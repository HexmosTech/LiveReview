package aiselection

import (
	"context"
	"errors"
	"testing"

	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/database"
)

// Chat bots ask this for every message: an AppSumo org must leave our model as soon as its allowance is gone.
func TestMessageConnector(t *testing.T) {
	db, err := database.NewDB()
	if err != nil {
		t.Skipf("skipping: no database available: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()

	var org int64
	if err := db.QueryRowContext(ctx, `INSERT INTO orgs (name) VALUES ('appsumo-chat-connector-test') RETURNING id`).Scan(&org); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM ai_connectors WHERE org_id = $1`, org)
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
	addConnector := func(provider string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `INSERT INTO ai_connectors (provider_name, api_key, connector_name, display_order, org_id)
			VALUES ($1, 'test-key', $1, 1, $2)`, provider, org); err != nil {
			t.Fatalf("insert connector: %v", err)
		}
	}
	addConnector(aidefault.ProviderName)
	next := MessageConnector(db, org) // one func for the bot's whole life, as the bots hold it

	setPlan("team_32usd", nil)
	if c, err := next(ctx); c != nil || err != nil {
		t.Fatalf("other plans keep the bot's connector: %v %v", c, err)
	}
	setPlan("appsumo_t1", 0)
	if _, err := next(ctx); !errors.Is(err, ErrChatNeedsOwnKey) {
		t.Fatalf("allowance used, no own key: err = %v", err)
	}
	addConnector("openai")
	c, err := next(ctx)
	if err != nil || c == nil || string(c.GetProvider()) != "openai" {
		t.Fatalf("allowance used, own key added later: %v %v", c, err)
	}
}
