package jobqueue

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/livereview/internal/newrelicintegration"
	"github.com/riverqueue/river"
)

// NewRelicSyncDispatchJobArgs is the periodic tick that sweeps every
// enabled org_newrelic_configs row and runs newrelicintegration.SyncOrg
// for any org whose sync_interval_minutes has elapsed since
// last_synced_at. Mirrors SentrySyncDispatchJobArgs's shape exactly -
// a single job needing only a *sql.DB, not a per-org job pair.
type NewRelicSyncDispatchJobArgs struct{}

func (NewRelicSyncDispatchJobArgs) Kind() string { return "newrelic_sync_dispatch" }

// NewRelicSyncDispatchWorker runs the dispatch tick.
type NewRelicSyncDispatchWorker struct {
	river.WorkerDefaults[NewRelicSyncDispatchJobArgs]
	db *sql.DB
}

func (w *NewRelicSyncDispatchWorker) Work(ctx context.Context, job *river.Job[NewRelicSyncDispatchJobArgs]) error {
	configs, err := newrelicintegration.NewStorage(w.db).GetAllEnabled(ctx)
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

		// Best-effort per org: one org's New Relic outage shouldn't block
		// the rest of the sweep.
		result, syncErr := newrelicintegration.SyncOrg(ctx, w.db, cfg.OrgID, 0)
		if syncErr != nil {
			log.Printf("[WARN] newrelic_sync_dispatch: sync failed for org %d: %v", cfg.OrgID, syncErr)
			continue
		}
		log.Printf("[INFO] newrelic_sync_dispatch: org %d synced %d entity link(s), %d events imported, %d PRs matched",
			cfg.OrgID, result.EntitiesSynced, result.EventsImported, result.PRsMatched)
	}
	return nil
}

// NewRelicBackfillJobArgs runs a one-off historical pull for a single
// entity link (repository + entity GUID, unlike Sentry's repository-
// only backfill, since a repo can have several linked entities).
// Enqueued from the "trigger backfill" API endpoint or run directly via
// cmd/backfill-newrelic-history for an initial bulk import.
type NewRelicBackfillJobArgs struct {
	OrgID        int64  `json:"org_id"`
	RepositoryID int64  `json:"repository_id"`
	EntityGUID   string `json:"entity_guid"`
	Days         int    `json:"days"`
}

func (NewRelicBackfillJobArgs) Kind() string { return "newrelic_backfill" }

// NewRelicBackfillWorker runs one entity link's backfill.
type NewRelicBackfillWorker struct {
	river.WorkerDefaults[NewRelicBackfillJobArgs]
	db *sql.DB
}

func (w *NewRelicBackfillWorker) Work(ctx context.Context, job *river.Job[NewRelicBackfillJobArgs]) error {
	_, err := newrelicintegration.BackfillRepo(ctx, w.db, job.Args.OrgID, job.Args.RepositoryID, job.Args.EntityGUID, job.Args.Days)
	return err
}

// QueueNewRelicBackfill enqueues a one-off backfill job on the
// "repo_sync" queue, mirroring QueueSentryBackfill's shape.
func (jq *JobQueue) QueueNewRelicBackfill(ctx context.Context, args NewRelicBackfillJobArgs) error {
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "repo_sync", MaxAttempts: 3})
	return err
}
