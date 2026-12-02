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

// GetWebhookSetupStatus reads the connector's webhook_install jobs from the last day. River keeps finished jobs for
// a while; older ones are not relevant to "what is happening now".
func GetWebhookSetupStatus(ctx context.Context, db *sql.DB, connectorID int) (WebhookSetupStatus, error) {
	var status WebhookSetupStatus
	var lastErr sql.NullString
	err := db.QueryRowContext(ctx, `
		WITH jobs AS (
			SELECT id, state, errors
			FROM river_job
			WHERE kind = 'webhook_install'
			  AND args->>'connector_id' = $1::text
			  AND created_at > now() - interval '1 day'
		)
		SELECT
			(SELECT count(*) FROM jobs WHERE state IN ('available', 'scheduled', 'running', 'retryable', 'pending')),
			(SELECT errors[array_length(errors, 1)]->>'error'
			   FROM jobs
			  WHERE state IN ('retryable', 'discarded') AND array_length(errors, 1) > 0
			  ORDER BY id DESC LIMIT 1)`, connectorID).Scan(&status.Pending, &lastErr)
	if err != nil {
		return WebhookSetupStatus{}, fmt.Errorf("read webhook setup status: %w", err)
	}
	status.LastError = trimSetupError(lastErr.String)
	return status, nil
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
