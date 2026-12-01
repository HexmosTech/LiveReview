package api

import (
	"context"
	"testing"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/database"
)

// Livi chat and PR comment replies pick a connector themselves; for AppSumo orgs they must follow the same
// AI rules as reviews.
func TestAppSumoConnectorOrder(t *testing.T) {
	db, err := database.NewDB()
	if err != nil {
		t.Skipf("skipping: no database available: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	s := &Server{db: db}

	var org int64
	if err := db.QueryRowContext(ctx, `INSERT INTO orgs (name) VALUES ('appsumo-connector-order-test') RETURNING id`).Scan(&org); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM org_billing_state WHERE org_id = $1`, org)
		_, _ = db.Exec(`DELETE FROM orgs WHERE id = $1`, org)
	})
	setPlan := func(plan string, allowance interface{}) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `
			INSERT INTO org_billing_state (org_id, current_plan_code, billing_period_start, billing_period_end, loc_used_month, loc_blocked, trial_readonly, last_reset_at, appsumo_managed_loc_allowance)
			VALUES ($1, $2, date_trunc('month', NOW()), date_trunc('month', NOW()) + INTERVAL '1 month', 0, FALSE, FALSE, NOW(), $3)
			ON CONFLICT (org_id) DO UPDATE SET current_plan_code = EXCLUDED.current_plan_code,
				appsumo_managed_loc_allowance = EXCLUDED.appsumo_managed_loc_allowance`, org, plan, allowance); err != nil {
			t.Fatalf("set plan: %v", err)
		}
	}
	managed := &aiconnectors.ConnectorRecord{ProviderName: aidefault.ProviderName}
	own := &aiconnectors.ConnectorRecord{ProviderName: "openai"}
	order := func() []string {
		t.Helper()
		out, err := s.appSumoConnectorOrder(ctx, org, []*aiconnectors.ConnectorRecord{managed, own})
		if err != nil {
			return []string{"error"}
		}
		names := make([]string, 0, len(out))
		for _, c := range out {
			names = append(names, c.ProviderName)
		}
		return names
	}
	expect := func(label string, want ...string) {
		t.Helper()
		got := order()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", label, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v, want %v", label, got, want)
			}
		}
	}

	setPlan("team_32usd", nil)
	expect("other plans unchanged", aidefault.ProviderName, "openai")

	setPlan("appsumo_t1", 30000)
	expect("AppSumo: own key first", "openai", aidefault.ProviderName)

	setPlan("appsumo_t1", 0)
	expect("AppSumo, allowance used: our model dropped", "openai")
}
