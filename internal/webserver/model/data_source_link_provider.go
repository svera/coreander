package model

import (
	datasourcemodel "github.com/svera/coreander/v5/internal/datasource/model"
	"github.com/svera/coreander/v5/internal/index"
)

type DataSourceLinkProvider interface {
	AuthorLink(author index.Author, language string) datasourcemodel.DataSourceLink
}

func DataSourceLinks(author index.Author, language string, providers ...DataSourceLinkProvider) []datasourcemodel.DataSourceLink {
	var links []datasourcemodel.DataSourceLink
	for _, provider := range providers {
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
