package webserver

import (
	"github.com/spf13/afero"
	"github.com/svera/coreander/v5/internal/index"
	"github.com/svera/coreander/v5/internal/webserver/controller/annotation"
	"github.com/svera/coreander/v5/internal/webserver/controller/auth"
	"github.com/svera/coreander/v5/internal/webserver/controller/author"
	"github.com/svera/coreander/v5/internal/webserver/controller/completed"
	"github.com/svera/coreander/v5/internal/webserver/controller/document"
	"github.com/svera/coreander/v5/internal/webserver/controller/highlight"
	"github.com/svera/coreander/v5/internal/webserver/controller/home"
	"github.com/svera/coreander/v5/internal/webserver/controller/search"
	"github.com/svera/coreander/v5/internal/webserver/controller/series"
	"github.com/svera/coreander/v5/internal/webserver/controller/user"
	"github.com/svera/coreander/v5/internal/webserver/model"
	"gorm.io/gorm"
)

type Controllers struct {
	Annotations *annotation.Controller
	Auth        *auth.Controller
	Users       *user.Controller
	Completed   *completed.Controller
	Highlights  *highlight.Controller
	Documents   *document.Controller
	Home        *home.Controller
	Authors     *author.Controller
	Search      *search.Controller
	Series      *series.Controller
}

func SetupControllers(cfg Config, db *gorm.DB, idx *index.BleveIndexer, sender Sender, appFs afero.Fs, authorDataSource author.DataSource, reviewProvider document.ReviewProvider, dataSourceLinkProviders ...author.DataSourceLinkProvider) Controllers {
	usersRepository := &model.UserRepository{DB: db}
	invitationsRepository := &model.InvitationRepository{DB: db}
	highlightsRepository := &model.HighlightRepository{DB: db, Idx: idx, IllustratedMinAmount: cfg.IllustratedMinAmount}
	readingRepository := &model.ReadingRepository{DB: db, Idx: idx}
	annotationsRepository := &model.AnnotationRepository{DB: db}

	authCfg := auth.Config{
		MinPasswordLength: cfg.MinPasswordLength,
		Secret:            cfg.JwtSecret,
		Hostname:          cfg.Hostname,
		Port:              cfg.Port,
		SessionTimeout:    cfg.SessionTimeout,
		RecoveryTimeout:   cfg.RecoveryTimeout,
	}

	inviteListMax := cfg.InviteEmailListMaxLength
	if inviteListMax <= 0 {
		inviteListMax = 2000
	}
	inviteMaxRec := cfg.InviteMaxRecipients
	if inviteMaxRec <= 0 {
		inviteMaxRec = 50
	}
	usersCfg := user.Config{
		MinPasswordLength:        cfg.MinPasswordLength,
		WordsPerMinute:           cfg.WordsPerMinute,
		Secret:                   cfg.JwtSecret,
		InvitationTimeout:        cfg.InvitationTimeout,
		FQDN:                     cfg.FQDN,
		InviteEmailListMaxLength: inviteListMax,
		InviteMaxRecipients:      inviteMaxRec,
	}

	documentsCfg := document.Config{
		WordsPerMinute:        cfg.WordsPerMinute,
		HomeDir:               cfg.HomeDir,
		CoverMaxWidth:         cfg.CoverMaxWidth,
		CacheDir:              cfg.CacheDir,
		CacheMaxSize:          cfg.CacheMaxSize,
		Hostname:              cfg.Hostname,
		Port:                  cfg.Port,
		UploadDocumentMaxSize: cfg.UploadDocumentMaxSize,
		ClientImageCacheTTL:   cfg.ClientDynamicImageCacheTTL,
		ServerImageCacheTTL:   cfg.ServerDynamicImageCacheTTL,
		ShareCommentMaxSize:   cfg.ShareCommentMaxSize,
		ShareMaxRecipients:    cfg.ShareMaxRecipients,
	}

	authorsCfg := author.Config{
		WordsPerMinute:         cfg.WordsPerMinute,
		CacheDir:               cfg.CacheDir,
		CacheMaxSize:           cfg.CacheMaxSize,
		AuthorImageMaxWidth:    cfg.AuthorImageMaxWidth,
		ClientImageCacheTTL:    cfg.ClientDynamicImageCacheTTL,
		ServerImageCacheTTL:    cfg.ServerDynamicImageCacheTTL,
		ReviewSourceConfigured: cfg.ReviewSourceConfigured,
	}

	seriesCfg := series.Config{
		WordsPerMinute:         cfg.WordsPerMinute,
		ReviewSourceConfigured: cfg.ReviewSourceConfigured,
	}

	searchCfg := search.Config{
		WordsPerMinute:         cfg.WordsPerMinute,
		ReviewSourceConfigured: cfg.ReviewSourceConfigured,
	}

	homeCfg := home.Config{
		LibraryPath:     cfg.LibraryPath,
		CoverMaxWidth:   cfg.CoverMaxWidth,
		LatestDocsLimit: 6,
	}

	authorsController := author.NewController(highlightsRepository, readingRepository, sender, idx, authorsCfg, authorDataSource, appFs, imagesFS, dataSourceLinkProviders...)
	if cfg.AuthorBioProvider != nil {
		authorsController.SetBioProvider(cfg.AuthorBioProvider)
	}
	go authorsController.MigrateJPEGsToWebP()

	searchDataSourceLinkProviders := make([]search.AuthorDataSourceLinkProvider, len(dataSourceLinkProviders))
	for i, provider := range dataSourceLinkProviders {
		searchDataSourceLinkProviders[i] = provider
	}

	return Controllers{
		Annotations: annotation.NewController(annotationsRepository, idx),
		Auth:        auth.NewController(usersRepository, sender, authCfg, translator),
		Users:       user.NewController(usersRepository, invitationsRepository, usersCfg, sender, translator),
		Completed:   completed.NewController(readingRepository, idx),
		Highlights:  highlight.NewController(highlightsRepository, readingRepository, usersRepository, sender, cfg.WordsPerMinute, cfg.ReviewSourceConfigured, idx),
		Documents:   document.NewController(highlightsRepository, usersRepository, readingRepository, annotationsRepository, sender, idx, appFs, documentsCfg, translator, reviewProvider, authorDataSource, dataSourceLinkProviders...),
		Home:        home.NewController(highlightsRepository, readingRepository, sender, idx, homeCfg),
		Authors:     authorsController,
		Search:      search.NewController(highlightsRepository, readingRepository, sender, idx, searchCfg, searchDataSourceLinkProviders...),
		Series:      series.NewController(highlightsRepository, readingRepository, sender, idx, seriesCfg, appFs)}
}
