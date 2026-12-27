package main

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/pbnjay/memory"
	"gorm.io/gorm"

	"github.com/alecthomas/kong"
	"github.com/spf13/afero"
	"github.com/svera/coreander/v5/internal/biography"
	"github.com/svera/coreander/v5/internal/datasource/biblioreads"
	"github.com/svera/coreander/v5/internal/datasource/wikidata"
	"github.com/svera/coreander/v5/internal/index"
	"github.com/svera/coreander/v5/internal/metadata"
	"github.com/svera/coreander/v5/internal/versioncheck"
	"github.com/svera/coreander/v5/internal/webserver"
	authorcontroller "github.com/svera/coreander/v5/internal/webserver/controller/author"
	"github.com/svera/coreander/v5/internal/webserver/controller/document"
	"github.com/svera/coreander/v5/internal/webserver/infrastructure"
	"github.com/svera/coreander/v5/internal/webserver/model"
)

var version string = "unknown"

const documentsIndexPath = "/.coreander/documents_index"
const authorsIndexPath = "/.coreander/authors_index"
const databasePath = "/.coreander/database.db"

var (
	input                CLIInput
	appFs                afero.Fs
	idx                  *index.BleveIndexer
	biblioreadsClient    *biblioreads.Client
	db                   *gorm.DB
	homeDir              string
	err                  error
	metadataReaders      map[string]metadata.Reader
	sender               webserver.Sender
	resolvedIndexWorkers int
)

func main() {
	ctx := kong.Parse(&input, kong.Description(`
		Coreander is a document management system which indexes metadata from documents in a library and allows users to search and read them through a web interface.
	`),
		// The defaultXxx entries interpolate CLIInput's struct tags (via
		// kong's "${name}" syntax) from index's own DefaultXxx constants, so
		// the CLI flag's advertised default and NewBleve's zero-value
		// fallback can never drift apart from a hand-copied literal going
		// stale in one place.
		kong.Vars{
			"version":                               version,
			"defaultMaxSimilarityCandidates":        fmt.Sprint(index.DefaultMaxSimilarityCandidates),
			"defaultMinSimilarityScoreRatio":        fmt.Sprint(index.DefaultMinSimilarityScoreRatio),
			"defaultMaxSimilarityPhrases":           fmt.Sprint(index.DefaultMaxSimilarityPhrases),
			"defaultMaxSimilarityPhraseFrequency":   fmt.Sprint(index.DefaultMaxSimilarityPhraseFrequency),
			"defaultMinSimilaritySharedPhrases":     fmt.Sprint(index.DefaultMinSimilaritySharedPhrases),
			"defaultMaxSimilaritySubjectFrequency":  fmt.Sprint(index.DefaultMaxSimilaritySubjectFrequency),
			"defaultCommonTextRankEntryRatio":       fmt.Sprint(index.DefaultCommonTextRankEntryRatio),
			"defaultMinCommonTextRankAbsoluteCount": fmt.Sprint(index.DefaultMinCommonTextRankAbsoluteCount),
			"defaultPruneChangeTriggerRatio":        fmt.Sprint(index.DefaultPruneChangeTriggerRatio),
		},
	)

	if ctx.Error != nil {
		log.Fatalf("Error parsing configuration: %s", ctx.Error)
	}

	log.Printf("Coreander version %s starting\n", version)

	resolvedIndexWorkers = index.ResolveMetadataWorkers(input.IndexWorkers)
	if input.IndexWorkers == 0 {
		log.Printf("INDEX_WORKERS is 0 (automatic), using %d metadata workers (%d CPUs)", resolvedIndexWorkers, runtime.NumCPU())
	}

	maxTextRankWords := input.MaxTextRankWords
	if maxTextRankWords == -1 {
		totalRAM := memory.TotalMemory()
		maxTextRankWords = index.DefaultMaxTextRankWords(totalRAM, resolvedIndexWorkers)
		log.Printf("MAX_TEXTRANK_WORDS is -1 (automatic), using %d (based on %d MB total RAM and %d workers)", maxTextRankWords, totalRAM/1024/1024, resolvedIndexWorkers)
	}

	homeDir, err = os.UserHomeDir()
	if err != nil {
		log.Fatal("Error retrieving user home dir")
	}

	if _, err := os.Stat(input.LibPath); os.IsNotExist(err) {
		log.Fatalf("Directory '%s' does not exist, exiting", input.LibPath)
	}

	appFs = afero.NewOsFs()
	metadataReaders = map[string]metadata.Reader{
		".epub": metadata.NewEpubReader(),
		".pdf":  metadata.PdfReader{Fs: appFs},
	}

	var documentsIndex, authorsIndex bleve.Index
	var needsReindex bool
	documentsIndex, authorsIndex, needsReindex = getIndexes(appFs, input.IllustratedMinSize, input.MinOccurrenceRatio, maxTextRankWords)
	var documentEnrichers []index.DocumentEnricher
	biblioReadsAdapter := biblioreads.NewEnricher(nil)
	if len(input.ReviewSourceInstances) > 0 {
		biblioreadsClient = biblioreads.NewClient(
			biblioreads.WithInstances(input.ReviewSourceInstances),
			biblioreads.WithCacheTTL(time.Duration(input.ReviewSourceCacheTTL)*time.Second),
		)
		biblioReadsAdapter = biblioreads.NewEnricher(biblioreadsClient)
		documentEnrichers = append(documentEnrichers, biblioReadsAdapter)
	} else {
		log.Println("Review lookups disabled: configure review-source-instances with self-hosted endpoints or endpoints whose operators permit automation.")
	}
	idx = index.NewBleve(documentsIndex, authorsIndex, appFs, input.LibPath, metadataReaders, index.Config{
		IllustratedMinAmount:           input.IllustratedMinAmount,
		IllustratedMinSize:             input.IllustratedMinSize,
		MinOccurrenceRatio:             input.MinOccurrenceRatio,
		MaxSimilarityCandidates:        input.MaxSimilarityCandidates,
		MinSimilarityScoreRatio:        input.MinSimilarityScoreRatio,
		MaxSimilarityPhrases:           input.MaxSimilarityPhrases,
		MaxSimilarityPhraseFrequency:   input.MaxSimilarityPhraseFrequency,
		MinSimilaritySharedPhrases:     input.MinSimilaritySharedPhrases,
		MaxSimilaritySubjectFrequency:  input.MaxSimilaritySubjectFrequency,
		MaxTextRankWords:               maxTextRankWords,
		CommonTextRankEntryRatio:       input.CommonTextRankEntryRatio,
		MinCommonTextRankAbsoluteCount: input.MinCommonTextRankAbsoluteCount,
		PruneChangeTriggerRatio:        input.PruneChangeTriggerRatio,
		TextRankEnrichWorkers:          resolvedIndexWorkers,
		DocumentEnrichers:              documentEnrichers,
	})
	biblioReadsAdapter.SetIndex(idx)
	// If index was newly created or recreated, force reindexing
	if needsReindex {
		input.ForceIndexing = true
	}

	db = infrastructure.Connect(homeDir+databasePath, input.WordsPerMinute)
	defer idx.Close()

	idx.BeginIndexing()
	indexReady := make(chan struct{})
	go startIndex(idx, input.BatchSize, input.LibPath, resolvedIndexWorkers, indexReady)
	stopRefresh := func() {}
	if input.ReviewSourceRefreshStart != nil {
		stopRefresh = biblioreads.StartScheduledRefresh(indexReady, idx, biblioreadsClient, input.BatchSize, biblioreads.RefreshSchedule{
			StartHour: *input.ReviewSourceRefreshStart, EndHour: *input.ReviewSourceRefreshEnd,
			Frequency: input.ReviewSourceRefreshFrequency,
		})
	}
	defer stopRefresh()

	sender = &infrastructure.NoEmail{}
	if input.SmtpServer != "" && input.SmtpUser != "" && input.SmtpPassword != "" {
		sender = &infrastructure.SMTP{
			Server:   input.SmtpServer,
			Port:     input.SmtpPort,
			User:     input.SmtpUser,
			Password: input.SmtpPassword,
		}
	}

	webserverConfig := webserver.Config{
		Version:                    version,
		MinPasswordLength:          input.MinPasswordLength,
		WordsPerMinute:             input.WordsPerMinute,
		TextRankEnabled:            input.MinOccurrenceRatio > 0,
		JwtSecret:                  []byte(input.JwtSecret),
		FQDN:                       webserver.ResolveFQDN(input.FQDN, input.Port),
		Port:                       input.Port,
		HomeDir:                    homeDir,
		CacheDir:                   input.CacheDir,
		CacheMaxSize:               input.CacheMaxSize,
		LibraryPath:                input.LibPath,
		AuthorImageMaxWidth:        input.AuthorImageMaxWidth,
		CoverMaxWidth:              input.CoverMaxWidth,
		RequireAuth:                input.RequireAuth,
		UploadDocumentMaxSize:      input.UploadDocumentMaxSize,
		ClientStaticCacheTTL:       input.ClientStaticCacheTTL,
		ClientDynamicImageCacheTTL: input.ClientDynamicImageCacheTTL,
		ServerStaticCacheTTL:       input.ServerStaticCacheTTL,
		ServerDynamicImageCacheTTL: input.ServerDynamicImageCacheTTL,
		ReviewSourceConfigured:     len(input.ReviewSourceInstances) > 0,
		ReviewSourceCacheTTL:       input.ReviewSourceCacheTTL,
		ShareCommentMaxSize:        input.ShareCommentMaxSize,
		ShareMaxRecipients:         input.ShareMaxRecipients,
		IllustratedMinAmount:       input.IllustratedMinAmount,
		InviteEmailListMaxLength:   input.InviteEmailListMaxLength,
		InviteMaxRecipients:        input.InviteMaxRecipients,
	}

	webserverConfig.SessionTimeout, err = time.ParseDuration(fmt.Sprintf("%fh", input.SessionTimeout))
	if err != nil {
		log.Fatal(fmt.Errorf("wrong value for session timeout"))
	}

	webserverConfig.RecoveryTimeout, err = time.ParseDuration(fmt.Sprintf("%fh", input.RecoveryTimeout))
	if err != nil {
		log.Fatal(fmt.Errorf("wrong value for recovery timeout"))
	}

	webserverConfig.InvitationTimeout, err = time.ParseDuration(fmt.Sprintf("%fh", input.InvitationTimeout))
	if err != nil {
		log.Fatal(fmt.Errorf("wrong value for invitation timeout"))
	}

	if webserverConfig.CacheDir == "" {
		webserverConfig.CacheDir = homeDir + "/.coreander/cache"
		if _, err := os.Stat(webserverConfig.CacheDir); os.IsNotExist(err) {
			if err = os.MkdirAll(webserverConfig.CacheDir, os.ModePerm); err != nil {
				log.Fatal(err)
			}
			log.Printf("Created cache folder at %s\n", webserverConfig.CacheDir)
		}
	}

	versionChecker := versioncheck.New(version)
	versionChecker.Start()
	webserverConfig.VersionChecker = versionChecker

	dataSource := wikidata.NewWikidataSource(wikidata.Gowikidata{})

	var reviewProvider document.ReviewProvider
	biblioReads := biblioreads.NewReviewProvider(biblioreadsClient, biblioReadsAdapter)
	webserverConfig.AuthorBioProvider = biography.NewService(wikidata.NewBioSource(), nil, idx)
	webserverConfig.AuthorProfileLinkProviders = []authorcontroller.ProfileLinkProvider{
		biblioreads.NewBioSource(nil),
	}
	if biblioreadsClient != nil {
		reviewProvider = biblioReads
	}
	controllers := webserver.SetupControllers(webserverConfig, db, idx, sender, appFs, dataSource, reviewProvider, dataSource, biblioReads)
	usersRepository := &model.UserRepository{DB: db}
	app := webserver.New(webserverConfig, controllers, sender, idx, usersRepository)
	if strings.ToLower(input.FQDN) == "localhost" {
		fmt.Printf("Warning: using \"localhost\" as FQDN. Links using this FQDN won't be accessible outside this system.\n")
	}
	log.Printf("Started listening on port %d\n", input.Port)
	if err := app.Listen(fmt.Sprintf(":%d", input.Port), fiber.ListenConfig{DisableStartupMessage: true}); err != nil {
		log.Printf("Server stopped with error: %s", err)
		stopRefresh()
		idx.Close()
		os.Exit(1)
	}
}

func startIndex(idx *index.BleveIndexer, batchSize int, libPath string, indexWorkers int, ready chan<- struct{}) {
	start := time.Now().Unix()
	log.Printf("Indexing documents at %s, this can take a while depending on the size of your library.", libPath)
	err := idx.AddLibrary(batchSize, input.ForceIndexing, indexWorkers)
	if err != nil {
		log.Fatal(err)
	}
	end := time.Now().Unix()
	dur, _ := time.ParseDuration(fmt.Sprintf("%ds", end-start))
	log.Printf("Indexing finished, took %d seconds", int(dur.Seconds()))
	close(ready)

	// Network-bound, so it runs alongside the CPU-bound TextRank enrichment.
	go func() {
		if err := idx.EnrichDocuments(batchSize); err != nil {
			log.Printf("Error enriching documents with provider data: %s", err)
		}
	}()

	if err := idx.EnrichTextRankKeywords(batchSize, indexWorkers); err != nil {
		log.Printf("Error enriching documents with TextRank keywords: %s", err)
	}

	dataSource := wikidata.NewWikidataSource(wikidata.Gowikidata{})
	if err := idx.EnrichAuthorsFromDataSource(dataSource, webserver.SupportedLanguages(), index.DefaultAuthorEnrichInterval); err != nil {
		log.Printf("Error enriching authors from Wikidata: %s", err)
	}

	idx.StartFileWatcher()
}

func getIndexes(fs afero.Fs, illustratedMinSize, minOccurrenceRatio float64, maxTextRankWords int) (bleve.Index, bleve.Index, bool) {
	needsReindex := false
	authorsIndexCreated := false

	// Open or create documents index
	documentsPath := homeDir + documentsIndexPath
	if err := index.RecoverDocumentsIndex(documentsPath); err != nil {
		log.Fatal(err)
	}
	documentsIndex, err := bleve.Open(documentsPath)
	if err == bleve.ErrorIndexPathDoesNotExist {
		log.Println("No documents index found, creating a new one.")
		documentsIndex = index.CreateDocumentsIndex(homeDir + documentsIndexPath)
		needsReindex = true
	} else if err != nil {
		log.Fatal(err)
	}

	// Open or create authors index
	authorsIndex, err := index.OpenAuthorsIndex(homeDir+authorsIndexPath, input.BatchSize)
	if err == bleve.ErrorIndexPathDoesNotExist {
		log.Println("No authors index found, creating a new one.")
		authorsIndex = index.CreateAuthorsIndex(homeDir + authorsIndexPath)
		authorsIndexCreated = true
	} else if err != nil {
		log.Fatal(err)
	}

	// Check documents index version
	version, err := documentsIndex.GetInternal([]byte("version"))
	if err != nil {
		log.Fatal(err)
	}
	if string(version) == "v13" && !input.ForceIndexing {
		log.Printf("Migrating documents index from v13 to %s.", index.DocumentVersion)
		documentsIndex, err = index.MigrateDocumentsIndexV13(documentsIndex, documentsPath, input.BatchSize)
		if err != nil {
			log.Fatal(err)
		}
		version = []byte(index.DocumentVersion)
	}
	reindexDocuments := slices.Contains([]string{
		"v1", "v2", "v3", "v4", "v5", "v6", "v7",
		"v8", "v9", "v10", "v11", "v12", "v13",
	}, string(version))
	if !reindexDocuments && string(version) != index.DocumentVersion {
		log.Fatalf("Unsupported documents index version %q; preserving the index instead of recreating it.", version)
	}
	if reindexDocuments {
		log.Printf("Documents index version %s found, recreating with %s mapping and reindexing the library.", version, index.DocumentVersion)
	}

	// Rebuild index if TextRank or illustration configuration changed (stored in index metadata).
	if !needsReindex && !reindexDocuments {
		reindexForConfig, err := index.NeedsReindex(documentsIndex, illustratedMinSize, minOccurrenceRatio, maxTextRankWords)
		if err != nil {
			log.Fatal(err)
		}
		if reindexForConfig {
			log.Println("Illustrated min size, min occurrence ratio, or max TextRank words config changed, recreating documents index.")
			reindexDocuments = true
		}
	}
	if reindexDocuments {
		if err = documentsIndex.Close(); err != nil {
			log.Fatal(err)
		}
		if err = fs.RemoveAll(homeDir + documentsIndexPath); err != nil {
			log.Fatal(err)
		}
		documentsIndex = index.CreateDocumentsIndex(homeDir + documentsIndexPath)
		needsReindex = true
	}

	// Check authors index version
	version, err = authorsIndex.GetInternal([]byte("version"))
	if err != nil {
		log.Fatal(err)
	}
	if string(version) == "" || string(version) != index.AuthorVersion {
		log.Println("Old version authors index found, recreating with new mapping.")
		if err = authorsIndex.Close(); err != nil {
			log.Fatal(err)
		}
		if err = fs.RemoveAll(homeDir + authorsIndexPath); err != nil {
			log.Fatal(err)
		}
		authorsIndex = index.CreateAuthorsIndex(homeDir + authorsIndexPath)
		if !needsReindex {
			// Authors mapping changed but documents are fine: rebuild authors from existing documents index.
			tmpIdx := index.NewBleve(documentsIndex, authorsIndex, nil, "", nil, index.Config{})
			if err = tmpIdx.RebuildAuthorsFromDocuments(input.BatchSize); err != nil {
				log.Fatal(err)
			}
		}
	} else if authorsIndexCreated && !needsReindex {
		// A missing authors index can be rebuilt from the existing documents index,
		// without forcing a scan of the library files.
		tmpIdx := index.NewBleve(documentsIndex, authorsIndex, nil, "", nil, index.Config{})
		if err = tmpIdx.RebuildAuthorsFromDocuments(input.BatchSize); err != nil {
			log.Fatal(err)
		}
	}

	return documentsIndex, authorsIndex, needsReindex
}
