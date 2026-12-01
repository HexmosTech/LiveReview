// One-off/CLI historical backfill for the Sentry production-signals
// integration: pulls up to --days of issue/release history for one
// repository (or every linked repository in an org, when --repository-id is
// omitted) and upserts sentry_file_signals rows. Safe to re-run -
// sentry_file_signals is upserted on its UNIQUE(repository_id, file_path,
// function_name, window_start) constraint, and the matching
// review_outcomes{source:'sentry'} insert is de-duplicated on
// (review_id, sentry_issue_url) inside sentryintegration.BackfillRepo.
//
// Usage:
//
//	go run ./cmd/backfill-sentry-history --org-id=1 [--repository-id=42] [--days=90]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"sync"

	"github.com/livereview/internal/database"
	"github.com/livereview/internal/sentryintegration"
)

func main() {
	orgID := flag.Int64("org-id", 0, "org id to backfill (required)")
	repositoryID := flag.Int64("repository-id", 0, "repository id to backfill; omit to backfill every Sentry-linked repository in the org")
	days := flag.Int("days", 90, "how many days of Sentry history to pull")
	concurrency := flag.Int("concurrency", 4, "how many repositories to backfill in parallel")
	flag.Parse()

	if *orgID == 0 {
		log.Fatal("--org-id is required")
	}
	if *days <= 0 {
		*days = 90
	}

	ctx := context.Background()
	db, err := database.NewDB()
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer db.Close()

	storage := sentryintegration.NewStorage(db)

	var repoIDs []int64
	if *repositoryID != 0 {
		repoIDs = []int64{*repositoryID}
	} else {
		links, err := storage.ListProjectLinks(ctx, *orgID)
		if err != nil {
			log.Fatalf("load sentry project links for org %d: %v", *orgID, err)
		}
		for _, link := range links {
			if link.Enabled {
				repoIDs = append(repoIDs, link.RepositoryID)
			}
		}
	}

	fmt.Printf("backfilling %d repositor(ies) for org %d, %d day(s) of history\n", len(repoIDs), *orgID, *days)

	var mu sync.Mutex
	var succeeded, failed, totalEvents, totalPRsMatched int

	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	for _, repoID := range repoIDs {
		wg.Add(1)
		sem <- struct{}{}
		go func(repoID int64) {
			defer wg.Done()
			defer func() { <-sem }()

			result, err := sentryintegration.BackfillRepo(ctx, db, *orgID, repoID, *days)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				log.Printf("repo %d: backfill failed: %v", repoID, err)
				failed++
				return
			}
			succeeded++
			totalEvents += result.EventsImported
			totalPRsMatched += result.PRsMatched
			fmt.Printf("repo %d: done (%d events imported, %d PRs matched)\n", repoID, result.EventsImported, result.PRsMatched)
		}(repoID)
	}
	wg.Wait()

	fmt.Printf("done: %d repo(s) succeeded, %d failed, %d events imported total, %d PRs matched total\n",
		succeeded, failed, totalEvents, totalPRsMatched)
}
