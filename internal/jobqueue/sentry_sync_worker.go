package jobqueue

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/livereview/internal/sentryintegration"
	"github.com/riverqueue/river"
)

// SentrySyncDispatchJobArgs is the periodic tick that sweeps every enabled
// org_sentry_configs row and runs sentryintegration.SyncOrg for any org
// whose sync_interval_minutes has elapsed since last_synced_at. Deliberately
// a single job (not a dispatch-then-per-org-job pair): it needs only a
// *sql.DB, matching every other periodic worker in this package (see
// RiskModelRefitWorker, which sweeps all orgs the same way for the daily
// refit) rather than threading a river.Client handle into the worker struct
// just to re-enqueue per org.
type SentrySyncDispatchJobArgs struct{}

func (SentrySyncDispatchJobArgs) Kind() string { return "sentry_sync_dispatch" }

// SentrySyncDispatchWorker runs the dispatch tick.
type SentrySyncDispatchWorker struct {
	river.WorkerDefaults[SentrySyncDispatchJobArgs]
	db *sql.DB
}

func (w *SentrySyncDispatchWorker) Work(ctx context.Context, job *river.Job[SentrySyncDispatchJobArgs]) error {
	configs, err := sentryintegration.NewStorage(w.db).GetAllEnabled(ctx)
	if err != nil {
		return err
	}

	for _, cfg := range configs {
		interval := cfg.SyncIntervalMinutes
		if interval <= 0 {
			interval = 60
		}
		due := cfg.LastSyncedAt == nil || time.Since(*cfg.LastSyncedAt) >= time.Duration(interval)*time.Minute
		if !due {
			continue
		}

		// Best-effort per org: one org's Sentry outage shouldn't block the
		// rest of the sweep.
		result, syncErr := sentryintegration.SyncOrg(ctx, w.db, cfg.OrgID, 0)
		if syncErr != nil {
			log.Printf("[WARN] sentry_sync_dispatch: sync failed for org %d: %v", cfg.OrgID, syncErr)
			continue
		}
		log.Printf("[INFO] sentry_sync_dispatch: org %d synced %d repo(s), %d events imported, %d PRs matched",
			cfg.OrgID, result.ReposSynced, result.EventsImported, result.PRsMatched)
	}
	return nil
}

// SentryBackfillJobArgs runs a one-off historical Sentry pull for a single
// repository, enqueued either from the "trigger backfill" API endpoint or
// run directly via cmd/backfill-sentry-history for an initial bulk import.
type SentryBackfillJobArgs struct {
	OrgID        int64 `json:"org_id"`
	RepositoryID int64 `json:"repository_id"`
	Days         int   `json:"days"`
}

func (SentryBackfillJobArgs) Kind() string { return "sentry_backfill" }

// SentryBackfillWorker runs one repo's backfill.
type SentryBackfillWorker struct {
	river.WorkerDefaults[SentryBackfillJobArgs]
	db *sql.DB
}

func (w *SentryBackfillWorker) Work(ctx context.Context, job *river.Job[SentryBackfillJobArgs]) error {
	_, err := sentryintegration.BackfillRepo(ctx, w.db, job.Args.OrgID, job.Args.RepositoryID, job.Args.Days)
	return err
}

// QueueSentryBackfill enqueues a one-off backfill job on the "repo_sync"
// queue, mirroring QueuePRPolicyForceApprove's shape.
func (jq *JobQueue) QueueSentryBackfill(ctx context.Context, args SentryBackfillJobArgs) error {
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "repo_sync", MaxAttempts: 3})
	return err
}
