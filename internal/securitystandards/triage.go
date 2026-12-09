package securitystandards

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Triage statuses.
const (
	TriageFalsePositive = "false_positive"
	TriageOpen          = "open"
)

// Errors returned by SetTriage.
var (
	ErrFindingNotFound = errors.New("finding not found on this review")
	ErrReasonRequired  = errors.New("a reason is required")
	ErrBadStatus       = errors.New("status must be false_positive or open")
)

// findingKey identifies a finding across re-scans (finding rows are replaced
// when a review is re-scanned, so a row id is not stable).
type findingKey struct {
	file string
	line int
	cwe  int
}

// TriageInput is one triage decision about a finding.
type TriageInput struct {
	FilePath string
	Line     int
	CWE      int
	Status   string
	Reason   string
}

// TriageEntry is a stored decision, as returned to callers.
type TriageEntry struct {
	FilePath string      `json:"file_path"`
	Line     int         `json:"line"`
	CWE      int         `json:"cwe"`
	Status   string      `json:"status"`
	Reason   string      `json:"reason"`
	By       TriageActor `json:"by"`
	At       string      `json:"at"`
}

// loadDismissed returns the findings whose latest triage decision is
// false_positive, keyed by (file, line, CWE).
func loadDismissed(ctx context.Context, db *sql.DB, orgID, reviewID int64) (map[findingKey]*FalsePositive, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT file_path, line_number, cwe_id, status, reason, actor_user_id, actor_email, actor_name, created_at
		FROM (
			SELECT DISTINCT ON (file_path, line_number, cwe_id) *
			FROM security_finding_triage
			WHERE org_id = $1 AND review_id = $2
			ORDER BY file_path, line_number, cwe_id, id DESC
		) latest WHERE status = 'false_positive'`, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[findingKey]*FalsePositive{}
	for rows.Next() {
		var fp FalsePositive
		var status string
		var at time.Time
		if err := rows.Scan(&fp.FilePath, &fp.Line, &fp.CWE, &status, &fp.Reason,
			&fp.MarkedBy.UserID, &fp.MarkedBy.Email, &fp.MarkedBy.Name, &at); err != nil {
			return nil, err
		}
		fp.MarkedAt = at.UTC().Format(time.RFC3339)
		out[findingKey{fp.FilePath, fp.Line, fp.CWE}] = &fp
	}
	return out, rows.Err()
}

// LoadTriageHistory returns every decision on a review, oldest first, for the UI audit trail.
func LoadTriageHistory(ctx context.Context, db *sql.DB, orgID, reviewID int64) ([]TriageEntry, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT file_path, line_number, cwe_id, status, reason, actor_user_id, actor_email, actor_name, created_at
		FROM security_finding_triage WHERE org_id = $1 AND review_id = $2 ORDER BY id`, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TriageEntry{}
	for rows.Next() {
		var e TriageEntry
		var at time.Time
		if err := rows.Scan(&e.FilePath, &e.Line, &e.CWE, &e.Status, &e.Reason, &e.By.UserID, &e.By.Email, &e.By.Name, &at); err != nil {
			return nil, err
		}
		e.At = at.UTC().Format(time.RFC3339)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetTriage records a decision about a finding of a review in orgID, inside the
// caller's transaction so the audit event commits (or rolls back) with it. The
// actor's identity is read from the users table, never taken from the client.
func SetTriage(ctx context.Context, tx *sql.Tx, orgID, reviewID, actorID int64, in TriageInput) (*TriageEntry, error) {
	if in.Status != TriageFalsePositive && in.Status != TriageOpen {
		return nil, ErrBadStatus
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return nil, ErrReasonRequired
	}
	if len(reason) > 2000 {
		reason = reason[:2000]
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM review_security_findings
		  WHERE org_id = $1 AND review_id = $2 AND file_path = $3 AND line_number = $4 AND cwe_id = $5)`,
		orgID, reviewID, in.FilePath, in.Line, in.CWE).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrFindingNotFound
	}
	var email, first, last sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT email, first_name, last_name FROM users WHERE id = $1`, actorID).Scan(&email, &first, &last); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(first.String + " " + last.String)
	var at time.Time
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO security_finding_triage
		  (org_id, review_id, file_path, line_number, cwe_id, status, reason, actor_user_id, actor_email, actor_name)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING created_at`,
		orgID, reviewID, in.FilePath, in.Line, in.CWE, in.Status, reason, actorID, email.String, name).Scan(&at); err != nil {
		return nil, err
	}
	return &TriageEntry{FilePath: in.FilePath, Line: in.Line, CWE: in.CWE, Status: in.Status, Reason: reason,
		By: TriageActor{UserID: actorID, Email: email.String, Name: name}, At: at.UTC().Format(time.RFC3339)}, nil
}
