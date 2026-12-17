package author

import (
	"io/fs"

	"github.com/rickb777/date/v2"
	"github.com/spf13/afero"
	datasourcemodel "github.com/svera/coreander/v5/internal/datasource/model"
	"github.com/svera/coreander/v5/internal/index"
	"github.com/svera/coreander/v5/internal/result"
	"github.com/svera/coreander/v5/internal/webserver/model"
)

type Sender interface {
	From() string
}

type ProfileInputProvider interface {
	ProfileServiceName() string
	ProfileValue(author index.Author) string
}

type AuthorDataSourceProfileProvider interface {
	ProfileInputProvider
	ReferenceKey() string
}

type ProfileLinkProvider interface {
	AuthorDataSourceProfileProvider
	NormalizeAuthorID(value string) (string, error)
}

type ProfileInput struct {
	Name         string
	ServiceName  string
	Value        string
	Method       string
	Action       string
	FormID       string
	Indicator    string
	Disabled     string
	Invalid      bool
	ErrorMessage string
	ErrorID      string
}

func NewProfileInput(provider ProfileInputProvider, author index.Author, name, method, action string) ProfileInput {
	return ProfileInput{
		Name: name, ServiceName: provider.ProfileServiceName(), Value: provider.ProfileValue(author),
		Method: method, Action: action,
	}
}

func AuthorDataSourceReference(author index.Author, provider AuthorDataSourceProfileProvider) string {
	key := "wikidata"
	if provider != nil {
		key = provider.ReferenceKey()
	}
	return author.DataSourceReferences[key]
}

func NewSourceProfileInput(provider AuthorDataSourceProfileProvider, author index.Author, style string) ProfileInput {
	action := "/authors/" + author.Slug + "?source=" + provider.ReferenceKey()
	if style == "clear" {
		action += "&style=clear"
	}
	return NewProfileInput(provider, author, "sourceID", "put", action)
}

// IdxReader defines a set of author reading operations over an index
type IdxReader interface {
	SearchAuthors(searchFields index.AuthorSearchFields, page, resultsPerPage int) (result.Paginated[[]index.Author], error)
	SearchByAuthor(searchFields index.SearchFields, page, resultsPerPage int) (result.Paginated[[]index.Document], error)
	FirstAuthorPublicationDateUpperBound(slug string) (date.Date, error)
	Author(slug, lang string) (index.Author, error)
	IndexAuthor(author index.Author) error
	UpdateAuthorDataSourceReference(slug, source, value string) error
	Languages() ([]string, error)
}

type highlightsRepository interface {
	HighlightedPaginatedResult(userID int, results result.Paginated[[]model.AugmentedDocument]) result.Paginated[[]model.AugmentedDocument]
}

type readingRepository interface {
	CompletedPaginatedResult(userID int, results result.Paginated[[]model.AugmentedDocument]) result.Paginated[[]model.AugmentedDocument]
}

type Config struct {
	WordsPerMinute         float64
	CacheDir               string
	CacheMaxSize           int
	AuthorImageMaxWidth    int
	ClientImageCacheTTL    int
	ServerImageCacheTTL    int
	ReviewSourceConfigured bool
	ProfileLinkProviders   []ProfileLinkProvider
}

type Controller struct {
	hlRepository            highlightsRepository
	readingRepository       readingRepository
	idx                     IdxReader
	sender                  Sender
	config                  Config
	dataSource              DataSource
	appFs                   afero.Fs
	embeddedImagesFS        fs.FS
	dataSourceLinkProviders []model.DataSourceLinkProvider
	profileLinkProviders    []ProfileLinkProvider
	bioProvider             BioProvider
}

func NewController(hlRepository highlightsRepository, readingRepository readingRepository, sender Sender, idx IdxReader, cfg Config, dataSource DataSource, appFs afero.Fs, embeddedImagesFS fs.FS, dataSourceLinkProviders ...model.DataSourceLinkProvider) *Controller {
	return &Controller{
		hlRepository:            hlRepository,
		readingRepository:       readingRepository,
		idx:                     idx,
		sender:                  sender,
		config:                  cfg,
		dataSource:              dataSource,
		appFs:                   appFs,
		embeddedImagesFS:        embeddedImagesFS,
		dataSourceLinkProviders: dataSourceLinkProviders,
		profileLinkProviders:    cfg.ProfileLinkProviders,
	}
}

func (a *Controller) authorDataSourceLinks(author index.Author, language string) []datasourcemodel.DataSourceLink {
	return model.DataSourceLinks(author, language, a.dataSourceLinkProviders...)
}

func (a *Controller) profileInputs(author index.Author, lang, style, invalidName, submittedValue, invalidSource string) []ProfileInput {
	var inputs []ProfileInput
	if a.dataSource != nil {
		input := NewSourceProfileInput(a.dataSource, author, style)
		if invalidName == input.Name && invalidSource == a.dataSource.ReferenceKey() {
			input.Value = submittedValue
			input.Invalid = true
			input.ErrorMessage = "Enter a valid profile URL or ID."
			input.ErrorID = "profile-error-" + author.Slug
		}
		inputs = append(inputs, input)
	}
	for _, provider := range a.profileLinkProviders {
		if a.dataSource != nil && provider.ReferenceKey() == a.dataSource.ReferenceKey() {
			continue
		}
		if a.bioProvider != nil && a.bioProvider.ProfileServiceName() == provider.ProfileServiceName() {
			continue
		}
		input := NewSourceProfileInput(provider, author, style)
		if invalidName == input.Name && invalidSource == provider.ReferenceKey() {
			input.Value = submittedValue
			input.Invalid = true
			input.ErrorMessage = "Enter a valid profile URL or ID."
			input.ErrorID = "profile-error-" + author.Slug
		}
		inputs = append(inputs, input)
	}
	_, unifiedBio := a.metadataBioProvider()
	if a.bioProvider != nil && !unifiedBio {
		input := NewProfileInput(a.bioProvider, author, a.bioProvider.ProfileInputName(), "post", "/authors/"+author.Slug+"/bio")
		if provider, ok := a.bioProvider.(interface {
			ProfileValueForLanguage(index.Author, string) string
		}); ok {
			input.Value = provider.ProfileValueForLanguage(author, lang)
		}
		input.FormID = "author-bio-refresh"
		input.Indicator = "#author-bio"
		input.Disabled = "find button"
		if invalidName == input.Name && invalidSource == "" {
			input.Value = submittedValue
			input.Invalid = true
			input.ErrorMessage = "Enter a valid profile URL or ID."
			input.ErrorID = "profile-error-" + author.Slug
		}
		inputs = append(inputs, input)
	}
	return inputs
}
