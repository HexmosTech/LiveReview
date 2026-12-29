package jobqueue

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/livereview/internal/secretbox"
	"github.com/riverqueue/river"
)

type updateOnlyKey struct{}

var errNoHookToRotate = errors.New("no existing webhook to rotate")

func updateOnly(ctx context.Context) bool {
	on, _ := ctx.Value(updateOnlyKey{}).(bool)
	return on
}

// webhookSecret is checked to be derivable before an install starts.
func webhookSecret(connectorID int) string {
	secret, _ := secretbox.WebhookSecret(int64(connectorID))
	return secret
}

const (
	rotationMarker = "webhook_secret_rotation"
	rotationGap    = 3 * time.Second // providers rate-limit; spread the updates out
)

// rotateWebhookSecretsOnce queues one update for every installed webhook, so hooks
// made with the old shared secret get their connector's own.
func (jq *JobQueue) rotateWebhookSecretsOnce(ctx context.Context) error {
	tx, err := jq.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "livereview."+rotationMarker); err != nil {
		return err
	}
	var done bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM system_settings WHERE name = $1)`, rotationMarker).Scan(&done); err != nil || done {
		return err
	}

	// "manual" GitHub and Bitbucket rows have live hooks too.
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT w.integration_token_id, w.project_full_name, t.provider, t.provider_url, COALESCE(t.pat_token, '')
		FROM webhook_registry w
		JOIN integration_tokens t ON t.id = w.integration_token_id
		WHERE w.status IN ('automatic', 'manual')
		  AND COALESCE(t.token_type, '') <> 'GITHUB_APP'
		  AND COALESCE(t.metadata->>'removed', 'false') <> 'true'
		ORDER BY 1, 2`)
	if err != nil {
		return err
	}
	var params []river.InsertManyParams
	for rows.Next() {
		args := WebhookInstallJobArgs{Rotate: true}
		var stored string
		if err := rows.Scan(&args.ConnectorID, &args.ProjectPath, &args.Provider, &args.BaseURL, &stored); err != nil {
			rows.Close()
			return err
		}
		pat, err := secretbox.Decrypt(stored)
		if err != nil {
			rows.Close()
			return fmt.Errorf("connector %d: %w", args.ConnectorID, err)
		}
		if args.PAT, err = secretbox.Encrypt(pat); err != nil {
			rows.Close()
			return err
		}
		params = append(params, river.InsertManyParams{Args: args, InsertOpts: &river.InsertOpts{
			MaxAttempts: 5,
			ScheduledAt: time.Now().Add(time.Duration(len(params)) * rotationGap),
		}})
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if len(params) > 0 {
		if _, err := jq.client.InsertManyTx(ctx, tx, params); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO system_settings (name, data) VALUES ($1, jsonb_build_object('queued', $2::int))`, rotationMarker, len(params)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if len(params) > 0 {
		log.Printf("[INFO] One-time upgrade: giving %d webhooks their own secret, in the background over about %s. Webhooks keep working meanwhile.",
			len(params), (time.Duration(len(params)) * rotationGap).Round(time.Minute))
	}
	return nil
}
