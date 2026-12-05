// One-off/CLI historical backfill for the Datadog production-signals
// integration: pulls up to --days of signal history for one service link
// (--repository-id + --service-name), or every enabled service link in an
// org when both are omitted, and upserts datadog_signals rows. Safe to
// re-run - datadog_signals is upserted on its unique index and the matching
// review_outcomes{source:'datadog'} insert is de-duplicated on
// (review_id, service, signal_type).
//
// Usage:
//
//	go run ./cmd/backfill-datadog-history --org-id=1 [--repository-id=42 --service-name=prodwatch-auth] [--days=90]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"sync"

	"github.com/livereview/internal/database"
	"github.com/livereview/internal/datadogintegration"
)

func main() {
	orgID := flag.Int64("org-id", 0, "org id to backfill (required)")
	repositoryID := flag.Int64("repository-id", 0, "repository id to backfill; omit (with --service-name also omitted) to backfill every enabled Datadog service link in the org")
	serviceName := flag.String("service-name", "", "Datadog service name to backfill; required if --repository-id is set")
	environment := flag.String("environment", "prod", "Datadog environment for the service link")
	days := flag.Int("days", 90, "how many days of Datadog history to pull")
	concurrency := flag.Int("concurrency", 4, "how many service links to backfill in parallel")
	flag.Parse()

	if *orgID == 0 {
		log.Fatal("--org-id is required")
	}
	if *repositoryID != 0 && *serviceName == "" {
		log.Fatal("--service-name is required when --repository-id is set")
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

	storage := datadogintegration.NewStorage(db)

	type target struct {
		repositoryID int64
		serviceName  string
		environment  string
	}
	var targets []target
	if *repositoryID != 0 {
		targets = []target{{*repositoryID, *serviceName, *environment}}
	} else {
		links, err := storage.ListEnabledServiceLinksForOrg(ctx, *orgID)
		if err != nil {
			log.Fatalf("load datadog service links for org %d: %v", *orgID, err)
		}
		for _, link := range links {
			targets = append(targets, target{link.RepositoryID, link.ServiceName, link.Environment})
		}
	}

	fmt.Printf("backfilling %d service link(s) for org %d, %d day(s) of history\n", len(targets), *orgID, *days)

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

			result, err := datadogintegration.BackfillRepo(ctx, db, *orgID, t.repositoryID, t.serviceName, t.environment, *days)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				log.Printf("repo %d service %s: backfill failed: %v", t.repositoryID, t.serviceName, err)
				failed++
				return
			}
			succeeded++
			totalEvents += result.EventsImported
			totalPRsMatched += result.PRsMatched
			fmt.Printf("repo %d service %s: done (%d events imported, %d PRs matched)\n", t.repositoryID, t.serviceName, result.EventsImported, result.PRsMatched)
		}(t)
	}
	wg.Wait()

	fmt.Printf("done: %d service link(s) succeeded, %d failed, %d events imported total, %d PRs matched total\n",
		succeeded, failed, totalEvents, totalPRsMatched)
}
