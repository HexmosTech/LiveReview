// One-off/CLI historical backfill for the New Relic production-signals
// integration: pulls up to --days of signal history for one entity
// link (--repository-id + --entity-guid), or every enabled entity link
// in an org when both are omitted, and upserts newrelic_signals rows.
// Safe to re-run - newrelic_signals is upserted on its unique index
// (entity_guid, signal_type, COALESCE(file_path, empty string),
// COALESCE(function_name, empty string), window_start), and the matching
// review_outcomes{source:'newrelic'} insert is de-duplicated on
// (review_id, entity_guid, signal_type) inside
// newrelicintegration.correlateDeployment/insertNewRelicOutcome.
//
// Usage:
//
//	go run ./cmd/backfill-newrelic-history --org-id=1 [--repository-id=42 --entity-guid=XYZ] [--days=90]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"sync"

	"github.com/livereview/internal/database"
	"github.com/livereview/internal/newrelicintegration"
)

func main() {
	orgID := flag.Int64("org-id", 0, "org id to backfill (required)")
	repositoryID := flag.Int64("repository-id", 0, "repository id to backfill; omit (with --entity-guid also omitted) to backfill every enabled New Relic entity link in the org")
	entityGUID := flag.String("entity-guid", "", "entity GUID to backfill; required if --repository-id is set")
	days := flag.Int("days", 90, "how many days of New Relic history to pull")
	concurrency := flag.Int("concurrency", 4, "how many entity links to backfill in parallel")
	flag.Parse()

	if *orgID == 0 {
		log.Fatal("--org-id is required")
	}
	if *repositoryID != 0 && *entityGUID == "" {
		log.Fatal("--entity-guid is required when --repository-id is set")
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

	storage := newrelicintegration.NewStorage(db)

	type target struct {
		repositoryID int64
		entityGUID   string
	}
	var targets []target
	if *repositoryID != 0 {
		targets = []target{{*repositoryID, *entityGUID}}
	} else {
		links, err := storage.ListEnabledEntityLinksForOrg(ctx, *orgID)
		if err != nil {
			log.Fatalf("load newrelic entity links for org %d: %v", *orgID, err)
		}
		for _, link := range links {
			targets = append(targets, target{link.RepositoryID, link.EntityGUID})
		}
	}

	fmt.Printf("backfilling %d entity link(s) for org %d, %d day(s) of history\n", len(targets), *orgID, *days)

	var mu sync.Mutex
	var succeeded, failed, totalEvents, totalPRsMatched int

	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(t target) {
			defer wg.Done()
			defer func() { <-sem }()

			result, err := newrelicintegration.BackfillRepo(ctx, db, *orgID, t.repositoryID, t.entityGUID, *days)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				log.Printf("repo %d entity %s: backfill failed: %v", t.repositoryID, t.entityGUID, err)
				failed++
				return
			}
			succeeded++
			totalEvents += result.EventsImported
			totalPRsMatched += result.PRsMatched
			fmt.Printf("repo %d entity %s: done (%d events imported, %d PRs matched)\n", t.repositoryID, t.entityGUID, result.EventsImported, result.PRsMatched)
		}(t)
	}
	wg.Wait()

	fmt.Printf("done: %d entity link(s) succeeded, %d failed, %d events imported total, %d PRs matched total\n",
		succeeded, failed, totalEvents, totalPRsMatched)
}
