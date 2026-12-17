package index

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/rickb777/date/v2"
	datasourcemodel "github.com/svera/coreander/v5/internal/datasource/model"
)

// indexAuthor stores references as one stored-only field so new sources need no mapping changes.
func indexAuthor(destination interface{ Index(string, any) error }, id string, author Author) error {
	links, err := json.Marshal(author.DataSourceReferences)
	if err != nil {
		return err
	}
	author.DataSourceReferences = nil
	return destination.Index(id, struct {
		Author
		DataSourceReferences string
	}{author, string(links)})
}

func (b *BleveIndexer) incrementAuthorCounts(names, slugs []string) error {
	for i, name := range names {
		if i < len(slugs) {
			if err := b.incrementAuthorCount(name, slugs[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// incrementAuthorCount creates the author with DocumentCount=1 if not yet indexed,
// or increments their DocumentCount if they already exist.
func (b *BleveIndexer) incrementAuthorCount(name, authorSlug string) error {
	if name == "" || authorSlug == "" {
		return nil
	}
	b.authorsMu.Lock()
	defer b.authorsMu.Unlock()
	existing, err := b.authorBySlugLocked(authorSlug)
	if err != nil {
		return err
	}
	if existing.Slug == "" {
		existing = Author{Name: name, Slug: authorSlug, DocumentCount: 1}
	} else {
		existing.DocumentCount++
	}
	return indexAuthor(b.authorsIdx, authorSlug, existing)
}

// RebuildAuthorsFromDocuments recalculates DocumentCount for every author from the documents
// index, creating missing author entries and updating existing ones.
func (b *BleveIndexer) RebuildAuthorsFromDocuments(batchSize int) error {
	counts, names, err := b.countDocumentsPerAuthor(batchSize)
	if err != nil {
		return err
	}
	if len(counts) == 0 {
		return nil
	}

	// Fetch all existing authors so their enriched metadata is preserved.
	b.authorsMu.Lock()
	defer b.authorsMu.Unlock()
	authorDocCount, err := b.authorsIdx.DocCount()
	if err != nil {
		return err
	}
	existingAuthors := make(map[string]Author, authorDocCount)
	if authorDocCount > 0 {
		req := bleve.NewSearchRequestOptions(bleve.NewMatchAllQuery(), int(authorDocCount), 0, false)
		req.Fields = []string{"*"}
		result, err := b.authorsIdx.Search(req)
		if err != nil {
			return err
		}
		for _, hit := range result.Hits {
			a := hydrateAuthor(hit)
			existingAuthors[a.Slug] = a
		}
	}

	batch := b.authorsIdx.NewBatch()
	for authorSlug, count := range counts {
		author, exists := existingAuthors[authorSlug]
		if !exists {
			author = Author{Name: names[authorSlug], Slug: authorSlug}
		}
		author.DocumentCount = count
		if err := indexAuthor(batch, authorSlug, author); err != nil {
			return err
		}
		if batch.Size() >= batchSize {
			err := b.authorsIdx.Batch(batch)
			if err != nil {
				return err
			}
			batch.Reset()
		}
	}
	if batch.Size() > 0 {
		return b.authorsIdx.Batch(batch)
	}
	return nil
}

// countDocumentsPerAuthor scans the documents index and returns per-author document counts
// and one representative name per author slug. Pages through the index batchSize documents
// at a time, requesting only the four contributor fields it needs.
func (b *BleveIndexer) countDocumentsPerAuthor(batchSize int) (counts map[string]uint64, names map[string]string, err error) {
	if batchSize <= 0 {
		return nil, nil, fmt.Errorf("author rebuild batch size must be positive")
	}
	b.documentsMu.RLock()
	docCount, err := b.documentsIdx.DocCount()
	b.documentsMu.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	if docCount == 0 {
		return map[string]uint64{}, map[string]string{}, nil
	}

	counts = make(map[string]uint64)
	names = make(map[string]string)

	for from := 0; uint64(from) < docCount; from += batchSize {
		req := bleve.NewSearchRequestOptions(bleve.NewMatchAllQuery(), batchSize, from, false)
		req.Fields = []string{"Authors", "AuthorsSlugs", "Illustrators", "IllustratorsSlugs"}
		req.SortBy([]string{"_id"})
		b.documentsMu.RLock()
		result, err := b.documentsIdx.Search(req)
		b.documentsMu.RUnlock()
		if err != nil {
			return nil, nil, err
		}
		if len(result.Hits) == 0 {
			break
		}

		for _, hit := range result.Hits {
			accumulateContributors(counts, names, slicer(hit.Fields["AuthorsSlugs"]), slicer(hit.Fields["Authors"]))
			accumulateContributors(counts, names, slicer(hit.Fields["IllustratorsSlugs"]), slicer(hit.Fields["Illustrators"]))
		}
	}
	return counts, names, nil
}

func accumulateContributors(counts map[string]uint64, names map[string]string, slugs []string, displayNames []string) {
	for i, slug := range slugs {
		if slug == "" {
			continue
		}
		counts[slug]++
		if _, seen := names[slug]; !seen && i < len(displayNames) {
			names[slug] = displayNames[i]
		}
	}
}

func (b *BleveIndexer) IndexAuthor(author Author) error {
	b.authorsMu.Lock()
	defer b.authorsMu.Unlock()
	current, err := b.authorBySlugLocked(author.Slug)
	if err != nil {
		return err
	}
	// Link enrichment runs independently of metadata enrichment and UI edits.
	links := maps.Clone(author.DataSourceReferences)
	if len(current.DataSourceReferences) > 0 {
		if links == nil {
			links = make(map[string]string)
		}
		for source, link := range current.DataSourceReferences {
			if author.ownsRefreshedLink == nil || !author.ownsRefreshedLink(source) {
				links[source] = link
			}
		}
	}
	author.DataSourceReferences = links
	if current.Slug != "" {
		author.Bio = current.Bio
	}
	if err := indexAuthor(b.authorsIdx, author.Slug, author); err != nil {
		return err
	}
	return nil
}

// UpdateAuthorDataSourceReference changes one author reference without disturbing other links.
func (b *BleveIndexer) UpdateAuthorDataSourceReference(slug, source, value string) error {
	if slug == "" || source == "" {
		return fmt.Errorf("author slug and data source are required")
	}

	b.authorsMu.Lock()
	defer b.authorsMu.Unlock()

	author, err := b.authorBySlugLocked(slug)
	if err != nil {
		return fmt.Errorf("reading author %s for profile update: %w", slug, err)
	}
	if author.Slug == "" {
		return fmt.Errorf("author %s not found", slug)
	}
	if author.DataSourceReferences == nil {
		author.DataSourceReferences = make(map[string]string)
	}
	if value == "" {
		delete(author.DataSourceReferences, source)
	} else {
		author.DataSourceReferences[source] = value
	}
	if err := indexAuthor(b.authorsIdx, slug, author); err != nil {
		return fmt.Errorf("updating author %s profile: %w", slug, err)
	}
	return nil
}

// StoreAuthorBio saves a biography for an indexed author. Texts for the same source and
// original language are merged with the stored ones, so translations accumulate; any other
// biography replaces the stored one.
func (b *BleveIndexer) StoreAuthorBio(slug string, bio AuthorBio) error {
	return b.storeAuthorBio(slug, bio, true)
}

// ReplaceAuthorBio stores bio as the biography of the author identified by slug, discarding any texts
// stored before, even if they come from the same source and are in the same language.
func (b *BleveIndexer) ReplaceAuthorBio(slug string, bio AuthorBio) error {
	return b.storeAuthorBio(slug, bio, false)
}

// StoreCanonicalAuthorBio replaces the bio and its source link atomically, unless the link changed.
func (b *BleveIndexer) StoreCanonicalAuthorBio(slug, linkKey, previousLink string, bio AuthorBio) error {
	b.authorsMu.Lock()
	defer b.authorsMu.Unlock()
	author, err := b.authorBySlugLocked(slug)
	if err != nil || author.Slug == "" {
		return err
	}
	if author.DataSourceReferences[linkKey] != previousLink {
		return fmt.Errorf("data source link changed while resolving primary profile for %s", slug)
	}
	if author.DataSourceReferences == nil {
		author.DataSourceReferences = make(map[string]string)
	}
	if bio.Source == "" {
		delete(author.DataSourceReferences, linkKey)
	} else {
		author.DataSourceReferences[linkKey] = bio.Source
	}
	author.Bio = bio
	return indexAuthor(b.authorsIdx, slug, author)
}

func (b *BleveIndexer) storeAuthorBio(slug string, bio AuthorBio, merge bool) error {
	return b.storeAuthorBioChecked(slug, "", bio, merge, nil)
}

// StoreAuthorBioForLink rejects biography results when the source link has changed.
func (b *BleveIndexer) StoreAuthorBioForLink(slug, linkKey, expectedLink string, bio AuthorBio, merge bool) error {
	return b.storeAuthorBioChecked(slug, linkKey, bio, merge, &expectedLink)
}

func (b *BleveIndexer) storeAuthorBioChecked(slug, linkKey string, bio AuthorBio, merge bool, expectedLink *string) error {
	b.authorsMu.Lock()
	defer b.authorsMu.Unlock()
	author, err := b.authorBySlugLocked(slug)
	if err != nil || author.Slug == "" {
		return err
	}
	if expectedLink != nil && author.DataSourceReferences[linkKey] != *expectedLink {
		return fmt.Errorf("data source link changed while retrieving biography for %s", slug)
	}
	if merge && author.Bio.Source == bio.Source && author.Bio.Language == bio.Language {
		texts := maps.Clone(author.Bio.Text)
		if texts == nil {
			texts = make(map[string]string, len(bio.Text))
		}
		maps.Copy(texts, bio.Text)
		bio.Text = texts
	}
	author.Bio = bio
	return indexAuthor(b.authorsIdx, slug, author)
}

func (b *BleveIndexer) authorBySlugLocked(slug string) (Author, error) {
	req := bleve.NewSearchRequest(bleve.NewDocIDQuery([]string{slug}))
	req.Fields = []string{"*"}
	result, err := b.authorsIdx.Search(req)
	if err != nil || len(result.Hits) == 0 {
		return Author{}, err
	}
	return hydrateAuthor(result.Hits[0]), nil
}

func (b *BleveIndexer) beginAuthorEnrichment(total int) {
	b.authorEnrichProgress.begin(total)
}

func (b *BleveIndexer) endAuthorEnrichment() {
	b.authorEnrichProgress.end()
}

func (b *BleveIndexer) recordAuthorEnrichmentProgress() {
	b.authorEnrichProgress.record()
}

const (
	AuthorEnrichRequestsPerMinute = 200
	DefaultAuthorEnrichInterval   = time.Minute / AuthorEnrichRequestsPerMinute
)

// AuthorDataSource retrieves author metadata from an external source.
type AuthorDataSource interface {
	ReferenceKey() string
	SearchAuthor(name string, languages []string, firstPublicationDateUpperBound date.Date) (datasourcemodel.Author, error)
	SearchEntityIDs(name string) ([]string, error)
	RetrieveAuthor(ids []string, languages []string, firstPublicationDateUpperBound date.Date) (datasourcemodel.Author, error)
	RetrieveAuthors(candidates map[string]datasourcemodel.AuthorCandidates, languages []string, batchInterval time.Duration, onResult func(slug string, author datasourcemodel.Author) error) error
}

// CombineWithDataSource merges external author metadata into an indexed author.
func CombineWithDataSource(author *Author, authorDataSource datasourcemodel.Author, supportedLanguages []string) {
	author.BirthName = authorDataSource.BirthName()
	author.RetrievedOn = authorDataSource.RetrievedOn()
	author.DataSourceReferences = maps.Clone(author.DataSourceReferences)
	author.ownsRefreshedLink = authorDataSource.OwnsLink
	if author.DataSourceReferences == nil {
		author.DataSourceReferences = make(map[string]string)
	}
	for source := range author.DataSourceReferences {
		if authorDataSource.OwnsLink(source) {
			delete(author.DataSourceReferences, source)
		}
	}
	author.InstanceOf = authorDataSource.InstanceOf()
	author.Description = make(map[string]string)
	author.DateOfBirth = authorDataSource.DateOfBirth()
	author.DateOfDeath = authorDataSource.DateOfDeath()
	for key, link := range authorDataSource.Links() {
		if link != "" {
			author.DataSourceReferences[key] = link
		}
	}
	author.DataSourceImage = authorDataSource.Image()
	author.Gender = authorDataSource.Gender()
	author.Pseudonyms = make([]string, 0, len(authorDataSource.Pseudonyms()))

	for _, pseudonym := range authorDataSource.Pseudonyms() {
		if pseudonym != author.Name {
			author.Pseudonyms = append(author.Pseudonyms, pseudonym)
		}
	}

	for _, lang := range supportedLanguages {
		author.Description[lang] = authorDataSource.Description(lang)
	}
}

// EnrichAuthorsFromDataSource fetches metadata for authors missing external info and updates the index.
// Name searches are throttled to at most one lookup per interval; entity details are fetched in batches.
func (b *BleveIndexer) EnrichAuthorsFromDataSource(dataSource AuthorDataSource, supportedLanguages []string, interval time.Duration) error {
	if interval <= 0 {
		interval = DefaultAuthorEnrichInterval
	}

	authors, err := b.AuthorsWithoutInfo()
	if err != nil {
		return err
	}
	if len(authors) == 0 {
		return nil
	}

	log.Printf("Enriching %d authors from data source", len(authors))

	b.beginAuthorEnrichment(len(authors) * 2)
	defer b.endAuthorEnrichment()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	candidates := make(map[string]datasourcemodel.AuthorCandidates, len(authors))
	authorsBySlug := make(map[string]Author, len(authors))

	searchIndex := 0
	for _, author := range authors {
		authorsBySlug[author.Slug] = author
		if id := author.DataSourceReferences[dataSource.ReferenceKey()]; id != "" {
			candidates[author.Slug] = datasourcemodel.AuthorCandidates{IDs: []string{id}}
			b.recordAuthorEnrichmentProgress()
			continue
		}

		if searchIndex > 0 {
			<-ticker.C
		}
		searchIndex++

		ids, err := dataSource.SearchEntityIDs(author.Name)
		if err != nil {
			log.Printf("Error searching author %s in data source: %s", author.Name, err)
		}
		var firstPublicationDateUpperBound date.Date
		if len(ids) > 0 {
			firstPublicationDateUpperBound, err = b.FirstAuthorPublicationDateUpperBound(author.Slug)
			if err != nil {
				return fmt.Errorf("finding publication date for author %s: %w", author.Name, err)
			}
		}
		candidates[author.Slug] = datasourcemodel.AuthorCandidates{IDs: ids, FirstPublicationDateUpperBound: firstPublicationDateUpperBound}
		b.recordAuthorEnrichmentProgress()
	}

	err = dataSource.RetrieveAuthors(candidates, supportedLanguages, interval, func(slug string, authorData datasourcemodel.Author) error {
		author := authorsBySlug[slug]
		if authorData != nil {
			CombineWithDataSource(&author, authorData, supportedLanguages)
		} else {
			author.RetrievedOn = time.Now().UTC()
		}
		if err := b.IndexAuthor(author); err != nil {
			log.Printf("Error indexing enriched author %s: %s", author.Name, err)
		}
		b.recordAuthorEnrichmentProgress()
		return nil
	})

	log.Printf("Author enrichment finished")
	return err
}
