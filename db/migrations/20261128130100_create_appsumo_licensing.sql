-- migrate:up

-- One row per AppSumo license key. A key is bound to at most one org; an org holds at most one bound key.
CREATE TABLE IF NOT EXISTS appsumo_licenses (
    license_key UUID PRIMARY KEY,
    tier INTEGER NULL,
    status TEXT NOT NULL CHECK (status IN ('inactive', 'active', 'deactivated')),
    -- Orgs are soft-deleted (is_active = false), so no ON DELETE action; super admins unbind/rebind.
    org_id BIGINT NULL REFERENCES orgs(id),
    superseded_by UUID NULL,
    prev_license_key UUID NULL,
    change_plan_url TEXT NULL,
    -- Ordering cursor from the AppSumo docs: apply an event only when
    -- (created_at, rank) >= (last_event_created_at, last_event_rank).
    last_event_created_at BIGINT NOT NULL DEFAULT 0,
    last_event_rank SMALLINT NOT NULL DEFAULT -1,
    claimed_by_user_id BIGINT NULL REFERENCES users(id),
    claimed_at TIMESTAMPTZ NULL,
    source TEXT NOT NULL CHECK (source IN ('webhook', 'oauth')),
    test BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- During an upgrade the old key stays non-deactivated until its deactivate arrives; the old row's org_id
-- is cleared and superseded_by set in the same transaction, so this never collides. A claimed key that
-- is temporarily 'inactive' still holds the org's slot.
CREATE UNIQUE INDEX IF NOT EXISTS uq_appsumo_licenses_bound_org
    ON appsumo_licenses (org_id)
    WHERE org_id IS NOT NULL AND status <> 'deactivated' AND superseded_by IS NULL;

-- Ledger of every verified webhook delivery (deduplicated on license_key + event + created_at).
CREATE TABLE IF NOT EXISTS appsumo_webhook_events (
    id BIGSERIAL PRIMARY KEY,
    license_key UUID NOT NULL,
    event TEXT NOT NULL,
    created_at_ms BIGINT NOT NULL,
    tier INTEGER NULL,
    test BOOLEAN NOT NULL DEFAULT FALSE,
    parent_license_key UUID NULL,
    applied BOOLEAN NOT NULL DEFAULT FALSE,
    outcome TEXT NOT NULL CHECK (outcome IN ('applied', 'duplicate', 'stale', 'test', 'addon_ignored', 'error')),
    -- Parsed fields only; never headers or the signature.
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_appsumo_webhook_events_delivery UNIQUE (license_key, event, created_at_ms)
);

CREATE INDEX IF NOT EXISTS idx_appsumo_webhook_events_license ON appsumo_webhook_events (license_key, created_at_ms);

-- Short-lived, single-use redemption tokens issued by the OAuth callback (only the sha256 is stored).
CREATE TABLE IF NOT EXISTS appsumo_redemptions (
    token_hash TEXT PRIMARY KEY,
    license_key UUID NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ NULL,
    consumed_by_user_id BIGINT NULL REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One-time free allowance on the LiveReview model for AppSumo orgs. Set once at the org's first claim
-- (COALESCE) and never cleared, so re-claims and tier changes never reset it. NULL for every other org.
ALTER TABLE org_billing_state ADD COLUMN IF NOT EXISTS appsumo_managed_loc_allowance BIGINT NULL;
ALTER TABLE org_billing_state ADD COLUMN IF NOT EXISTS appsumo_managed_started_at TIMESTAMPTZ NULL;

-- migrate:down

ALTER TABLE org_billing_state DROP COLUMN IF EXISTS appsumo_managed_started_at;
ALTER TABLE org_billing_state DROP COLUMN IF EXISTS appsumo_managed_loc_allowance;
DROP TABLE IF EXISTS appsumo_redemptions;
DROP TABLE IF EXISTS appsumo_webhook_events;
DROP TABLE IF EXISTS appsumo_licenses;
