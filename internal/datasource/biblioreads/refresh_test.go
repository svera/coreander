package biblioreads

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/svera/coreander/v5/internal/index"
)

type scheduledRefreshClientFunc func(context.Context, string) (BookResponse, error)

func (f scheduledRefreshClientFunc) RefreshBook(ctx context.Context, id string) (BookResponse, error) {
	return f(ctx, id)
}

func addRefreshDocument(t *testing.T, idx *testIndexer, id, url string) index.Document {
	t.Helper()
	doc := index.Document{ID: id, DataSourceScoreValue: 3}
	doc.Title = id
	doc = withData(t, doc, DocumentData{
		URL: url, RatingCount: "10", Enriched: true,
	})
	if err := index.IndexDocument(idx.documentsIdx, id, doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestRefreshWindowLocalCalendar(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		startHour, endHour int
		now, start, end    string
	}{
		{2, 6, "2026-03-28 01:59", "2026-03-28 02:00", "2026-03-28 06:00"},
		{2, 6, "2026-03-28 02:00", "2026-03-28 02:00", "2026-03-28 06:00"},
		{2, 6, "2026-03-28 06:00", "2026-03-29 03:00", "2026-03-29 06:00"},
		{2, 6, "2026-03-29 03:30", "2026-03-29 03:00", "2026-03-29 06:00"},
		{2, 6, "2026-10-25 05:59", "2026-10-25 02:00", "2026-10-25 06:00"},
		{2, 6, "2026-10-25 06:00", "2026-10-26 02:00", "2026-10-26 06:00"},
		{22, 6, "2026-03-28 21:59", "2026-03-28 22:00", "2026-03-29 06:00"},
		{22, 6, "2026-03-29 00:01", "2026-03-28 22:00", "2026-03-29 06:00"},
		{22, 6, "2026-03-29 06:00", "2026-03-29 22:00", "2026-03-30 06:00"},
		{0, 1, "2026-03-28 00:00", "2026-03-28 00:00", "2026-03-28 01:00"},
		{23, 0, "2026-03-28 23:59", "2026-03-28 23:00", "2026-03-29 00:00"},
		{1, 2, "2026-03-29 01:30", "2026-03-29 01:00", "2026-03-29 03:00"},
	} {
		t.Run(tt.now, func(t *testing.T) {
			now, err := time.ParseInLocation("2006-01-02 15:04", tt.now, loc)
			if err != nil {
				t.Fatal(err)
			}
			start, end := refreshWindow(now, tt.startHour, tt.endHour)
			if start.Format("2006-01-02 15:04") != tt.start || end.Format("2006-01-02 15:04") != tt.end {
				t.Fatalf("window = %v to %v, want %s to %s", start, end, tt.start, tt.end)
			}
		})
	}
}

func TestRefreshDue(t *testing.T) {
	for _, tt := range []struct {
		name, completed, window string
		frequency               int
		after                   string
		want                    bool
		wantErr                 bool
	}{
		{name: "first pass", window: "2026-01-01", frequency: 7, want: true},
		{name: "same window", completed: "2026-01-01", window: "2026-01-01", frequency: 1},
		{name: "two days early", completed: "2026-01-01", window: "2026-01-02", frequency: 2},
		{name: "two days due", completed: "2026-01-01", window: "2026-01-03", frequency: 2, want: true},
		{name: "seven days early", completed: "2026-03-26", window: "2026-04-01", frequency: 7},
		{name: "seven days due across DST", completed: "2026-03-26", window: "2026-04-02", frequency: 7, want: true},
		{name: "fourteen days early", completed: "2026-01-01", window: "2026-01-14", frequency: 14},
		{name: "fourteen days due", completed: "2026-01-01", window: "2026-01-15", frequency: 14, want: true},
		{name: "leap day", completed: "2024-02-28", window: "2024-03-01", frequency: 2, want: true},
		{name: "unfinished pass", completed: "2026-01-01", window: "2026-01-02", frequency: 7, after: "book", want: true},
		{name: "invalid date", completed: "invalid", window: "2026-01-02", frequency: 7, wantErr: true},
		{name: "invalid frequency", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := refreshDue(index.ReviewRefreshProgress{CompletedDate: tt.completed, After: tt.after}, tt.window, RefreshSchedule{Frequency: tt.frequency})
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("due = %v, error = %v; want %v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestRefreshIntervalWaitsAfterCompletion(t *testing.T) {
	idx := newTestIndexer(t, nil)
	addRefreshDocument(t, idx, "a", "/book/show/1")
	var calls int
	client := scheduledRefreshClientFunc(func(context.Context, string) (BookResponse, error) {
		calls++
		return BookResponse{Rating: "4", ResourceID: "work", LegacyBookID: 1}, nil
	})
	schedule := RefreshSchedule{Frequency: 7}
	for _, tt := range []struct {
		date      string
		wantCalls int
	}{
		{"2026-01-01", 1},
		{"2026-01-01", 1},
		{"2026-01-07", 1},
		{"2026-01-08", 2},
	} {
		if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 1, tt.date, schedule); err != nil {
			t.Fatal(err)
		}
		if calls != tt.wantCalls {
			t.Fatalf("calls on %s = %d, want %d", tt.date, calls, tt.wantCalls)
		}
	}
}

func TestRefreshIntervalResumesBeforeNextInterval(t *testing.T) {
	idx := newTestIndexer(t, nil)
	addRefreshDocument(t, idx, "a", "/book/show/1")
	addRefreshDocument(t, idx, "b", "/book/show/2")
	if err := idx.StoreReviewRefreshProgress(index.ReviewRefreshProgress{CompletedDate: "2026-01-01"}); err != nil {
		t.Fatal(err)
	}
	schedule := RefreshSchedule{Frequency: 7}
	ctx, cancel := context.WithCancel(context.Background())
	var calls []string
	client := scheduledRefreshClientFunc(func(ctx context.Context, id string) (BookResponse, error) {
		calls = append(calls, id)
		if id == "2" {
			cancel()
			return BookResponse{}, ctx.Err()
		}
		return BookResponse{Rating: "4", ResourceID: "work", LegacyBookID: 1}, nil
	})
	if err := refreshWindowDocuments(ctx, idx.BleveIndexer, client, 1, "2026-01-08", schedule); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted refresh = %v", err)
	}
	client = func(_ context.Context, id string) (BookResponse, error) {
		calls = append(calls, id)
		return BookResponse{Rating: "4", ResourceID: "work", LegacyBookID: 1}, nil
	}
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 1, "2026-01-09", schedule); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"1", "2", "2"}) {
		t.Fatalf("resumed calls = %v", calls)
	}
	progress, err := idx.ReviewRefreshProgress()
	if err != nil || progress.CompletedDate != "2026-01-09" || progress.After != "" {
		t.Fatalf("completed progress = %+v, %v", progress, err)
	}
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 1, "2026-01-15", schedule); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 {
		t.Fatalf("refresh ran before seven days after completion: %v", calls)
	}
}

func TestScheduledRefreshResumesAndCompletesOnce(t *testing.T) {
	idx := newTestIndexer(t, nil)
	addRefreshDocument(t, idx, "a", "/book/show/1")
	addRefreshDocument(t, idx, "b", "")
	addRefreshDocument(t, idx, "c", "/book/show/3")
	ctx, cancel := context.WithCancel(context.Background())
	var calls []string
	client := scheduledRefreshClientFunc(func(ctx context.Context, id string) (BookResponse, error) {
		calls = append(calls, id)
		if id == "3" {
			cancel()
			return BookResponse{}, ctx.Err()
		}
		return BookResponse{Rating: "4.5", RatingCount: "20", ResourceID: "work", LegacyBookID: 1}, nil
	})
	if err := refreshWindowDocuments(ctx, idx.BleveIndexer, client, 1, "2026-01-01", RefreshSchedule{Frequency: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	progress, err := idx.ReviewRefreshProgress()
	if err != nil || progress.After != "b" || progress.CompletedDate != "" {
		t.Fatalf("progress = %+v, %v", progress, err)
	}
	addRefreshDocument(t, idx, "aa", "/book/show/2")
	calls = nil
	client = func(_ context.Context, id string) (BookResponse, error) {
		calls = append(calls, id)
		return BookResponse{Rating: "4.1", RatingCount: "21", ResourceID: "work", LegacyBookID: 1}, nil
	}
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 2, "2026-01-02", RefreshSchedule{Frequency: 1}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"3"}) {
		t.Fatalf("resumed calls = %v", calls)
	}
	progress, err = idx.ReviewRefreshProgress()
	if err != nil || progress.After != "" || progress.CompletedDate != "2026-01-02" {
		t.Fatalf("completed progress = %+v, %v", progress, err)
	}
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 2, "2026-01-02", RefreshSchedule{Frequency: 1}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("completed window ran twice: %v", calls)
	}
	calls = nil
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 2, "2026-01-03", RefreshSchedule{Frequency: 1}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"1", "2", "3"}) {
		t.Fatalf("next pass calls = %v", calls)
	}
}

func TestScheduledRefreshPreservesRatingsAndCorrections(t *testing.T) {
	for _, mode := range []string{"error", "zero", "invalid", "incomplete", "corrected", "newer-score"} {
		t.Run(mode, func(t *testing.T) {
			idx := newTestIndexer(t, nil)
			doc := addRefreshDocument(t, idx, "a", "/book/show/1")
			data := mustData(t, doc)
			client := scheduledRefreshClientFunc(func(context.Context, string) (BookResponse, error) {
				switch mode {
				case "error":
					return BookResponse{}, errors.New("unavailable")
				case "zero":
					return BookResponse{Rating: "0", RatingCount: "0"}, nil
				case "invalid":
					return BookResponse{Rating: "NaN", RatingCount: "0"}, nil
				case "incomplete":
					return BookResponse{Rating: "4.5", RatingCount: "20"}, nil
				case "corrected":
					if err := idx.UpdateDataSourceLink(doc.ID, "/book/show/2"); err != nil {
						t.Fatal(err)
					}
				case "newer-score":
					if err := idx.UpdateDocument(doc.ID, func(update *index.DocumentUpdate) (bool, error) {
						update.DataSourceScoreValue = 4.8
						return true, nil
					}); err != nil {
						t.Fatal(err)
					}
				}
				return BookResponse{Rating: "4.5", RatingCount: "20", ResourceID: "work", LegacyBookID: 1}, nil
			})
			err := refreshRating(context.Background(), idx.BleveIndexer, client, doc, data)
			if err == nil {
				t.Fatalf("error = %v", err)
			}
			current, err := idx.DocumentByID(doc.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := 3.0
			if mode == "corrected" {
				want = 0
				if got := mustData(t, current).URL; got != "/book/show/2" {
					t.Fatalf("link = %s", got)
				}
			}
			if mode == "newer-score" {
				want = 4.8
			}
			if current.DataSourceScoreValue != want {
				t.Fatalf("score = %v, want %v", current.DataSourceScoreValue, want)
			}
		})
	}
}

func TestScheduledRefreshFailureDoesNotStarveOtherBooks(t *testing.T) {
	idx := newTestIndexer(t, nil)
	addRefreshDocument(t, idx, "a", "/book/show/1")
	addRefreshDocument(t, idx, "b", "/book/show/2")
	var calls []string
	fail := true
	client := scheduledRefreshClientFunc(func(_ context.Context, id string) (BookResponse, error) {
		calls = append(calls, id)
		if id == "1" && fail {
			return BookResponse{}, errors.New("unavailable")
		}
		return BookResponse{Rating: "4", RatingCount: "20", ResourceID: "work", LegacyBookID: 1}, nil
	})
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 1, "2026-01-01", RefreshSchedule{Frequency: 1}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"1", "2"}) {
		t.Fatalf("calls = %v", calls)
	}
	doc, err := idx.DocumentByID("b")
	if err != nil || doc.DataSourceScoreValue != 4 {
		t.Fatalf("second document score = %v, %v", doc.DataSourceScoreValue, err)
	}
	fail = false
	calls = nil
	if err := refreshWindowDocuments(context.Background(), idx.BleveIndexer, client, 1, "2026-01-02", RefreshSchedule{Frequency: 1}); err != nil {
		t.Fatal(err)
	}
	doc, err = idx.DocumentByID("a")
	if err != nil || doc.DataSourceScoreValue != 4 {
		t.Fatalf("retried document score = %v, %v", doc.DataSourceScoreValue, err)
	}
	if !reflect.DeepEqual(calls, []string{"1", "2"}) {
		t.Fatalf("retry calls = %v", calls)
	}
}

func TestScheduledRefreshDoesNotWriteAfterCancellation(t *testing.T) {
	idx := newTestIndexer(t, nil)
	doc := addRefreshDocument(t, idx, "a", "/book/show/1")
	ctx, cancel := context.WithCancel(context.Background())
	client := scheduledRefreshClientFunc(func(context.Context, string) (BookResponse, error) {
		cancel()
		return BookResponse{Rating: "4", RatingCount: "20", ResourceID: "work", LegacyBookID: 1}, nil
	})
	if err := refreshRating(ctx, idx.BleveIndexer, client, doc, mustData(t, doc)); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
	current, err := idx.DocumentByID("a")
	if err != nil || current.DataSourceScoreValue != 3 {
		t.Fatalf("score after cancellation = %v, %v", current.DataSourceScoreValue, err)
	}
}

func TestScheduledRefreshDoesNotCompleteAfterCancellation(t *testing.T) {
	idx := newTestIndexer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	canceledIndex := &cancelOnEmptyRefreshIndex{BleveIndexer: idx.BleveIndexer, cancel: cancel}
	err := refreshWindowDocuments(ctx, canceledIndex, nil, 1, "2026-01-01", RefreshSchedule{Frequency: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("refresh error = %v, want cancellation", err)
	}
	progress, err := idx.ReviewRefreshProgress()
	if err != nil || progress.CompletedDate != "" {
		t.Fatalf("canceled refresh progress = %+v, %v", progress, err)
	}
}

type cancelOnEmptyRefreshIndex struct {
	*index.BleveIndexer
	cancel context.CancelFunc
}

func (i *cancelOnEmptyRefreshIndex) ReviewRefreshDocuments(string, int) ([]index.Document, error) {
	i.cancel()
	return nil, nil
}

func TestScheduledRefreshCanceledBeforeIndexReady(t *testing.T) {
	stop := StartScheduledRefresh(make(chan struct{}), nil, nil, 1, RefreshSchedule{StartHour: 2, EndHour: 6, Frequency: 1})
	done := make(chan struct{})
	go func() {
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop while waiting for indexing")
	}
}

func TestScheduledRefreshWaitsForWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		start, end := refreshWindow(now, 2, 6)
		if !now.Before(start) {
			start, _ = refreshWindow(end, 2, 6)
		}
		time.Sleep(time.Until(start) - time.Minute)
		idx := &emptyScheduledRefreshIndex{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			runScheduledRefresh(ctx, idx, nil, 1, RefreshSchedule{StartHour: 2, EndHour: 6, Frequency: 1})
			close(done)
		}()
		synctest.Wait()
		if idx.searches.Load() != 0 {
			t.Fatal("worker ran before the window")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if idx.searches.Load() != 1 {
			t.Fatalf("searches inside window = %d", idx.searches.Load())
		}
		cancel()
		<-done
	})
}

func TestScheduledRefreshRunsWeekly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		start, end := refreshWindow(now, 2, 6)
		if !now.Before(start) {
			start, _ = refreshWindow(end, 2, 6)
		}
		time.Sleep(time.Until(start))
		idx := &emptyScheduledRefreshIndex{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			runScheduledRefresh(ctx, idx, nil, 1, RefreshSchedule{StartHour: 2, EndHour: 6, Frequency: 7})
			close(done)
		}()
		synctest.Wait()
		if idx.searches.Load() != 1 {
			t.Fatalf("initial searches = %d", idx.searches.Load())
		}
		time.Sleep(6 * 24 * time.Hour)
		synctest.Wait()
		if idx.searches.Load() != 1 {
			t.Fatalf("searches before a week = %d", idx.searches.Load())
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if idx.searches.Load() != 2 {
			t.Fatalf("searches after a week = %d", idx.searches.Load())
		}
		cancel()
		<-done
	})
}

func TestScheduledRefreshCrossMidnightRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
		time.Sleep(time.Until(tomorrow) - time.Minute)
		idx := &emptyScheduledRefreshIndex{}
		start := func() (context.CancelFunc, <-chan struct{}) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				runScheduledRefresh(ctx, idx, nil, 1, RefreshSchedule{StartHour: 22, EndHour: 6, Frequency: 1})
				close(done)
			}()
			synctest.Wait()
			return cancel, done
		}
		cancel, done := start()
		if idx.searches.Load() != 1 {
			t.Fatalf("initial searches = %d", idx.searches.Load())
		}
		cancel()
		<-done
		time.Sleep(2 * time.Minute)
		cancel, done = start()
		if idx.searches.Load() != 1 {
			t.Fatalf("restarted the same cross-midnight window: %d", idx.searches.Load())
		}
		time.Sleep(22 * time.Hour)
		synctest.Wait()
		if idx.searches.Load() != 2 {
			t.Fatalf("next window searches = %d", idx.searches.Load())
		}
		cancel()
		<-done
	})
}

func TestRefreshWindowRepeatedHour(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	for _, instant := range []string{"2026-10-25T02:30:00+02:00", "2026-10-25T02:30:00+01:00"} {
		now, err := time.Parse(time.RFC3339, instant)
		if err != nil {
			t.Fatal(err)
		}
		start, end := refreshWindow(now.In(loc), 2, 3)
		if start.Format(time.RFC3339) != "2026-10-25T02:00:00+02:00" || end.Format(time.RFC3339) != "2026-10-25T03:00:00+01:00" {
			t.Fatalf("window for %s = %s to %s", instant, start.Format(time.RFC3339), end.Format(time.RFC3339))
		}
	}
}

type emptyScheduledRefreshIndex struct {
	progress index.ReviewRefreshProgress
	searches atomic.Int32
}

func (i *emptyScheduledRefreshIndex) ReviewRefreshProgress() (index.ReviewRefreshProgress, error) {
	return i.progress, nil
}

func (i *emptyScheduledRefreshIndex) StoreReviewRefreshProgress(progress index.ReviewRefreshProgress) error {
	i.progress = progress
	return nil
}

func (i *emptyScheduledRefreshIndex) ReviewRefreshDocuments(string, int) ([]index.Document, error) {
	i.searches.Add(1)
	return nil, nil
}

func (*emptyScheduledRefreshIndex) UpdateDocument(string, func(*index.DocumentUpdate) (bool, error)) error {
	panic("unexpected update")
}

func TestScheduledRefreshPreventsOlderOnDemandWrite(t *testing.T) {
	idx := newTestIndexer(t, nil)
	doc := addRefreshDocument(t, idx, "a", "/book/show/1")
	client := scheduledRefreshClientFunc(func(context.Context, string) (BookResponse, error) {
		return BookResponse{Rating: "4.5", RatingCount: "20", ResourceID: "work", LegacyBookID: 1}, nil
	})
	if err := refreshRating(context.Background(), idx.BleveIndexer, client, doc, mustData(t, doc)); err != nil {
		t.Fatal(err)
	}
	if err := idx.StoreDetails(doc, "/book/show/1", BookResponse{Rating: "2", RatingCount: "5"}); err == nil {
		t.Fatal("expected stale details to be rejected")
	}
	current, err := idx.DocumentByID(doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.DataSourceScoreValue != 4.5 || mustData(t, current).RatingCount != "20" {
		t.Fatalf("stale details replaced fresh rating: %+v", current)
	}
}

func TestRefreshBookBypassesCache(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"status":"Received","statusCode":200,"rating":"%d","resourceID":"work-id","legacyBookID":1}`, calls.Add(1))
	}))
	defer server.Close()
	client := newTestClient(WithInstances([]string{server.URL}), WithCacheTTL(time.Hour))
	first, err := client.Book(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	refreshed, err := client.RefreshBook(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := client.Book(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	if first.Rating != "1" || refreshed.Rating != "2" || cached.Rating != "2" || calls.Load() != 2 {
		t.Fatalf("ratings = %s, %s, %s; requests = %d", first.Rating, refreshed.Rating, cached.Rating, calls.Load())
	}
}
