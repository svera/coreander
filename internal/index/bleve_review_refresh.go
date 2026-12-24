package index

import (
	"encoding/json"
	"fmt"

	"github.com/blevesearch/bleve/v2"
)

var reviewRefreshKey = []byte("review_refresh_progress")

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

// ReviewRefreshDocuments returns documents in stable index ID order.
func (b *BleveIndexer) ReviewRefreshDocuments(after string, size int) ([]Document, error) {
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
