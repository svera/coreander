package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/blevesearch/bleve/v2"
)

// documentEnrichWorkers sets lookup parallelism for each pool. Enrichers must enforce
// their own source request limits because batch and upload pools run concurrently.
const documentEnrichWorkers = 4

var reviewRefreshKey = []byte("review_refresh_progress")

// DocumentEnricher owns a provider's lookup policy and persisted payload.
type DocumentEnricher interface {
	// Source is the persisted storage key; Name is shown to users.
	Source() string
	Name() string
	NeedsEnrichment(Document) (bool, error)
	// Enrich persists an enriched=true payload for completed lookups, including no matches.
	// Transient failures must leave the document pending. Enrich may be called concurrently
	// by multiple pools, so implementations must limit their own requests to the source.
	Enrich(context.Context, *BleveIndexer, Document) error
}

// ProcessDocumentBatches runs batches until the next function returns no documents.
func ProcessDocumentBatches(ctx context.Context, next func() ([]Document, error), process func([]Document) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		documents, err := next()
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(documents) == 0 {
			return nil
		}
		if err := process(documents); err != nil {
			return err
		}
	}
}

func (b *BleveIndexer) documentsNeedingProvider(source string, size int, excluded map[string]struct{}) ([]Document, uint64, error) {
	enriched := bleve.NewTermQuery(source)
	enriched.SetField("EnrichedDataSources")
	q := bleve.NewBooleanQuery()
	q.AddMust(bleve.NewMatchAllQuery())
	q.AddMustNot(enriched)
	if len(excluded) > 0 {
		ids := make([]string, 0, len(excluded))
		for id := range excluded {
			ids = append(ids, id)
		}
		q.AddMustNot(bleve.NewDocIDQuery(ids))
	}
	req := bleve.NewSearchRequestOptions(q, size, 0, false)
	req.Fields = []string{"*"}
	b.documentsMu.RLock()
	result, err := b.documentsIdx.Search(req)
	b.documentsMu.RUnlock()
	if err != nil {
		return nil, 0, err
	}
	documents := make([]Document, 0, len(result.Hits))
	for _, hit := range result.Hits {
		documents = append(documents, hydrateDocument(hit))
	}
	return documents, result.Total, nil
}

// EnrichDocuments resumes pending lookups for every configured provider.
// A provider failure does not prevent independent providers from running.
func (b *BleveIndexer) EnrichDocuments(batchSize int) error {
	if batchSize <= 0 {
		return fmt.Errorf("document enrichment batch size must be positive")
	}
	var failures []error
	for i, provider := range b.documentEnrichers {
		if err := b.enrichProvider(provider, b.documentEnrichTracker(i), batchSize); err != nil {
			failures = append(failures, fmt.Errorf("enriching documents with %s: %w", provider.Source(), err))
		}
	}
	return errors.Join(failures...)
}

func (b *BleveIndexer) documentEnrichTracker(i int) *progressTracker {
	if i < len(b.documentEnrichProgress) {
		return &b.documentEnrichProgress[i]
	}
	return &progressTracker{}
}

func (b *BleveIndexer) enrichProvider(provider DocumentEnricher, tracker *progressTracker, batchSize int) (resultErr error) {
	defer func() {
		tracker.failed.Store(resultErr != nil)
		tracker.end()
	}()
	_, total, err := b.documentsNeedingProvider(provider.Source(), 0, nil)
	if err != nil || total == 0 {
		return err
	}
	tracker.begin(int(total))
	log.Printf("Enriching %d documents with %s data", total, provider.Source())
	var failures []error
	failedDocuments := make(map[string]struct{})
	iteration := 0
	exhausted := false
	err = ProcessDocumentBatches(context.Background(), func() ([]Document, error) {
		if iteration >= int(total)+10 {
			exhausted = true
			return nil, nil
		}
		iteration++
		documents, _, err := b.documentsNeedingProvider(provider.Source(), batchSize, failedDocuments)
		return documents, err
	}, func(documents []Document) error {
		for id, err := range b.enrichProviderBatch(provider, tracker, documents) {
			failedDocuments[id] = struct{}{}
			failures = append(failures, err)
		}
		return nil
	})
	if err != nil {
		failures = append(failures, err)
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	if exhausted {
		return fmt.Errorf("document enrichment did not finish; some documents remain pending")
	}
	return nil
}

func (b *BleveIndexer) enrichProviderBatch(provider DocumentEnricher, tracker *progressTracker, documents []Document) map[string]error {
	jobs := make(chan Document, len(documents))
	for _, document := range documents {
		jobs <- document
	}
	close(jobs)
	var workers sync.WaitGroup
	var failureMu sync.Mutex
	failures := make(map[string]error)
	for range min(documentEnrichWorkers, len(documents)) {
		workers.Go(func() {
			for document := range jobs {
				needed, err := provider.NeedsEnrichment(document)
				if err == nil && needed {
					err = provider.Enrich(context.Background(), b, document)
				}
				if err != nil {
					failureMu.Lock()
					failures[document.ID] = fmt.Errorf("enriching document %s: %w", document.ID, err)
					failureMu.Unlock()
				}
				tracker.record()
			}
		})
	}
	workers.Wait()
	return failures
}

func (b *BleveIndexer) runDocumentEnrichWorker() {
	for id := range b.documentEnrichJobs {
		for _, provider := range b.documentEnrichers {
			document, err := b.documentByIndexID(id)
			if err != nil {
				log.Printf("Error reading document %s for %s enrichment: %s", id, provider.Source(), err)
				continue
			}
			if document.ID == "" {
				break
			}
			needed, err := provider.NeedsEnrichment(document)
			if err == nil && needed {
				err = provider.Enrich(context.Background(), b, document)
			}
			if err != nil {
				log.Printf("Error enriching document %s with %s: %s", id, provider.Source(), err)
			}
		}
	}
}

func (b *BleveIndexer) scheduleDocumentEnrichment(id string) {
	if len(b.documentEnrichers) > 0 {
		go func() { b.documentEnrichJobs <- id }()
	}
}

// StoreDocumentData replaces only one provider's payload under the document write lock.
func (b *BleveIndexer) StoreDocumentData(documentID, source string, data any) error {
	b.documentsMu.Lock()
	defer b.documentsMu.Unlock()
	document, found, err := b.documentByIndexIDLocked(documentID)
	if err != nil {
		return err
	}
	if !found {
		return ErrDocumentNotFound
	}
	if err := SetDataSourceData(&document, source, data); err != nil {
		return err
	}
	if err := IndexDocument(b.documentsIdx, documentID, document); err != nil {
		return err
	}
	b.providerProgressVersion.Add(1)
	return nil
}

// ReviewRefreshProgress stores the last attempted document and completed local date.
type ReviewRefreshProgress struct {
	After         string `json:"after"`
	CompletedDate string `json:"completedDate"`
}

func (b *BleveIndexer) ReviewRefreshProgress() (ReviewRefreshProgress, error) {
	b.documentsMu.RLock()
	defer b.documentsMu.RUnlock()
	raw, err := b.documentsIdx.GetInternal(reviewRefreshKey)
	if err != nil {
		return ReviewRefreshProgress{}, err
	}
	var progress ReviewRefreshProgress
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &progress); err != nil {
			return progress, fmt.Errorf("decoding review refresh progress: %w", err)
		}
	}
	return progress, nil
}

func (b *BleveIndexer) StoreReviewRefreshProgress(progress ReviewRefreshProgress) error {
	raw, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	b.documentsMu.Lock()
	defer b.documentsMu.Unlock()
	return b.documentsIdx.SetInternal(reviewRefreshKey, raw)
}

// DocumentsAfterID returns a batch in index ID order, starting after the given ID.
func (b *BleveIndexer) DocumentsAfterID(after string, size int) ([]Document, error) {
	if size <= 0 {
		return nil, fmt.Errorf("review refresh batch size must be positive")
	}
	req := bleve.NewSearchRequestOptions(bleve.NewMatchAllQuery(), size, 0, false)
	req.SortBy([]string{"_id"})
	if after != "" {
		req.SetSearchAfter([]string{after})
	}
	req.Score = "none"
	req.Fields = []string{"*"}
	b.documentsMu.RLock()
	result, err := b.documentsIdx.Search(req)
	b.documentsMu.RUnlock()
	if err != nil {
		return nil, err
	}
	documents := make([]Document, 0, len(result.Hits))
	for _, hit := range result.Hits {
		document := hydrateDocument(hit)
		if document.ID != hit.ID {
			return nil, fmt.Errorf("could not hydrate document %s for review refresh", hit.ID)
		}
		document.DataSources, err = decodeDataSources(hit.Fields, hit.ID)
		if err != nil {
			return nil, err
		}
		documents = append(documents, document)
	}
	return documents, nil
}
