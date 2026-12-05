-- migrate:up

-- Backfill progress for the Datadog service links: status alone ("running")
-- gives the UI a spinner with no sense of whether an import will take ten
-- seconds or ten minutes. Track a coarse percent + current stage while
-- pullAndUpsert walks the signal categories, so the settings table can show
-- real progress and an ETA instead of an indefinite "Importing...".
ALTER TABLE datadog_service_links
    ADD COLUMN IF NOT EXISTS backfill_progress SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS backfill_stage TEXT;

-- Repair rows clobbered by a concurrent org sync: the backfill finished
-- (finished_at at/after the current started_at) but a stale 'running' write
-- from SyncOrg's counter update overwrote the final status, so the row showed
-- "Importing..." forever. Only rows whose finish follows the current start are
-- touched, so an old finished_at from a previous run is never mistaken for
-- completion.
UPDATE datadog_service_links
SET backfill_status = 'done',
    backfill_progress = 100,
    backfill_stage = 'done'
WHERE backfill_status = 'running'
  AND backfill_started_at IS NOT NULL
  AND backfill_finished_at IS NOT NULL
  AND backfill_finished_at >= backfill_started_at;

ALTER TABLE datadog_service_links
    ADD CONSTRAINT datadog_service_links_backfill_progress_check
    CHECK (backfill_progress BETWEEN 0 AND 100);

-- migrate:down

ALTER TABLE datadog_service_links
    DROP CONSTRAINT IF EXISTS datadog_service_links_backfill_progress_check;
ALTER TABLE datadog_service_links
    DROP COLUMN IF EXISTS backfill_stage,
    DROP COLUMN IF EXISTS backfill_progress;
