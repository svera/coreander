package webserver

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cache"
	"github.com/gofiber/fiber/v3/middleware/favicon"
	"github.com/svera/coreander/v5/internal/i18n"
	"github.com/svera/coreander/v5/internal/index"
	"github.com/svera/coreander/v5/internal/versioncheck"
	"github.com/svera/coreander/v5/internal/webserver/controller/author"
	"github.com/svera/coreander/v5/internal/webserver/infrastructure"
	"github.com/svera/coreander/v5/internal/webserver/model"
	"golang.org/x/exp/slices"
)

var (
	//go:embed embedded
	embedded           embed.FS
	cssFS              fs.FS
	jsFS               fs.FS
	imagesFS           fs.FS
	translator         i18n.Translator
	supportedLanguages []string
)

type Config struct {
	Version                    string
	SessionTimeout             time.Duration
	RecoveryTimeout            time.Duration
	InvitationTimeout          time.Duration
	MinPasswordLength          int
	WordsPerMinute             float64
	TextRankEnabled            bool
	JwtSecret                  []byte
	Hostname                   string
	FQDN                       string
	Port                       int
	HomeDir                    string
	CacheDir                   string
	CacheMaxSize               int
	LibraryPath                string
	AuthorImageMaxWidth        int
	CoverMaxWidth              int
	RequireAuth                bool
	UploadDocumentMaxSize      int
	ClientStaticCacheTTL       int
	ClientDynamicImageCacheTTL int
	ServerStaticCacheTTL       int
	ServerDynamicImageCacheTTL int
	ReviewSourceConfigured     bool
	ReviewSourceCacheTTL       int
	ShareCommentMaxSize        int
	ShareMaxRecipients         int
	IllustratedMinAmount       int
	InviteEmailListMaxLength   int
	InviteMaxRecipients        int
	VersionChecker             *versioncheck.Checker
	// AuthorBioProvider enables author biographies on author pages when set.
	AuthorBioProvider author.BioProvider
	// AuthorProfileLinkProviders provide independently editable author profile links.
	AuthorProfileLinkProviders []author.ProfileLinkProvider
}

type Sender interface {
	Send(address, subject, body string) error
	SendBCC(addresses []string, subject, body string) error
	SendDocument(address, subject string, file []byte, fileName string) error
	From() string
}

type IndexInfo interface {
	IndexingProgress() (index.Progress, error)
	BackgroundProgress() ([]index.Progress, error)
	Languages() ([]string, error)
	Formats() ([]string, error)
}

func init() {
	var err error

	cssFS, err = fs.Sub(embedded, "embedded/css")
	if err != nil {
		log.Fatal(err)
	}

	jsFS, err = fs.Sub(embedded, "embedded/js")
	if err != nil {
		log.Fatal(err)
	}

	imagesFS, err = fs.Sub(embedded, "embedded/images")
	if err != nil {
		log.Fatal(err)
	}

	dir, err := fs.Sub(embedded, "embedded/translations")
	if err != nil {
		log.Fatal(err)
	}

	translator, err = i18n.New(dir, "en")
	if err != nil {
		log.Fatal(err)
	}

	supportedLanguages = translator.SupportedLanguages()
}

func SupportedLanguages() []string {
	return supportedLanguages
}

// ResolveFQDN uses the listening port unless fqdn includes an explicit port.
func ResolveFQDN(fqdn string, port int) string {
	host := strings.TrimPrefix(strings.TrimSuffix(fqdn, "]"), "[")
	if net.ParseIP(host) != nil || !strings.Contains(fqdn, ":") {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return fqdn
}

// New builds a new Fiber application and set up the required routes
func New(cfg Config, controllers Controllers, sender Sender, idx IndexInfo, usersRepository *model.UserRepository) *fiber.App {
	viewsFS, err := fs.Sub(embedded, "embedded/views")
	if err != nil {
		log.Fatal(err)
	}

	assetVersion := strconv.FormatInt(time.Now().Unix(), 10)
	engine, err := infrastructure.TemplateEngine(viewsFS, translator, assetVersion)
	if err != nil {
		log.Fatal(err)
	}
	engine.AddFunc("storedDocumentScore", controllers.Documents.StoredScore)
	engine.AddFunc("remainingTime", fmtRemainingTime)
	engine.AddFunc("backgroundProgress", func() fiber.Map {
		tasks, err := idx.BackgroundProgress()
		if err != nil {
			log.Printf("Error reading background progress: %s", err)
		}
		return fiber.Map{"Tasks": tasks, "Error": err != nil}
	})

	// UploadDocumentMaxSize <= 0 means "unlimited", but fiber has no such
	// sentinel for BodyLimit - it coerces any value <= 0 to its own 4MB
	// default - so pass the largest body limit fiber accepts instead.
	bodyLimit := cfg.UploadDocumentMaxSize * 1024 * 1024
	if cfg.UploadDocumentMaxSize <= 0 {
		bodyLimit = math.MaxInt32
	}

	app := fiber.New(fiber.Config{
		Views: engine, AppName: cfg.Version,
		PassLocalsToViews:            true,
		ErrorHandler:                 errorHandler,
		BodyLimit:                    bodyLimit,
		DisablePreParseMultipartForm: true,
		StreamRequestBody:            true,
	})

	app.Use(
		SetFQDN(cfg),
		favicon.New(),
		cache.New(cache.Config{
			Next: func(c fiber.Ctx) bool {
				return c.Path() == "/background-progress"
			},
			ExpirationGenerator: func(c fiber.Ctx, cfg *cache.Config) time.Duration {
				newCacheTime, _ := strconv.Atoi(c.GetRespHeader("Cache-Time", "0"))
				return time.Second * time.Duration(newCacheTime)
			},
		}),
		OneTimeMessages(),
	)
	addCompressMiddleware(app)

	worker, err := readerOfflineWorker(assetVersion)
	if err != nil {
		log.Fatal(err)
	}
	app.Get("/reader-service-worker.js", serveReaderOfflineWorker(worker))

	routes(app, controllers, cfg.JwtSecret, sender, translator, cfg, idx, usersRepository)
	return app
}

func chooseBestLanguage(c fiber.Ctx) string {
	lang := c.Query("l")
	if lang != "" {
		c.Cookie(&fiber.Cookie{
			Name:     "locale",
			Value:    lang,
			Path:     "/",
			MaxAge:   34560000, // 400 days which is the life limit imposed by Chrome
			Secure:   false,
			HTTPOnly: true,
		})
		return lang
	}
	lang = c.Cookies("locale")
	if !slices.Contains(supportedLanguages, lang) {
		lang = c.AcceptsLanguages(supportedLanguages...)
		if lang == "" {
			lang = "en"
		}
	}

	return lang
}

func errorHandler(c fiber.Ctx, err error) error {
	// Status code defaults to 500
	code := fiber.StatusInternalServerError
	// Retrieve the custom status code if it's a *fiber.Error
	var e *fiber.Error
	if errors.As(err, &e) {
		code = e.Code
	}

	session, _ := c.Locals("Session").(model.Session)
	// Send custom error page
	c.Status(code)

	// Only render the error page if the request is not an htmx request
	if c.Get("hx-request") == "true" {
		return nil
	}

	err = c.Render(
		fmt.Sprintf("errors/%d", code),
		fiber.Map{
			"Lang":    chooseBestLanguage(c),
			"Title":   "Error",
			"Session": session,
		},
		"layout")

	if err != nil {
		log.Println(err)
		// In case the Render fails
		return c.Status(fiber.StatusInternalServerError).SendString("Internal Server Error")
	}

	return nil
}
