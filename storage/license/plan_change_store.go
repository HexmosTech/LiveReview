package license

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type OrgBillingState struct {
	OrgID                    int64
	CurrentPlanCode          string
	BillingPeriodStart       time.Time
	BillingPeriodEnd         time.Time
	LOCUsedMonth             int64
	UpgradeLOCGrantCurrent   int64
	UpgradeLOCGrantExpiresAt sql.NullTime
	TrialStartedAt           sql.NullTime
	TrialEndsAt              sql.NullTime
	TrialReadOnly            bool
	ScheduledPlanCode        sql.NullString
	ScheduledPlanEffectiveAt sql.NullTime
}

type PlanChangeStore struct {
	db *sql.DB
}

func NewPlanChangeStore(db *sql.DB) *PlanChangeStore {
	return &PlanChangeStore{db: db}
}

func (s *PlanChangeStore) EnsureOrgBillingState(ctx context.Context, orgID int64, defaultPlanCode string) error {
	now := time.Now().UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	periodEnd := periodStart.AddDate(0, 1, 0)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO org_billing_state (
			org_id,
			current_plan_code,
			billing_period_start,
			billing_period_end,
			loc_used_month,
			loc_blocked,
			trial_readonly,
			last_reset_at
		) VALUES ($1, $2, $3, $4, 0, FALSE, FALSE, NOW())
		ON CONFLICT (org_id) DO NOTHING
	`, orgID, defaultPlanCode, periodStart, periodEnd)
	if err != nil {
		return fmt.Errorf("ensure org billing state: %w", err)
	}
	return nil
}

func (s *PlanChangeStore) GetOrgBillingState(ctx context.Context, orgID int64) (OrgBillingState, error) {
	var row OrgBillingState
	err := s.db.QueryRowContext(ctx, `
		SELECT
			org_id,
			current_plan_code,
			billing_period_start,
			billing_period_end,
			loc_used_month,
			upgrade_loc_grant_current_cycle,
			upgrade_loc_grant_expires_at,
			trial_started_at,
			trial_ends_at,
			trial_readonly,
			scheduled_plan_code,
			scheduled_plan_effective_at
		FROM org_billing_state
		WHERE org_id = $1
	`, orgID).Scan(
		&row.OrgID,
		&row.CurrentPlanCode,
		&row.BillingPeriodStart,
		&row.BillingPeriodEnd,
		&row.LOCUsedMonth,
		&row.UpgradeLOCGrantCurrent,
		&row.UpgradeLOCGrantExpiresAt,
		&row.TrialStartedAt,
		&row.TrialEndsAt,
		&row.TrialReadOnly,
		&row.ScheduledPlanCode,
		&row.ScheduledPlanEffectiveAt,
	)
	if err != nil {
		return OrgBillingState{}, err
	}
	return row, nil
}

// ErrAppSumoPlanOwned is returned when a Razorpay plan change targets an org whose plan belongs to its
// AppSumo license; nothing is written.
var ErrAppSumoPlanOwned = errors.New("organization is on an AppSumo plan")

func (s *PlanChangeStore) ApplyImmediatePlanUpgrade(ctx context.Context, orgID int64, targetPlanCode string, actorUserID int64, payload map[string]interface{}) error {
	return s.ApplyImmediatePlanUpgradeWithDates(ctx, orgID, targetPlanCode, actorUserID, time.Time{}, time.Time{}, payload)
}

func (s *PlanChangeStore) ApplyImmediatePlanUpgradeWithDates(ctx context.Context, orgID int64, targetPlanCode string, actorUserID int64, periodStart, periodEnd time.Time, payload map[string]interface{}) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upgrade tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// A Razorpay upgrade resolved after the org claimed an AppSumo license must not replace that plan.
	var currentPlan string
	err = tx.QueryRowContext(ctx, `SELECT current_plan_code FROM org_billing_state WHERE org_id = $1 FOR UPDATE`, orgID).Scan(&currentPlan)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read plan before immediate upgrade: %w", err)
	}
	if strings.HasPrefix(currentPlan, "appsumo_") {
		return ErrAppSumoPlanOwned
	}
	if !periodStart.IsZero() && !periodEnd.IsZero() && periodEnd.After(periodStart) {
		if _, err := tx.ExecContext(ctx, `
			UPDATE org_billing_state
			SET current_plan_code = $1,
				scheduled_plan_code = NULL,
				scheduled_plan_effective_at = NULL,
				upgrade_loc_grant_current_cycle = 0,
				upgrade_loc_grant_expires_at = NULL,
				trial_readonly = FALSE,
				trial_ends_at = NULL,
				billing_period_start = $3,
				billing_period_end = $4,
				updated_at = NOW()
			WHERE org_id = $2
		`, targetPlanCode, orgID, periodStart.UTC(), periodEnd.UTC()); err != nil {
			return fmt.Errorf("update immediate upgrade with dates: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE org_billing_state
			SET current_plan_code = $1,
				scheduled_plan_code = NULL,
				scheduled_plan_effective_at = NULL,
				upgrade_loc_grant_current_cycle = 0,
				upgrade_loc_grant_expires_at = NULL,
				trial_readonly = FALSE,
				trial_ends_at = NULL,
				updated_at = NOW()
			WHERE org_id = $2
		`, targetPlanCode, orgID); err != nil {
			return fmt.Errorf("update immediate upgrade: %w", err)
		}
	}

	if err := insertLifecycleEventTx(ctx, tx, orgID, "plan_upgraded", targetPlanCode, actorUserID, payload, fmt.Sprintf("plan-upgraded:%d:%s:%d", orgID, targetPlanCode, time.Now().UTC().Unix())); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit upgrade tx: %w", err)
	}
	return nil
}

func (s *PlanChangeStore) ScheduleDowngrade(ctx context.Context, orgID int64, targetPlanCode string, effectiveAt time.Time, actorUserID int64, payload map[string]interface{}) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schedule downgrade tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE org_billing_state
		SET scheduled_plan_code = $1,
			scheduled_plan_effective_at = $2,
			updated_at = NOW()
		WHERE org_id = $3
	`, targetPlanCode, effectiveAt.UTC(), orgID); err != nil {
		return fmt.Errorf("update scheduled downgrade: %w", err)
	}

	if err := insertLifecycleEventTx(ctx, tx, orgID, "plan_downgrade_scheduled", targetPlanCode, actorUserID, payload, fmt.Sprintf("plan-downgrade-scheduled:%d:%s:%d", orgID, targetPlanCode, effectiveAt.UTC().Unix())); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schedule downgrade tx: %w", err)
	}
	return nil
}

func (s *PlanChangeStore) ScheduleUpgradeWithCurrentCycleGrant(ctx context.Context, orgID int64, targetPlanCode string, effectiveAt time.Time, currentCycleLOCGrant int64, actorUserID int64, payload map[string]interface{}) error {
	if currentCycleLOCGrant < 0 {
		currentCycleLOCGrant = 0
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schedule upgrade tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE org_billing_state
		SET scheduled_plan_code = $1,
			scheduled_plan_effective_at = $2,
			upgrade_loc_grant_current_cycle = $3,
			upgrade_loc_grant_expires_at = $2,
			trial_readonly = FALSE,
			updated_at = NOW()
		WHERE org_id = $4
	`, targetPlanCode, effectiveAt.UTC(), currentCycleLOCGrant, orgID); err != nil {
		return fmt.Errorf("update scheduled upgrade: %w", err)
	}

	if err := insertLifecycleEventTx(ctx, tx, orgID, "plan_upgrade_scheduled", targetPlanCode, actorUserID, payload, fmt.Sprintf("plan-upgrade-scheduled:%d:%s:%d", orgID, targetPlanCode, effectiveAt.UTC().Unix())); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schedule upgrade tx: %w", err)
	}
	return nil
}

func (s *PlanChangeStore) CancelScheduledDowngrade(ctx context.Context, orgID int64, actorUserID int64, payload map[string]interface{}) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cancel downgrade tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE org_billing_state
		SET scheduled_plan_code = NULL,
			scheduled_plan_effective_at = NULL,
			updated_at = NOW()
		WHERE org_id = $1
	`, orgID); err != nil {
		return fmt.Errorf("cancel scheduled downgrade: %w", err)
	}

	if err := insertLifecycleEventTx(ctx, tx, orgID, "plan_downgrade_cancelled", "", actorUserID, payload, fmt.Sprintf("plan-downgrade-cancelled:%d:%d", orgID, time.Now().UTC().Unix())); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cancel downgrade tx: %w", err)
	}
	return nil
}

type DueTransition struct {
	OrgID          int64
	FromPlanCode   string
	TargetPlanCode string
	EffectiveAt    time.Time
}

func (s *PlanChangeStore) ListDueScheduledDowngrades(ctx context.Context, asOf time.Time, limit int) ([]DueTransition, error) {
	return s.ListDueScheduledPlanChanges(ctx, asOf, limit)
}

func (s *PlanChangeStore) ListDueScheduledPlanChanges(ctx context.Context, asOf time.Time, limit int) ([]DueTransition, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT org_id, current_plan_code, scheduled_plan_code, scheduled_plan_effective_at
		FROM org_billing_state
		WHERE scheduled_plan_code IS NOT NULL
		  AND scheduled_plan_effective_at IS NOT NULL
		  AND scheduled_plan_effective_at <= $1
		ORDER BY scheduled_plan_effective_at ASC
		LIMIT $2
	`, asOf.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list due scheduled plan changes: %w", err)
	}
	defer rows.Close()

	out := make([]DueTransition, 0)
	for rows.Next() {
		var d DueTransition
		if err := rows.Scan(&d.OrgID, &d.FromPlanCode, &d.TargetPlanCode, &d.EffectiveAt); err != nil {
			return nil, fmt.Errorf("scan due plan change: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PlanChangeStore) ApplyScheduledDowngrade(ctx context.Context, tr DueTransition) error {
	return s.ApplyScheduledPlanChange(ctx, tr)
}

func (s *PlanChangeStore) ApplyScheduledPlanChange(ctx context.Context, tr DueTransition) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin apply scheduled plan change tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE org_billing_state
		SET current_plan_code = $1,
			scheduled_plan_code = NULL,
			scheduled_plan_effective_at = NULL,
			upgrade_loc_grant_current_cycle = 0,
			upgrade_loc_grant_expires_at = NULL,
			updated_at = NOW()
		WHERE org_id = $2
	`, tr.TargetPlanCode, tr.OrgID); err != nil {
		return fmt.Errorf("apply scheduled plan change: %w", err)
	}

	if tr.TargetPlanCode == "free_30k" {
		// Intentionally not filtered by role: subscription_service.go's
		// ConfirmPurchase provisions both a leader and a helper
		// 'livereview-default-ai' connector on upgrade, and both should be
		// removed together on downgrade so no orphaned helper connector is
		// left behind for a free-tier org that can no longer use it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM ai_connectors WHERE org_id = $1 AND provider_name = 'livereview-default-ai'`, tr.OrgID); err != nil {
			return fmt.Errorf("remove default ai connector on scheduled downgrade to free: %w", err)
		}
	}

	payload := map[string]interface{}{
		"from_plan_code": tr.FromPlanCode,
		"to_plan_code":   tr.TargetPlanCode,
		"effective_at":   tr.EffectiveAt.UTC().Format(time.RFC3339),
	}
	if err := insertLifecycleEventTx(ctx, tx, tr.OrgID, "plan_change_applied", tr.TargetPlanCode, 0, payload, fmt.Sprintf("plan-change-applied:%d:%s:%d", tr.OrgID, tr.TargetPlanCode, tr.EffectiveAt.UTC().Unix())); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit apply scheduled plan change tx: %w", err)
	}
	return nil
}

func insertLifecycleEventTx(ctx context.Context, tx *sql.Tx, orgID int64, eventType, planCode string, actorUserID int64, payload map[string]interface{}, eventKey string) error {
	if payload == nil {
		payload = map[string]interface{}{}
	}
	if actorUserID > 0 {
		payload["actor_user_id"] = actorUserID
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal lifecycle payload: %w", err)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO loc_lifecycle_log (
			org_id,
			event_type,
			plan_code,
			event_key,
			payload,
			notified_email,
			created_at
		) VALUES ($1, $2, NULLIF($3, ''), $4, $5, FALSE, NOW())
		ON CONFLICT (org_id, event_key) DO NOTHING
	`, orgID, eventType, planCode, eventKey, payloadJSON)
	if err != nil {
		return fmt.Errorf("insert lifecycle event: %w", err)
	}
	return nil
}

// ImmediatePlanChange describes a plan switch applied inside the caller's transaction (AppSumo claim,
// tier change, deactivation).
type ImmediatePlanChange struct {
	OrgID           int64
	PlanCode        string
	MonthlyLOCLimit int64 // the new plan's limit, used to recompute loc_blocked (-1 = unlimited)
	EventType       string
	EventKey        string // idempotency key for loc_lifecycle_log
	ActorUserID     int64
	Payload         map[string]interface{}
	// ClearTrial also clears the trial window, so an expired trial cannot re-lock the org on the next
	// quota preflight.
	ClearTrial bool
}

// ApplyImmediatePlanChangeTx switches an org's plan within tx. Unlike ApplyImmediatePlanUpgrade (left
// unchanged for existing callers), it creates the billing row when missing, locks it, and fails unless
// exactly one row was updated.
func ApplyImmediatePlanChangeTx(ctx context.Context, tx *sql.Tx, ch ImmediatePlanChange) error {
	if tx == nil {
		return fmt.Errorf("apply plan change: transaction is required")
	}
	if ch.OrgID <= 0 || ch.PlanCode == "" || ch.EventType == "" || ch.EventKey == "" {
		return fmt.Errorf("apply plan change: org, plan, event type and event key are required")
	}
	now := time.Now().UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	periodEnd := periodStart.AddDate(0, 1, 0)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO org_billing_state (
			org_id, current_plan_code, billing_period_start, billing_period_end,
			loc_used_month, loc_blocked, trial_readonly, last_reset_at
		) VALUES ($1, 'free_30k', $2, $3, 0, FALSE, FALSE, NOW())
		ON CONFLICT (org_id) DO NOTHING
	`, ch.OrgID, periodStart, periodEnd); err != nil {
		return fmt.Errorf("apply plan change: ensure billing state: %w", err)
	}
	var used int64
	if err := tx.QueryRowContext(ctx, `SELECT loc_used_month FROM org_billing_state WHERE org_id = $1 FOR UPDATE`, ch.OrgID).Scan(&used); err != nil {
		return fmt.Errorf("apply plan change: lock billing state: %w", err)
	}
	blocked := ch.MonthlyLOCLimit >= 0 && used >= ch.MonthlyLOCLimit
	res, err := tx.ExecContext(ctx, `
		UPDATE org_billing_state
		SET current_plan_code = $2,
			scheduled_plan_code = NULL,
			scheduled_plan_effective_at = NULL,
			upgrade_loc_grant_current_cycle = 0,
			upgrade_loc_grant_expires_at = NULL,
			trial_readonly = FALSE,
			trial_started_at = CASE WHEN $3 THEN NULL ELSE trial_started_at END,
			trial_ends_at = CASE WHEN $3 THEN NULL ELSE trial_ends_at END,
			loc_blocked = $4,
			updated_at = NOW()
		WHERE org_id = $1
	`, ch.OrgID, ch.PlanCode, ch.ClearTrial, blocked)
	if err != nil {
		return fmt.Errorf("apply plan change: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("apply plan change: expected 1 billing row for org %d, updated %d", ch.OrgID, n)
	}
	return insertLifecycleEventTx(ctx, tx, ch.OrgID, ch.EventType, ch.PlanCode, ch.ActorUserID, ch.Payload, ch.EventKey)
}

// EnsureAndLockOrgBillingStateTx creates the org's billing row on free_30k when missing, locks it
// FOR UPDATE, and returns its current plan code. Claim takes this lock before any check, and the
// Razorpay writers' upserts take the same row lock, so a claim and a Razorpay write cannot interleave.
func EnsureAndLockOrgBillingStateTx(ctx context.Context, tx *sql.Tx, orgID int64) (string, error) {
	now := time.Now().UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO org_billing_state (
			org_id, current_plan_code, billing_period_start, billing_period_end,
			loc_used_month, loc_blocked, trial_readonly, last_reset_at
		) VALUES ($1, 'free_30k', $2, $3, 0, FALSE, FALSE, NOW())
		ON CONFLICT (org_id) DO NOTHING
	`, orgID, periodStart, periodStart.AddDate(0, 1, 0)); err != nil {
		return "", fmt.Errorf("ensure billing state: %w", err)
	}
	var plan string
	if err := tx.QueryRowContext(ctx, `SELECT current_plan_code FROM org_billing_state WHERE org_id = $1 FOR UPDATE`, orgID).Scan(&plan); err != nil {
		return "", fmt.Errorf("lock billing state: %w", err)
	}
	return plan, nil
}
