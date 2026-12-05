-- migrate:up

CREATE TABLE org_datadog_configs (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL UNIQUE REFERENCES orgs(id) ON DELETE CASCADE,
    api_key                 TEXT NOT NULL,
    app_key                 TEXT NOT NULL,
    site                    TEXT NOT NULL DEFAULT 'datadoghq.com',
    enabled                 BOOLEAN NOT NULL DEFAULT true,
    sync_interval_minutes   INTEGER NOT NULL DEFAULT 60,
    lookback_days           INTEGER NOT NULL DEFAULT 30,
    last_synced_at          TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT org_datadog_configs_site_check
        CHECK (site = ANY (ARRAY['datadoghq.com', 'datadoghq.eu', 'us3.datadoghq.com', 'us5.datadoghq.com', 'ap1.datadoghq.com']))
);

-- One-to-many: a repository usually owns several Datadog services (an API
-- service, a worker, a cache). Datadog has no entity GUID, so the service
-- name (plus environment) is the stable key a link is built on.
CREATE TABLE datadog_service_links (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    repository_id           BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    service_name            TEXT NOT NULL,
    environment             TEXT NOT NULL DEFAULT 'prod',
    match_method            TEXT NOT NULL DEFAULT 'manual',
    enabled                 BOOLEAN NOT NULL DEFAULT true,
    backfill_status         TEXT NOT NULL DEFAULT 'pending',
    backfill_error          TEXT,
    backfill_started_at     TIMESTAMPTZ,
    backfill_finished_at    TIMESTAMPTZ,
    events_imported         INTEGER NOT NULL DEFAULT 0,
    prs_matched             INTEGER NOT NULL DEFAULT 0,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT datadog_service_links_match_method_check
        CHECK (match_method = ANY (ARRAY['tag_match', 'deploy_match', 'manual'])),
    CONSTRAINT datadog_service_links_backfill_status_check
        CHECK (backfill_status = ANY (ARRAY['pending', 'running', 'done', 'error'])),
    CONSTRAINT uq_datadog_service_links_repo_service UNIQUE (repository_id, service_name, environment)
);

CREATE INDEX idx_datadog_service_links_org_id ON datadog_service_links(org_id);
CREATE INDEX idx_datadog_service_links_repo_id ON datadog_service_links(repository_id);

-- Generic across signal types (counts, milliseconds, 0..1 rates, flags).
-- correlation_level is the honesty marker at the heart of production-aware
-- review: 'file' means Datadog resolved a real code location
-- (Error Tracking's file_path/function_name, or a span/log's
-- @code.filepath/@code.function), 'service' means the evidence is only
-- attributable to the service as a whole (metrics, monitors, SLOs,
-- incidents), and 'dependency' means the evidence belongs to a downstream
-- peer (an erroring datastore/queue), never to a specific hunk.
CREATE TABLE datadog_signals (
    id                      BIGSERIAL PRIMARY KEY,
    org_id                  BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    repository_id           BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    service_name            TEXT NOT NULL,
    signal_type             TEXT NOT NULL,
    file_path               TEXT,
    function_name           TEXT,
    peer_service            TEXT,
    correlation_level       TEXT NOT NULL DEFAULT 'service',
    window_start            TIMESTAMPTZ NOT NULL,
    window_end              TIMESTAMPTZ NOT NULL,
    value                   DOUBLE PRECISION NOT NULL DEFAULT 0,
    event_count             INTEGER NOT NULL DEFAULT 0,
    detail_url              TEXT,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT datadog_signals_type_check
        CHECK (signal_type = ANY (ARRAY[
            'datadog_error_count', 'datadog_error_rate', 'datadog_p95_latency_ms',
            'datadog_db_query_time_ms', 'datadog_apdex_deficit', 'datadog_infra_saturation',
            'datadog_pod_restarts', 'datadog_slo_burn', 'datadog_alert_violations',
            'datadog_deploy_regression', 'datadog_dependency_errors', 'datadog_incident_count'
        ])),
    CONSTRAINT datadog_signals_correlation_level_check
        CHECK (correlation_level = ANY (ARRAY['file', 'service', 'dependency']))
);

-- NULL is distinct in a plain UNIQUE constraint, so COALESCE the nullable
-- correlation keys to '' to keep ON CONFLICT deduping service- and
-- dependency-scoped rows across syncs.
CREATE UNIQUE INDEX uq_datadog_signals_window ON datadog_signals (
    repository_id, service_name, signal_type,
    COALESCE(file_path, ''), COALESCE(function_name, ''), COALESCE(peer_service, ''), window_start
);

CREATE INDEX idx_datadog_signals_repo_file ON datadog_signals(repository_id, file_path);
CREATE INDEX idx_datadog_signals_org_window ON datadog_signals(org_id, window_start);
CREATE INDEX idx_datadog_signals_service ON datadog_signals(service_name, signal_type);
CREATE INDEX idx_datadog_signals_correlation ON datadog_signals(repository_id, correlation_level);

COMMENT ON TABLE org_datadog_configs IS 'Per-org Datadog API/Application keys, site and sync cadence for the production-signals integration. One row per org.';
COMMENT ON TABLE datadog_service_links IS 'Maps a LiveReview repository to zero or more Datadog services (by service name + environment), each with its own backfill status and mapping tier.';
COMMENT ON TABLE datadog_signals IS 'Rolling-window production signals pulled from Datadog, tagged with an explicit correlation_level (file/service/dependency) so indirect evidence is never presented as an exact file finding.';

ALTER TABLE review_outcomes DROP CONSTRAINT review_outcomes_source_check;
ALTER TABLE review_outcomes ADD CONSTRAINT review_outcomes_source_check
    CHECK (source = ANY (ARRAY['webhook', 'manual', 'ci', 'test', 'sentry', 'newrelic', 'datadog']));

-- migrate:down

ALTER TABLE review_outcomes DROP CONSTRAINT review_outcomes_source_check;
ALTER TABLE review_outcomes ADD CONSTRAINT review_outcomes_source_check
    CHECK (source = ANY (ARRAY['webhook', 'manual', 'ci', 'test', 'sentry', 'newrelic']));

DROP TABLE IF EXISTS datadog_signals;
DROP TABLE IF EXISTS datadog_service_links;
DROP TABLE IF EXISTS org_datadog_configs;
