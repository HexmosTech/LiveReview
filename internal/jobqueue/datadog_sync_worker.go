package jobqueue

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/livereview/internal/datadogintegration"
	"github.com/riverqueue/river"
)

// DatadogSyncDispatchJobArgs is the periodic tick that sweeps every enabled
// org_datadog_configs row and runs datadogintegration.SyncOrg for any org
// whose sync_interval_minutes has elapsed. Mirrors
// NewRelicSyncDispatchJobArgs's shape.
type DatadogSyncDispatchJobArgs struct{}

func (DatadogSyncDispatchJobArgs) Kind() string { return "datadog_sync_dispatch" }

// DatadogSyncDispatchWorker runs the dispatch tick.
type DatadogSyncDispatchWorker struct {
	river.WorkerDefaults[DatadogSyncDispatchJobArgs]
	db *sql.DB
}

func (w *DatadogSyncDispatchWorker) Work(ctx context.Context, job *river.Job[DatadogSyncDispatchJobArgs]) error {
	configs, err := datadogintegration.NewStorage(w.db).GetAllEnabled(ctx)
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

		result, syncErr := datadogintegration.SyncOrg(ctx, w.db, cfg.OrgID, 0)
		if syncErr != nil {
			log.Printf("[WARN] datadog_sync_dispatch: sync failed for org %d: %v", cfg.OrgID, syncErr)
			continue
		}
		log.Printf("[INFO] datadog_sync_dispatch: org %d synced %d service link(s), %d events imported, %d PRs matched",
			cfg.OrgID, result.ServicesSynced, result.EventsImported, result.PRsMatched)
	}
	return nil
}

// DatadogBackfillJobArgs runs a one-off historical pull for a single
// service link.
type DatadogBackfillJobArgs struct {
	OrgID        int64  `json:"org_id"`
	RepositoryID int64  `json:"repository_id"`
	ServiceName  string `json:"service_name"`
	Environment  string `json:"environment"`
	Days         int    `json:"days"`
}

func (DatadogBackfillJobArgs) Kind() string { return "datadog_backfill" }

// DatadogBackfillWorker runs one service link's backfill.
type DatadogBackfillWorker struct {
	river.WorkerDefaults[DatadogBackfillJobArgs]
	db *sql.DB
}

func (w *DatadogBackfillWorker) Work(ctx context.Context, job *river.Job[DatadogBackfillJobArgs]) error {
	_, err := datadogintegration.BackfillRepo(ctx, w.db, job.Args.OrgID, job.Args.RepositoryID, job.Args.ServiceName, job.Args.Environment, job.Args.Days)
	return err
}

// QueueDatadogBackfill enqueues a one-off backfill job on the "repo_sync"
// queue.
func (jq *JobQueue) QueueDatadogBackfill(ctx context.Context, args DatadogBackfillJobArgs) error {
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "repo_sync", MaxAttempts: 3})
	return err
}
