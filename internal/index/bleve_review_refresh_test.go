package index

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/blevesearch/bleve/v2"
)

func TestReviewRefreshProgressSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "documents.bleve")
	documents, err := bleve.New(path, CreateDocumentsMapping())
	if err != nil {
		t.Fatal(err)
	}
	idx := &BleveIndexer{documentsIdx: documents}
	for _, id := range []string{"a", "b", "c"} {
		if err := IndexDocument(documents, id, Document{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	want := ReviewRefreshProgress{After: "a", CompletedDate: "2026-01-01"}
	if err := idx.StoreReviewRefreshProgress(want); err != nil {
		t.Fatal(err)
	}
	if err := documents.Close(); err != nil {
		t.Fatal(err)
	}
	documents, err = bleve.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer documents.Close()
	idx = &BleveIndexer{documentsIdx: documents}
	got, err := idx.ReviewRefreshProgress()
	if err != nil || got != want {
		t.Fatalf("progress = %+v, %v; want %+v", got, err, want)
	}
	if err := documents.Delete("a"); err != nil {
		t.Fatal(err)
	}
	batch, err := idx.ReviewRefreshDocuments(got.After, 2)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, doc := range batch {
		ids = append(ids, doc.ID)
	}
	if !reflect.DeepEqual(ids, []string{"b", "c"}) {
		t.Fatalf("resumed IDs = %v", ids)
	}
}
