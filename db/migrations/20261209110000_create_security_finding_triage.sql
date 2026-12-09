-- migrate:up

-- Human triage of security findings (false positives). Append-only history:
-- every mark / reopen is a new row naming who did it, when and why; the
-- current state of a finding is its latest row. Findings are keyed by
-- (review, file, line, CWE) because review_security_findings rows are
-- replaced when a review is re-scanned.
CREATE TABLE security_finding_triage (
    id            BIGSERIAL PRIMARY KEY,
    org_id        BIGINT NOT NULL REFERENCES orgs(id),
    review_id     BIGINT NOT NULL REFERENCES reviews(id),
    file_path     TEXT NOT NULL DEFAULT '',
    line_number   INTEGER NOT NULL DEFAULT 0,
    cwe_id        INTEGER NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('false_positive', 'open')),
    reason        TEXT NOT NULL CHECK (length(btrim(reason)) > 0),
    actor_user_id BIGINT NOT NULL REFERENCES users(id),
    -- Snapshots, so the record stays readable if the user is later renamed or deactivated.
    actor_email   TEXT NOT NULL,
    actor_name    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_security_finding_triage_review
    ON security_finding_triage (org_id, review_id, file_path, line_number, cwe_id, id);

CREATE OR REPLACE FUNCTION security_finding_triage_append_only() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'security_finding_triage is append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER security_finding_triage_no_update_delete
    BEFORE UPDATE OR DELETE ON security_finding_triage
    FOR EACH ROW EXECUTE FUNCTION security_finding_triage_append_only();

-- migrate:down

DROP TRIGGER IF EXISTS security_finding_triage_no_update_delete ON security_finding_triage;
DROP FUNCTION IF EXISTS security_finding_triage_append_only();
DROP TABLE IF EXISTS security_finding_triage;
