package commentpolicy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"

	cp "github.com/livereview/internal/commentpolicy"
)

// GetOrgPolicy loads the PR comment withholding policy from public.orgs.settings->'pr_comments'.
// Returns DefaultPolicy() when unset or if db is nil.
func GetOrgPolicy(ctx context.Context, db *sql.DB, orgID int64) (cp.Policy, error) {
	if db == nil || orgID <= 0 {
		return cp.DefaultPolicy(), nil
	}

	var raw []byte
	err := db.QueryRowContext(
		ctx,
		`SELECT settings->'pr_comments' FROM public.orgs WHERE id = $1`,
		orgID,
	).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return cp.DefaultPolicy(), nil
		}
		return cp.DefaultPolicy(), fmt.Errorf("read org pr_comments policy: %w", err)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return cp.DefaultPolicy(), nil
	}

	var parsed cp.Policy
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return cp.DefaultPolicy(), fmt.Errorf("unmarshal org pr_comments policy: %w", err)
	}
	normalized, err := cp.ValidateAndNormalize(parsed)
	if err != nil {
		// Fall back to safe disabled default if stored JSON is malformed.
		log.Printf("[WARN] commentpolicy.GetOrgPolicy(org=%d): malformed stored policy, falling back to default: %v", orgID, err)
		return cp.DefaultPolicy(), nil
	}
	return normalized, nil
}

// SaveOrgPolicyTx writes the normalized PR comment withholding policy into
// public.orgs.settings->'pr_comments' within the provided transaction.
func SaveOrgPolicyTx(ctx context.Context, tx *sql.Tx, orgID int64, policy cp.Policy) (cp.Policy, error) {
	normalized, err := cp.ValidateAndNormalize(policy)
	if err != nil {
		return cp.Policy{}, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return cp.Policy{}, fmt.Errorf("marshal pr_comments policy: %w", err)
	}

	var lockedID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM public.orgs WHERE id = $1 FOR UPDATE`, orgID).Scan(&lockedID); err != nil {
		return cp.Policy{}, fmt.Errorf("lock org row for pr_comments policy: %w", err)
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE public.orgs
		SET settings = jsonb_set(
			COALESCE(settings, '{}'::jsonb),
			'{pr_comments}',
			$2::jsonb
		),
		updated_at = now()
		WHERE id = $1
	`, orgID, payload)
	if err != nil {
		return cp.Policy{}, fmt.Errorf("update org pr_comments policy: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return cp.Policy{}, fmt.Errorf("check rows affected for org pr_comments policy: %w", err)
	}
	if n == 0 {
		return cp.Policy{}, sql.ErrNoRows
	}
	return normalized, nil
}
