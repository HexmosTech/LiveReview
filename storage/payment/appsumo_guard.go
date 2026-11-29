package payment

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
)

// OrgBillingStateNotAppSumoSQL is the condition every Razorpay writer of org_billing_state adds to its
// UPDATE (or to its upsert's ON CONFLICT ... DO UPDATE ... WHERE). An AppSumo org's plan is owned by its
// AppSumo license, so a late Razorpay webhook or a stale paid checkout must never overwrite it.
//
// AppSumo plan codes always start with "appsumo_": the plan catalog validator enforces that a code has
// the prefix if and only if it carries the appsumo_ltd flag, so this storage-level check needs no access
// to the catalog. For every other org the condition is true and the write is unchanged.
const OrgBillingStateNotAppSumoSQL = `org_billing_state.current_plan_code NOT LIKE 'appsumo\_%'`

// RecordRazorpayWriteSkippedAppSumoTx logs, and records in license_log, that a Razorpay path skipped its
// org_billing_state write because the org is on an AppSumo plan. It is an alert for manual follow-up
// (for example a refund if money was captured); the Razorpay event itself still succeeds.
func RecordRazorpayWriteSkippedAppSumoTx(ctx context.Context, tx *sql.Tx, orgID int64, subscriptionID int64, writer string, razorpaySubscriptionID string) error {
	if tx == nil {
		return fmt.Errorf("transaction is required")
	}
	log.Printf("[ERROR] [AppSumo] Razorpay %s skipped org_billing_state write for AppSumo org=%d (razorpay_subscription=%s); manual follow-up needed", writer, orgID, razorpaySubscriptionID)
	metadata, err := json.Marshal(map[string]interface{}{
		"writer":                   writer,
		"razorpay_subscription_id": razorpaySubscriptionID,
	})
	if err != nil {
		return fmt.Errorf("marshal skip metadata: %w", err)
	}
	var subID interface{}
	if subscriptionID > 0 {
		subID = subscriptionID
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO license_log (subscription_id, org_id, event_type, metadata, processed, processed_at)
		VALUES ($1, $2, 'razorpay_write_skipped_appsumo', $3, TRUE, NOW())
	`, subID, orgID, metadata); err != nil {
		return fmt.Errorf("record razorpay write skipped for appsumo org: %w", err)
	}
	return nil
}
