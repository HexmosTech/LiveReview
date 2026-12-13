-- migrate:up

-- Read-only "Share review" links for guests without an account. Only the
-- SHA-256 of the token is stored; the token itself is shown once, at creation.
CREATE TABLE review_share_links (
    id                 BIGSERIAL PRIMARY KEY,
    org_id             BIGINT NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    review_id          BIGINT NOT NULL REFERENCES reviews(id) ON DELETE CASCADE,
    token_hash         TEXT NOT NULL UNIQUE,
    created_by_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at         TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ,
    revoked_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    last_viewed_at     TIMESTAMPTZ,
    view_count         BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX idx_review_share_links_review ON review_share_links (org_id, review_id);

-- Per-org sharing switch. No row means enabled with no default expiry.
CREATE TABLE org_share_settings (
    org_id              BIGINT PRIMARY KEY REFERENCES orgs(id) ON DELETE CASCADE,
    enabled             BOOLEAN NOT NULL DEFAULT true,
    default_expiry_days INTEGER CHECK (default_expiry_days > 0),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- migrate:down

DROP TABLE IF EXISTS org_share_settings;
DROP TABLE IF EXISTS review_share_links;
