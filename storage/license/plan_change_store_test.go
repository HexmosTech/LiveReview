package license

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// newBillingTestOrg creates an org with a billing row on startPlan, including a schedule, an upgrade
// grant and an expired, read-only trial, so tests can see which columns a plan change touches.
func newBillingTestOrg(t *testing.T, db *sql.DB, startPlan string) int64 {
	t.Helper()
	ctx := context.Background()
	var orgID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO orgs (name) VALUES ('plan-change-test-org') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM loc_lifecycle_log WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM org_billing_state WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orgs WHERE id = $1`, orgID)
	})
	if err := NewPlanChangeStore(db).EnsureOrgBillingState(ctx, orgID, startPlan); err != nil {
		t.Fatalf("ensure billing state: %v", err)
	}
	trialStart := time.Now().UTC().Add(-14 * 24 * time.Hour)
	trialEnd := time.Now().UTC().Add(-7 * 24 * time.Hour)
	if _, err := db.ExecContext(ctx, `
		UPDATE org_billing_state
		SET scheduled_plan_code = 'free_30k',
		    scheduled_plan_effective_at = NOW() + INTERVAL '10 days',
		    upgrade_loc_grant_current_cycle = 5000,
		    upgrade_loc_grant_expires_at = NOW() + INTERVAL '10 days',
		    trial_started_at = $2,
		    trial_ends_at = $3,
		    trial_readonly = TRUE,
		    loc_used_month = 1234
		WHERE org_id = $1`, orgID, trialStart, trialEnd); err != nil {
		t.Fatalf("seed billing state: %v", err)
	}
	return orgID
}

// Characterization of ApplyImmediatePlanUpgrade as it behaves today. Release 2 turns it into a wrapper
// around ApplyImmediatePlanChangeTx; this test must keep passing unchanged.
func TestApplyImmediatePlanUpgradeCharacterization(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	orgID := newBillingTestOrg(t, db, "free_30k")
	store := NewPlanChangeStore(db)

	if err := store.ApplyImmediatePlanUpgrade(ctx, orgID, "team_32usd", 0, map[string]interface{}{"k": "v"}); err != nil {
		t.Fatalf("ApplyImmediatePlanUpgrade: %v", err)
	}
	st, err := store.GetOrgBillingState(ctx, orgID)
	if err != nil {
		t.Fatalf("get state: %v", err)
	}
	if st.CurrentPlanCode != "team_32usd" {
		t.Fatalf("plan = %s, want team_32usd", st.CurrentPlanCode)
	}
	if st.ScheduledPlanCode.Valid || st.ScheduledPlanEffectiveAt.Valid {
		t.Fatalf("schedule must be cleared, got %+v", st)
	}
	if st.UpgradeLOCGrantCurrent != 0 || st.UpgradeLOCGrantExpiresAt.Valid {
		t.Fatalf("upgrade grant must be cleared, got %+v", st)
	}
	if st.TrialReadOnly {
		t.Fatalf("trial_readonly must be cleared")
	}
	// Today it does NOT clear the trial window (the gap Release 2's clearTrial fixes for AppSumo).
	if !st.TrialStartedAt.Valid || !st.TrialEndsAt.Valid {
		t.Fatalf("trial window is expected to be left as-is, got %+v", st)
	}
	if st.LOCUsedMonth != 1234 {
		t.Fatalf("loc_used_month must be untouched, got %d", st.LOCUsedMonth)
	}

	var events int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM loc_lifecycle_log
		WHERE org_id = $1 AND event_type = 'plan_upgraded' AND plan_code = 'team_32usd'
		  AND event_key LIKE 'plan-upgraded:%'`, orgID).Scan(&events); err != nil {
		t.Fatalf("count lifecycle: %v", err)
	}
	if events != 1 {
		t.Fatalf("lifecycle events = %d, want 1", events)
	}
}

// Characterization: with no billing row, ApplyImmediatePlanUpgrade succeeds without creating one
// (the UPDATE matches nothing and RowsAffected is not checked). Release 2's ApplyImmediatePlanChangeTx
// must not change this for the existing wrapper.
func TestApplyImmediatePlanUpgradeWithoutBillingRowCharacterization(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	var orgID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO orgs (name) VALUES ('plan-change-norow-org') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM loc_lifecycle_log WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM org_billing_state WHERE org_id = $1`, orgID)
		_, _ = db.ExecContext(ctx, `DELETE FROM orgs WHERE id = $1`, orgID)
	})

	if err := NewPlanChangeStore(db).ApplyImmediatePlanUpgrade(ctx, orgID, "team_32usd", 0, nil); err != nil {
		t.Fatalf("ApplyImmediatePlanUpgrade: %v", err)
	}
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM org_billing_state WHERE org_id = $1`, orgID).Scan(&rows); err != nil {
		t.Fatalf("count billing rows: %v", err)
	}
	if rows != 0 {
		t.Fatalf("billing rows = %d, want 0 (current behaviour)", rows)
	}
}

// ResolvePolicy feeds quota math. Existing plans (metering_price_usd NULL) must resolve their own
// monthly price exactly as before; a $0 plan with a metering price resolves the metering price.
func TestResolvePolicyMeteringPrice(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	store := NewQuotaStore(db)

	for code, want := range map[string]int64{"free_30k": 0, "team_32usd": 32, "loc_800k": 256} {
		got, err := store.ResolvePolicy(ctx, code, "default")
		if err != nil {
			t.Fatalf("%s: %v", code, err)
		}
		if got.MonthlyPriceUSD != want {
			t.Fatalf("%s: MonthlyPriceUSD = %d, want %d (unchanged)", code, got.MonthlyPriceUSD, want)
		}
	}

	const plan = "appsumo_meteringtest"
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM quota_policy_catalog WHERE plan_code = $1`, plan)
		_, _ = db.ExecContext(ctx, `DELETE FROM plan_catalog WHERE plan_code = $1`, plan)
	})
	if _, err := db.ExecContext(ctx, `
		INSERT INTO plan_catalog (plan_code, display_name, active, rank, monthly_price_usd, monthly_loc_limit, feature_flags, trial_enabled, trial_days, envelope_show_price, metering_price_usd)
		VALUES ($1, 'metering test', FALSE, 901, 0, 100000, '["appsumo_ltd"]'::jsonb, FALSE, 0, FALSE, 32)
		ON CONFLICT (plan_code) DO NOTHING`, plan); err != nil {
		t.Fatalf("insert plan: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO quota_policy_catalog (plan_code, provider_key, input_chars_per_loc, output_chars_per_loc, chars_per_token,
			loc_budget_ratio, context_budget_ratio, ops_reserved_ratio, input_cost_per_million_tokens_usd, output_cost_per_million_tokens_usd, rounding_scale, active)
		SELECT $1, provider_key, input_chars_per_loc, output_chars_per_loc, chars_per_token,
			loc_budget_ratio, context_budget_ratio, ops_reserved_ratio, input_cost_per_million_tokens_usd, output_cost_per_million_tokens_usd, rounding_scale, active
		FROM quota_policy_catalog WHERE plan_code = 'team_32usd'
		ON CONFLICT (plan_code, provider_key) DO NOTHING`, plan); err != nil {
		t.Fatalf("copy policies: %v", err)
	}
	got, err := store.ResolvePolicy(ctx, plan, "default")
	if err != nil {
		t.Fatalf("resolve test plan: %v", err)
	}
	if got.MonthlyPriceUSD != 32 {
		t.Fatalf("metering price not applied: MonthlyPriceUSD = %d, want 32", got.MonthlyPriceUSD)
	}
}

// A Razorpay upgrade resolved after the org claimed an AppSumo license leaves the AppSumo plan alone.
func TestApplyImmediatePlanUpgradeKeepsAppSumoPlan(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	orgID := newBillingTestOrg(t, db, "appsumo_t2")
	store := NewPlanChangeStore(db)

	if err := store.ApplyImmediatePlanUpgrade(ctx, orgID, "team_32usd", 0, nil); !errors.Is(err, ErrAppSumoPlanOwned) {
		t.Fatalf("err = %v, want ErrAppSumoPlanOwned", err)
	}
	st, err := store.GetOrgBillingState(ctx, orgID)
	if err != nil {
		t.Fatalf("get state: %v", err)
	}
	if st.CurrentPlanCode != "appsumo_t2" {
		t.Fatalf("plan = %s, want appsumo_t2", st.CurrentPlanCode)
	}
}
