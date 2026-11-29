package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/license/payment"
	storagelicense "github.com/livereview/storage/license"
)

type SubscriptionResponse struct {
	ID                     int64      `json:"id"`
	OrgID                  int64      `json:"org_id"`
	PlanType               string     `json:"plan_type"`
	Status                 string     `json:"status"`
	CurrentPeriodEnd       *time.Time `json:"current_period_end"`
	Quantity               int        `json:"quantity"`
	CancelAtPeriodEnd      bool       `json:"cancel_at_period_end"`
	LicenseExpiresAt       *time.Time `json:"license_expires_at"`
	RazorpaySubscriptionID *string    `json:"razorpay_subscription_id,omitempty"`
}

// SubscriptionsHandler handles subscription-related API endpoints
//
// Timestamp Handling:
// All timestamp fields (created_at, updated_at, current_period_start, current_period_end, license_expires_at)
// are returned in RFC3339 format with timezone information (e.g., "2024-12-10T14:30:00Z" or "2024-12-10T14:30:00+05:30").
// This allows frontend applications to:
//   - Display times in the user's local timezone
//   - Show human-friendly relative times (e.g., "2 hours ago")
//   - Sort subscriptions accurately by creation time
//   - Distinguish between multiple subscriptions created on the same day
//
// Frontend implementations should use JavaScript's Date object or libraries like date-fns/dayjs
// to parse and format these timestamps according to user preferences.
type SubscriptionsHandler struct {
	service *payment.SubscriptionService
	db      *sql.DB
}

var razorpaySubscriptionIDRegex = regexp.MustCompile(`^sub_[A-Za-z0-9]+$`)

func resolveRazorpayMode() string {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("RAZORPAY_MODE")))
	if mode == "" {
		return "live"
	}
	return mode
}

// NewSubscriptionsHandler creates a new subscriptions handler
func NewSubscriptionsHandler(db *sql.DB) *SubscriptionsHandler {
	return &SubscriptionsHandler{
		service: payment.NewSubscriptionService(db),
		db:      db,
	}
}

func validateSubscriptionID(subscriptionID string) bool {
	trimmed := strings.TrimSpace(subscriptionID)
	if trimmed == "" {
		return false
	}
	return razorpaySubscriptionIDRegex.MatchString(trimmed)
}

func requireBillingManagerPermission(c echo.Context) error {
	permCtx := auth.GetPermissionContext(c)
	if permCtx == nil {
		return echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}

	if permCtx.IsOwner || permCtx.IsSuperAdmin || strings.EqualFold(permCtx.Role, "admin") {
		return nil
	}

	return echo.NewHTTPError(http.StatusForbidden, "only owner/admin can manage subscription cancellation")
}

// CreateSubscriptionRequest represents the request to create a subscription
type CreateSubscriptionRequest struct {
	PlanCode string `json:"plan_code"`
	PlanType string `json:"plan_type"` // deprecated compatibility field
	Quantity int    `json:"quantity"`  // deprecated compatibility field
	Currency string `json:"currency,omitempty"`
}

func resolvePlanCodeFromRequest(req CreateSubscriptionRequest) (license.PlanType, error) {
	if strings.TrimSpace(req.PlanCode) != "" {
		planCode := license.PlanType(strings.TrimSpace(req.PlanCode))
		if !planCode.IsRazorpayTarget() {
			return "", echo.NewHTTPError(http.StatusBadRequest, "invalid plan_code")
		}
		if planCode.GetLimits().MonthlyPriceUSD <= 0 {
			return "", echo.NewHTTPError(http.StatusBadRequest, "plan_code must be a paid LOC slab")
		}
		return planCode, nil
	}

	legacyPlanType := strings.ToLower(strings.TrimSpace(req.PlanType))
	if legacyPlanType == "team_annual" || legacyPlanType == "team_yearly" || legacyPlanType == "annual" || legacyPlanType == "yearly" {
		return "", echo.NewHTTPError(http.StatusBadRequest, "yearly billing is not supported for LOC slab checkout in this release")
	}

	if req.Quantity > 0 {
		switch req.Quantity {
		case 1:
			return license.PlanTeam32USD, nil
		case 2:
			return license.PlanLOC200K, nil
		case 4:
			return license.PlanLOC400K, nil
		case 8:
			return license.PlanLOC800K, nil
		case 16:
			return license.PlanLOC1600K, nil
		case 32:
			return license.PlanLOC3200K, nil
		default:
			return "", echo.NewHTTPError(http.StatusBadRequest, "legacy quantity is unsupported; provide plan_code")
		}
	}

	if legacyPlanType == "team_monthly" || legacyPlanType == "monthly" {
		return license.PlanTeam32USD, nil
	}

	return "", echo.NewHTTPError(http.StatusBadRequest, "plan_code is required")
}

// CreateSubscription creates a new team subscription
func (h *SubscriptionsHandler) CreateSubscription(c echo.Context) error {
	// Get org context (set by middleware)
	orgIDVal := c.Get("org_id")
	var orgID int64
	switch v := orgIDVal.(type) {
	case int64:
		orgID = v
	case int:
		orgID = int64(v)
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required (create subscription handler)",
		})
	}

	if orgID == 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required (create subscription handler)",
		})
	}

	// Get authenticated user from context
	user := auth.GetUser(c)
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "authentication required",
		})
	}
	userID := int(user.ID)

	// Parse request
	var req CreateSubscriptionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	planCode, err := resolvePlanCodeFromRequest(req)
	if err != nil {
		if httpErr, ok := err.(*echo.HTTPError); ok {
			message := "invalid request"
			if msg, ok := httpErr.Message.(string); ok && msg != "" {
				message = msg
			}
			return c.JSON(httpErr.Code, map[string]string{"error": message})
		}
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}

	// An AppSumo org's plan is owned by its AppSumo license: never start a Razorpay subscription for it.
	if h.db != nil {
		state, err := storagelicense.NewPlanChangeStore(h.db).GetOrgBillingState(c.Request().Context(), orgID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to fetch billing state"})
		}
		if err == nil && license.PlanType(state.CurrentPlanCode).IsAppSumo() {
			return c.JSON(http.StatusConflict, map[string]string{"error": ErrMsgAppSumoPlan})
		}
	}

	// Determine mode (test vs live)
	mode := resolveRazorpayMode()
	resolvedCurrency, err := resolvePurchaseCurrency(req.Currency, c.Request())
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": currencyErrorMessage(err)})
	}

	// Create subscription
	sub, err := h.service.CreateTeamSubscription(userID, int(orgID), planCode.String(), mode, resolvedCurrency)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	// Fetch Razorpay public key for checkout initialization
	keyID, _, err := payment.GetRazorpayKeys(mode)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to resolve Razorpay configuration",
		})
	}

	limits := planCode.GetLimits()
	response := map[string]interface{}{
		"razorpay_subscription_id":         sub.ID,
		"razorpay_key_id":                  keyID,
		"status":                           sub.Status,
		"quantity":                         sub.Quantity,
		"plan_code":                        planCode.String(),
		"plan_type":                        "monthly",
		"currency":                         resolvedCurrency,
		"monthly_loc_limit":                limits.MonthlyLOCLimit,
		"monthly_price_usd":                limits.MonthlyPriceUSD,
		"short_url":                        sub.ShortURL,
		"current_period_start":             sub.CurrentStart,
		"current_period_end":               sub.CurrentEnd,
		"trial_applied":                    sub.TrialApplied,
		"trial_days":                       sub.TrialDays,
		"plan_unit_amount_minor":           sub.PlanUnitMinor,
		"expected_recurring_amount_minor":  sub.RecurringMinor,
		"expected_recurring_currency":      sub.RecurringCurrency,
		"checkout_authorization_may_apply": sub.CheckoutAuthorizationMayApply,
	}
	if sub.CheckoutAuthorizationMayApply {
		response["checkout_authorization_note"] = "Razorpay may show a small authorization amount while setting up trial checkout. Recurring billing starts after trial ends."
	}
	if sub.TrialStartsAt > 0 {
		response["trial_started_at"] = time.Unix(sub.TrialStartsAt, 0).UTC().Format(time.RFC3339)
	}
	if sub.TrialEndsAt > 0 {
		response["trial_ends_at"] = time.Unix(sub.TrialEndsAt, 0).UTC().Format(time.RFC3339)
	}

	return c.JSON(http.StatusCreated, response)
}

// UpdateQuantityRequest represents the request to update subscription quantity
type UpdateQuantityRequest struct {
	Quantity         int   `json:"quantity"`
	ScheduleChangeAt int64 `json:"schedule_change_at,omitempty"` // Unix timestamp, optional
}

// UpdateQuantity updates the quantity of a subscription
func (h *SubscriptionsHandler) UpdateQuantity(c echo.Context) error {
	// Get subscription ID from URL
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "subscription_id required",
		})
	}

	// Parse request
	var req UpdateQuantityRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	// Validate quantity
	if req.Quantity < 1 {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "quantity must be at least 1",
		})
	}

	// Determine mode
	mode := resolveRazorpayMode()

	// Update quantity
	sub, err := h.service.UpdateQuantity(subscriptionID, req.Quantity, req.ScheduleChangeAt, mode)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, sub)
}

// CancelSubscriptionRequest represents the request to cancel a subscription
type CancelSubscriptionRequest struct {
	Immediate bool `json:"immediate"` // true = cancel immediately, false = cancel at end of cycle
}

// CancelSubscription cancels a subscription
func (h *SubscriptionsHandler) CancelSubscription(c echo.Context) error {
	// Get subscription ID from URL
	subscriptionID := c.Param("id")
	if !validateSubscriptionID(subscriptionID) {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "valid subscription_id required",
		})
	}

	if err := requireBillingManagerPermission(c); err != nil {
		if httpErr, ok := err.(*echo.HTTPError); ok {
			msg := fmt.Sprintf("%v", httpErr.Message)
			if msg == "" {
				msg = http.StatusText(httpErr.Code)
			}
			return c.JSON(httpErr.Code, map[string]string{"error": msg})
		}
		return c.JSON(http.StatusForbidden, map[string]string{"error": "forbidden"})
	}

	// Parse request
	var req CancelSubscriptionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	// Determine mode
	mode := resolveRazorpayMode()

	// Cancel subscription
	sub, err := h.service.CancelSubscriptionWithContext(c.Request().Context(), subscriptionID, req.Immediate, mode)
	if err != nil {
		if errors.Is(err, payment.ErrCancellationNotVerified) {
			fmt.Printf("[API.SUBSCRIPTIONS] cancel verification conflict subscription_id=%s immediate=%t mode=%s reason=%v\n", subscriptionID, req.Immediate, mode, err)
			return c.JSON(http.StatusConflict, map[string]string{
				"error": "Razorpay did not return a verifiable scheduled-cancellation marker for this subscription. No local billing changes were applied.",
			})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, sub)
}

// KeepPlan clears a scheduled cancellation so the current plan remains active.
func (h *SubscriptionsHandler) KeepPlan(c echo.Context) error {
	subscriptionID := c.Param("id")
	if !validateSubscriptionID(subscriptionID) {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "valid subscription_id required",
		})
	}

	if err := requireBillingManagerPermission(c); err != nil {
		if httpErr, ok := err.(*echo.HTTPError); ok {
			msg := fmt.Sprintf("%v", httpErr.Message)
			if msg == "" {
				msg = http.StatusText(httpErr.Code)
			}
			return c.JSON(httpErr.Code, map[string]string{"error": msg})
		}
		return c.JSON(http.StatusForbidden, map[string]string{"error": "forbidden"})
	}

	mode := resolveRazorpayMode()

	sub, err := h.service.KeepPlanWithContext(c.Request().Context(), subscriptionID, mode)
	if err != nil {
		if errors.Is(err, payment.ErrKeepPlanNotVerified) {
			fmt.Printf("[API.SUBSCRIPTIONS] keep-plan verification conflict subscription_id=%s mode=%s reason=%v\n", subscriptionID, mode, err)
			return c.JSON(http.StatusConflict, map[string]string{
				"error": "Keep plan could not be verified on Razorpay yet. No local billing changes were applied.",
			})
		}

		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, sub)
}

// GetSubscription retrieves subscription details
func (h *SubscriptionsHandler) GetSubscription(c echo.Context) error {
	// Get subscription ID from URL
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "subscription_id required",
		})
	}

	// Query subscription from database with all fields
	type SubscriptionResponse struct {
		ID                     int64      `json:"id"`
		RazorpaySubscriptionID string     `json:"razorpay_subscription_id"`
		OwnerUserID            int        `json:"owner_user_id"`
		OwnerEmail             string     `json:"owner_email"`
		OwnerName              string     `json:"owner_name"`
		OrgID                  *int       `json:"org_id,omitempty"` // Nullable for self-hosted subscriptions
		PlanType               string     `json:"plan_type"`
		Quantity               int        `json:"quantity"`
		AssignedSeats          int        `json:"assigned_seats"`
		Status                 string     `json:"status"`
		RazorpayPlanID         string     `json:"razorpay_plan_id"`
		CurrentPeriodStart     *time.Time `json:"current_period_start,omitempty"`
		CurrentPeriodEnd       *time.Time `json:"current_period_end,omitempty"`
		CreatedAt              time.Time  `json:"created_at"`
		UpdatedAt              time.Time  `json:"updated_at"`
		PaymentVerified        bool       `json:"payment_verified"`
		LastPaymentID          *string    `json:"last_payment_id,omitempty"`
		LastPaymentStatus      *string    `json:"last_payment_status,omitempty"`
		CancelAtPeriodEnd      bool       `json:"cancel_at_period_end"`
		ShortURL               *string    `json:"short_url,omitempty"`
	}

	var sub SubscriptionResponse
	err := h.db.QueryRow(`
		SELECT 
			s.id, s.razorpay_subscription_id, s.owner_user_id, s.org_id, s.plan_type,
			s.quantity, 
			COALESCE((SELECT COUNT(*) FROM user_roles ur WHERE ur.active_subscription_id = s.id AND ur.plan_type = 'team'), 0) as assigned_seats,
			s.status, s.razorpay_plan_id,
			s.current_period_start, s.current_period_end,
			s.created_at, s.updated_at,
			s.payment_verified, s.last_payment_id, s.last_payment_status,
			s.cancel_at_period_end, s.short_url,
			u.email,
			TRIM(CONCAT(COALESCE(u.first_name,''), ' ', COALESCE(u.last_name,''))) as owner_name
		FROM subscriptions s
		LEFT JOIN users u ON u.id = s.owner_user_id
		WHERE s.razorpay_subscription_id = $1
	`, subscriptionID).Scan(
		&sub.ID, &sub.RazorpaySubscriptionID, &sub.OwnerUserID, &sub.OrgID, &sub.PlanType,
		&sub.Quantity, &sub.AssignedSeats, &sub.Status, &sub.RazorpayPlanID,
		&sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
		&sub.CreatedAt, &sub.UpdatedAt,
		&sub.PaymentVerified, &sub.LastPaymentID, &sub.LastPaymentStatus,
		&sub.CancelAtPeriodEnd, &sub.ShortURL,
		&sub.OwnerEmail, &sub.OwnerName,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, map[string]string{
				"error": "subscription not found",
			})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to fetch subscription",
		})
	}

	return c.JSON(http.StatusOK, sub)
}

// AssignLicenseRequest represents the request to assign a license to a user
type AssignLicenseRequest struct {
	UserID int `json:"user_id"`
}

// AssignLicense assigns a license from a subscription to a user
func (h *SubscriptionsHandler) AssignLicense(c echo.Context) error {
	// Get subscription ID from URL
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "subscription_id required",
		})
	}

	// Get authenticated user
	user := auth.GetUser(c)
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "authentication required",
		})
	}

	// Get org context
	orgIDVal := c.Get("org_id")
	var orgID int64
	switch v := orgIDVal.(type) {
	case int64:
		orgID = v
	case int:
		orgID = int64(v)
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required (assign license handler)",
		})
	}

	if orgID == 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required (assign license handler)",
		})
	}

	// Verify user owns this subscription
	var ownerUserID int
	err := h.db.QueryRow(`
		SELECT owner_user_id
		FROM subscriptions
		WHERE razorpay_subscription_id = $1`,
		subscriptionID,
	).Scan(&ownerUserID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, map[string]string{
				"error": "subscription not found",
			})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to verify subscription ownership",
		})
	}

	if ownerUserID != int(user.ID) {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "only subscription owner can assign licenses",
		})
	}

	// Parse request
	var req AssignLicenseRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	// Assign license
	if err := h.service.AssignLicense(subscriptionID, req.UserID, int(orgID)); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"message": "license assigned successfully",
	})
}

// RevokeLicense revokes a license from a user
func (h *SubscriptionsHandler) RevokeLicense(c echo.Context) error {
	// Get subscription ID from URL
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "subscription_id required",
		})
	}

	// Get authenticated user
	user := auth.GetUser(c)
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "authentication required",
		})
	}

	// Get org context
	orgIDVal := c.Get("org_id")
	var orgID int64
	switch v := orgIDVal.(type) {
	case int64:
		orgID = v
	case int:
		orgID = int64(v)
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required (revoke license handler)",
		})
	}

	if orgID == 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required (revoke license handler)",
		})
	}

	// Verify user owns this subscription
	var ownerUserID int
	err := h.db.QueryRow(`
		SELECT owner_user_id
		FROM subscriptions
		WHERE razorpay_subscription_id = $1`,
		subscriptionID,
	).Scan(&ownerUserID)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, map[string]string{
				"error": "subscription not found",
			})
		}
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to verify subscription ownership",
		})
	}

	if ownerUserID != int(user.ID) {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "only subscription owner can revoke licenses",
		})
	}

	// Get user_id from URL
	userIDStr := c.Param("user_id")
	userID, err := strconv.Atoi(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid user_id",
		})
	}

	// Revoke license
	if err := h.service.RevokeLicense(subscriptionID, userID, int(orgID)); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"message": "license revoked successfully",
	})
}

// GetCurrentSubscription returns the active subscription for the requesting user/org context
func (h *SubscriptionsHandler) GetCurrentSubscription(c echo.Context) error {
	// Auth user
	user := auth.GetUser(c)
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
	}

	// Org context (set by middleware)
	orgIDVal := c.Get("org_id")
	var orgID int64
	switch v := orgIDVal.(type) {
	case int64:
		orgID = v
	case int:
		orgID = int64(v)
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "organization context required"})
	}

	if orgID == 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "organization context required"})
	}

	// Choose the strongest current subscription pointer for this user/org.
	// This avoids leaking stale canceled-role rows after replacement cutovers.
	var activeSubID sql.NullInt64
	err := h.db.QueryRow(`
		SELECT ur.active_subscription_id
		FROM user_roles ur
		JOIN subscriptions s ON s.id = ur.active_subscription_id AND s.org_id = ur.org_id
		WHERE ur.user_id = $1
		  AND ur.org_id = $2
		  AND ur.active_subscription_id IS NOT NULL
		ORDER BY
			CASE
				WHEN LOWER(TRIM(COALESCE(s.status, ''))) IN ('active', 'authenticated', 'created', 'pending', 'halted')
				     AND COALESCE(s.cancel_at_period_end, FALSE) = FALSE THEN 0
				WHEN LOWER(TRIM(COALESCE(s.status, ''))) IN ('active', 'authenticated', 'created', 'pending', 'halted') THEN 1
				WHEN COALESCE(s.cancel_at_period_end, FALSE) = FALSE
				     AND LOWER(TRIM(COALESCE(s.status, ''))) NOT IN ('cancelled', 'expired', 'completed') THEN 2
				WHEN COALESCE(s.cancel_at_period_end, FALSE) = FALSE THEN 3
				ELSE 4
			END,
			s.updated_at DESC,
			ur.updated_at DESC
		LIMIT 1
	`, user.ID, orgID).Scan(&activeSubID)

	if err == sql.ErrNoRows {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"plan_type":            "free",
			"status":               "free",
			"cancel_at_period_end": false,
			"subscription":         nil,
		})
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to fetch user role"})
	}

	// If no active subscription, treat as free
	if !activeSubID.Valid {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"plan_type":            "free",
			"status":               "free",
			"cancel_at_period_end": false,
			"subscription":         nil,
		})
	}

	// Load subscription details
	var sub struct {
		ID                int64
		RZPID             string
		Status            string
		CancelAtPeriodEnd bool
		CurrentPeriodEnd  *time.Time
		LicenseExpiresAt  *time.Time
		PlanType          string
		Quantity          int
		AssignedSeats     int
		ShortURL          *string
	}

	err = h.db.QueryRow(`
		SELECT s.id, s.razorpay_subscription_id, s.status, s.cancel_at_period_end,
		       s.current_period_end, s.license_expires_at, s.plan_type, s.quantity,
		       COALESCE((SELECT COUNT(*) FROM user_roles ur WHERE ur.active_subscription_id = s.id AND ur.plan_type = 'team'), 0) as assigned_seats,
		       s.short_url
		FROM subscriptions s
		WHERE s.id = $1 AND s.org_id = $2
	`, activeSubID.Int64, orgID).Scan(
		&sub.ID, &sub.RZPID, &sub.Status, &sub.CancelAtPeriodEnd,
		&sub.CurrentPeriodEnd, &sub.LicenseExpiresAt, &sub.PlanType, &sub.Quantity,
		&sub.AssignedSeats, &sub.ShortURL,
	)
	if err == sql.ErrNoRows {
		// Subscription reference missing, treat as free
		return c.JSON(http.StatusOK, map[string]interface{}{
			"plan_type":            "free",
			"status":               "free",
			"cancel_at_period_end": false,
			"subscription":         nil,
		})
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load subscription"})
	}

	// Defensive fallback for replacement-cutover drift: if selected pointer is cancellation-scheduled,
	// prefer an org-level non-cancelled subscription with a healthy status.
	if sub.CancelAtPeriodEnd {
		fallbackErr := h.db.QueryRow(`
			SELECT s.id, s.razorpay_subscription_id, s.status, s.cancel_at_period_end,
			       s.current_period_end, s.license_expires_at, s.plan_type, s.quantity,
			       COALESCE((SELECT COUNT(*) FROM user_roles ur WHERE ur.active_subscription_id = s.id AND ur.plan_type = 'team'), 0) as assigned_seats,
			       s.short_url
			FROM subscriptions s
			WHERE s.org_id = $1
			  AND COALESCE(s.cancel_at_period_end, FALSE) = FALSE
			ORDER BY
				CASE
					WHEN LOWER(TRIM(COALESCE(s.status, ''))) IN ('active', 'authenticated', 'created', 'pending', 'halted') THEN 0
					WHEN LOWER(TRIM(COALESCE(s.status, ''))) IN ('cancelled', 'expired', 'completed') THEN 2
					ELSE 1
				END,
				s.updated_at DESC,
				s.created_at DESC
			LIMIT 1
		`, orgID).Scan(
			&sub.ID, &sub.RZPID, &sub.Status, &sub.CancelAtPeriodEnd,
			&sub.CurrentPeriodEnd, &sub.LicenseExpiresAt, &sub.PlanType, &sub.Quantity,
			&sub.AssignedSeats, &sub.ShortURL,
		)
		if fallbackErr != nil && fallbackErr != sql.ErrNoRows {
			c.Logger().Warnf("GetCurrentSubscription: org-level fallback failed for org_id=%d: %v", orgID, fallbackErr)
		}
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"plan_type":            sub.PlanType,
		"status":               sub.Status,
		"cancel_at_period_end": sub.CancelAtPeriodEnd,
		"current_period_end":   sub.CurrentPeriodEnd,
		"license_expires_at":   sub.LicenseExpiresAt,
		"subscription_id":      sub.RZPID,
		"quantity":             sub.Quantity,
		"assigned_seats":       sub.AssignedSeats,
		"short_url":            sub.ShortURL,
	})
}

// ListUserSubscriptions lists all subscriptions owned by the authenticated user
func (h *SubscriptionsHandler) ListUserSubscriptions(c echo.Context) error {
	// Get authenticated user
	user := auth.GetUser(c)
	if user == nil {
		c.Logger().Warn("ListUserSubscriptions: authentication required")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "authentication required",
		})
	}

	var orgID int64
	switch v := c.Get("org_id").(type) {
	case int64:
		orgID = v
	case int:
		orgID = int64(v)
	}

	if orgID > 0 {
		c.Logger().Infof("ListUserSubscriptions: fetching subscriptions for user_id=%d email=%s org_id=%d", user.ID, user.Email, orgID)
	} else {
		c.Logger().Infof("ListUserSubscriptions: fetching subscriptions for user_id=%d email=%s", user.ID, user.Email)
	}

	// Query subscriptions owned by the user with calculated assigned_seats from user_roles
	// Only return subscriptions that are active or have assigned seats
	rows, err := h.db.Query(`
		SELECT 
			s.id, s.razorpay_subscription_id, s.owner_user_id, s.org_id, s.plan_type,
			s.quantity, 
			COALESCE((SELECT COUNT(*) FROM user_roles ur WHERE ur.active_subscription_id = s.id AND ur.plan_type = 'team'), 0) as assigned_seats,
			s.status, s.razorpay_plan_id,
			s.current_period_start, s.current_period_end, s.license_expires_at,
			s.created_at, s.updated_at, s.cancel_at_period_end, s.short_url
		FROM subscriptions s
		WHERE s.owner_user_id = $1
		  AND ($2 = 0 OR s.org_id = $2)
		  AND (s.status IN ('created', 'authenticated', 'active') OR EXISTS (SELECT 1 FROM user_roles ur WHERE ur.active_subscription_id = s.id))
		ORDER BY s.created_at DESC
	`, user.ID, orgID)
	if err != nil {
		c.Logger().Errorf("ListUserSubscriptions: failed to execute query for user_id=%d: %v", user.ID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to fetch subscriptions",
		})
	}
	defer rows.Close()

	type SubscriptionResponse struct {
		ID                     int64      `json:"id"`
		RazorpaySubscriptionID string     `json:"razorpay_subscription_id"`
		OwnerUserID            int        `json:"owner_user_id"`
		OrgID                  *int       `json:"org_id,omitempty"` // Nullable for self-hosted subscriptions
		PlanType               string     `json:"plan_type"`
		Quantity               int        `json:"quantity"`
		AssignedSeats          int        `json:"assigned_seats"`
		Status                 string     `json:"status"`
		RazorpayPlanID         string     `json:"razorpay_plan_id"`
		CurrentPeriodStart     *time.Time `json:"current_period_start,omitempty"` // Nullable timestamp, RFC3339 with timezone
		CurrentPeriodEnd       *time.Time `json:"current_period_end,omitempty"`   // Nullable timestamp, RFC3339 with timezone
		LicenseExpiresAt       *time.Time `json:"license_expires_at,omitempty"`   // Nullable timestamp, RFC3339 with timezone
		CreatedAt              time.Time  `json:"created_at"`                     // RFC3339 with timezone for precise sorting and display
		UpdatedAt              time.Time  `json:"updated_at"`                     // RFC3339 with timezone
		CancelAtPeriodEnd      bool       `json:"cancel_at_period_end"`
		ShortURL               *string    `json:"short_url,omitempty"`
	}

	var subscriptions []SubscriptionResponse
	rowCount := 0
	for rows.Next() {
		rowCount++
		var sub SubscriptionResponse
		if err := rows.Scan(
			&sub.ID, &sub.RazorpaySubscriptionID, &sub.OwnerUserID, &sub.OrgID, &sub.PlanType,
			&sub.Quantity, &sub.AssignedSeats, &sub.Status, &sub.RazorpayPlanID,
			&sub.CurrentPeriodStart, &sub.CurrentPeriodEnd, &sub.LicenseExpiresAt,
			&sub.CreatedAt, &sub.UpdatedAt, &sub.CancelAtPeriodEnd, &sub.ShortURL,
		); err != nil {
			c.Logger().Errorf("ListUserSubscriptions: failed to scan row %d for user_id=%d: %v", rowCount, user.ID, err)
			return c.JSON(http.StatusInternalServerError, map[string]string{
				"error": "failed to parse subscriptions",
			})
		}
		c.Logger().Debugf("ListUserSubscriptions: parsed subscription id=%d rzp_id=%s plan=%s status=%s",
			sub.ID, sub.RazorpaySubscriptionID, sub.PlanType, sub.Status)
		subscriptions = append(subscriptions, sub)
	}

	if err := rows.Err(); err != nil {
		c.Logger().Errorf("ListUserSubscriptions: error iterating rows for user_id=%d: %v", user.ID, err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "error iterating subscriptions",
		})
	}

	c.Logger().Infof("ListUserSubscriptions: successfully fetched %d subscriptions for user_id=%d", len(subscriptions), user.ID)
	return c.JSON(http.StatusOK, map[string]interface{}{
		"subscriptions": subscriptions,
		"count":         len(subscriptions),
	})
}

// ListOrgSubscriptions lists all subscriptions for an organization (deprecated, kept for compatibility)
func (h *SubscriptionsHandler) ListOrgSubscriptions(c echo.Context) error {
	// Get org context
	orgIDVal := c.Get("org_id")
	var orgID int64
	switch v := orgIDVal.(type) {
	case int64:
		orgID = v
	case int:
		orgID = int64(v)
	default:
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required",
		})
	}

	if orgID == 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "organization context required",
		})
	}

	// Query subscriptions for the org
	rows, err := h.db.Query(`
		SELECT 
			id, razorpay_subscription_id, owner_user_id, org_id, plan_type,
			quantity, assigned_seats, status, razorpay_plan_id,
			current_period_start, current_period_end, license_expires_at,
			created_at, updated_at, cancel_at_period_end, short_url
		FROM subscriptions
		WHERE org_id = $1
		ORDER BY created_at DESC
	`, orgID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to fetch subscriptions",
		})
	}
	defer rows.Close()

	type SubscriptionResponse struct {
		ID                     int64      `json:"id"`
		RazorpaySubscriptionID string     `json:"razorpay_subscription_id"`
		OwnerUserID            int        `json:"owner_user_id"`
		OrgID                  int        `json:"org_id"`
		PlanType               string     `json:"plan_type"`
		Quantity               int        `json:"quantity"`
		AssignedSeats          int        `json:"assigned_seats"`
		Status                 string     `json:"status"`
		RazorpayPlanID         string     `json:"razorpay_plan_id"`
		CurrentPeriodStart     *time.Time `json:"current_period_start,omitempty"` // Nullable timestamp, RFC3339 with timezone
		CurrentPeriodEnd       *time.Time `json:"current_period_end,omitempty"`   // Nullable timestamp, RFC3339 with timezone
		LicenseExpiresAt       *time.Time `json:"license_expires_at,omitempty"`   // Nullable timestamp, RFC3339 with timezone
		CreatedAt              time.Time  `json:"created_at"`                     // RFC3339 with timezone for precise sorting and display
		UpdatedAt              time.Time  `json:"updated_at"`                     // RFC3339 with timezone
		CancelAtPeriodEnd      bool       `json:"cancel_at_period_end"`
	}

	var subscriptions []SubscriptionResponse
	for rows.Next() {
		var sub SubscriptionResponse
		if err := rows.Scan(
			&sub.ID, &sub.RazorpaySubscriptionID, &sub.OwnerUserID, &sub.OrgID, &sub.PlanType,
			&sub.Quantity, &sub.AssignedSeats, &sub.Status, &sub.RazorpayPlanID,
			&sub.CurrentPeriodStart, &sub.CurrentPeriodEnd, &sub.LicenseExpiresAt,
			&sub.CreatedAt, &sub.UpdatedAt, &sub.CancelAtPeriodEnd,
		); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{
				"error": "failed to parse subscriptions",
			})
		}
		subscriptions = append(subscriptions, sub)
	}

	if err := rows.Err(); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "error iterating subscriptions",
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"subscriptions": subscriptions,
		"count":         len(subscriptions),
	})
}

// ConfirmPurchase is called by the frontend immediately after a successful purchase
// to pre-populate the database with subscription and payment relationship.
// This prevents race conditions where Razorpay webhooks arrive before the subscription
// is properly recorded in our database.
func (h *SubscriptionsHandler) ConfirmPurchase(c echo.Context) error {
	// Parse request
	var req payment.PurchaseConfirmationRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	// Validate required fields
	if req.RazorpaySubscriptionID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "razorpay_subscription_id is required",
		})
	}
	if req.RazorpayPaymentID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "razorpay_payment_id is required",
		})
	}
	if strings.TrimSpace(req.RazorpaySignature) == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "razorpay_signature is required",
		})
	}

	// Determine mode
	mode := resolveRazorpayMode()

	// Confirm purchase
	if err := h.service.ConfirmPurchase(&req, mode); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "invalid razorpay signature") {
			return c.JSON(http.StatusBadRequest, map[string]string{
				"error": err.Error(),
			})
		}

		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"message": "purchase confirmed successfully",
	})
}

// CreateSelfHostedPurchase creates a self-hosted purchase (no auth required)
func (h *SubscriptionsHandler) CreateSelfHostedPurchase(c echo.Context) error {
	var req struct {
		Email    string `json:"email"`
		Quantity int    `json:"quantity"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	if req.Email == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "email is required",
		})
	}

	if req.Quantity < 1 {
		req.Quantity = 1
	}

	// Read mode from environment: "test" or "live" (defaults to "test" for safety)
	mode := resolveRazorpayMode()
	result, err := h.service.CreateSelfHostedPurchase(req.Email, req.Quantity, mode)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, result)
}

// ConfirmSelfHostedPurchase confirms a self-hosted purchase and generates license
func (h *SubscriptionsHandler) ConfirmSelfHostedPurchase(c echo.Context) error {
	var req struct {
		SubscriptionID string `json:"subscription_id"`
		PaymentID      string `json:"payment_id"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid request body",
		})
	}

	if req.SubscriptionID == "" || req.PaymentID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "subscription_id and payment_id are required",
		})
	}

	// Read mode from environment: "test" or "live" (defaults to "test" for safety)
	mode := resolveRazorpayMode()
	licenseKey, err := h.service.ConfirmSelfHostedPurchase(req.SubscriptionID, req.PaymentID, mode)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"license_key": licenseKey,
		"message":     "License generated successfully",
	})
}
