package api

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"golang.org/x/time/rate"

	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/license"
	appsumosvc "github.com/livereview/internal/license/appsumo"
	"github.com/livereview/internal/license/payment"
	networkappsumo "github.com/livereview/network/appsumo"
	storageappsumo "github.com/livereview/storage/appsumo"
)

// AppSumo licensing routes (Cloud only). Registered only when LIVEREVIEW_IS_CLOUD=true, so they 404 on
// self-hosted. They are registered even before the AppSumo env vars exist: AppSumo issues the signing
// key only after the URLs are saved, so missing configuration answers explicitly (503 or an error
// redirect) instead of the routes not existing.

const appSumoWebhookMaxBody = 64 << 10

// What the delivery log keeps of a request that did not pass the signature check: anyone can send one.
const (
	appSumoUnverifiedBodyLogMax = 2 << 10
	appSumoTimestampLogMax      = 64
)

// appSumoRedeemCookie marks the browser that came through the OAuth callback. It holds the hash of the redemption
// token, so the redeem page can activate without a click only there, not for a token someone sent in a link.
const (
	appSumoRedeemCookie     = "appsumo_redemption"
	appSumoRedeemCookiePath = "/api/v1/appsumo/redemptions"
)

type appSumoHandlers struct {
	s   *Server
	svc *appsumosvc.Service
}

func (s *Server) newAppSumoHandlers() *appSumoHandlers {
	cancel := func(ctx context.Context, razorpaySubscriptionID string) error {
		mode := resolveRazorpayMode()
		_, err := payment.CancelSubscription(mode, razorpaySubscriptionID, false)
		if err == nil {
			return nil
		}
		// The claim cancels inside its transaction, so a claim that failed after cancelling leaves our row at
		// 'created' while Razorpay already has it cancelled. A retry must count that as done, or every retry
		// fails until a Razorpay webhook updates the row.
		if sub, getErr := payment.GetSubscriptionByID(mode, razorpaySubscriptionID); getErr == nil && strings.EqualFold(sub.Status, "cancelled") {
			return nil
		}
		return err
	}
	return &appSumoHandlers{
		s:   s,
		svc: appsumosvc.NewService(s.db, networkappsumo.NewClient(), appsumosvc.ConfigFromEnv(), s.auditRecorder, cancel),
	}
}

func (s *Server) registerAppSumoRoutes(v1 *echo.Group, authMiddleware *auth.AuthMiddleware) {
	if !s.deploymentConfig.IsCloud {
		return
	}
	h := s.newAppSumoHandlers()

	// Public: signature-verified webhook, and the OAuth redirect AppSumo sends buyers to.
	s.audited(v1, echo.POST, "/webhooks/appsumo", auditlog.Spec{
		Action: auditlog.ActionAppSumoWebhookApply, Category: auditlog.CategoryBilling, ResourceType: "appsumo_license",
	}, h.Webhook)
	// One global bucket, not per IP: echo's IP extraction trusts spoofable X-Forwarded-For (see the
	// subscription limiter). This caps outbound AppSumo calls so a flood cannot exhaust their API quota.
	callbackLimiter := middleware.RateLimiterWithConfig(middleware.RateLimiterConfig{
		Store:               middleware.NewRateLimiterMemoryStoreWithConfig(middleware.RateLimiterMemoryStoreConfig{Rate: rate.Limit(1), Burst: 30, ExpiresIn: time.Minute}),
		IdentifierExtractor: func(echo.Context) (string, error) { return "appsumo-oauth-callback", nil },
		DenyHandler: func(c echo.Context, _ string, _ error) error {
			return c.Redirect(http.StatusFound, appSumoRedeemURL("error", "busy"))
		},
	})
	v1.GET("/appsumo/oauth/callback", h.OAuthCallback, callbackLimiter)

	// Signed-in user (session only; API keys are rejected by RequireAuth).
	redeem := v1.Group("/appsumo/redemptions")
	redeem.Use(authMiddleware.RequireAuth())
	s.audited(redeem, echo.POST, "/lookup", auditlog.Spec{
		Action: auditlog.ActionAppSumoRedemptionLookup, Category: auditlog.CategoryBilling, ResourceType: "appsumo_license",
	}, h.LookupRedemption)
	s.audited(redeem, echo.POST, "/claim", auditlog.Spec{
		Action: auditlog.ActionAppSumoLicenseClaim, Category: auditlog.CategoryBilling, ResourceType: "appsumo_license", Sensitive: true,
		Severity: auditlog.SeverityCritical,
	}, h.Claim, authMiddleware.BuildOrgContextFromHeader(), authMiddleware.ValidateOrgAccess(), authMiddleware.BuildPermissionContext())

	// Org-scoped read for the Subscription page and AI settings.
	orgScoped := v1.Group("/appsumo")
	orgScoped.Use(RequireAuthOrAPIKey(s.tokenService, s.db))
	orgScoped.Use(authMiddleware.BuildOrgContextFromHeader())
	orgScoped.Use(authMiddleware.ValidateOrgAccess())
	orgScoped.Use(authMiddleware.BuildPermissionContext())
	orgScoped.GET("/license", h.OrgLicense)

	// Super-admin support tools (session only).
	admin := v1.Group("/admin/appsumo")
	admin.Use(authMiddleware.RequireAuth())
	admin.Use(authMiddleware.RequireSuperAdmin())
	admin.GET("/licenses", h.AdminList)
	s.audited(admin, echo.POST, "/licenses/:key/unbind", auditlog.Spec{
		Action: auditlog.ActionAppSumoAdminUnbind, Category: auditlog.CategoryBilling, ResourceType: "appsumo_license", Sensitive: true,
	}, h.AdminUnbind)
	s.audited(admin, echo.POST, "/licenses/:key/rebind", auditlog.Spec{
		Action: auditlog.ActionAppSumoAdminRebind, Category: auditlog.CategoryBilling, ResourceType: "appsumo_license", Sensitive: true,
	}, h.AdminRebind)
	s.audited(admin, echo.POST, "/licenses/:key/tier", auditlog.Spec{
		Action: auditlog.ActionAppSumoAdminSetTier, Category: auditlog.CategoryBilling, ResourceType: "appsumo_license", Sensitive: true,
	}, h.AdminSetTier)
}

// ---------------------------------------------------------------- webhook

func (h *appSumoHandlers) Webhook(c echo.Context) error {
	cfg := h.svc.Config()
	// Every delivery, accepted or not, goes to the appsumo_deliveries debug log (never the signature header).
	var body []byte
	var verified bool
	var ev *appsumosvc.WebhookEvent
	reply := func(status int, result string, procErr error) error {
		timestamp := c.Request().Header.Get("X-Appsumo-Timestamp")
		rec := appsumosvc.DeliveryRecord{
			Kind: appsumosvc.DeliveryKindWebhook, HTTPStatus: status, Result: result, Err: procErr, RawBody: body,
			Details: map[string]interface{}{"timestamp_header": timestamp[:min(len(timestamp), appSumoTimestampLogMax)], "body_bytes": len(body)},
		}
		if !verified {
			rec.RawBody = body[:min(len(body), appSumoUnverifiedBodyLogMax)]
		}
		if ev != nil { // only set once the signature checked out
			test := ev.Test
			rec.LicenseKey, rec.Event, rec.Test = ev.LicenseKey, ev.Event, &test
		}
		h.svc.RecordDelivery(rec)
		if status == http.StatusOK {
			return c.JSON(status, map[string]interface{}{"success": true, "event": ev.Event})
		}
		return c.JSON(status, map[string]interface{}{"success": false, "error": result})
	}

	if !cfg.HasSigningKey() {
		return reply(http.StatusServiceUnavailable, "not_configured", nil)
	}
	// Raw bytes, read before any parsing: the signature covers them exactly.
	raw, err := io.ReadAll(io.LimitReader(c.Request().Body, appSumoWebhookMaxBody+1))
	if err != nil {
		return reply(http.StatusBadRequest, "unreadable_body", err)
	}
	if len(raw) > appSumoWebhookMaxBody {
		body = raw[:appSumoWebhookMaxBody]
		return reply(http.StatusRequestEntityTooLarge, "body_too_large", nil)
	}
	body = raw
	if err := appsumosvc.VerifySignature(cfg.PrivateKeys, c.Request().Header.Get("X-Appsumo-Timestamp"), body,
		c.Request().Header.Get("X-Appsumo-Signature"), time.Now()); err != nil {
		// Never log the body or the signature. The delivery log keeps the start of the body (marked invalid_signature).
		return reply(http.StatusUnauthorized, "invalid_signature", err)
	}
	verified = true
	parsed, err := appsumosvc.ParseWebhook(body)
	if err != nil {
		return reply(http.StatusBadRequest, "invalid_payload", err)
	}
	ev = &parsed
	outcome, err := h.svc.HandleEvent(c.Request().Context(), parsed)
	if err != nil {
		log.Printf("[ERROR] [AppSumo] webhook %s for license %s failed: %v", parsed.Event, appsumosvc.KeyRef(parsed.LicenseKey), err)
		return reply(http.StatusInternalServerError, "processing_failed", err)
	}
	log.Printf("[AppSumo] webhook %s license=%s test=%v outcome=%s", parsed.Event, appsumosvc.KeyRef(parsed.LicenseKey), parsed.Test, outcome)
	auditlog.MarkRecorded(c) // the service wrote this webhook's audit row in its transaction
	return reply(http.StatusOK, outcome, nil)
}

// ---------------------------------------------------------------- OAuth redirect

func appSumoRedeemURL(kv ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	return "/#/appsumo/redeem?" + q.Encode()
}

func (h *appSumoHandlers) OAuthCallback(c echo.Context) error {
	code := strings.TrimSpace(c.QueryParam("code"))
	if code == "" {
		// AppSumo validates the redirect URL with a plain GET and expects 200.
		return c.String(http.StatusOK, "ok")
	}
	if !h.svc.Config().HasOAuth() {
		h.svc.RecordDelivery(appsumosvc.DeliveryRecord{Kind: appsumosvc.DeliveryKindOAuth, HTTPStatus: http.StatusFound, Result: "not_configured"})
		return c.Redirect(http.StatusFound, appSumoRedeemURL("error", "not_configured"))
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 25*time.Second)
	defer cancel()
	res, err := h.svc.StartRedemption(ctx, code)
	// The delivery log gets the result only: never the OAuth code or the redemption token.
	rec := appsumosvc.DeliveryRecord{Kind: appsumosvc.DeliveryKindOAuth, HTTPStatus: http.StatusFound, LicenseKey: res.LicenseKey}
	if err != nil {
		log.Printf("[WARN] [AppSumo] redemption failed: %v", err)
		rec.Result, rec.Err = appSumoErrorCode(err), err
		h.svc.RecordDelivery(rec)
		return c.Redirect(http.StatusFound, appSumoRedeemURL("error", appSumoErrorCode(err)))
	}
	if res.AlreadyLinkedOrg > 0 {
		rec.Result, rec.Details = "already_linked", map[string]interface{}{"org_id": res.AlreadyLinkedOrg}
		h.svc.RecordDelivery(rec)
		return c.Redirect(http.StatusFound, appSumoRedeemURL("status", "already_linked", "org", strconv.FormatInt(res.AlreadyLinkedOrg, 10)))
	}
	rec.Result = "token_issued"
	h.svc.RecordDelivery(rec)
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure -- Secure is set whenever the request is HTTPS (plain HTTP only happens in local development)
	c.SetCookie(&http.Cookie{
		Name: appSumoRedeemCookie, Value: appsumosvc.TokenHash(res.Token), Path: appSumoRedeemCookiePath,
		MaxAge: int(appsumosvc.RedemptionTTL.Seconds()), HttpOnly: true, Secure: c.Scheme() == "https", SameSite: http.SameSiteLaxMode,
	})
	return c.Redirect(http.StatusFound, appSumoRedeemURL("token", res.Token))
}

// ---------------------------------------------------------------- redemption (signed-in user)

type appSumoTokenRequest struct {
	Token string `json:"token"`
}

func (h *appSumoHandlers) LookupRedemption(c echo.Context) error {
	user := auth.GetUser(c)
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
	}
	var req appSumoTokenRequest
	if err := c.Bind(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "token is required"})
	}
	info, err := h.svc.LookupRedemption(c.Request().Context(), req.Token)
	if err != nil {
		return appSumoErrorResponse(c, err)
	}
	orgs, err := storageappsumo.NewStore(h.s.db).ListClaimableOrgs(c.Request().Context(), user.ID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to list organizations"})
	}
	orgList := make([]map[string]interface{}, 0, len(orgs))
	for _, o := range orgs {
		orgList = append(orgList, map[string]interface{}{
			"id": o.ID, "name": o.Name, "role": o.Role, "current_plan_code": o.CurrentPlan,
			"has_appsumo_license": license.PlanType(o.CurrentPlan).IsAppSumo(),
		})
	}
	cookie, cookieErr := c.Cookie(appSumoRedeemCookie)
	sameBrowser := cookieErr == nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(appsumosvc.TokenHash(req.Token))) == 1
	return c.JSON(http.StatusOK, map[string]interface{}{
		"same_browser":          sameBrowser,
		"tier":                  info.Tier,
		"plan_code":             info.PlanCode.String(),
		"monthly_loc_limit":     info.MonthlyLOCLimit,
		"managed_loc_allowance": info.ManagedLOC,
		"orgs":                  orgList,
	})
}

func (h *appSumoHandlers) Claim(c echo.Context) error {
	pc := auth.GetPermissionContext(c)
	if pc == nil || pc.User == nil || pc.OrgID <= 0 {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "organization context required"})
	}
	// Owner-level membership of this org, from the database (a super admin's global role is not enough).
	ok, err := storageappsumo.NewStore(h.s.db).IsClaimableOrg(c.Request().Context(), pc.User.ID, pc.OrgID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to check organization role"})
	}
	if !ok {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "only an owner of this organization can attach an AppSumo license"})
	}
	var req appSumoTokenRequest
	if err := c.Bind(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "token is required"})
	}
	res, err := h.svc.Claim(c.Request().Context(), appsumosvc.ClaimInput{
		UserID: pc.User.ID,
		OrgID:  pc.OrgID,
		Token:  req.Token,
		RecordAuditTx: func(tx *sql.Tx, details auditlog.Fields, licenseKey string) error {
			return h.s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
				Action:       auditlog.ActionAppSumoLicenseClaim,
				ResourceType: "appsumo_license",
				ResourceID:   appsumosvc.KeyRef(licenseKey),
				Details:      details,
			})
		},
	})
	if err != nil {
		return appSumoErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"plan_code":                  res.PlanCode.String(),
		"tier":                       res.Tier,
		"monthly_loc_limit":          res.MonthlyLOCLimit,
		"managed_loc_allowance":      license.AppSumoManagedLOCAllowance,
		"cancelled_unpaid_checkouts": res.CancelledUnpaid,
	})
}

func (h *appSumoHandlers) OrgLicense(c echo.Context) error {
	pc := auth.GetPermissionContext(c)
	if pc == nil || pc.OrgID <= 0 {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "organization context required"})
	}
	view, err := h.svc.OrgLicense(c.Request().Context(), pc.OrgID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load AppSumo license"})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"linked":                        view.Linked,
		"tier":                          view.Tier,
		"plan_code":                     view.PlanCode.String(),
		"status":                        view.Status,
		"change_plan_url":               view.ChangePlanURL,
		"managed_allowance_granted":     view.ManagedAllowanceOn,
		"appsumo_managed_loc_allowance": view.ManagedAllowance,
		"appsumo_managed_loc_remaining": view.ManagedRemaining,
	})
}

// ---------------------------------------------------------------- super admin

func (h *appSumoHandlers) adminAudit(c echo.Context, action auditlog.Action, key string) appsumosvc.AdminAuditTx {
	return func(tx *sql.Tx, orgID int64, details auditlog.Fields) error {
		return h.s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			OrgID:         orgID,
			ActorKind:     auditlog.ActorKindSuperAdmin,
			ActorCapacity: auditlog.ActorCapacityAdmin,
			Action:        action,
			ResourceType:  "appsumo_license",
			ResourceID:    appsumosvc.KeyRef(key),
			Details:       details,
		})
	}
}

func adminActorID(c echo.Context) int64 {
	if u := auth.GetUser(c); u != nil {
		return u.ID
	}
	return 0
}

func (h *appSumoHandlers) AdminList(c echo.Context) error {
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	rows, total, err := h.svc.ListLicenses(c.Request().Context(), limit, offset)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to list licenses"})
	}
	out := make([]map[string]interface{}, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]interface{}{
			"license_key":   r.LicenseKey,
			"tier":          nullInt64Value(r.Tier),
			"status":        r.Status,
			"org_id":        nullInt64Value(r.OrgID),
			"org_name":      r.OrgName.String,
			"superseded_by": r.SupersededBy.String,
			"prev_key":      r.PrevLicenseKey.String,
			"claimed_at":    nullTime(sql.NullTime(r.ClaimedAt)),
			"source":        r.Source,
			"test":          r.Test,
			"updated_at":    r.UpdatedAt,
		})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"licenses": out, "total": total})
}

func nullInt64Value(v sql.NullInt64) interface{} {
	if !v.Valid {
		return nil
	}
	return v.Int64
}

func (h *appSumoHandlers) AdminUnbind(c echo.Context) error {
	key := c.Param("key")
	if err := h.svc.AdminUnbind(c.Request().Context(), key, adminActorID(c), h.adminAudit(c, auditlog.ActionAppSumoAdminUnbind, key)); err != nil {
		return appSumoErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"message": "license unbound; the organization is now on Free"})
}

func (h *appSumoHandlers) AdminRebind(c echo.Context) error {
	key := c.Param("key")
	var req struct {
		OrgID int64 `json:"org_id"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request body"})
	}
	if req.OrgID <= 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "org_id is required"})
	}
	res, err := h.svc.AdminRebind(c.Request().Context(), key, req.OrgID, adminActorID(c), h.adminAudit(c, auditlog.ActionAppSumoAdminRebind, key))
	if err != nil {
		return appSumoErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"plan_code": res.PlanCode.String(), "org_id": req.OrgID})
}

func (h *appSumoHandlers) AdminSetTier(c echo.Context) error {
	key := c.Param("key")
	var req struct {
		Tier int `json:"tier"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "tier is required"})
	}
	if _, err := license.TierPlan(req.Tier); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	if err := h.svc.AdminSetTier(c.Request().Context(), key, req.Tier, adminActorID(c), h.adminAudit(c, auditlog.ActionAppSumoAdminSetTier, key)); err != nil {
		return appSumoErrorResponse(c, err)
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"tier": req.Tier})
}

// ---------------------------------------------------------------- errors

func appSumoErrorCode(err error) string {
	var blocked *appsumosvc.BlockedError
	switch {
	case errors.Is(err, appsumosvc.ErrNotConfigured):
		return "not_configured"
	case errors.Is(err, appsumosvc.ErrLicenseDeactivated):
		return "license_deactivated"
	case errors.Is(err, appsumosvc.ErrAlreadyLinked):
		return "already_linked"
	case errors.Is(err, appsumosvc.ErrOrgHasLicense):
		return "org_has_license"
	case errors.Is(err, appsumosvc.ErrNotBound):
		return "not_bound"
	case errors.Is(err, appsumosvc.ErrOrgNotFound):
		return "org_not_found"
	case errors.Is(err, appsumosvc.ErrTierUnknown):
		return "tier_unknown"
	case errors.Is(err, appsumosvc.ErrRazorpayCancel):
		return "razorpay_cancel_failed"
	case errors.As(err, &blocked):
		return "razorpay_blocking"
	case errors.Is(err, storageappsumo.ErrRedemptionNotFound):
		return "token_invalid"
	case errors.Is(err, storageappsumo.ErrRedemptionConsumed):
		return "token_used"
	case errors.Is(err, storageappsumo.ErrRedemptionExpired):
		return "token_expired"
	case errors.Is(err, storageappsumo.ErrLicenseNotFound):
		return "license_not_found"
	}
	return "redemption_failed"
}

func appSumoErrorResponse(c echo.Context, err error) error {
	code := appSumoErrorCode(err)
	status := http.StatusInternalServerError
	message := "Something went wrong. Please try again."
	var blocked *appsumosvc.BlockedError
	switch {
	case errors.As(err, &blocked):
		status, message = http.StatusConflict, blocked.Error()
	case code == "not_configured":
		status, message = http.StatusServiceUnavailable, "AppSumo licensing is not configured yet."
	case code == "token_invalid", code == "license_not_found":
		status, message = http.StatusNotFound, "This redemption link is not valid. Start again from AppSumo."
	case code == "token_used", code == "token_expired":
		status, message = http.StatusGone, "This redemption link has expired or was already used. Start again from AppSumo."
	case code == "org_not_found":
		status, message = http.StatusNotFound, err.Error()
	case code == "razorpay_cancel_failed":
		status, message = http.StatusBadGateway, err.Error()
	case code == "license_deactivated", code == "already_linked", code == "org_has_license", code == "tier_unknown", code == "not_bound":
		status, message = http.StatusConflict, err.Error()
	default:
		log.Printf("[ERROR] [AppSumo] %v", err)
	}
	return c.JSON(status, map[string]string{"error": code, "message": message})
}

func appSumoPlanCodeStrings() []string {
	codes := license.AppSumoPlanCodes()
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		out = append(out, c.String())
	}
	return out
}
