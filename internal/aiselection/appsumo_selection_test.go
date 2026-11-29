package aiselection

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	_ "github.com/lib/pq"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/license"
	storageappsumo "github.com/livereview/storage/appsumo"
)

func selectionTestDB(t *testing.T) *sql.DB {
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
	var col sql.NullString
	if err := db.QueryRow(`SELECT column_name FROM information_schema.columns WHERE table_name='org_billing_state' AND column_name='appsumo_managed_loc_allowance'`).Scan(&col); err != nil {
		t.Skip("appsumo migrations not applied")
	}
	return db
}

// appSumoOrg creates an AppSumo org with the given allowance (nil = never granted). The launch-trial
// grant is set too, to prove AppSumo plans ignore it.
func appSumoOrg(t *testing.T, db *sql.DB, allowance *int64) int64 {
	t.Helper()
	var orgID int64
	if err := db.QueryRow(`INSERT INTO orgs (name) VALUES ('aiselection-appsumo-test') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM org_billing_state WHERE org_id = $1`, orgID)
		_, _ = db.Exec(`DELETE FROM orgs WHERE id = $1`, orgID)
	})
	if _, err := db.Exec(`
		INSERT INTO org_billing_state (org_id, current_plan_code, billing_period_start, billing_period_end, loc_used_month, loc_blocked, trial_readonly, last_reset_at, free_managed_ai_granted_at, appsumo_managed_loc_allowance)
		VALUES ($1, 'appsumo_t1', date_trunc('month', NOW()), date_trunc('month', NOW()) + INTERVAL '1 month', 0, FALSE, FALSE, NOW(), NOW(), $2)`, orgID, allowance); err != nil {
		t.Fatalf("insert billing: %v", err)
	}
	return orgID
}

func i64(v int64) *int64 { return &v }

var (
	managedRec = &aiconnectors.ConnectorRecord{ProviderName: aidefault.ProviderName, ConnectorName: "LiveReview AI Model",
		SelectedModel: sql.NullString{String: "default", Valid: true}}
	ownRec = &aiconnectors.ConnectorRecord{ProviderName: "gemini", ConnectorName: "My Gemini",
		SelectedModel: sql.NullString{String: "gemini-x", Valid: true}}
)

func TestAppSumoLeaderOwnKeyAlwaysWins(t *testing.T) {
	db := selectionTestDB(t)
	org := appSumoOrg(t, db, i64(30000))
	// Own key wins even when our model is first in display order and allowance remains.
	cfg, err := selectLeaderAIConfig(context.Background(), db, org, []*aiconnectors.ConnectorRecord{managedRec, ownRec}, license.PlanAppSumoT1)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if cfg.Config["ai_execution_mode"] != "byok_required" || cfg.Config["ai_execution_source"] != "connector" {
		t.Fatalf("expected BYOK, got %v", cfg.Config)
	}
}

func TestAppSumoLeaderAllowanceUsedOrNeverGranted(t *testing.T) {
	db := selectionTestDB(t)
	for name, allowance := range map[string]*int64{"used up": i64(0), "never granted (launch-trial grant ignored)": nil} {
		t.Run(name, func(t *testing.T) {
			org := appSumoOrg(t, db, allowance)
			_, err := selectLeaderAIConfig(context.Background(), db, org, []*aiconnectors.ConnectorRecord{managedRec}, license.PlanAppSumoT1)
			if !errors.Is(err, ErrAppSumoAllowanceUsed) {
				t.Fatalf("err = %v, want ErrAppSumoAllowanceUsed", err)
			}
			// No connector at all must not fall through to the paid plans' hosted default.
			if _, err := selectLeaderAIConfig(context.Background(), db, org, nil, license.PlanAppSumoT1); err == nil {
				t.Fatalf("AppSumo org with no connector must not get the hosted default")
			}
		})
	}
}

func TestAppSumoLeaderManagedWhileAllowanceRemains(t *testing.T) {
	db := selectionTestDB(t)
	org := appSumoOrg(t, db, i64(30000))
	cfg, err := selectLeaderAIConfig(context.Background(), db, org, []*aiconnectors.ConnectorRecord{managedRec}, license.PlanAppSumoT1)
	if errors.Is(err, ErrAppSumoAllowanceUsed) {
		t.Fatalf("allowance remains but selection refused: %v", err)
	}
	if err != nil {
		t.Skipf("managed model not configured on this database: %v", err)
	}
	if cfg.Config["ai_execution_source"] != storageappsumo.ExecutionSourceAppSumoTrial || cfg.Config["ai_execution_mode"] != "managed_default" {
		t.Fatalf("expected our model tagged appsumo_trial, got %v", cfg.Config)
	}
}

func TestWithoutManagedUnlessAllowance(t *testing.T) {
	db := selectionTestDB(t)
	conns := []*aiconnectors.ConnectorRecord{managedRec, ownRec}
	// Non-AppSumo plans are never filtered.
	got, err := WithoutManagedUnlessAllowance(context.Background(), db, 0, license.PlanTeam32USD, conns)
	if err != nil || len(got) != 2 {
		t.Fatalf("team plan filtered: %v %v", got, err)
	}
	used := appSumoOrg(t, db, i64(0))
	got, err = WithoutManagedUnlessAllowance(context.Background(), db, used, license.PlanAppSumoT1, conns)
	if err != nil || len(got) != 1 || got[0] != ownRec {
		t.Fatalf("used-up allowance must drop our model: %v %v", got, err)
	}
	fresh := appSumoOrg(t, db, i64(30000))
	got, err = WithoutManagedUnlessAllowance(context.Background(), db, fresh, license.PlanAppSumoT1, conns)
	if err != nil || len(got) != 2 {
		t.Fatalf("remaining allowance must keep our model: %v %v", got, err)
	}
}

// The helper never runs on our model for AppSumo plans, even while the allowance remains: only the leader's
// LOC count toward it.
func TestAppSumoHelperNeedsOwnKey(t *testing.T) {
	if got := withoutManaged([]*aiconnectors.ConnectorRecord{managedRec, ownRec}); len(got) != 1 || got[0] != ownRec {
		t.Fatalf("withoutManaged = %v, want only the own-key connector", got)
	}
	if got := withoutManaged([]*aiconnectors.ConnectorRecord{managedRec}); len(got) != 0 {
		t.Fatalf("withoutManaged kept our model: %v", got)
	}
}
