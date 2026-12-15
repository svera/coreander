package search

import (
	datasourcemodel "github.com/svera/coreander/v5/internal/datasource/model"
	"github.com/svera/coreander/v5/internal/index"
	"github.com/svera/coreander/v5/internal/result"
	"github.com/svera/coreander/v5/internal/webserver/model"
)

const (
	TypeDocuments = "documents"
	TypeAuthors   = "authors"
)

type Sender interface {
	From() string
}

type AuthorDataSourceLinkProvider interface {
	AuthorLink(author index.Author, language string) datasourcemodel.DataSourceLink
}

type IdxReader interface {
	Search(searchFields index.SearchFields, page, resultsPerPage int) (result.CappedPaginatedResult[[]index.Document], error)
	SearchAuthors(searchFields index.AuthorSearchFields, page, resultsPerPage int) (result.Paginated[[]index.Author], error)
	CountDocuments(searchFields index.SearchFields) (int, error)
	CountAuthors(searchFields index.AuthorSearchFields) (int, error)
	TotalDocs() (uint64, error)
	TotalAuthors() (uint64, error)
	Subjects() (map[string][]string, error)
	Document(slug string) (index.Document, error)
}

type highlightsRepository interface {
	HighlightedPaginatedResult(userID int, results result.Paginated[[]model.AugmentedDocument]) result.Paginated[[]model.AugmentedDocument]
}

type readingRepository interface {
	CompletedPaginatedResult(userID int, results result.Paginated[[]model.AugmentedDocument]) result.Paginated[[]model.AugmentedDocument]
}

type Config struct {
	WordsPerMinute         float64
	ReviewSourceConfigured bool
}

type Controller struct {
	hlRepository            highlightsRepository
	readingRepository       readingRepository
	idx                     IdxReader
	sender                  Sender
	config                  Config
	dataSourceLinkProviders []AuthorDataSourceLinkProvider
}

func NewController(hlRepository highlightsRepository, readingRepository readingRepository, sender Sender, idx IdxReader, cfg Config, dataSourceLinkProviders ...AuthorDataSourceLinkProvider) *Controller {
	return &Controller{
		hlRepository:            hlRepository,
		readingRepository:       readingRepository,
		idx:                     idx,
		sender:                  sender,
		config:                  cfg,
		dataSourceLinkProviders: dataSourceLinkProviders,
	}
}

func (s *Controller) authorDataSourceLinks(author index.Author, language string) []datasourcemodel.DataSourceLink {
	var links []datasourcemodel.DataSourceLink
	for _, provider := range s.dataSourceLinkProviders {
		if provider == nil {
			continue
		}
		link := provider.AuthorLink(author, language)
		if link.URL != "" {
			links = append(links, link)
		}
	}
	return links
}
