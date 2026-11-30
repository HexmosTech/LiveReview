-- migrate:up

CREATE TABLE org_sentry_configs (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL UNIQUE REFERENCES orgs(id) ON DELETE CASCADE,
    api_token               TEXT NOT NULL,
    sentry_org_slug         TEXT NOT NULL,
    enabled                 BOOLEAN NOT NULL DEFAULT true,
    sync_interval_minutes   INTEGER NOT NULL DEFAULT 60,
    lookback_days           INTEGER NOT NULL DEFAULT 30,
    last_synced_at          TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE sentry_project_links (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    repository_id           BIGINT NOT NULL UNIQUE REFERENCES repositories(id) ON DELETE CASCADE,
    sentry_project_slug     TEXT NOT NULL,
    enabled                 BOOLEAN NOT NULL DEFAULT true,
    backfill_status         TEXT NOT NULL DEFAULT 'pending',
    backfill_error          TEXT,
    backfill_started_at     TIMESTAMPTZ,
    backfill_finished_at    TIMESTAMPTZ,
    events_imported         INTEGER NOT NULL DEFAULT 0,
    prs_matched             INTEGER NOT NULL DEFAULT 0,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT sentry_project_links_backfill_status_check
        CHECK (backfill_status = ANY (ARRAY['pending', 'running', 'done', 'error']))
);

CREATE INDEX idx_sentry_project_links_org_id ON sentry_project_links(org_id);

CREATE TABLE sentry_file_signals (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    repository_id           BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    file_path               TEXT NOT NULL,
    function_name           TEXT,
    window_start            TIMESTAMPTZ NOT NULL,
    window_end              TIMESTAMPTZ NOT NULL,
    error_count             INTEGER NOT NULL DEFAULT 0,
    error_rate              DOUBLE PRECISION NOT NULL DEFAULT 0,
    blast_radius            DOUBLE PRECISION NOT NULL DEFAULT 0,
    p95_latency_ms          DOUBLE PRECISION,
    avg_breadcrumb_depth    DOUBLE PRECISION NOT NULL DEFAULT 0,
    seer_fixability         DOUBLE PRECISION NOT NULL DEFAULT 0,
    seer_priority           TEXT,
    regression_flag         BOOLEAN NOT NULL DEFAULT false,
    sentry_issue_url        TEXT,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uq_sentry_file_signals_window
        UNIQUE (repository_id, file_path, function_name, window_start)
);

CREATE INDEX idx_sentry_file_signals_repo_file ON sentry_file_signals(repository_id, file_path);
CREATE INDEX idx_sentry_file_signals_org_window ON sentry_file_signals(org_id, window_start);

ALTER TABLE review_outcomes DROP CONSTRAINT review_outcomes_source_check;
ALTER TABLE review_outcomes ADD CONSTRAINT review_outcomes_source_check
    CHECK (source = ANY (ARRAY['webhook', 'manual', 'ci', 'test', 'sentry']));

COMMENT ON TABLE org_sentry_configs IS 'Per-org Sentry API credentials + sync cadence for the production-signals integration (docs/sentry-signals plan). One row per org (org_id UNIQUE).';
COMMENT ON TABLE sentry_project_links IS 'Maps a LiveReview repository to a Sentry project slug, plus the backfill job state for that repo (repository_id UNIQUE: one Sentry project per repo).';
COMMENT ON TABLE sentry_file_signals IS 'Rolling-window per-file/function production signals pulled from Sentry (error rate, blast radius, Seer fixability/priority), consumed as extra risk-model features and surfaced on the review as a best-effort artifact.';

-- migrate:down

ALTER TABLE review_outcomes DROP CONSTRAINT review_outcomes_source_check;
ALTER TABLE review_outcomes ADD CONSTRAINT review_outcomes_source_check
    CHECK (source = ANY (ARRAY['webhook', 'manual', 'ci', 'test']));

DROP TABLE IF EXISTS sentry_file_signals;
DROP TABLE IF EXISTS sentry_project_links;
DROP TABLE IF EXISTS org_sentry_configs;
