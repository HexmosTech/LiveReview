-- migrate:up

-- Security standards checks (OWASP, PCI DSS, ISO 27001, ...). See
-- /docs plan: findings are tagged with CWE IDs; a curated, cited CWE -> control
-- mapping projects them onto the standards an org/repo has enabled.
-- Catalog tables (1-3) are instance-wide and seeded from vetted, embedded data
-- files; they are intentionally created empty here (mappings must be vetted
-- against primary sources before being seeded).

-- 0. Catalog releases: the database is the source of truth for the catalog.
--    The embedded file is only a bootstrap seed, applied when its content hash
--    is not yet recorded here. Certificates cite the release they were issued
--    against (id + hash) so a result can be traced to the exact mapping data.
CREATE TABLE security_catalog_releases (
    id             BIGSERIAL PRIMARY KEY,
    version        TEXT NOT NULL,              -- human label (generation date)
    content_sha256 TEXT NOT NULL UNIQUE,
    source         TEXT NOT NULL,              -- 'embedded' | 'import'
    standards      JSONB NOT NULL,             -- [{slug,version,controls,mappings}]
    loaded_by      BIGINT,
    loaded_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 1. Standards catalog (e.g. OWASP Top 10 2025, ASVS 5.0, PCI DSS 4.0.1).
CREATE TABLE security_standards (
    id         BIGSERIAL PRIMARY KEY,
    slug       TEXT NOT NULL UNIQUE,          -- e.g. owasp-top10-2025
    name       TEXT NOT NULL,
    version    TEXT NOT NULL,
    publisher  TEXT NOT NULL,
    source_url TEXT NOT NULL,
    coverage   TEXT NOT NULL CHECK (coverage IN ('full', 'partial')),
    is_active  BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 2. Controls within a standard (e.g. A03:2021, V5.3.4, 6.2.4).
CREATE TABLE security_controls (
    id          BIGSERIAL PRIMARY KEY,
    standard_id BIGINT NOT NULL REFERENCES security_standards(id) ON DELETE CASCADE,
    control_ref TEXT NOT NULL,
    title       TEXT NOT NULL,
    source_url  TEXT NOT NULL,
    UNIQUE (standard_id, control_ref)
);

-- 3. Curated CWE -> control mapping. Every row must cite its primary source and
--    record who vetted it; the data-validation test enforces this.
CREATE TABLE security_cwe_controls (
    cwe_id          INTEGER NOT NULL,
    control_id      BIGINT NOT NULL REFERENCES security_controls(id) ON DELETE CASCADE,
    -- 'official': the standard's publisher lists this CWE for the control.
    -- 'derived': LiveReview-authored inference (no official crosswalk exists,
    -- e.g. PCI DSS / NIST SSDF / ISO 27001); derivation_note says how.
    mapping_basis   TEXT NOT NULL CHECK (mapping_basis IN ('official', 'derived')),
    derivation_note TEXT NOT NULL DEFAULT '',
    mapping_source  TEXT NOT NULL,
    mapping_version TEXT NOT NULL,
    vetted_at       TIMESTAMPTZ NOT NULL,
    vetted_by       TEXT NOT NULL,
    PRIMARY KEY (cwe_id, control_id)
);

CREATE INDEX idx_security_cwe_controls_control ON security_cwe_controls (control_id);

-- 4. Org-level toggles (the "global" layer for an org). A missing row falls
--    back to the instance default in system_settings('security_standards_default').
CREATE TABLE org_security_standards (
    org_id      BIGINT NOT NULL REFERENCES orgs(id),
    standard_id BIGINT NOT NULL REFERENCES security_standards(id) ON DELETE CASCADE,
    enabled     BOOLEAN NOT NULL,
    updated_by  BIGINT,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, standard_id)
);

-- 5. Repo-level override. 'inherit' (or no row) defers to the org layer;
--    'enabled'/'disabled' override it.
CREATE TABLE repo_security_standards (
    org_id        BIGINT NOT NULL REFERENCES orgs(id),
    repository_id BIGINT NOT NULL REFERENCES repositories(id),
    standard_id   BIGINT NOT NULL REFERENCES security_standards(id) ON DELETE CASCADE,
    mode          TEXT NOT NULL CHECK (mode IN ('inherit', 'enabled', 'disabled')),
    updated_by    BIGINT,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (repository_id, standard_id)
);

CREATE INDEX idx_repo_security_standards_org ON repo_security_standards (org_id);

-- 6. Normalized per-review findings so counters and certificates are queries,
--    not JSONB scans. 'source' leaves a seam for static scanners.
CREATE TABLE review_security_findings (
    id          BIGSERIAL PRIMARY KEY,
    review_id   BIGINT NOT NULL REFERENCES reviews(id),
    org_id      BIGINT NOT NULL REFERENCES orgs(id),
    comment_id  BIGINT,
    file_path   TEXT NOT NULL DEFAULT '',
    line_number INTEGER NOT NULL DEFAULT 0,
    cwe_id      INTEGER NOT NULL,
    control_id  BIGINT REFERENCES security_controls(id),
    standard_id BIGINT REFERENCES security_standards(id),
    severity    TEXT NOT NULL DEFAULT 'info',
    confidence  INTEGER,
    source      TEXT NOT NULL DEFAULT 'llm' CHECK (source IN ('llm', 'sast')),
    rule_id     TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_review_security_findings_review ON review_security_findings (org_id, review_id);
CREATE INDEX idx_review_security_findings_standard ON review_security_findings (org_id, standard_id);

-- 7. Signed per-scan certificates. Append-only: never updated or deleted.
CREATE TABLE scan_certificates (
    id           UUID PRIMARY KEY,
    org_id       BIGINT NOT NULL REFERENCES orgs(id),
    review_id    BIGINT NOT NULL REFERENCES reviews(id),
    content_hash TEXT NOT NULL,
    payload      JSONB NOT NULL,
    signature    TEXT NOT NULL,
    key_id       TEXT NOT NULL,
    issued_by    BIGINT,
    issued_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_scan_certificates_review ON scan_certificates (org_id, review_id);

CREATE OR REPLACE FUNCTION scan_certificates_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'scan_certificates is append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER scan_certificates_no_update_delete
    BEFORE UPDATE OR DELETE ON scan_certificates
    FOR EACH ROW EXECUTE FUNCTION scan_certificates_append_only();

-- migrate:down

DROP TRIGGER IF EXISTS scan_certificates_no_update_delete ON scan_certificates;
DROP FUNCTION IF EXISTS scan_certificates_append_only();
DROP TABLE IF EXISTS scan_certificates;
DROP TABLE IF EXISTS review_security_findings;
DROP TABLE IF EXISTS repo_security_standards;
DROP TABLE IF EXISTS org_security_standards;
DROP TABLE IF EXISTS security_cwe_controls;
DROP TABLE IF EXISTS security_controls;
DROP TABLE IF EXISTS security_standards;
DROP TABLE IF EXISTS security_catalog_releases;
