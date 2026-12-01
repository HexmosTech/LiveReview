package appsumo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/livereview/internal/auditlog"
	networkappsumo "github.com/livereview/network/appsumo"
	storageappsumo "github.com/livereview/storage/appsumo"
)

func testDB(t *testing.T) *sql.DB {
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
	var reg sql.NullString
	if err := db.QueryRow(`SELECT to_regclass('public.appsumo_licenses')::text`).Scan(&reg); err != nil || !reg.Valid {
		t.Skip("appsumo migrations not applied")
	}
	return db
}

// fixture tracks rows to clean up.
type fixture struct {
	t    *testing.T
	db   *sql.DB
	keys []string
	orgs []int64
	usrs []int64
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, db: testDB(t)}
	t.Cleanup(f.cleanup)
	return f
}

func (f *fixture) cleanup() {
	ctx := context.Background()
	for _, k := range f.keys {
		_, _ = f.db.ExecContext(ctx, `DELETE FROM appsumo_redemptions WHERE license_key = $1`, k)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM appsumo_deliveries WHERE license_key = $1`, k)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM appsumo_webhook_events WHERE license_key = $1`, k)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM appsumo_licenses WHERE license_key = $1`, k)
	}
	for _, o := range f.orgs {
		_, _ = f.db.ExecContext(ctx, `DELETE FROM subscriptions WHERE org_id = $1`, o)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM ai_connectors WHERE org_id = $1`, o)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM loc_lifecycle_log WHERE org_id = $1`, o)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM org_billing_state WHERE org_id = $1`, o)
		_, _ = f.db.ExecContext(ctx, `DELETE FROM orgs WHERE id = $1`, o)
	}
	for _, u := range f.usrs {
		_, _ = f.db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, u)
	}
}

func (f *fixture) key() string {
	k := uuid.NewString()
	f.keys = append(f.keys, k)
	return k
}

func (f *fixture) org(plan string) int64 {
	var id int64
	if err := f.db.QueryRow(`INSERT INTO orgs (name) VALUES ('appsumo-test-org') RETURNING id`).Scan(&id); err != nil {
		f.t.Fatalf("insert org: %v", err)
	}
	f.orgs = append(f.orgs, id)
	if plan != "" {
		if _, err := f.db.Exec(`
			INSERT INTO org_billing_state (org_id, current_plan_code, billing_period_start, billing_period_end, loc_used_month, loc_blocked, trial_readonly, last_reset_at)
			VALUES ($1, $2, date_trunc('month', NOW()), date_trunc('month', NOW()) + INTERVAL '1 month', 0, FALSE, FALSE, NOW())`, id, plan); err != nil {
			f.t.Fatalf("insert billing: %v", err)
		}
	}
	return id
}

func (f *fixture) user() int64 {
	var id int64
	if err := f.db.QueryRow(`INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id`, uuid.NewString()+"@appsumo-test.local").Scan(&id); err != nil {
		f.t.Fatalf("insert user: %v", err)
	}
	f.usrs = append(f.usrs, id)
	return id
}

func (f *fixture) plan(org int64) string {
	var p string
	if err := f.db.QueryRow(`SELECT current_plan_code FROM org_billing_state WHERE org_id = $1`, org).Scan(&p); err != nil {
		f.t.Fatalf("read plan: %v", err)
	}
	return p
}

func (f *fixture) lic(key string) storageappsumo.License {
	l, err := storageappsumo.NewStore(f.db).GetByKey(context.Background(), key)
	if err != nil {
		f.t.Fatalf("read license %s: %v", key, err)
	}
	return l
}

func (f *fixture) countLifecycle(org int64) int {
	var n int
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM loc_lifecycle_log WHERE org_id = $1`, org).Scan(&n)
	return n
}

// bind attaches key to org directly (as a completed claim would).
func (f *fixture) bind(key string, org int64) {
	if _, err := f.db.Exec(`UPDATE appsumo_licenses SET org_id = $2 WHERE license_key = $1`, key, org); err != nil {
		f.t.Fatalf("bind: %v", err)
	}
	if _, err := f.db.Exec(`UPDATE org_billing_state SET current_plan_code = 'appsumo_t1' WHERE org_id = $1`, org); err != nil {
		f.t.Fatalf("set plan: %v", err)
	}
}

func intp(v int) *int { return &v }

func svc(db *sql.DB, net Network) *Service {
	return NewService(db, net, Config{PrivateKeys: []string{"k"}, ClientID: "c", ClientSecret: "s", RedirectURI: "https://x/cb"},
		auditlog.NewRecorder(db), nil)
}

func mustHandle(t *testing.T, s *Service, ev WebhookEvent) string {
	t.Helper()
	out, err := s.HandleEvent(context.Background(), ev)
	if err != nil {
		t.Fatalf("HandleEvent(%s): %v", ev.Event, err)
	}
	return out
}

func TestWebhookPurchaseActivateAndDuplicate(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	k := f.key()
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "purchase", CreatedAt: 1000, Tier: intp(2)}); out != OutcomeApplied {
		t.Fatalf("purchase outcome %s", out)
	}
	if l := f.lic(k); l.Status != "inactive" || l.Tier.Int64 != 2 || l.OrgID.Valid {
		t.Fatalf("after purchase: %+v", l)
	}
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "activate", CreatedAt: 2000, Tier: intp(2)})
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "activate", CreatedAt: 2000, Tier: intp(2)}); out != OutcomeDuplicate {
		t.Fatalf("duplicate outcome %s", out)
	}
	if l := f.lic(k); l.Status != "active" || l.OrgID.Valid {
		t.Fatalf("after activate: %+v", l)
	}
}

func TestWebhookActivateDeactivateTieEndsDeactivated(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	k := f.key()
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "deactivate", CreatedAt: 5000, Tier: intp(1)})
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "activate", CreatedAt: 5000, Tier: intp(1)}); out != OutcomeStale {
		t.Fatalf("activate after deactivate at same created_at must be stale, got %s", out)
	}
	if l := f.lic(k); l.Status != "deactivated" {
		t.Fatalf("status %s", l.Status)
	}
}

func TestWebhookLatePurchaseNeverDowngradesActiveClaimedKey(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	k := f.key()
	org := f.org("free_30k")
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "activate", CreatedAt: 2000, Tier: intp(1)})
	f.bind(k, org)
	// A retried purchase with a later created_at than our cursor still must not lower 'active'.
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "purchase", CreatedAt: 3000, Tier: intp(1)})
	if l := f.lic(k); l.Status != "active" || !l.IsBound() {
		t.Fatalf("late purchase changed a claimed key: %+v", l)
	}
}

func TestWebhookUpgradeMovesOrgThenDeactivatePrevKeepsTier(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	oldK, newK := f.key(), f.key()
	org := f.org("free_30k")
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "activate", CreatedAt: 1000, Tier: intp(1)})
	f.bind(oldK, org)

	mustHandle(t, s, WebhookEvent{LicenseKey: newK, PrevLicenseKey: oldK, Event: "upgrade", CreatedAt: 2000, Tier: intp(3)})
	if p := f.plan(org); p != "appsumo_t3" {
		t.Fatalf("plan after upgrade = %s", p)
	}
	if l := f.lic(newK); !l.IsBound() || l.OrgID.Int64 != org {
		t.Fatalf("new key not bound: %+v", l)
	}
	if l := f.lic(oldK); l.OrgID.Valid || !l.SupersededBy.Valid {
		t.Fatalf("old key not superseded: %+v", l)
	}
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "deactivate", CreatedAt: 3000})
	if p := f.plan(org); p != "appsumo_t3" {
		t.Fatalf("deactivating the superseded key changed the org plan to %s", p)
	}
}

func TestWebhookUpgradeWhenNewKeyAlreadyClaimedLeavesBothOrgs(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	oldK, newK := f.key(), f.key()
	orgX, orgY := f.org("free_30k"), f.org("free_30k")
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "activate", CreatedAt: 1000, Tier: intp(1)})
	f.bind(oldK, orgX)
	mustHandle(t, s, WebhookEvent{LicenseKey: newK, Event: "activate", CreatedAt: 1500, Tier: intp(2)})
	f.bind(newK, orgY)

	mustHandle(t, s, WebhookEvent{LicenseKey: newK, PrevLicenseKey: oldK, Event: "upgrade", CreatedAt: 2000, Tier: intp(2)})
	if l := f.lic(newK); l.OrgID.Int64 != orgY {
		t.Fatalf("new key moved away from Y: %+v", l)
	}
	if l := f.lic(oldK); l.OrgID.Int64 != orgX {
		t.Fatalf("X lost its key before deactivate: %+v", l)
	}
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "deactivate", CreatedAt: 3000})
	if p := f.plan(orgX); p != "free_30k" {
		t.Fatalf("X should be on free after deactivate(prev), got %s", p)
	}
}

func TestWebhookRefundOfClaimedKeyMovesOrgToFree(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	k := f.key()
	org := f.org("free_30k")
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "activate", CreatedAt: 1000, Tier: intp(1)})
	f.bind(k, org)
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "deactivate", CreatedAt: 2000})
	if p := f.plan(org); p != "free_30k" {
		t.Fatalf("plan = %s", p)
	}
	if l := f.lic(k); l.OrgID.Valid || l.Status != "deactivated" {
		t.Fatalf("license after refund: %+v", l)
	}
	// Replaying the same deactivate is a duplicate and writes nothing more.
	before := f.countLifecycle(org)
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "deactivate", CreatedAt: 2000}); out != OutcomeDuplicate {
		t.Fatalf("replay outcome %s", out)
	}
	if after := f.countLifecycle(org); after != before {
		t.Fatalf("duplicate wrote lifecycle rows: %d -> %d", before, after)
	}
}

func TestWebhookDeactivateUnclaimedTouchesNoOrg(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	k := f.key()
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "purchase", CreatedAt: 1000, Tier: intp(1)})
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "deactivate", CreatedAt: 2000}); out != OutcomeApplied {
		t.Fatalf("outcome %s", out)
	}
}

func TestWebhookTestAddonUnknownTier(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	k := f.key()
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "activate", CreatedAt: 1, Tier: intp(1), Test: true}); out != OutcomeTest {
		t.Fatalf("test outcome %s", out)
	}
	if _, err := storageappsumo.NewStore(f.db).GetByKey(context.Background(), k); !errors.Is(err, storageappsumo.ErrLicenseNotFound) {
		t.Fatalf("test event created a license row")
	}
	k2 := f.key()
	if out := mustHandle(t, s, WebhookEvent{LicenseKey: k2, ParentLicenseKey: k, Event: "purchase", CreatedAt: 1, Tier: intp(1)}); out != OutcomeAddonIgnored {
		t.Fatalf("addon outcome %s", out)
	}
	k3 := f.key()
	if _, err := s.HandleEvent(context.Background(), WebhookEvent{LicenseKey: k3, Event: "activate", CreatedAt: 1, Tier: intp(9)}); err == nil {
		t.Fatalf("unknown tier must return an error (5xx)")
	}
	var n int
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM appsumo_webhook_events WHERE license_key = $1`, k3).Scan(&n)
	if n != 0 {
		t.Fatalf("failed event must roll back its ledger row so the retry is processed")
	}
}

// ---- redemption + claim ----

type stubNet struct {
	key, status string
	tier        int
}

func (n stubNet) ExchangeCode(context.Context, networkappsumo.OAuthCredentials, string) (networkappsumo.TokenResponse, error) {
	return networkappsumo.TokenResponse{AccessToken: "tok"}, nil
}
func (n stubNet) FetchOAuthLicense(context.Context, string) (networkappsumo.OAuthLicense, error) {
	return networkappsumo.OAuthLicense{LicenseKey: n.key, Status: n.status}, nil
}
func (n stubNet) GetLicense(context.Context, string, string) (networkappsumo.License, error) {
	return networkappsumo.License{LicenseKey: n.key, Status: n.status, Tier: n.tier,
		LicenseChangePlanURL: "https://appsumo.com/change", UpdatedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

func redeem(t *testing.T, s *Service) string {
	t.Helper()
	res, err := s.StartRedemption(context.Background(), "code")
	if err != nil || res.Token == "" {
		t.Fatalf("StartRedemption: %+v %v", res, err)
	}
	return res.Token
}

func TestClaimBeforeWebhookExpiredTrialAndAllowance(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	s := svc(f.db, stubNet{key: k, status: "inactive", tier: 2})
	org := f.org("team_32usd")
	user := f.user()
	if _, err := f.db.Exec(`UPDATE org_billing_state SET trial_started_at = NOW() - INTERVAL '20 days', trial_ends_at = NOW() - INTERVAL '6 days', trial_readonly = TRUE WHERE org_id = $1`, org); err != nil {
		t.Fatal(err)
	}
	token := redeem(t, s) // no webhook yet: the row comes from the Licensing API
	info, err := s.LookupRedemption(context.Background(), token)
	if err != nil || info.PlanCode != "appsumo_t2" {
		t.Fatalf("lookup: %+v %v", info, err)
	}
	res, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: token})
	if err != nil || res.PlanCode != "appsumo_t2" {
		t.Fatalf("claim: %+v %v", res, err)
	}
	var plan string
	var trialEnds sql.NullTime
	var readonly bool
	var allowance sql.NullInt64
	if err := f.db.QueryRow(`SELECT current_plan_code, trial_ends_at, trial_readonly, appsumo_managed_loc_allowance FROM org_billing_state WHERE org_id = $1`, org).
		Scan(&plan, &trialEnds, &readonly, &allowance); err != nil {
		t.Fatal(err)
	}
	if plan != "appsumo_t2" || trialEnds.Valid || readonly || allowance.Int64 != 30000 {
		t.Fatalf("billing after claim: plan=%s trialEnds=%v readonly=%v allowance=%v", plan, trialEnds, readonly, allowance)
	}
	var managed int
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM ai_connectors WHERE org_id = $1 AND provider_name = 'livereview-default-ai' AND role = 'leader'`, org).Scan(&managed)
	if managed != 1 {
		t.Fatalf("managed leader connectors = %d, want 1", managed)
	}
	// The token is single-use.
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: token}); !errors.Is(err, storageappsumo.ErrRedemptionConsumed) {
		t.Fatalf("second claim err = %v", err)
	}
	// Redeeming again now reports the linked org.
	res2, err := s.StartRedemption(context.Background(), "code")
	if err != nil || res2.AlreadyLinkedOrg != org {
		t.Fatalf("re-redeem: %+v %v", res2, err)
	}
	// A late purchase webhook leaves the claimed license active and bound.
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "purchase", CreatedAt: 1, Tier: intp(2)})
	if l := f.lic(k); l.Status != "active" && l.Status != "inactive" || !l.IsBound() {
		t.Fatalf("late purchase broke the claimed license: %+v", l)
	}
}

func TestClaimBlockedByActiveRazorpaySubscription(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	s := svc(f.db, stubNet{key: k, status: "active", tier: 1})
	org := f.org("team_32usd")
	user := f.user()
	if _, err := f.db.Exec(`INSERT INTO subscriptions (razorpay_subscription_id, razorpay_plan_id, owner_user_id, org_id, plan_type, quantity, status)
		VALUES ($1, 'plan_x', $2, $3, 'team_32usd', 1, 'active')`, "sub_test"+fmt.Sprint(org), user, org); err != nil {
		t.Fatal(err)
	}
	token := redeem(t, s)
	_, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: token})
	var blocked *BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("err = %v, want BlockedError", err)
	}
	if p := f.plan(org); p != "team_32usd" {
		t.Fatalf("blocked claim changed the plan to %s", p)
	}
}

func TestClaimCancelsUnpaidCheckout(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	cancelled := []string{}
	s := NewService(f.db, stubNet{key: k, status: "active", tier: 1},
		Config{PrivateKeys: []string{"k"}, ClientID: "c", ClientSecret: "s", RedirectURI: "https://x/cb"}, auditlog.NewRecorder(f.db),
		func(_ context.Context, id string) error { cancelled = append(cancelled, id); return nil })
	org := f.org("free_30k")
	user := f.user()
	subID := "sub_created" + fmt.Sprint(org)
	if _, err := f.db.Exec(`INSERT INTO subscriptions (razorpay_subscription_id, razorpay_plan_id, owner_user_id, org_id, plan_type, quantity, status)
		VALUES ($1, 'plan_x', $2, $3, 'team_32usd', 1, 'created')`, subID, user, org); err != nil {
		t.Fatal(err)
	}
	token := redeem(t, s)
	res, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: token})
	if err != nil || res.CancelledUnpaid != 1 || len(cancelled) != 1 || cancelled[0] != subID {
		t.Fatalf("claim: %+v err=%v cancelled=%v", res, err, cancelled)
	}
	var status string
	_ = f.db.QueryRow(`SELECT status FROM subscriptions WHERE razorpay_subscription_id = $1`, subID).Scan(&status)
	if status != "cancelled" {
		t.Fatalf("subscription status = %s", status)
	}
}

func TestClaimSecondLicenseIntoSameOrgRejected(t *testing.T) {
	f := newFixture(t)
	k1, k2 := f.key(), f.key()
	org := f.org("free_30k")
	user := f.user()
	s1 := svc(f.db, stubNet{key: k1, status: "active", tier: 1})
	if _, err := s1.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s1)}); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	s2 := svc(f.db, stubNet{key: k2, status: "active", tier: 4})
	if _, err := s2.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s2)}); !errors.Is(err, ErrOrgHasLicense) {
		t.Fatalf("second claim err = %v", err)
	}
	if p := f.plan(org); p != "appsumo_t1" {
		t.Fatalf("plan = %s", p)
	}
}

func TestClaimExpiredTokenAndNewOrgWithoutBillingRow(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	s := svc(f.db, stubNet{key: k, status: "active", tier: 1})
	org := f.org("") // no billing row at all
	user := f.user()
	token := redeem(t, s)
	s.now = func() time.Time { return time.Now().UTC().Add(RedemptionTTL + time.Minute) }
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: token}); !errors.Is(err, storageappsumo.ErrRedemptionExpired) {
		t.Fatalf("expired token err = %v", err)
	}
	s.now = func() time.Time { return time.Now().UTC() }
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatalf("claim into org without billing row: %v", err)
	}
	if p := f.plan(org); p != "appsumo_t1" {
		t.Fatalf("plan = %s", p)
	}
}

func TestManagedAllowanceCountsOnlyTrialReviews(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	s := svc(f.db, stubNet{key: k, status: "active", tier: 1})
	org := f.org("free_30k")
	user := f.user()
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatal(err)
	}
	addReview := func(source string, loc int64) {
		var rid int64
		if err := f.db.QueryRow(`INSERT INTO reviews (repository, status, org_id, metadata) VALUES ('r', 'completed', $1, jsonb_build_object('leader_ai_execution_source', $2::text)) RETURNING id`, org, source).Scan(&rid); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = f.db.Exec(`DELETE FROM loc_usage_ledger WHERE review_id = $1`, rid)
			_, _ = f.db.Exec(`DELETE FROM reviews WHERE id = $1`, rid)
		})
		if _, err := f.db.Exec(`INSERT INTO loc_usage_ledger (org_id, review_id, operation_type, trigger_source, operation_id, idempotency_key, billable_loc, billing_period_start, billing_period_end, status)
			VALUES ($1, $2, 'review', 'test', $3, $3, $4, date_trunc('month', NOW()), date_trunc('month', NOW()) + INTERVAL '1 month', 'accounted')`,
			org, rid, uuid.NewString(), loc); err != nil {
			t.Fatal(err)
		}
	}
	addReview(storageappsumo.ExecutionSourceAppSumoTrial, 12000)
	addReview("byok", 50000) // BYOK reviews do not use the allowance
	allowance, remaining, granted, err := ManagedAllowanceRemaining(context.Background(), f.db, org)
	if err != nil || !granted || allowance != 30000 || remaining != 18000 {
		t.Fatalf("allowance=%d remaining=%d granted=%v err=%v", allowance, remaining, granted, err)
	}
	addReview(storageappsumo.ExecutionSourceAppSumoTrial, 25000) // crosses the cap: soft cap, floor at 0
	if _, remaining, _, _ := ManagedAllowanceRemaining(context.Background(), f.db, org); remaining != 0 {
		t.Fatalf("remaining after overshoot = %d, want 0", remaining)
	}
}

type auditRow struct {
	action string
	orgID  int64
	key    string
	detail map[string]interface{}
}

func (f *fixture) auditRows(keys ...string) []auditRow {
	refs := make([]string, len(keys))
	for i, k := range keys {
		refs[i] = KeyRef(k)
	}
	rows, err := f.db.Query(`SELECT action, org_id, resource_id, details FROM audit_events
		WHERE resource_type = 'appsumo_license' AND resource_id = ANY($1) ORDER BY occurred_at, id`, pq.Array(refs))
	if err != nil {
		f.t.Fatalf("read audit rows: %v", err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		var raw []byte
		if err := rows.Scan(&r.action, &r.orgID, &r.key, &raw); err != nil {
			f.t.Fatalf("scan audit row: %v", err)
		}
		_ = json.Unmarshal(raw, &r.detail)
		out = append(out, r)
	}
	return out
}

// Every webhook writes exactly one audit row: the domain row when an org moved, otherwise a generic row
// filed under the license's org (following a superseded key to its replacement). Keys are never stored
// in full.
func TestWebhookAuditOneRowPerEventUnderTheRightOrg(t *testing.T) {
	f := newFixture(t)
	s := svc(f.db, nil)
	oldK, newK := f.key(), f.key()
	org := f.org("free_30k")

	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "activate", CreatedAt: 1000, Tier: intp(1)})
	f.bind(oldK, org)
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "activate", CreatedAt: 1000, Tier: intp(1)}) // duplicate
	mustHandle(t, s, WebhookEvent{LicenseKey: newK, PrevLicenseKey: oldK, Event: "upgrade", CreatedAt: 2000, Tier: intp(2)})
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "deactivate", CreatedAt: 3000})

	got := f.auditRows(oldK, newK)
	want := []struct {
		action  auditlog.Action
		org     int64
		key     string
		outcome string
	}{
		{auditlog.ActionAppSumoWebhookApply, 0, oldK, OutcomeApplied},     // activate, not yet claimed
		{auditlog.ActionAppSumoWebhookApply, org, oldK, OutcomeDuplicate}, // retry after the claim
		{auditlog.ActionAppSumoTierChange, org, newK, OutcomeApplied},     // one row, not two
		{auditlog.ActionAppSumoWebhookApply, org, oldK, OutcomeApplied},   // superseded key -> replacement's org
	}
	if len(got) != len(want) {
		t.Fatalf("got %d audit rows, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.action != string(w.action) || g.orgID != w.org || g.key != KeyRef(w.key) || g.detail["outcome"] != w.outcome {
			t.Fatalf("row %d = %+v, want %+v", i, g, w)
		}
		for k, v := range g.detail {
			if sv, ok := v.(string); ok && (sv == oldK || sv == newK) {
				t.Fatalf("row %d stores a full license key in %q", i, k)
			}
		}
	}
	if got[2].detail["prev_license"] != KeyRef(oldK) {
		t.Fatalf("tier change prev_license = %v", got[2].detail["prev_license"])
	}
}

func TestAdminActionsExplainBadInput(t *testing.T) {
	f := newFixture(t)
	key := f.key()
	org := f.org("free_30k")
	user := f.user()
	s := svc(f.db, stubNet{key: key, status: "active", tier: 1})
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	// A mistyped org ID is rejected before the license leaves its current org.
	if _, err := s.AdminRebind(context.Background(), key, 1<<40, user, nil); !errors.Is(err, ErrOrgNotFound) {
		t.Fatalf("rebind to missing org err = %v", err)
	}
	if p := f.plan(org); p != "appsumo_t1" {
		t.Fatalf("plan after rejected move = %s", p)
	}
	if err := s.AdminUnbind(context.Background(), key, user, nil); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if err := s.AdminUnbind(context.Background(), key, user, nil); !errors.Is(err, ErrNotBound) {
		t.Fatalf("second unbind err = %v", err)
	}
}

func managedConnectors(t *testing.T, db *sql.DB, org int64) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ai_connectors WHERE org_id = $1 AND provider_name = 'livereview-default-ai'`, org).Scan(&n); err != nil {
		t.Fatalf("count managed connectors: %v", err)
	}
	return n
}

// AppSumo sends upgrade then deactivate(old); when the deactivate arrives first the org must still end up
// on the new tier, not on Free.
func TestWebhookDeactivateBeforeUpgradeRestoresOrgOnNewTier(t *testing.T) {
	f := newFixture(t)
	oldK, newK := f.key(), f.key()
	org := f.org("free_30k")
	user := f.user()
	s := svc(f.db, stubNet{key: oldK, status: "active", tier: 1})
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatalf("claim: %v", err)
	}

	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "deactivate", CreatedAt: later(3000)})
	if p := f.plan(org); p != "free_30k" {
		t.Fatalf("plan after early deactivate = %s", p)
	}
	if n := managedConnectors(t, f.db, org); n != 0 {
		t.Fatalf("managed connector kept after the org left AppSumo: %d", n)
	}

	mustHandle(t, s, WebhookEvent{LicenseKey: newK, PrevLicenseKey: oldK, Event: "upgrade", CreatedAt: later(2000), Tier: intp(3)})
	if p := f.plan(org); p != "appsumo_t3" {
		t.Fatalf("plan after the late upgrade = %s, want appsumo_t3", p)
	}
	if l := f.lic(newK); !l.IsBound() || l.OrgID.Int64 != org || l.ClaimedByUserID.Int64 != user {
		t.Fatalf("new key not bound to the org: %+v", l)
	}
	if l := f.lic(oldK); l.SupersededBy.String != newK {
		t.Fatalf("old key not marked superseded: %+v", l)
	}
	if n := managedConnectors(t, f.db, org); n != 1 {
		t.Fatalf("managed connector not restored: %d", n)
	}
}

// The org has moved on (here: another license) before the late upgrade: the new key waits to be redeemed.
func TestWebhookLateUpgradeLeavesOrgThatMovedOn(t *testing.T) {
	f := newFixture(t)
	oldK, newK, otherK := f.key(), f.key(), f.key()
	org := f.org("free_30k")
	user := f.user()
	s := svc(f.db, stubNet{key: oldK, status: "active", tier: 1})
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	mustHandle(t, s, WebhookEvent{LicenseKey: oldK, Event: "deactivate", CreatedAt: later(3000)})
	s2 := svc(f.db, stubNet{key: otherK, status: "active", tier: 2})
	if _, err := s2.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s2)}); err != nil {
		t.Fatalf("second claim: %v", err)
	}

	mustHandle(t, s, WebhookEvent{LicenseKey: newK, PrevLicenseKey: oldK, Event: "upgrade", CreatedAt: later(2000), Tier: intp(4)})
	if p := f.plan(org); p != "appsumo_t2" {
		t.Fatalf("plan = %s, want the other license's appsumo_t2", p)
	}
	if l := f.lic(newK); l.OrgID.Valid {
		t.Fatalf("new key should stay unclaimed: %+v", l)
	}
}

// A new tier on a key that already holds an org moves the org to that tier.
func TestWebhookTierChangeOnBoundKeyMovesOrg(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	org := f.org("free_30k")
	user := f.user()
	s := svc(f.db, stubNet{key: k, status: "active", tier: 1})
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	mustHandle(t, s, WebhookEvent{LicenseKey: k, Event: "upgrade", CreatedAt: later(5000), Tier: intp(2)})
	if p := f.plan(org); p != "appsumo_t2" {
		t.Fatalf("plan = %s, want appsumo_t2", p)
	}
}

// Leaving AppSumo removes the managed connector, except for orgs with the launch-trial grant.
func TestLeavingAppSumoKeepsLaunchTrialConnector(t *testing.T) {
	f := newFixture(t)
	k := f.key()
	org := f.org("free_30k")
	user := f.user()
	if _, err := f.db.Exec(`UPDATE org_billing_state SET free_managed_ai_granted_at = NOW() WHERE org_id = $1`, org); err != nil {
		t.Fatalf("grant: %v", err)
	}
	s := svc(f.db, stubNet{key: k, status: "active", tier: 1})
	if _, err := s.Claim(context.Background(), ClaimInput{UserID: user, OrgID: org, Token: redeem(t, s)}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := s.AdminUnbind(context.Background(), k, user, nil); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if n := managedConnectors(t, f.db, org); n != 1 {
		t.Fatalf("launch-trial org lost its managed connector: %d", n)
	}
}

// later returns a webhook timestamp after any claim made in this test (claims stamp the current time).
func later(offsetMs int64) int64 { return time.Now().Add(time.Hour).UnixMilli() + offsetMs }
