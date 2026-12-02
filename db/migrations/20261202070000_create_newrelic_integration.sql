-- migrate:up

CREATE TABLE org_newrelic_configs (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL UNIQUE REFERENCES orgs(id) ON DELETE CASCADE,
    api_key                 TEXT NOT NULL,
    account_id              TEXT NOT NULL,
    region                  TEXT NOT NULL DEFAULT 'US',
    enabled                 BOOLEAN NOT NULL DEFAULT true,
    sync_interval_minutes   INTEGER NOT NULL DEFAULT 60,
    lookback_days           INTEGER NOT NULL DEFAULT 30,
    last_synced_at          TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT org_newrelic_configs_region_check
        CHECK (region = ANY (ARRAY['US', 'EU']))
);

-- One-to-many: a repo can have several linked entities (an APM service
-- AND its Kubernetes workload AND a Browser app, for example) -- unlike
-- Sentry's one-project-per-repo sentry_project_links, which is
-- UNIQUE(repository_id). match_method records which mapping tier
-- (tag match / deploy-marker commit match / manual fuzzy-confirm) created
-- the link, surfaced in the UI so an admin can see which were automatic.
CREATE TABLE newrelic_entity_links (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    repository_id           BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    entity_guid             TEXT NOT NULL,
    entity_name             TEXT NOT NULL,
    entity_type             TEXT NOT NULL,
    match_method            TEXT NOT NULL DEFAULT 'manual',
    enabled                 BOOLEAN NOT NULL DEFAULT true,
    backfill_status         TEXT NOT NULL DEFAULT 'pending',
    backfill_error          TEXT,
    backfill_started_at     TIMESTAMPTZ,
    backfill_finished_at    TIMESTAMPTZ,
    events_imported         INTEGER NOT NULL DEFAULT 0,
    prs_matched             INTEGER NOT NULL DEFAULT 0,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT newrelic_entity_links_type_check
        CHECK (entity_type = ANY (ARRAY['APM', 'BROWSER', 'MOBILE', 'INFRA_HOST', 'KUBERNETES', 'SYNTHETIC'])),
    CONSTRAINT newrelic_entity_links_match_method_check
        CHECK (match_method = ANY (ARRAY['tag_match', 'deploy_match', 'manual'])),
    CONSTRAINT newrelic_entity_links_backfill_status_check
        CHECK (backfill_status = ANY (ARRAY['pending', 'running', 'done', 'error'])),
    CONSTRAINT uq_newrelic_entity_links_repo_entity UNIQUE (repository_id, entity_guid)
);

CREATE INDEX idx_newrelic_entity_links_org_id ON newrelic_entity_links(org_id);
CREATE INDEX idx_newrelic_entity_links_repo_id ON newrelic_entity_links(repository_id);

-- Generic across signal types: Apdex/CPU%/pod-restarts/crash-rate aren't
-- the same unit and don't belong in fixed typed columns the way Sentry's
-- sentry_file_signals could get away with (error_count/blast_radius/
-- seer_* are all Sentry-specific and comparable across every Sentry row).
-- file_path/function_name are nullable on purpose: entity-scoped signal
-- types (host saturation, pod health, synthetic uptime, alert
-- violations, performance-risk score) have no code location at all, by
-- design -- see the New Relic integration plan's mapping section.
CREATE TABLE newrelic_signals (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    repository_id           BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    entity_guid             TEXT NOT NULL,
    entity_type             TEXT NOT NULL,
    signal_type             TEXT NOT NULL,
    file_path               TEXT,
    function_name           TEXT,
    window_start            TIMESTAMPTZ NOT NULL,
    window_end              TIMESTAMPTZ NOT NULL,
    value                   DOUBLE PRECISION NOT NULL DEFAULT 0,
    event_count             INTEGER NOT NULL DEFAULT 0,
    detail_url              TEXT,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT newrelic_signals_type_check
        CHECK (signal_type = ANY (ARRAY[
            'error_group_count', 'apdex_deficit', 'p95_latency_ms', 'db_query_time_ms',
            'host_cpu_saturation', 'host_memory_saturation', 'pod_restart_count', 'pod_oom_killed_count',
            'synthetic_failure_rate', 'synthetic_latency_ms', 'browser_js_error_rate', 'core_web_vital_regression',
            'mobile_crash_rate', 'log_error_count', 'span_error_rate', 'alert_violation_count',
            'deploy_regression_flag', 'performance_risk_score'
        ]))
);

-- Postgres treats NULL as distinct in a plain UNIQUE constraint, which
-- would let entity-only signals (file_path/function_name NULL by design,
-- see the plan's mapping section) accumulate duplicate rows across syncs
-- instead of updating in place -- COALESCE to '' here so ON CONFLICT
-- actually dedupes those rows too.
CREATE UNIQUE INDEX uq_newrelic_signals_window ON newrelic_signals (
    entity_guid, signal_type, COALESCE(file_path, ''), COALESCE(function_name, ''), window_start
);

CREATE INDEX idx_newrelic_signals_repo_file ON newrelic_signals(repository_id, file_path);
CREATE INDEX idx_newrelic_signals_org_window ON newrelic_signals(org_id, window_start);
CREATE INDEX idx_newrelic_signals_entity ON newrelic_signals(entity_guid, signal_type);

COMMENT ON TABLE org_newrelic_configs IS 'Per-org New Relic API credentials (User API Key + account ID + region) and sync cadence for the production-signals integration. One row per org (org_id UNIQUE).';
COMMENT ON TABLE newrelic_entity_links IS 'Maps a LiveReview repository to zero or more New Relic entities (APM/Browser/Mobile/Infra/Kubernetes/Synthetic), each with its own backfill status and the mapping tier that created it.';
COMMENT ON TABLE newrelic_signals IS 'Rolling-window production signals pulled from New Relic, generic across entity/signal types since Apdex/CPU%/pod-restarts/crash-rate are not comparable units -- consumed as extra risk-model features and surfaced on the review as a best-effort artifact.';

ALTER TABLE review_outcomes DROP CONSTRAINT review_outcomes_source_check;
ALTER TABLE review_outcomes ADD CONSTRAINT review_outcomes_source_check
    CHECK (source = ANY (ARRAY['webhook', 'manual', 'ci', 'test', 'sentry', 'newrelic']));

-- migrate:down

ALTER TABLE review_outcomes DROP CONSTRAINT review_outcomes_source_check;
ALTER TABLE review_outcomes ADD CONSTRAINT review_outcomes_source_check
    CHECK (source = ANY (ARRAY['webhook', 'manual', 'ci', 'test', 'sentry']));

DROP TABLE IF EXISTS newrelic_signals;
DROP TABLE IF EXISTS newrelic_entity_links;
DROP TABLE IF EXISTS org_newrelic_configs;
