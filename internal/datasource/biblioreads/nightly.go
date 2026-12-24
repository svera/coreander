package biblioreads

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/svera/coreander/v5/internal/index"
)

type nightlyIndex interface {
	ReviewRefreshProgress() (index.ReviewRefreshProgress, error)
	StoreReviewRefreshProgress(index.ReviewRefreshProgress) error
	ReviewRefreshDocuments(string, int) ([]index.Document, error)
	UpdateDocument(string, func(*index.DocumentUpdate) (bool, error)) error
}

type nightlyClient interface {
	RefreshBook(context.Context, string) (BookResponse, error)
}

// StartNightlyRefresh starts one worker after initial library indexing finishes.
// The returned function cancels the worker and waits for it to stop.
func StartNightlyRefresh(ready <-chan struct{}, idx *index.BleveIndexer, client *Client, batchSize int) func() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		runNightly(ctx, idx, client, batchSize)
	})
	return func() {
		cancel()
		wg.Wait()
	}
}

func runNightly(ctx context.Context, idx nightlyIndex, client nightlyClient, batchSize int) {
	for ctx.Err() == nil {
		now := time.Now()
		start, end := refreshWindow(now)
		if now.Hour() >= 2 && now.Hour() < 6 && now.Before(end) {
			windowCtx, cancel := context.WithDeadline(ctx, end)
			if err := refreshWindowDocuments(windowCtx, idx, client, batchSize, now.Format("2006-01-02")); err != nil && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
				log.Printf("Nightly Goodreads refresh failed: %v", err)
			}
			cancel()
			start, _ = refreshWindow(end.Add(time.Second))
		}
		wait := time.Until(start)
		if wait <= 0 {
			wait = time.Minute
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// refreshWindow returns the current or next local calendar window.
func refreshWindow(now time.Time) (time.Time, time.Time) {
	year, month, day := now.Date()
	loc := now.Location()
	end := time.Date(year, month, day, 6, 0, 0, 0, loc)
	if !now.Before(end) {
		tomorrow := time.Date(year, month, day+1, 12, 0, 0, 0, loc)
		year, month, day = tomorrow.Date()
		end = time.Date(year, month, day, 6, 0, 0, 0, loc)
	}
	start := time.Date(year, month, day, 2, 0, 0, 0, loc)
	// Some locations skip 02:00 when daylight saving time begins.
	if start.Hour() < 2 {
		start = time.Date(year, month, day, 3, 0, 0, 0, loc)
	}
	return start, end
}

func refreshWindowDocuments(ctx context.Context, idx nightlyIndex, client nightlyClient, batchSize int, date string) error {
	progress, err := idx.ReviewRefreshProgress()
	if err != nil {
		return fmt.Errorf("reading review refresh progress: %w", err)
	}
	if progress.CompletedDate == date {
		return nil
	}
	log.Printf("Starting nightly Goodreads refresh from %q", progress.After)
	var attempted, failed int
	defer func() {
		if ctx.Err() != nil {
			log.Printf("Nightly Goodreads refresh interrupted: %d attempted, %d failed", attempted, failed)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		documents, err := idx.ReviewRefreshDocuments(progress.After, batchSize)
		if err != nil {
			return fmt.Errorf("listing documents for review refresh: %w", err)
		}
		if len(documents) == 0 {
			progress.After = ""
			progress.CompletedDate = date
			if err := idx.StoreReviewRefreshProgress(progress); err != nil {
				return fmt.Errorf("saving review refresh completion: %w", err)
			}
			log.Printf("Nightly Goodreads refresh finished: %d attempted, %d failed", attempted, failed)
			return nil
		}
		for _, document := range documents {
			if err := ctx.Err(); err != nil {
				return err
			}
			data, err := index.DataSourceData[DocumentData](document, Source)
			if err == nil && data.URL != "" {
				attempted++
				err = refreshRating(ctx, idx, client, document, data)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				failed++
				log.Printf("Nightly Goodreads refresh for %s: %v", document.ID, err)
			}
			progress.After = document.ID
			if err := idx.StoreReviewRefreshProgress(progress); err != nil {
				return fmt.Errorf("saving review refresh progress: %w", err)
			}
		}
	}
}

func refreshRating(ctx context.Context, idx nightlyIndex, client nightlyClient, document index.Document, original DocumentData) error {
	id, err := bookID(original.URL)
	if err != nil {
		return err
	}
	book, err := client.RefreshBook(ctx, id)
	if err != nil {
		return err
	}
	if !hasRating(book.Rating) || book.ResourceID == "" || book.LegacyBookID <= 0 {
		return fmt.Errorf("incomplete or invalid details for Goodreads book %s", id)
	}
	value := parseRating(book.Rating, document.ID)
	return idx.UpdateDocument(document.ID, func(current *index.DocumentUpdate) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		data, err := index.DataSourceData[DocumentData](current.Document, Source)
		if err != nil {
			return false, err
		}
		if data != original || current.DataSourceScoreValue != document.DataSourceScoreValue ||
			searchQuery(current.Document) != searchQuery(document) ||
			current.Series != document.Series || current.SeriesIndex != document.SeriesIndex {
			return false, fmt.Errorf("document %s changed during Goodreads refresh", document.ID)
		}
		changed := current.DataSourceScoreValue != value
		current.DataSourceScoreValue = value
		if book.RatingCount != "" && data.RatingCount != book.RatingCount {
			data.RatingCount = book.RatingCount
			changed = true
		}
		if !changed {
			return false, nil
		}
		return true, index.SetDataSourceData(&current.Document, Source, data)
	})
}
