package webserver

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/svera/coreander/v5/internal/i18n"
	"github.com/svera/coreander/v5/internal/webserver/model"
	"github.com/svera/coreander/v5/internal/webserver/view"
)

func routes(app *fiber.App, controllers Controllers, jwtSecret []byte, sender Sender, translator i18n.Translator, cfg Config, idx IndexInfo, usersRepository *model.UserRepository) {
	// Middlewares
	var (
		allowIfNotLoggedIn          = AllowIfNotLoggedIn(jwtSecret)
		alwaysRequireAuthentication = AlwaysRequireAuthentication(jwtSecret, sender, translator, usersRepository, cfg.VersionChecker)
		configurableAuthentication  = ConfigurableAuthentication(jwtSecret, sender, translator, cfg.RequireAuth, usersRepository, cfg.VersionChecker)
	)

	staticCacheControl := fmt.Sprintf("public, max-age=%d, immutable", cfg.ClientStaticCacheTTL)
	staticCacheTime := fmt.Sprintf("%d", cfg.ServerStaticCacheTTL)

	app.Use("/css", func(c fiber.Ctx) error {
		// Set cache control headers for CSS and font files
		c.Set("Cache-Control", staticCacheControl)
		c.Append("Cache-Time", staticCacheTime)
		return c.Next()
	}, static.New("", static.Config{
		FS: cssFS,
	}))

	app.Use("/js", func(c fiber.Ctx) error {
		// Set cache control headers for JS files
		c.Set("Cache-Control", staticCacheControl)
		c.Append("Cache-Time", staticCacheTime)
		return c.Next()
	}, static.New("", static.Config{
		FS: jsFS,
	}))

	app.Use("/images", func(c fiber.Ctx) error {
		// Set cache control headers for image files
		c.Set("Cache-Control", staticCacheControl)
		c.Append("Cache-Time", staticCacheTime)
		return c.Next()
	}, static.New("", static.Config{
		FS: imagesFS,
	}))

	app.Use(func(c fiber.Ctx) error {
		c.Locals("Version", c.App().Config().AppName)
		c.Locals("SupportedLanguages", supportedLanguages)
		c.Locals("Lang", chooseBestLanguage(c))
		c.Locals("DataSourceName", controllers.Documents.DataSourceName())
		q := c.Queries()
		delete(q, "l")
		c.Locals("URLPath", c.Path())
		c.Locals("QueryString", view.ToQueryString(q))
		return c.Next()
	})

	app.Use(SetConfigLocals(cfg), SetProgress(idx))

	// Set available languages for the language filter
	app.Use(SetAvailableLanguages(idx))

	// Determine which format-dependent filters (pages, reading time) apply to this library
	app.Use(SetSearchFilterAvailability(idx, cfg.TextRankEnabled))

	// Set email sending configuration (must be early so it's available in all routes)
	app.Use(SetEmailSendingConfigured(sender))

	app.Get("/background-progress", configurableAuthentication, func(c fiber.Ctx) error {
		c.Set("Cache-Control", "no-store")
		return c.Render("partials/background-progress", fiber.Map{})
	})

	app.Get("/sessions/new", allowIfNotLoggedIn, controllers.Auth.Login)
	app.Post("/sessions", allowIfNotLoggedIn, controllers.Auth.SignIn)
	app.Get("/recover", allowIfNotLoggedIn, controllers.Auth.Recover)
	app.Post("/recover", allowIfNotLoggedIn, controllers.Auth.Request)
	app.Get("/reset-password", allowIfNotLoggedIn, controllers.Auth.EditPassword)
	app.Post("/reset-password", allowIfNotLoggedIn, controllers.Auth.UpdatePassword)
	app.Delete("/sessions", alwaysRequireAuthentication, controllers.Auth.SignOut)

	// Public routes for invitation acceptance (must be before usersGroup)
	app.Get("/invite", allowIfNotLoggedIn, controllers.Users.AcceptInviteForm)
	app.Post("/invite", allowIfNotLoggedIn, controllers.Users.AcceptInvite)

	usersGroup := app.Group("/users", alwaysRequireAuthentication)

	usersGroup.Get("/", RequireAdmin, controllers.Users.List)
	usersGroup.Get("/new", RequireAdmin, controllers.Users.New)
	usersGroup.Post("/", RequireAdmin, controllers.Users.Create)
	usersGroup.Post("/invite", RequireAdmin, controllers.Users.SendInvite)
	usersGroup.Get("/share-recipients", controllers.Users.ShareRecipients)
	app.Get("/completed", alwaysRequireAuthentication, controllers.Completed.Completed)
	usersGroup.Get("/:username", controllers.Users.Edit)
	usersGroup.Put("/:username", controllers.Users.Update)
	usersGroup.Delete("/:username", controllers.Users.Delete)

	docsGroup := app.Group("/documents")
	app.Get("/upload", alwaysRequireAuthentication, RequireAdmin, controllers.Documents.UploadForm)
	docsGroup.Post("/", alwaysRequireAuthentication, RequireAdmin, controllers.Documents.Upload)
	docsGroup.Delete("/:slug", alwaysRequireAuthentication, RequireAdmin, controllers.Documents.Delete)
	docsGroup.Put("/:slug/review-link", alwaysRequireAuthentication, RequireAdmin, controllers.Documents.UpdateReviewLink)

	// Authentication requirement is configurable for all routes below this middleware
	app.Use(configurableAuthentication)

	// Set action preferences for templates (after authentication so Session is available)
	app.Use(SetActionPreferences(sender))

	highlightsGroup := app.Group("/highlights", alwaysRequireAuthentication)
	highlightsGroup.Get("/", controllers.Highlights.List)
	highlightsGroup.Post("/:slug", controllers.Highlights.Create)
	highlightsGroup.Delete("/:slug", controllers.Highlights.Delete)

	docsGroup.Get("/:slug/cover", controllers.Documents.Cover)
	// The detail page's similar-documents widget loads this htmx-side for its
	// small preview (?widget=1); anything else - the full page itself, or the
	// filter sidebar's own htmx-driven updates while browsing it, which also
	// hit this same URL - gets the full similar-to search results, so the
	// "similar to X" search keeps living under its own URL rather than
	// /search. Can't key this off the hx-request header alone: both the
	// widget's load and the filter sidebar's updates are htmx requests.
	docsGroup.Get("/:slug/similar", func(c fiber.Ctx) error {
		if c.Query("widget") == "1" {
			return controllers.Documents.Similar(c)
		}
		c.Locals("SimilarToSlug", c.Params("slug"))
		return controllers.Search.SearchDocuments(c)
	})
	docsGroup.Get("/:slug/score", controllers.Documents.Score)
	docsGroup.Get("/:slug/reviews", controllers.Documents.Reviews)
	docsGroup.Get("/:slug/read", controllers.Documents.Reader)
	docsGroup.Get("/:slug/annotations", alwaysRequireAuthentication, controllers.Annotations.List)
	docsGroup.Post("/:slug/annotations", alwaysRequireAuthentication, controllers.Annotations.Save)
	docsGroup.Delete("/:slug/annotations", alwaysRequireAuthentication, controllers.Annotations.Delete)
	docsGroup.Get("/:slug/position", alwaysRequireAuthentication, controllers.Documents.GetPosition)
	docsGroup.Put("/:slug/position", alwaysRequireAuthentication, controllers.Documents.UpdatePosition)
	docsGroup.Post("/:slug/complete", alwaysRequireAuthentication, controllers.Completed.ToggleComplete)
	docsGroup.Put("/:slug/complete", alwaysRequireAuthentication, controllers.Completed.ToggleComplete)
	docsGroup.Get("/:slug/download", controllers.Documents.Download)
	docsGroup.Post("/:slug/send", alwaysRequireAuthentication, controllers.Documents.Send)
	docsGroup.Post("/:slug/share", alwaysRequireAuthentication, controllers.Documents.Share)
	docsGroup.Get("/:slug", controllers.Documents.Detail)
	docsGroup.Get("/", controllers.Search.SearchDocuments)

	app.Get("/subjects", controllers.Search.Subjects)

	app.Get("/authors/:slug.:extension<regex(webp)$/i>", controllers.Authors.Image)
	app.Get("/authors", controllers.Search.SearchAuthors)
	app.Get("/authors/:slug", controllers.Authors.Documents)
	app.Get("/authors/:slug/summary", controllers.Authors.Summary)
	app.Get("/authors/:slug/bio", controllers.Authors.Bio)
	app.Post("/authors/:slug/bio", alwaysRequireAuthentication, RequireAdmin, controllers.Authors.RefreshBio)
	app.Put("/authors/:slug", alwaysRequireAuthentication, RequireAdmin, controllers.Authors.Update)
	app.Put("/authors/:slug/goodreads-profile", alwaysRequireAuthentication, RequireAdmin, controllers.Authors.UpdateGoodreadsProfile)
	app.Post("/authors/:slug/image", alwaysRequireAuthentication, RequireAdmin, controllers.Authors.UploadImage)

	app.Get("/series/:slug", controllers.Series.Documents)

	app.Get("/resume-reading", alwaysRequireAuthentication, controllers.Home.ResumeReading)
	app.Get("/search", controllers.Search.Search)
	app.Get("/", controllers.Home.Index)
}
