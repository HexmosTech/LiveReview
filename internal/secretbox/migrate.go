package secretbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

// The one-time encryption of secrets that were stored before encryption existed.
// Completion is recorded in system_settings, so later starts do one primary-key
// lookup. Bump markerVersion when a column is added to secretColumns.
const (
	markerName    = "secrets_encryption"
	markerVersion = 1
	lockName      = "livereview.secrets_encryption"
	keyCheck      = "livereview"
)

type marker struct {
	Version  int    `json:"version"`
	KeyCheck string `json:"key_check"` // keyCheck, encrypted: detects a wrong ENCRYPTION_KEY
}

type column struct {
	table string
	name  string // label used in messages
	read  string // SQL expression for the value
	write string // SQL that stores $1 in the row with id $2
	where string // extra filter, to use an index on a large table
}

func plainColumn(table, col string) column {
	return column{table: table, name: table + "." + col, read: col,
		write: fmt.Sprintf(`UPDATE %s SET %s = $1 WHERE id = $2`, table, col)}
}

// jobArgument names the job kinds carrying the argument: river_job can hold millions
// of rows, and the kind index keeps the search to the few that matter.
func jobArgument(key, kinds string) column {
	return column{table: "river_job", name: "queued job " + key, read: fmt.Sprintf(`args->>'%s'`, key),
		write: fmt.Sprintf(`UPDATE river_job SET args = jsonb_set(args, '{%s}', to_jsonb($1::text)) WHERE id = $2`, key),
		where: fmt.Sprintf(`kind IN (%s) AND `, kinds)}
}

var secretColumns = []column{
	plainColumn("integration_tokens", "pat_token"),
	plainColumn("integration_tokens", "access_token"),
	plainColumn("integration_tokens", "refresh_token"),
	plainColumn("integration_tokens", "client_secret"),
	plainColumn("webhook_registry", "webhook_secret"),
	jobArgument("pat", "'webhook_install', 'webhook_removal'"),
	jobArgument("request_json", "'manual_review'"),
}

// pending selects the values of a column that are still plaintext. "NA" is the
// access_token placeholder of PAT rows.
func (c column) pending() string {
	return fmt.Sprintf(`FROM %s WHERE %sCOALESCE(%s, '') NOT IN ('', 'NA') AND %s NOT LIKE '%s%%'`,
		c.table, c.where, c.read, c.read, Prefix)
}

// Prepare runs at startup, before anything reads a secret. It fails on a wrong
// ENCRYPTION_KEY and encrypts, once, whatever is still stored as plaintext.
func Prepare(ctx context.Context, db *sql.DB) error {
	done, err := checkMarker(ctx, db)
	if err != nil {
		return err
	}
	if !done {
		if err := VerifyKey(ctx, db); err != nil {
			return err
		}
		if err := encryptExisting(ctx, db); err != nil {
			return fmt.Errorf("one-time encryption of stored secrets failed, nothing was changed: %w", err)
		}
	}
	watchFallback(db)
	return nil
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func checkMarker(ctx context.Context, q queryer) (bool, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT data FROM system_settings WHERE name = $1`, markerName).Scan(&raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("secretbox: reading encryption status: %w", err)
	}
	var m marker
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, fmt.Errorf("secretbox: reading encryption status: %w", err)
	}
	if got, err := Decrypt(m.KeyCheck); err != nil || got != keyCheck {
		return false, fmt.Errorf("ENCRYPTION_KEY does not match the key that encrypted the stored secrets; restore the original key")
	}
	return m.Version >= markerVersion, nil
}

func encryptExisting(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// The API and the workers start together; one does the work, the rest wait.
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, lockName).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		log.Printf("[INFO] Another LiveReview process is encrypting stored secrets (one-time upgrade). Waiting for it to finish...")
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, lockName); err != nil {
			return err
		}
	}
	if done, err := checkMarker(ctx, tx); err != nil || done {
		return err
	}

	// River creates its table with its own migrations.
	var haveJobs bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('river_job') IS NOT NULL`).Scan(&haveJobs); err != nil {
		return err
	}
	var columns []column
	total := 0
	for _, c := range secretColumns {
		if c.table == "river_job" && !haveJobs {
			continue
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) `+c.pending()).Scan(&n); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		if n > 0 {
			columns = append(columns, c)
			total += n
		}
	}

	start := time.Now()
	if total > 0 {
		log.Printf("[INFO] One-time upgrade: encrypting %d stored secrets. This runs only once; please do not stop LiveReview while it runs.", total)
	}
	written, last := 0, time.Now()
	for _, c := range columns {
		values, err := pendingValues(ctx, tx, c)
		if err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		for id, value := range values {
			// Not EncryptFields: it would accept a value that only looks encrypted.
			encrypted, err := Encrypt(value)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, c.write, encrypted, id); err != nil {
				return fmt.Errorf("%s row %d: %w", c.name, id, err)
			}
			written++
			if time.Since(last) > 5*time.Second {
				log.Printf("[INFO] One-time upgrade: %d of %d secrets encrypted...", written, total)
				last = time.Now()
			}
		}
	}

	check, err := Encrypt(keyCheck)
	if err != nil {
		return err
	}
	data, err := json.Marshal(marker{Version: markerVersion, KeyCheck: check})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO system_settings (name, data) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET data = EXCLUDED.data, updated_at = now()`, markerName, string(data)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if total > 0 {
		log.Printf("[INFO] One-time upgrade complete: %d secrets encrypted in %s. Keep a backup of ENCRYPTION_KEY; without it they cannot be read.",
			written, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// pendingValues locks and returns the plaintext values, so a token refreshed by a
// process still running the old version is not overwritten with its stale value.
func pendingValues(ctx context.Context, tx *sql.Tx, c column) (map[int64]string, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT id, %s %s ORDER BY id FOR UPDATE`, c.read, strings.TrimSpace(c.pending())))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[int64]string{}
	for rows.Next() {
		var id int64
		var v string
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		values[id] = v
	}
	return values, rows.Err()
}
