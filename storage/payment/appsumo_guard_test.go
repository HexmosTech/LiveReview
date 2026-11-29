package payment

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func guardTestDB(t *testing.T) *sql.DB {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping database integration test")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://livereview:livereview_password_123@localhost:5432/livereview?sslmode=disable"
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Ping(); err != nil {
		t.Skipf("db not reachable: %v", err)
	}
	return db
}

const guardTestAppSumoPlan = "appsumo_guardtest"

// ensureGuardTestPlan adds a throwaway AppSumo-style plan_catalog row (the org_billing_state FK needs it).
func ensureGuardTestPlan(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO plan_catalog (plan_code, display_name, active, rank, monthly_price_usd, monthly_loc_limit, feature_flags, trial_enabled, trial_days, envelope_show_price)
		VALUES ($1, 'AppSumo guard test', FALSE, 900, 0, 100000, '["appsumo_ltd"]'::jsonb, FALSE, 0, FALSE)
		ON CONFLICT (plan_code) DO NOTHING`, guardTestAppSumoPlan); err != nil {
		t.Fatalf("insert test plan: %v", err)
	}
}

// newGuardTestOrg creates an org on plan with a managed "LiveReview AI Model" connector.
func newGuardTestOrg(t *testing.T, db *sql.DB, plan string) int64 {
	t.Helper()
	ctx := context.Background()
	var orgID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO orgs (name) VALUES ('appsumo-guard-test-org') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM license_log WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM ai_connectors WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM org_billing_state WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orgs WHERE id = $1`, orgID)
	})
	if _, err := db.ExecContext(ctx, `
		INSERT INTO org_billing_state (org_id, current_plan_code, billing_period_start, billing_period_end, loc_used_month, loc_blocked, trial_readonly, last_reset_at)
		VALUES ($1, $2, date_trunc('month', NOW()), date_trunc('month', NOW()) + INTERVAL '1 month', 0, FALSE, FALSE, NOW())`, orgID, plan); err != nil {
		t.Fatalf("insert billing state: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO ai_connectors (provider_name, api_key, connector_name, selected_model, display_order, role, org_id, created_at, updated_at)
		VALUES ('livereview-default-ai', 'system_managed', 'LiveReview AI Model', 'default', 1, 'leader', $1, NOW(), NOW())`, orgID); err != nil {
		t.Fatalf("insert managed connector: %v", err)
	}
	return orgID
}

func orgPlanAndConnectors(t *testing.T, db *sql.DB, orgID int64) (string, int) {
	t.Helper()
	var plan string
	var connectors int
	if err := db.QueryRow(`SELECT current_plan_code FROM org_billing_state WHERE org_id = $1`, orgID).Scan(&plan); err != nil {
		t.Fatalf("read plan: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM ai_connectors WHERE org_id = $1 AND provider_name = 'livereview-default-ai'`, orgID).Scan(&connectors); err != nil {
		t.Fatalf("count connectors: %v", err)
	}
	return plan, connectors
}

func syncToFree(t *testing.T, db *sql.DB, orgID int64) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := SyncOrgBillingStateToFreeTx(context.Background(), tx, int(orgID), time.Now().UTC()); err != nil {
		t.Fatalf("SyncOrgBillingStateToFreeTx: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// Existing behaviour for a Razorpay org is unchanged: moved to free_30k and its managed connector removed.
func TestSyncOrgBillingStateToFreeTxRazorpayOrgUnchanged(t *testing.T) {
	db := guardTestDB(t)
	orgID := newGuardTestOrg(t, db, "team_32usd")
	syncToFree(t, db, orgID)
	plan, connectors := orgPlanAndConnectors(t, db, orgID)
	if plan != "free_30k" || connectors != 0 {
		t.Fatalf("got plan=%s connectors=%d, want free_30k/0", plan, connectors)
	}
}

// An AppSumo org keeps its plan and its managed connector, and the skip is recorded.
func TestSyncOrgBillingStateToFreeTxSkipsAppSumoOrg(t *testing.T) {
	db := guardTestDB(t)
	ensureGuardTestPlan(t, db)
	orgID := newGuardTestOrg(t, db, guardTestAppSumoPlan)
	syncToFree(t, db, orgID)
	plan, connectors := orgPlanAndConnectors(t, db, orgID)
	if plan != guardTestAppSumoPlan || connectors != 1 {
		t.Fatalf("got plan=%s connectors=%d, want %s/1", plan, connectors, guardTestAppSumoPlan)
	}
	var skips int
	if err := db.QueryRow(`SELECT COUNT(*) FROM license_log WHERE org_id = $1 AND event_type = 'razorpay_write_skipped_appsumo'`, orgID).Scan(&skips); err != nil {
		t.Fatal(err)
	}
	if skips != 1 {
		t.Fatalf("skip log rows = %d, want 1", skips)
	}
}
