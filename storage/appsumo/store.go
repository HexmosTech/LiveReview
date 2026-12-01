// Package appsumo holds every database operation for AppSumo licensing (Cloud only): license rows, the
// webhook ledger, redemption tokens, the one-time managed-model allowance, and the Razorpay checks a
// claim needs. No outbound network calls belong here.
package appsumo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

func pqStringArray(v []string) interface{} { return pq.Array(v) }

var (
	ErrLicenseNotFound    = errors.New("appsumo license not found")
	ErrRedemptionNotFound = errors.New("appsumo redemption not found")
	ErrRedemptionConsumed = errors.New("appsumo redemption already used")
	ErrRedemptionExpired  = errors.New("appsumo redemption expired")
)

// Event ranks from the AppSumo docs, used to break created_at ties: purchase < activate/upgrade/
// downgrade/migrate < deactivate.
const (
	RankPurchase   = 0
	RankActivate   = 1
	RankDeactivate = 2
)

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) BeginTx(ctx context.Context) (*sql.Tx, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("appsumo store: missing db handle")
	}
	return s.db.BeginTx(ctx, nil)
}

type License struct {
	LicenseKey         string
	Tier               sql.NullInt64
	Status             string
	OrgID              sql.NullInt64
	SupersededBy       sql.NullString
	PrevLicenseKey     sql.NullString
	ChangePlanURL      sql.NullString
	LastEventCreatedAt int64
	LastEventRank      int
	ClaimedByUserID    sql.NullInt64
	ClaimedAt          sql.NullTime
	Source             string
	Test               bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
	// ReleasedOrgID is the org the license held when its deactivate arrived (see ReleaseTx).
	ReleasedOrgID sql.NullInt64
}

const licenseColumns = `license_key::text, tier, status, org_id, superseded_by::text, prev_license_key::text, change_plan_url,
	last_event_created_at, last_event_rank, claimed_by_user_id, claimed_at, source, test, created_at, updated_at, released_org_id`

func scanLicense(row *sql.Row) (License, error) {
	var l License
	err := row.Scan(&l.LicenseKey, &l.Tier, &l.Status, &l.OrgID, &l.SupersededBy, &l.PrevLicenseKey, &l.ChangePlanURL,
		&l.LastEventCreatedAt, &l.LastEventRank, &l.ClaimedByUserID, &l.ClaimedAt, &l.Source, &l.Test, &l.CreatedAt, &l.UpdatedAt, &l.ReleasedOrgID)
	if errors.Is(err, sql.ErrNoRows) {
		return License{}, ErrLicenseNotFound
	}
	return l, err
}

// IsBound reports whether the license currently holds an org: bound, not superseded, not deactivated.
func (l License) IsBound() bool {
	return l.OrgID.Valid && !l.SupersededBy.Valid && l.Status != "deactivated"
}

// CheckSchemaReady verifies that the AppSumo tables exist and that every AppSumo plan has a plan_catalog
// row and an active default quota policy. Cloud startup calls it so a missing migration fails loudly.
func CheckSchemaReady(ctx context.Context, db *sql.DB, planCodes []string) error {
	if db == nil {
		return fmt.Errorf("appsumo schema check: missing db handle")
	}
	for _, table := range []string{"appsumo_licenses", "appsumo_webhook_events", "appsumo_redemptions", "appsumo_deliveries"} {
		var reg sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT to_regclass('public.' || $1)::text`, table).Scan(&reg); err != nil {
			return fmt.Errorf("appsumo schema check: table %s: %w", table, err)
		}
		if !reg.Valid || reg.String == "" {
			return fmt.Errorf("appsumo schema check: missing table %s. Run dbmate up", table)
		}
	}
	for _, code := range planCodes {
		var hasPlan, hasPolicy bool
		if err := db.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM plan_catalog WHERE plan_code = $1),
			       EXISTS (SELECT 1 FROM quota_policy_catalog WHERE plan_code = $1 AND provider_key = 'default' AND active = TRUE)
		`, code).Scan(&hasPlan, &hasPolicy); err != nil {
			return fmt.Errorf("appsumo schema check: plan %s: %w", code, err)
		}
		if !hasPlan {
			return fmt.Errorf("appsumo schema check: missing plan_catalog row %s. Run dbmate up", code)
		}
		if !hasPolicy {
			return fmt.Errorf("appsumo schema check: missing default quota_policy_catalog row for %s. Run dbmate up", code)
		}
	}
	return nil
}

// ---- Webhook ledger and license events ----

type LedgerEvent struct {
	LicenseKey       string
	Event            string
	CreatedAtMs      int64
	Tier             sql.NullInt64
	Test             bool
	ParentLicenseKey sql.NullString
	Payload          []byte // parsed fields only, JSON
}

// InsertLedgerTx records a verified delivery. inserted is false when the same
// (license_key, event, created_at) was already recorded, i.e. a duplicate delivery.
func InsertLedgerTx(ctx context.Context, tx *sql.Tx, ev LedgerEvent, outcome string) (bool, error) {
	payload := ev.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO appsumo_webhook_events (license_key, event, created_at_ms, tier, test, parent_license_key, applied, outcome, payload)
		VALUES ($1, $2, $3, $4, $5, $6, FALSE, $7, $8)
		ON CONFLICT (license_key, event, created_at_ms) DO NOTHING
	`, ev.LicenseKey, ev.Event, ev.CreatedAtMs, ev.Tier, ev.Test, ev.ParentLicenseKey, outcome, payload)
	if err != nil {
		return false, fmt.Errorf("insert appsumo webhook ledger: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func SetLedgerOutcomeTx(ctx context.Context, tx *sql.Tx, ev LedgerEvent, outcome string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE appsumo_webhook_events SET outcome = $4, applied = ($4 = 'applied')
		WHERE license_key = $1 AND event = $2 AND created_at_ms = $3
	`, ev.LicenseKey, ev.Event, ev.CreatedAtMs, outcome)
	if err != nil {
		return fmt.Errorf("update appsumo webhook ledger outcome: %w", err)
	}
	return nil
}

type LicenseEvent struct {
	LicenseKey     string
	Event          string // purchase, activate, upgrade, downgrade, deactivate
	Status         string // target status
	Tier           sql.NullInt64
	PrevLicenseKey sql.NullString
	CreatedAtMs    int64
	Rank           int
	Test           bool
}

// ApplyLicenseEventTx upserts the license row for a webhook event, but only when the event is not older
// than the last one applied to this key: (created_at, rank) >= (last_event_created_at, last_event_rank).
// A purchase never lowers an active license back to inactive (a retried purchase can arrive after the
// buyer already redeemed). applied is false for a stale event.
func ApplyLicenseEventTx(ctx context.Context, tx *sql.Tx, ev LicenseEvent) (bool, error) {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO appsumo_licenses (license_key, tier, status, prev_license_key, last_event_created_at, last_event_rank, source, test)
		VALUES ($1, $2, $3, $4, $5, $6, 'webhook', $7)
		ON CONFLICT (license_key) DO UPDATE SET
			tier = COALESCE(EXCLUDED.tier, appsumo_licenses.tier),
			status = CASE
				WHEN $8 = 'purchase' AND appsumo_licenses.status = 'active' THEN 'active'
				ELSE EXCLUDED.status
			END,
			prev_license_key = COALESCE(EXCLUDED.prev_license_key, appsumo_licenses.prev_license_key),
			last_event_created_at = EXCLUDED.last_event_created_at,
			last_event_rank = EXCLUDED.last_event_rank,
			updated_at = NOW()
		WHERE (EXCLUDED.last_event_created_at, EXCLUDED.last_event_rank)
		   >= (appsumo_licenses.last_event_created_at, appsumo_licenses.last_event_rank)
	`, ev.LicenseKey, ev.Tier, ev.Status, ev.PrevLicenseKey, ev.CreatedAtMs, ev.Rank, ev.Test, ev.Event)
	if err != nil {
		return false, fmt.Errorf("apply appsumo license event: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UpsertFromOAuthTx creates the license row when the buyer redeems before any webhook arrived, or fills
// in what the row is missing. The ordering cursor comes from the Licensing API's updated_at, so an older
// retried webhook (for example a purchase) cannot overwrite what the redemption saw.
func UpsertFromOAuthTx(ctx context.Context, tx *sql.Tx, key, status string, tier sql.NullInt64, changePlanURL sql.NullString, updatedAtMs int64) error {
	rank := RankPurchase
	switch status {
	case "active":
		rank = RankActivate
	case "deactivated":
		rank = RankDeactivate
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO appsumo_licenses (license_key, tier, status, change_plan_url, last_event_created_at, last_event_rank, source)
		VALUES ($1, $2, $3, $4, $5, $6, 'oauth')
		ON CONFLICT (license_key) DO NOTHING
	`, key, tier, status, changePlanURL, updatedAtMs, rank); err != nil {
		return fmt.Errorf("insert appsumo license from oauth: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses
		SET tier = COALESCE(tier, $2),
		    change_plan_url = COALESCE($3, change_plan_url),
		    updated_at = NOW()
		WHERE license_key = $1
	`, key, tier, changePlanURL); err != nil {
		return fmt.Errorf("fill appsumo license from oauth: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses
		SET status = $2, last_event_created_at = $3, last_event_rank = $4, updated_at = NOW()
		WHERE license_key = $1 AND ($3::bigint, $4::smallint) > (last_event_created_at, last_event_rank)
	`, key, status, updatedAtMs, rank); err != nil {
		return fmt.Errorf("advance appsumo license from oauth: %w", err)
	}
	return nil
}

// ---- Lookups and binding ----

func (s *Store) GetByKey(ctx context.Context, key string) (License, error) {
	return scanLicense(s.db.QueryRowContext(ctx, `SELECT `+licenseColumns+` FROM appsumo_licenses WHERE license_key = $1`, key))
}

func LockByKeyTx(ctx context.Context, tx *sql.Tx, key string) (License, error) {
	return scanLicense(tx.QueryRowContext(ctx, `SELECT `+licenseColumns+` FROM appsumo_licenses WHERE license_key = $1 FOR UPDATE`, key))
}

// GetBoundByOrg returns the license that currently holds orgID (ErrLicenseNotFound when none).
func GetBoundByOrg(ctx context.Context, q queryer, orgID int64) (License, error) {
	return scanLicense(q.QueryRowContext(ctx, `
		SELECT `+licenseColumns+` FROM appsumo_licenses
		WHERE org_id = $1 AND status <> 'deactivated' AND superseded_by IS NULL
	`, orgID))
}

func (s *Store) GetBoundByOrg(ctx context.Context, orgID int64) (License, error) {
	return GetBoundByOrg(ctx, s.db, orgID)
}

// BindTx attaches an unbound license to an org.
func BindTx(ctx context.Context, tx *sql.Tx, key string, orgID, userID int64) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses
		SET org_id = $2, claimed_by_user_id = $3, claimed_at = NOW(), updated_at = NOW()
		WHERE license_key = $1 AND org_id IS NULL AND superseded_by IS NULL AND status <> 'deactivated'
	`, key, orgID, userID)
	if err != nil {
		return fmt.Errorf("bind appsumo license: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("bind appsumo license: license %s is not claimable", key)
	}
	return nil
}

// UnbindTx detaches a license from its org (deactivate, admin unbind).
func UnbindTx(ctx context.Context, tx *sql.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE appsumo_licenses SET org_id = NULL, updated_at = NOW() WHERE license_key = $1`, key); err != nil {
		return fmt.Errorf("unbind appsumo license: %w", err)
	}
	return nil
}

// ReleaseTx detaches a deactivated license from its org and remembers that org, so an upgrade whose
// deactivate of the old key arrived first can still give the org the new key.
func ReleaseTx(ctx context.Context, tx *sql.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses SET released_org_id = org_id, org_id = NULL, updated_at = NOW() WHERE license_key = $1
	`, key); err != nil {
		return fmt.Errorf("release appsumo license: %w", err)
	}
	return nil
}

// MarkSupersededTx records that newKey replaced an unbound oldKey (the org binding was handled separately).
func MarkSupersededTx(ctx context.Context, tx *sql.Tx, oldKey, newKey string) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses SET superseded_by = $2, updated_at = NOW() WHERE license_key = $1 AND superseded_by IS NULL
	`, oldKey, newKey); err != nil {
		return fmt.Errorf("mark appsumo license superseded: %w", err)
	}
	return nil
}

// SupersedeTx moves the org binding from oldKey to newKey (AppSumo upgrade/downgrade issues a new key).
// The caller has checked that newKey is unbound.
func SupersedeTx(ctx context.Context, tx *sql.Tx, oldKey, newKey string) error {
	var orgID, claimedBy sql.NullInt64
	var claimedAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT org_id, claimed_by_user_id, claimed_at FROM appsumo_licenses WHERE license_key = $1 FOR UPDATE
	`, oldKey).Scan(&orgID, &claimedBy, &claimedAt); err != nil {
		return fmt.Errorf("supersede appsumo license: read %s: %w", oldKey, err)
	}
	if !orgID.Valid {
		return fmt.Errorf("supersede appsumo license: %s was not bound", oldKey)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses SET org_id = NULL, superseded_by = $2, updated_at = NOW() WHERE license_key = $1
	`, oldKey, newKey); err != nil {
		return fmt.Errorf("supersede appsumo license: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE appsumo_licenses
		SET org_id = $2, claimed_by_user_id = $3, claimed_at = COALESCE($4, NOW()), updated_at = NOW()
		WHERE license_key = $1 AND org_id IS NULL
	`, newKey, orgID, claimedBy, claimedAt)
	if err != nil {
		return fmt.Errorf("bind superseding appsumo license: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("bind superseding appsumo license: %s is already bound", newKey)
	}
	return nil
}

func SetChangePlanURLTx(ctx context.Context, tx *sql.Tx, key string, url sql.NullString) error {
	if !url.Valid {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE appsumo_licenses SET change_plan_url = $2, updated_at = NOW() WHERE license_key = $1`, key, url)
	return err
}

// SetTierTx is a super-admin support action.
func SetTierTx(ctx context.Context, tx *sql.Tx, key string, tier int) error {
	res, err := tx.ExecContext(ctx, `UPDATE appsumo_licenses SET tier = $2, updated_at = NOW() WHERE license_key = $1`, key, tier)
	if err != nil {
		return fmt.Errorf("set appsumo license tier: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrLicenseNotFound
	}
	return nil
}

type AdminLicenseRow struct {
	License
	OrgName sql.NullString
}

// ListLicenses is a super-admin view across every org (licenses are not tenant data until bound).
func (s *Store) ListLicenses(ctx context.Context, limit, offset int) ([]AdminLicenseRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT l.license_key::text, l.tier, l.status, l.org_id, l.superseded_by::text, l.prev_license_key::text, l.change_plan_url,
		       l.last_event_created_at, l.last_event_rank, l.claimed_by_user_id, l.claimed_at, l.source, l.test, l.created_at, l.updated_at,
		       o.name
		FROM appsumo_licenses l
		LEFT JOIN orgs o ON o.id = l.org_id
		ORDER BY l.updated_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list appsumo licenses: %w", err)
	}
	defer rows.Close()
	out := make([]AdminLicenseRow, 0)
	for rows.Next() {
		var r AdminLicenseRow
		if err := rows.Scan(&r.LicenseKey, &r.Tier, &r.Status, &r.OrgID, &r.SupersededBy, &r.PrevLicenseKey, &r.ChangePlanURL,
			&r.LastEventCreatedAt, &r.LastEventRank, &r.ClaimedByUserID, &r.ClaimedAt, &r.Source, &r.Test, &r.CreatedAt, &r.UpdatedAt,
			&r.OrgName); err != nil {
			return nil, fmt.Errorf("scan appsumo license: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- Redemption tokens ----

func (s *Store) CreateRedemption(ctx context.Context, tokenHash, licenseKey string, expiresAt time.Time) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO appsumo_redemptions (token_hash, license_key, expires_at) VALUES ($1, $2, $3)
	`, tokenHash, licenseKey, expiresAt.UTC()); err != nil {
		return fmt.Errorf("create appsumo redemption: %w", err)
	}
	return nil
}

func checkRedemption(consumedAt sql.NullTime, expiresAt, now time.Time) error {
	if consumedAt.Valid {
		return ErrRedemptionConsumed
	}
	if !now.Before(expiresAt) {
		return ErrRedemptionExpired
	}
	return nil
}

// PeekRedemption returns the license key of a usable token without consuming it.
func (s *Store) PeekRedemption(ctx context.Context, tokenHash string, now time.Time) (string, error) {
	var key string
	var expiresAt time.Time
	var consumedAt sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT license_key::text, expires_at, consumed_at FROM appsumo_redemptions WHERE token_hash = $1
	`, tokenHash).Scan(&key, &expiresAt, &consumedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRedemptionNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read appsumo redemption: %w", err)
	}
	return key, checkRedemption(consumedAt, expiresAt, now)
}

// ConsumeRedemptionTx locks a usable token and marks it used by userID, returning its license key.
func ConsumeRedemptionTx(ctx context.Context, tx *sql.Tx, tokenHash string, userID int64, now time.Time) (string, error) {
	var key string
	var expiresAt time.Time
	var consumedAt sql.NullTime
	err := tx.QueryRowContext(ctx, `
		SELECT license_key::text, expires_at, consumed_at FROM appsumo_redemptions WHERE token_hash = $1 FOR UPDATE
	`, tokenHash).Scan(&key, &expiresAt, &consumedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRedemptionNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lock appsumo redemption: %w", err)
	}
	if err := checkRedemption(consumedAt, expiresAt, now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE appsumo_redemptions SET consumed_at = $2, consumed_by_user_id = $3 WHERE token_hash = $1
	`, tokenHash, now.UTC(), userID); err != nil {
		return "", fmt.Errorf("consume appsumo redemption: %w", err)
	}
	return key, nil
}

// ---- One-time managed-model allowance ----

// InitManagedAllowanceTx sets the org's allowance and start time once; later calls never reset them.
func InitManagedAllowanceTx(ctx context.Context, tx *sql.Tx, orgID int64, allowance int64) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE org_billing_state
		SET appsumo_managed_loc_allowance = COALESCE(appsumo_managed_loc_allowance, $2),
		    appsumo_managed_started_at = COALESCE(appsumo_managed_started_at, NOW()),
		    updated_at = NOW()
		WHERE org_id = $1
	`, orgID, allowance)
	if err != nil {
		return fmt.Errorf("init appsumo managed allowance: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("init appsumo managed allowance: org %d has no billing state", orgID)
	}
	return nil
}

// ExecutionSourceAppSumoTrial tags reviews served by the free allowance (reviews.metadata ai_execution_source).
const ExecutionSourceAppSumoTrial = "appsumo_trial"

// ManagedAllowance returns the org's allowance (invalid when never granted) and the LOC already used by
// reviews that ran on it. Only accounted ledger rows of reviews whose leader ran with source
// appsumo_trial count; chat has no review_id and BYOK reviews carry a different source, so neither counts.
func ManagedAllowance(ctx context.Context, q queryer, orgID int64) (sql.NullInt64, int64, error) {
	var allowance sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT appsumo_managed_loc_allowance FROM org_billing_state WHERE org_id = $1`, orgID).Scan(&allowance)
	if errors.Is(err, sql.ErrNoRows) {
		return sql.NullInt64{}, 0, nil
	}
	if err != nil {
		return sql.NullInt64{}, 0, fmt.Errorf("read appsumo managed allowance: %w", err)
	}
	if !allowance.Valid {
		return allowance, 0, nil
	}
	var used int64
	if err := q.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(l.billable_loc), 0)
		FROM loc_usage_ledger l
		JOIN reviews r ON r.id = l.review_id
		WHERE l.org_id = $1
		  AND l.status = 'accounted'
		  -- Every review path stores the leader's source as leader_ai_execution_source.
		  AND COALESCE(r.metadata->>'leader_ai_execution_source', r.metadata->>'ai_execution_source') = $2
	`, orgID, ExecutionSourceAppSumoTrial).Scan(&used); err != nil {
		return sql.NullInt64{}, 0, fmt.Errorf("sum appsumo managed usage: %w", err)
	}
	return allowance, used, nil
}

// ---- Razorpay state that blocks or must be cleaned up before a claim ----

type CreatedSubscription struct {
	ID                     int64
	RazorpaySubscriptionID string
}

// RemoveManagedConnectorsTx removes the org's "LiveReview AI Model" connectors when it leaves AppSumo
// (refund, admin unbind or move), as a Razorpay downgrade to Free does. Orgs with the launch-trial grant
// keep them: Free lets those orgs review on our model.
func RemoveManagedConnectorsTx(ctx context.Context, tx *sql.Tx, orgID int64, providerName string) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM ai_connectors
		WHERE org_id = $1 AND provider_name = $2
		  AND NOT EXISTS (
			SELECT 1 FROM org_billing_state
			WHERE org_id = $1 AND free_managed_ai_granted_at IS NOT NULL
		  )
	`, orgID, providerName); err != nil {
		return fmt.Errorf("remove managed ai connectors: %w", err)
	}
	return nil
}

// OrgExistsTx reports whether an organization with this ID exists.
func OrgExistsTx(ctx context.Context, tx *sql.Tx, orgID int64) (bool, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM orgs WHERE id = $1)`, orgID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check org exists: %w", err)
	}
	return exists, nil
}

// OrgRazorpayStateTx locks the org's subscription rows and reports what blocks an AppSumo claim, plus
// checkouts that were opened but never paid (status 'created'), which the caller cancels instead of
// blocking on: abandoned checkouts stay 'created' forever.
func OrgRazorpayStateTx(ctx context.Context, tx *sql.Tx, orgID int64) ([]string, []CreatedSubscription, error) {
	blocking := make([]string, 0)
	created := make([]CreatedSubscription, 0)

	rows, err := tx.QueryContext(ctx, `
		SELECT id, razorpay_subscription_id, LOWER(TRIM(COALESCE(status, ''))),
		       COALESCE(cancel_at_period_end, FALSE), current_period_end
		FROM subscriptions
		WHERE org_id = $1
		FOR UPDATE
	`, orgID)
	if err != nil {
		return nil, nil, fmt.Errorf("read org subscriptions: %w", err)
	}
	now := time.Now().UTC()
	for rows.Next() {
		var sub CreatedSubscription
		var status string
		var cancelAtPeriodEnd bool
		var periodEnd sql.NullTime
		if err := rows.Scan(&sub.ID, &sub.RazorpaySubscriptionID, &status, &cancelAtPeriodEnd, &periodEnd); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan org subscription: %w", err)
		}
		switch status {
		case "created":
			created = append(created, sub)
		case "authenticated", "active", "pending", "halted", "paused":
			blocking = append(blocking, "This organization has a Razorpay subscription ("+status+"). Cancel it and wait for the billing period to end, or claim into another organization.")
		case "cancelled":
			if cancelAtPeriodEnd && periodEnd.Valid && periodEnd.Time.After(now) {
				blocking = append(blocking, "This organization's cancelled Razorpay plan is still active until the end of its billing period. Claim after it ends, or into another organization.")
			}
		}
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}

	var pendingUpgrades, capturedAttempts int
	var scheduled sql.NullString
	if err := tx.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM upgrade_requests WHERE org_id = $1 AND current_status NOT IN ('resolved', 'failed')),
			(SELECT COUNT(*) FROM upgrade_payment_attempts WHERE org_id = $1 AND status = 'payment_captured'),
			(SELECT scheduled_plan_code FROM org_billing_state WHERE org_id = $1)
	`, orgID).Scan(&pendingUpgrades, &capturedAttempts, &scheduled); err != nil {
		return nil, nil, fmt.Errorf("read org pending razorpay changes: %w", err)
	}
	if pendingUpgrades > 0 || capturedAttempts > 0 {
		blocking = append(blocking, "This organization has a Razorpay plan change in progress. Wait for it to finish, or claim into another organization.")
	}
	if scheduled.Valid && scheduled.String != "" {
		blocking = append(blocking, "This organization has a scheduled Razorpay plan change. Cancel it first, or claim into another organization.")
	}
	return blocking, created, nil
}

// MarkSubscriptionCancelledTx records that an unpaid checkout was cancelled with Razorpay during a claim.
func MarkSubscriptionCancelledTx(ctx context.Context, tx *sql.Tx, subscriptionID int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE subscriptions SET status = 'cancelled', cancelled_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND LOWER(TRIM(COALESCE(status, ''))) = 'created'
	`, subscriptionID)
	if err != nil {
		return fmt.Errorf("mark subscription cancelled: %w", err)
	}
	return nil
}

// ---- Orgs a user may claim into ----

type ClaimableOrg struct {
	ID          int64
	Name        string
	Role        string
	CurrentPlan string
}

// claimableRoles are the membership roles that may attach a license. A super admin's global power does
// not count: only orgs the user is actually a member of, with one of these roles, are offered.
var claimableRoles = []string{"owner", "super_admin"}

// ListClaimableOrgs returns the active orgs where userID is a member with an owner-level role.
func (s *Store) ListClaimableOrgs(ctx context.Context, userID int64) ([]ClaimableOrg, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT o.id, o.name, r.name, COALESCE(obs.current_plan_code, 'free_30k')
		FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id
		JOIN orgs o ON o.id = ur.org_id
		LEFT JOIN org_billing_state obs ON obs.org_id = o.id
		WHERE ur.user_id = $1 AND o.is_active = TRUE AND r.name = ANY($2)
		ORDER BY o.id
	`, userID, pqStringArray(claimableRoles))
	if err != nil {
		return nil, fmt.Errorf("list claimable orgs: %w", err)
	}
	defer rows.Close()
	out := make([]ClaimableOrg, 0)
	for rows.Next() {
		var o ClaimableOrg
		if err := rows.Scan(&o.ID, &o.Name, &o.Role, &o.CurrentPlan); err != nil {
			return nil, fmt.Errorf("scan claimable org: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// IsClaimableOrg reports whether userID is an active member of orgID with an owner-level role.
func (s *Store) IsClaimableOrg(ctx context.Context, userID, orgID int64) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM user_roles ur
			JOIN roles r ON r.id = ur.role_id
			JOIN orgs o ON o.id = ur.org_id
			WHERE ur.user_id = $1 AND ur.org_id = $2 AND o.is_active = TRUE AND r.name = ANY($3)
		)
	`, userID, orgID, pqStringArray(claimableRoles)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check claimable org: %w", err)
	}
	return ok, nil
}

// CountLicenses is the total for the super-admin list's pagination.
func (s *Store) CountLicenses(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM appsumo_licenses`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count appsumo licenses: %w", err)
	}
	return n, nil
}

// Delivery is one row of appsumo_deliveries: the debug log of every AppSumo webhook delivery and OAuth
// redirect, written outside any processing transaction so failed and rejected requests are kept too.
type Delivery struct {
	Kind         string // "webhook" or "oauth"
	HTTPStatus   int
	Result       string // the outcome or error code returned, e.g. "applied", "invalid_signature"
	ErrorMessage string // empty when there was no error
	LicenseKey   string // empty when unknown (rejected before parsing, OAuth failed before the license was read)
	Event        string
	Test         *bool
	RawBody      string // the request body exactly as received (webhooks only)
	DetailsJSON  []byte // small extra context; never the signature, OAuth code or redemption token
}

// InsertDelivery writes one appsumo_deliveries row.
func (s *Store) InsertDelivery(ctx context.Context, d Delivery) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("appsumo store: missing db handle")
	}
	details := d.DetailsJSON
	if len(details) == 0 {
		details = []byte("{}")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO appsumo_deliveries (kind, http_status, result, error_message, license_key, event, test, raw_body, details)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, '')::uuid, NULLIF($6, ''), $7, NULLIF($8, ''), $9)
	`, d.Kind, d.HTTPStatus, d.Result, d.ErrorMessage, d.LicenseKey, d.Event, d.Test, d.RawBody, details)
	if err != nil {
		return fmt.Errorf("insert appsumo delivery: %w", err)
	}
	return nil
}

// DeleteDeliveriesBefore removes appsumo_deliveries rows received before cutoff and returns how many it removed.
func (s *Store) DeleteDeliveriesBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("appsumo store: missing db handle")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM appsumo_deliveries WHERE received_at < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete old appsumo deliveries: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
