-- migrate:up

-- Debug log of every AppSumo request that reached us: each webhook delivery (including ones rejected for a bad
-- signature or payload, and ones whose processing failed and rolled back) and each OAuth redirect. Written
-- outside the processing transaction so failures are kept. appsumo_webhook_events stays the dedupe ledger;
-- this table is only for looking at what happened. Never holds the signature header, the OAuth code or the
-- redemption token. Rows older than 90 days are removed by the service.
CREATE TABLE IF NOT EXISTS appsumo_deliveries (
    id BIGSERIAL PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('webhook', 'oauth')),
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    http_status INTEGER NOT NULL,
    result TEXT NOT NULL,
    error_message TEXT NULL,
    license_key UUID NULL,
    event TEXT NULL,
    test BOOLEAN NULL,
    raw_body TEXT NULL,
    details JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_appsumo_deliveries_received ON appsumo_deliveries (received_at);
CREATE INDEX IF NOT EXISTS idx_appsumo_deliveries_license ON appsumo_deliveries (license_key, received_at);

-- migrate:down

DROP TABLE IF EXISTS appsumo_deliveries;
