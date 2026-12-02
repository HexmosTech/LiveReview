package jobqueue

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// WebhookSetupStatus summarises a connector's webhook installation jobs, so the connector page can say "setting up"
// instead of "not connected" while they run in the background.
type WebhookSetupStatus struct {
	// Pending counts install jobs that are queued, running or waiting to retry.
	Pending int
	// LastError is the most recent install failure (from a job that is retrying or gave up), trimmed for display;
	// empty when none.
	LastError string
}

// GetWebhookSetupStatus reads the webhook_install jobs from the last day for connectorID, which must belong to orgID
// (jobs are joined to integration_tokens on both, so another org's connector reads as nothing). River keeps finished
// jobs for a while; older ones are not relevant to "what is happening now".
func GetWebhookSetupStatus(ctx context.Context, db *sql.DB, orgID int64, connectorID int) (WebhookSetupStatus, error) {
	var status WebhookSetupStatus
	var lastErr sql.NullString
	err := db.QueryRowContext(ctx, `
		WITH jobs AS (
			SELECT j.id, j.state, j.errors
			FROM river_job j
			JOIN integration_tokens it ON it.id::text = j.args->>'connector_id' AND it.org_id = $2
			WHERE j.kind = 'webhook_install'
			  AND j.args->>'connector_id' = $1::text
			  AND j.created_at > now() - interval '1 day'
		)
		SELECT
			(SELECT count(*) FROM jobs WHERE state IN ('available', 'scheduled', 'running', 'retryable', 'pending')),
			(SELECT errors[array_length(errors, 1)]->>'error'
			   FROM jobs
			  WHERE state IN ('retryable', 'discarded') AND array_length(errors, 1) > 0
			  ORDER BY id DESC LIMIT 1)`, connectorID, orgID).Scan(&status.Pending, &lastErr)
	if err != nil {
		return WebhookSetupStatus{}, fmt.Errorf("read webhook setup status: %w", err)
	}
	status.LastError = trimSetupError(lastErr.String)
	return status, nil
}

// GetPendingWebhookSetups returns, for every connector of orgID with webhook installs still queued, running or
// retrying, how many there are: one query for the whole connector list.
func GetPendingWebhookSetups(ctx context.Context, db *sql.DB, orgID int64) (map[int]int, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT it.id, count(*)
		FROM river_job j
		JOIN integration_tokens it ON it.id::text = j.args->>'connector_id' AND it.org_id = $1
		WHERE j.kind = 'webhook_install'
		  AND j.state IN ('available', 'scheduled', 'running', 'retryable', 'pending')
		  AND j.created_at > now() - interval '1 day'
		GROUP BY it.id`, orgID)
	if err != nil {
		return nil, fmt.Errorf("read pending webhook setups: %w", err)
	}
	defer rows.Close()
	out := map[int]int{}
	for rows.Next() {
		var id, n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("scan pending webhook setups: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// trimSetupError keeps the first line of a job error, capped for display.
func trimSetupError(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	const max = 300
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}
