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
func StartNightlyRefresh(ready <-chan struct{}, idx *index.BleveIndexer, client *Client, batchSize, startHour, endHour int) func() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		runNightly(ctx, idx, client, batchSize, startHour, endHour)
	})
	return func() {
		cancel()
		wg.Wait()
	}
}

func runNightly(ctx context.Context, idx nightlyIndex, client nightlyClient, batchSize, startHour, endHour int) {
	for ctx.Err() == nil {
		now := time.Now()
		start, end := refreshWindow(now, startHour, endHour)
		if !now.Before(start) && now.Before(end) {
			windowCtx, cancel := context.WithDeadline(ctx, end)
			if err := refreshWindowDocuments(windowCtx, idx, client, batchSize, start.Format("2006-01-02")); err != nil && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
				log.Printf("Nightly Goodreads refresh failed: %v", err)
			}
			cancel()
			start, _ = refreshWindow(end, startHour, endHour)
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
func refreshWindow(now time.Time, startHour, endHour int) (time.Time, time.Time) {
	year, month, day := now.Date()
	today := time.Date(year, month, day, 12, 0, 0, 0, now.Location())
	for offset := -1; ; offset++ {
		date := today.AddDate(0, 0, offset)
		start := localHour(date, startHour)
		endDate := date
		if endHour < startHour {
			endDate = date.AddDate(0, 0, 1)
		}
		end := localHour(endDate, endHour)
		if now.Before(end) {
			return start, end
		}
	}
}

// localHour chooses the first occurrence of a repeated hour, or the first
// valid local time after a skipped hour during a clock change.
func localHour(date time.Time, hour int) time.Time {
	year, month, day := date.Date()
	current := time.Date(year, month, day-1, 12, 0, 0, 0, date.Location())
	for {
		y, m, d := current.Date()
		if y == year && m == month && d == day && current.Hour() >= hour {
			return current
		}
		if y > year || (y == year && (m > month || (m == month && d > day))) {
			return current
		}
		current = current.Add(time.Minute)
	}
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
