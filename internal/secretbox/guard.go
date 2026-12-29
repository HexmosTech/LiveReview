package secretbox

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
)

var (
	warned sync.Map
	// forgetMarker makes the next start repeat the one-time encryption.
	forgetMarker func()
	watchMu      sync.Mutex
)

// watchFallback arms the repair for plaintext that appears after the one-time
// encryption, e.g. written by an older version during a rollback.
func watchFallback(db *sql.DB) {
	watchMu.Lock()
	defer watchMu.Unlock()
	var once sync.Once
	forgetMarker = func() {
		once.Do(func() {
			go func() { // the caller may still be holding a connection
				if _, err := db.Exec(`DELETE FROM system_settings WHERE name = $1`, markerName); err != nil {
					log.Printf("[WARN] secretbox: could not schedule re-encryption: %v", err)
				}
			}()
		})
	}
}

// plaintextFallback reports a secret that was stored unencrypted. The value itself
// is never logged.
func plaintextFallback(value string) {
	if value == "NA" { // access_token placeholder of PAT rows
		return
	}
	site := caller()
	if _, seen := warned.LoadOrStore(site, true); !seen {
		log.Printf("[WARN] secretbox: plaintext secret read from the database at %s; it will be encrypted automatically at the next start", site)
	}
	watchMu.Lock()
	defer watchMu.Unlock()
	if forgetMarker != nil {
		forgetMarker()
	}
}

// caller is the first frame outside this package's helpers.
func caller() string {
	pcs := make([]uintptr, 12)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		f, more := frames.Next()
		if !strings.HasSuffix(f.File, "internal/secretbox/global.go") && !strings.HasSuffix(f.File, "internal/secretbox/guard.go") {
			return fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		if !more {
			return "unknown"
		}
	}
}

// VerifyKey fails when the database already holds secrets this key cannot read, so a
// wrong ENCRYPTION_KEY stops the process instead of adding rows under a second key.
func VerifyKey(ctx context.Context, db *sql.DB) error {
	for _, q := range []string{
		`SELECT pat_token FROM integration_tokens WHERE pat_token LIKE $1 ORDER BY updated_at DESC LIMIT 1`,
		`SELECT access_token FROM integration_tokens WHERE access_token LIKE $1 ORDER BY updated_at DESC LIMIT 1`,
		`SELECT webhook_secret FROM webhook_registry WHERE webhook_secret LIKE $1 ORDER BY updated_at DESC LIMIT 1`,
	} {
		var value string
		// q is one of the constants above; the value is bound as $1.
		// nosemgrep: go.lang.security.audit.sqli.gosql-sqli.gosql-sqli
		switch err := db.QueryRowContext(ctx, q, Prefix+"%").Scan(&value); {
		case err == sql.ErrNoRows:
			continue
		case err != nil:
			return fmt.Errorf("secretbox: checking the encryption key: %w", err)
		}
		if _, err := Decrypt(value); err != nil {
			return fmt.Errorf("ENCRYPTION_KEY does not match the key that encrypted the stored secrets: %w", err)
		}
	}
	return nil
}
