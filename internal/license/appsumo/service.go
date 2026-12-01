package appsumo

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/license"
	networkappsumo "github.com/livereview/network/appsumo"
	storageaiconnectors "github.com/livereview/storage/aiconnectors"
	storageappsumo "github.com/livereview/storage/appsumo"
	storagelicense "github.com/livereview/storage/license"
)

// RedemptionTTL is how long a redemption token from the OAuth callback stays usable.
const RedemptionTTL = 30 * time.Minute

var (
	ErrNotConfigured      = errors.New("appsumo licensing is not configured")
	ErrLicenseDeactivated = errors.New("this AppSumo license has been deactivated")
	ErrAlreadyLinked      = errors.New("this AppSumo license is already linked to an organization")
	ErrOrgHasLicense      = errors.New("this organization already has an AppSumo license")
	ErrNotBound           = errors.New("this license is not attached to an organization")
	ErrOrgNotFound        = errors.New("no organization has that ID")
	ErrTierUnknown        = errors.New("this AppSumo license's tier is not known yet; try again in a minute")
	ErrRazorpayCancel     = errors.New("could not cancel this organization's unpaid Razorpay checkout; try again")
)

// BlockedError lists why an org cannot take an AppSumo license (existing Razorpay billing).
type BlockedError struct{ Reasons []string }

func (e *BlockedError) Error() string { return strings.Join(e.Reasons, " ") }

// Config comes from the environment (Cloud only).
type Config struct {
	PrivateKeys  []string // APPSUMO_PRIVATE_KEY, then APPSUMO_PRIVATE_KEY_PREVIOUS
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

func ConfigFromEnv() Config {
	return Config{
		PrivateKeys:  []string{strings.TrimSpace(os.Getenv("APPSUMO_PRIVATE_KEY")), strings.TrimSpace(os.Getenv("APPSUMO_PRIVATE_KEY_PREVIOUS"))},
		ClientID:     strings.TrimSpace(os.Getenv("APPSUMO_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("APPSUMO_CLIENT_SECRET")),
		RedirectURI:  strings.TrimSpace(os.Getenv("APPSUMO_REDIRECT_URI")),
	}
}

func (c Config) HasSigningKey() bool {
	for _, k := range c.PrivateKeys {
		if k != "" {
			return true
		}
	}
	return false
}

func (c Config) apiKey() string {
	if len(c.PrivateKeys) > 0 {
		return c.PrivateKeys[0]
	}
	return ""
}

func (c Config) HasOAuth() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.RedirectURI != ""
}

// Network is the subset of network/appsumo.Client the service uses (stubbed in tests).
type Network interface {
	ExchangeCode(ctx context.Context, creds networkappsumo.OAuthCredentials, code string) (networkappsumo.TokenResponse, error)
	FetchOAuthLicense(ctx context.Context, accessToken string) (networkappsumo.OAuthLicense, error)
	GetLicense(ctx context.Context, apiKey, licenseKey string) (networkappsumo.License, error)
}

// RazorpayCanceller cancels an unpaid Razorpay subscription immediately.
type RazorpayCanceller func(ctx context.Context, razorpaySubscriptionID string) error

type Service struct {
	db             *sql.DB
	store          *storageappsumo.Store
	net            Network
	cfg            Config
	audit          *auditlog.Recorder
	cancelRazorpay RazorpayCanceller
	now            func() time.Time
}

func NewService(db *sql.DB, net Network, cfg Config, audit *auditlog.Recorder, cancel RazorpayCanceller) *Service {
	return &Service{
		db:             db,
		store:          storageappsumo.NewStore(db),
		net:            net,
		cfg:            cfg,
		audit:          audit,
		cancelRazorpay: cancel,
		now:            func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) Config() Config { return s.cfg }

// ---------------------------------------------------------------- webhook

// WebhookEvent is the parsed body of an AppSumo licensing webhook.
type WebhookEvent struct {
	LicenseKey       string `json:"license_key"`
	PrevLicenseKey   string `json:"prev_license_key"`
	ParentLicenseKey string `json:"parent_license_key"`
	Event            string `json:"event"`
	LicenseStatus    string `json:"license_status"`
	EventTimestamp   int64  `json:"event_timestamp"`
	CreatedAt        int64  `json:"created_at"`
	Tier             *int   `json:"tier"`
	Test             bool   `json:"test"`
}

func ParseWebhook(body []byte) (WebhookEvent, error) {
	var ev WebhookEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		return WebhookEvent{}, fmt.Errorf("parse appsumo webhook: %w", err)
	}
	ev.LicenseKey = strings.TrimSpace(ev.LicenseKey)
	ev.Event = strings.ToLower(strings.TrimSpace(ev.Event))
	if ev.LicenseKey == "" || ev.Event == "" {
		return WebhookEvent{}, fmt.Errorf("parse appsumo webhook: license_key and event are required")
	}
	return ev, nil
}

// Webhook outcomes (also stored in appsumo_webhook_events.outcome).
const (
	OutcomeApplied      = "applied"
	OutcomeDuplicate    = "duplicate"
	OutcomeStale        = "stale"
	OutcomeTest         = "test"
	OutcomeAddonIgnored = "addon_ignored"
	OutcomeError        = "error"
)

func eventRankAndStatus(event string) (int, string, bool) {
	switch event {
	case "purchase":
		return storageappsumo.RankPurchase, "inactive", true
	case "activate", "upgrade", "downgrade":
		return storageappsumo.RankActivate, "active", true
	case "deactivate":
		return storageappsumo.RankDeactivate, "deactivated", true
	}
	return 0, "", false
}

func nullInt(p *int) sql.NullInt64 {
	if p == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*p), Valid: true}
}

func nullStr(v string) sql.NullString {
	v = strings.TrimSpace(v)
	return sql.NullString{String: v, Valid: v != ""}
}

// HandleEvent applies one verified webhook in a single transaction (ledger, license row, any org plan
// change). It returns the outcome to log; err is non-nil only for our own failures (answer 5xx so
// AppSumo retries). Duplicates, stale and test events succeed.
func (s *Service) HandleEvent(ctx context.Context, ev WebhookEvent) (string, error) {
	createdAt := ev.CreatedAt
	if createdAt == 0 {
		createdAt = ev.EventTimestamp // created_at is documented; fall back only if missing
	}
	parsed, _ := json.Marshal(ev)
	ledger := storageappsumo.LedgerEvent{
		LicenseKey: ev.LicenseKey, Event: ev.Event, CreatedAtMs: createdAt, Tier: nullInt(ev.Tier),
		Test: ev.Test, ParentLicenseKey: nullStr(ev.ParentLicenseKey), Payload: parsed,
	}

	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return OutcomeError, err
	}
	defer func() { _ = tx.Rollback() }()

	inserted, err := storageappsumo.InsertLedgerTx(ctx, tx, ledger, OutcomeApplied)
	if err != nil {
		return OutcomeError, err
	}
	if !inserted {
		if err := s.recordGenericWebhookAuditTx(ctx, tx, ev, OutcomeDuplicate); err != nil {
			return OutcomeError, err
		}
		return OutcomeDuplicate, tx.Commit()
	}

	outcome, audited, err := s.applyEventTx(ctx, tx, ev, createdAt)
	if err != nil {
		return OutcomeError, err
	}
	if err := storageappsumo.SetLedgerOutcomeTx(ctx, tx, ledger, outcome); err != nil {
		return OutcomeError, err
	}
	// Exactly one audit row per webhook: the domain row (tier change / deactivate) when the event moved
	// an org, otherwise a generic row. Written in this transaction, so it commits with the change.
	if !audited {
		if err := s.recordGenericWebhookAuditTx(ctx, tx, ev, outcome); err != nil {
			return OutcomeError, err
		}
	}
	if err := tx.Commit(); err != nil {
		return OutcomeError, fmt.Errorf("commit appsumo webhook: %w", err)
	}
	return outcome, nil
}

func (s *Service) applyEventTx(ctx context.Context, tx *sql.Tx, ev WebhookEvent, createdAt int64) (string, bool, error) {
	if ev.Test {
		return OutcomeTest, false, nil // verified upstream; never touch real accounts
	}
	if ev.ParentLicenseKey != "" || ev.Event == "migrate" {
		return OutcomeAddonIgnored, false, nil // add-on events: no add-ons are configured
	}
	rank, status, known := eventRankAndStatus(ev.Event)
	if !known {
		log.Printf("[ERROR] [AppSumo] unknown webhook event %q for license %s; recorded only", ev.Event, ev.LicenseKey)
		return OutcomeError, false, nil
	}
	if ev.Event != "deactivate" {
		if ev.Tier == nil {
			return OutcomeError, false, fmt.Errorf("appsumo %s event without tier", ev.Event)
		}
		if _, err := license.TierPlan(*ev.Tier); err != nil {
			return OutcomeError, false, err // 5xx: AppSumo retries while we fix the mapping
		}
	}

	// The new key's binding before this event: an upgraded key the buyer already redeemed keeps its org.
	before, err := storageappsumo.LockByKeyTx(ctx, tx, ev.LicenseKey)
	if err != nil && !errors.Is(err, storageappsumo.ErrLicenseNotFound) {
		return OutcomeError, false, err
	}
	newKeyWasBound := err == nil && before.IsBound()

	applied, err := storageappsumo.ApplyLicenseEventTx(ctx, tx, storageappsumo.LicenseEvent{
		LicenseKey: ev.LicenseKey, Event: ev.Event, Status: status, Tier: nullInt(ev.Tier),
		PrevLicenseKey: nullStr(ev.PrevLicenseKey), CreatedAtMs: createdAt, Rank: rank, Test: ev.Test,
	})
	if err != nil {
		return OutcomeError, false, err
	}
	if !applied {
		return OutcomeStale, false, nil
	}

	// A new tier on a key that already holds an org (it was redeemed before its upgrade webhook arrived, or
	// AppSumo re-sent the tier): the org follows the key's tier.
	if newKeyWasBound && ev.Event != "deactivate" && ev.Tier != nil {
		return s.syncBoundTierTx(ctx, tx, ev, before.OrgID.Int64, createdAt)
	}

	switch ev.Event {
	case "upgrade", "downgrade":
		if ev.PrevLicenseKey == "" {
			return OutcomeApplied, false, nil
		}
		prev, err := storageappsumo.LockByKeyTx(ctx, tx, ev.PrevLicenseKey)
		if errors.Is(err, storageappsumo.ErrLicenseNotFound) {
			return OutcomeApplied, false, nil // prev never seen (e.g. QA fixtures): no org to move
		}
		if err != nil {
			return OutcomeError, false, err
		}
		if !prev.IsBound() {
			return s.restoreReleasedOrgTx(ctx, tx, ev, prev, createdAt)
		}
		orgID := prev.OrgID.Int64
		if err := storageappsumo.SupersedeTx(ctx, tx, ev.PrevLicenseKey, ev.LicenseKey); err != nil {
			return OutcomeError, false, err
		}
		plan, _ := license.TierPlan(*ev.Tier)
		if err := s.changePlanTx(ctx, tx, orgID, plan, "appsumo_tier_changed",
			fmt.Sprintf("appsumo-tier:%s:%d", ev.LicenseKey, createdAt), 0); err != nil {
			return OutcomeError, false, err
		}
		if err := s.recordWebhookAuditTx(ctx, tx, orgID, auditlog.ActionAppSumoTierChange, ev.LicenseKey, auditlog.Details(
			"event", ev.Event, "outcome", OutcomeApplied, "test", ev.Test, "plan_code", plan.String(), "tier", *ev.Tier,
			"prev_license", KeyRef(ev.PrevLicenseKey))); err != nil {
			return OutcomeError, false, err
		}
		return OutcomeApplied, true, nil
	case "deactivate":
		after, err := storageappsumo.LockByKeyTx(ctx, tx, ev.LicenseKey)
		if err != nil {
			return OutcomeError, false, err
		}
		// Only the key that currently holds an org moves it to Free; superseded or unclaimed keys never do.
		if !after.OrgID.Valid || after.SupersededBy.Valid {
			return OutcomeApplied, false, nil
		}
		orgID := after.OrgID.Int64
		if err := s.leaveAppSumoTx(ctx, tx, orgID, "appsumo_deactivated",
			fmt.Sprintf("appsumo-deactivate:%s:%d", ev.LicenseKey, createdAt), 0); err != nil {
			return OutcomeError, false, err
		}
		if err := storageappsumo.ReleaseTx(ctx, tx, ev.LicenseKey); err != nil {
			return OutcomeError, false, err
		}
		if err := s.recordWebhookAuditTx(ctx, tx, orgID, auditlog.ActionAppSumoLicenseDeactivate, ev.LicenseKey, auditlog.Details(
			"event", ev.Event, "outcome", OutcomeApplied, "test", ev.Test, "plan_code", license.PlanFree30K.String())); err != nil {
			return OutcomeError, false, err
		}
		return OutcomeApplied, true, nil
	}
	return OutcomeApplied, false, nil
}

// syncBoundTierTx moves the org held by an already-bound key to the plan of the key's (new) tier.
func (s *Service) syncBoundTierTx(ctx context.Context, tx *sql.Tx, ev WebhookEvent, orgID, createdAt int64) (string, bool, error) {
	plan, err := license.TierPlan(*ev.Tier)
	if err != nil {
		return OutcomeError, false, err
	}
	current, err := storagelicense.EnsureAndLockOrgBillingStateTx(ctx, tx, orgID)
	if err != nil {
		return OutcomeError, false, err
	}
	if current == plan.String() {
		return OutcomeApplied, false, nil
	}
	if err := s.changePlanTx(ctx, tx, orgID, plan, "appsumo_tier_changed",
		fmt.Sprintf("appsumo-tier:%s:%d", ev.LicenseKey, createdAt), 0); err != nil {
		return OutcomeError, false, err
	}
	if err := s.recordWebhookAuditTx(ctx, tx, orgID, auditlog.ActionAppSumoTierChange, ev.LicenseKey, auditlog.Details(
		"event", ev.Event, "outcome", OutcomeApplied, "test", ev.Test, "plan_code", plan.String(), "tier", *ev.Tier)); err != nil {
		return OutcomeError, false, err
	}
	return OutcomeApplied, true, nil
}

// restoreReleasedOrgTx handles an upgrade/downgrade whose old key is no longer bound. When the old key's
// deactivate arrived first, it moved the org to Free; the org gets the new key on its new tier, unless it has
// since taken another license or a Razorpay plan, in which case the new key waits to be redeemed.
func (s *Service) restoreReleasedOrgTx(ctx context.Context, tx *sql.Tx, ev WebhookEvent, prev storageappsumo.License, createdAt int64) (string, bool, error) {
	if prev.Status != "deactivated" || prev.SupersededBy.Valid || !prev.ReleasedOrgID.Valid || !prev.ClaimedByUserID.Valid {
		return OutcomeApplied, false, nil
	}
	orgID := prev.ReleasedOrgID.Int64
	lic, err := storageappsumo.LockByKeyTx(ctx, tx, ev.LicenseKey)
	if err != nil {
		return OutcomeError, false, err
	}
	res, err := s.bindIntoOrgTx(ctx, tx, lic, orgID, prev.ClaimedByUserID.Int64)
	var blocked *BlockedError
	if errors.Is(err, ErrOrgHasLicense) || errors.As(err, &blocked) || errors.Is(err, ErrRazorpayCancel) {
		return OutcomeApplied, false, nil
	}
	if err != nil {
		return OutcomeError, false, err
	}
	if err := storageappsumo.MarkSupersededTx(ctx, tx, ev.PrevLicenseKey, ev.LicenseKey); err != nil {
		return OutcomeError, false, err
	}
	if err := s.recordWebhookAuditTx(ctx, tx, orgID, auditlog.ActionAppSumoTierChange, ev.LicenseKey, auditlog.Details(
		"event", ev.Event, "outcome", OutcomeApplied, "test", ev.Test, "plan_code", res.PlanCode.String(), "tier", res.Tier,
		"prev_license", KeyRef(ev.PrevLicenseKey), "restored_after_deactivate", true)); err != nil {
		return OutcomeError, false, err
	}
	return OutcomeApplied, true, nil
}

// leaveAppSumoTx moves an org that no longer holds a license to Free and removes the managed AI connector
// the claim gave it.
func (s *Service) leaveAppSumoTx(ctx context.Context, tx *sql.Tx, orgID int64, eventType, eventKey string, actorUserID int64) error {
	if err := s.changePlanTx(ctx, tx, orgID, license.PlanFree30K, eventType, eventKey, actorUserID); err != nil {
		return err
	}
	return storageappsumo.RemoveManagedConnectorsTx(ctx, tx, orgID, aidefault.ProviderName)
}

func (s *Service) changePlanTx(ctx context.Context, tx *sql.Tx, orgID int64, plan license.PlanType, eventType, eventKey string, actorUserID int64) error {
	return storagelicense.ApplyImmediatePlanChangeTx(ctx, tx, storagelicense.ImmediatePlanChange{
		OrgID:           orgID,
		PlanCode:        plan.String(),
		MonthlyLOCLimit: int64(plan.GetLimits().MonthlyLOCLimit),
		EventType:       eventType,
		EventKey:        eventKey,
		ActorUserID:     actorUserID,
		Payload:         map[string]interface{}{"source": "appsumo"},
		ClearTrial:      true,
	})
}

func (s *Service) recordWebhookAuditTx(ctx context.Context, tx *sql.Tx, orgID int64, action auditlog.Action, key string, details auditlog.Fields) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.RecordTx(ctx, tx, auditlog.Event{
		OrgID:         orgID,
		ActorKind:     auditlog.ActorKindWebhook,
		ActorCapacity: auditlog.ActorCapacitySystem,
		Action:        action,
		ResourceType:  "appsumo_license",
		ResourceID:    KeyRef(key),
		Details:       details,
		Source:        auditlog.SourceWebhook,
	})
}

// recordGenericWebhookAuditTx writes the audit row for a webhook that did not move an org (purchase,
// activate, test events, duplicates, a superseded key's deactivate, ...). It is filed under the org the
// license belongs to, following a superseded key to its replacement, so an owner sees both halves of an
// upgrade. Unbound licenses go to org 0 (super admins only).
func (s *Service) recordGenericWebhookAuditTx(ctx context.Context, tx *sql.Tx, ev WebhookEvent, outcome string) error {
	if s.audit == nil {
		return nil
	}
	details := auditlog.Details("event", ev.Event, "outcome", outcome, "test", ev.Test)
	if ev.Tier != nil {
		details["tier"] = *ev.Tier
	}
	if ev.PrevLicenseKey != "" {
		details["prev_license"] = KeyRef(ev.PrevLicenseKey)
	}
	orgID, err := webhookAuditOrgTx(ctx, tx, ev)
	if err != nil {
		return err
	}
	return s.recordWebhookAuditTx(ctx, tx, orgID, auditlog.ActionAppSumoWebhookApply, ev.LicenseKey, details)
}

func webhookAuditOrgTx(ctx context.Context, tx *sql.Tx, ev WebhookEvent) (int64, error) {
	if ev.Test {
		return 0, nil // AppSumo's fixed test keys belong to no customer
	}
	lic, err := storageappsumo.LockByKeyTx(ctx, tx, ev.LicenseKey)
	if errors.Is(err, storageappsumo.ErrLicenseNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if lic.OrgID.Valid {
		return lic.OrgID.Int64, nil
	}
	if lic.SupersededBy.Valid {
		next, err := storageappsumo.LockByKeyTx(ctx, tx, lic.SupersededBy.String)
		if errors.Is(err, storageappsumo.ErrLicenseNotFound) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if next.OrgID.Valid {
			return next.OrgID.Int64, nil
		}
	}
	return 0, nil
}

// ---------------------------------------------------------------- redemption

type RedemptionResult struct {
	Token            string // set when the license can be claimed
	AlreadyLinkedOrg int64  // set when the license is already bound to an org
	LicenseKey       string // never sent to the browser
}

// StartRedemption runs in the OAuth callback: exchange the code, read the license, make sure we have its
// row (the activate webhook may still be retrying), and issue a short-lived redemption token.
func (s *Service) StartRedemption(ctx context.Context, code string) (RedemptionResult, error) {
	if !s.cfg.HasOAuth() {
		return RedemptionResult{}, ErrNotConfigured
	}
	tok, err := s.net.ExchangeCode(ctx, networkappsumo.OAuthCredentials{
		ClientID: s.cfg.ClientID, ClientSecret: s.cfg.ClientSecret, RedirectURI: s.cfg.RedirectURI,
	}, code)
	if err != nil {
		return RedemptionResult{}, err
	}
	oauthLic, err := s.net.FetchOAuthLicense(ctx, tok.AccessToken)
	if err != nil {
		return RedemptionResult{}, err
	}
	key := strings.TrimSpace(oauthLic.LicenseKey)
	status := strings.ToLower(strings.TrimSpace(oauthLic.Status))
	if status == "deactivated" {
		return RedemptionResult{}, ErrLicenseDeactivated
	}
	if status != "active" && status != "inactive" {
		return RedemptionResult{}, fmt.Errorf("appsumo license has unexpected status %q", oauthLic.Status)
	}

	row, err := s.store.GetByKey(ctx, key)
	if err != nil && !errors.Is(err, storageappsumo.ErrLicenseNotFound) {
		return RedemptionResult{}, err
	}
	haveRow := err == nil
	if !haveRow || !row.Tier.Valid || !row.ChangePlanURL.Valid {
		if s.cfg.apiKey() == "" {
			if !haveRow || !row.Tier.Valid {
				return RedemptionResult{}, ErrNotConfigured
			}
		} else {
			apiLic, err := s.net.GetLicense(ctx, s.cfg.apiKey(), key)
			if err != nil {
				if !haveRow || !row.Tier.Valid {
					return RedemptionResult{}, err
				}
				log.Printf("[WARN] [AppSumo] licensing API lookup failed for a known license; continuing: %v", err)
			} else {
				if strings.EqualFold(apiLic.Status, "deactivated") {
					return RedemptionResult{}, ErrLicenseDeactivated
				}
				tier := sql.NullInt64{}
				if apiLic.Tier > 0 {
					tier = sql.NullInt64{Int64: int64(apiLic.Tier), Valid: true}
				}
				apiStatus := strings.ToLower(strings.TrimSpace(apiLic.Status))
				if apiStatus == "" {
					apiStatus = status
				}
				tx, err := s.store.BeginTx(ctx)
				if err != nil {
					return RedemptionResult{}, err
				}
				if err := storageappsumo.UpsertFromOAuthTx(ctx, tx, key, apiStatus, tier, nullStr(apiLic.LicenseChangePlanURL), apiLic.UpdatedAtMs()); err != nil {
					_ = tx.Rollback()
					return RedemptionResult{}, err
				}
				if err := tx.Commit(); err != nil {
					return RedemptionResult{}, err
				}
			}
		}
		if row, err = s.store.GetByKey(ctx, key); err != nil {
			return RedemptionResult{}, err
		}
	}
	if row.Status == "deactivated" {
		return RedemptionResult{}, ErrLicenseDeactivated
	}
	if !row.Tier.Valid {
		return RedemptionResult{}, ErrTierUnknown
	}
	if row.IsBound() {
		return RedemptionResult{AlreadyLinkedOrg: row.OrgID.Int64, LicenseKey: key}, nil
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return RedemptionResult{}, fmt.Errorf("generate redemption token: %w", err)
	}
	token := hex.EncodeToString(raw)
	if err := s.store.CreateRedemption(ctx, hashToken(token), key, s.now().Add(RedemptionTTL)); err != nil {
		return RedemptionResult{}, err
	}
	return RedemptionResult{Token: token, LicenseKey: key}, nil
}

// TokenHash is the form of a redemption token that is stored, and set in the browser-binding cookie.
func TokenHash(token string) string { return hashToken(token) }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// RedemptionInfo is what the redeem page shows before claiming.
type RedemptionInfo struct {
	Tier            int
	PlanCode        license.PlanType
	MonthlyLOCLimit int
	ManagedLOC      int64
}

func (s *Service) LookupRedemption(ctx context.Context, token string) (RedemptionInfo, error) {
	key, err := s.store.PeekRedemption(ctx, hashToken(token), s.now())
	if err != nil {
		return RedemptionInfo{}, err
	}
	row, err := s.store.GetByKey(ctx, key)
	if err != nil {
		return RedemptionInfo{}, err
	}
	if row.Status == "deactivated" {
		return RedemptionInfo{}, ErrLicenseDeactivated
	}
	if row.IsBound() || row.SupersededBy.Valid {
		return RedemptionInfo{}, ErrAlreadyLinked
	}
	if !row.Tier.Valid {
		return RedemptionInfo{}, ErrTierUnknown
	}
	plan, err := license.TierPlan(int(row.Tier.Int64))
	if err != nil {
		return RedemptionInfo{}, ErrTierUnknown
	}
	return RedemptionInfo{Tier: int(row.Tier.Int64), PlanCode: plan, MonthlyLOCLimit: plan.GetLimits().MonthlyLOCLimit, ManagedLOC: license.AppSumoManagedLOCAllowance}, nil
}

// ---------------------------------------------------------------- claim

type ClaimInput struct {
	UserID int64
	OrgID  int64
	Token  string
	// RecordAuditTx writes the claim's audit row inside the claim transaction (fail-closed).
	RecordAuditTx func(tx *sql.Tx, details auditlog.Fields, licenseKey string) error
}

type ClaimResult struct {
	PlanCode        license.PlanType
	Tier            int
	MonthlyLOCLimit int
	CancelledUnpaid int
}

// Claim binds the redeemed license to an org the user owns and moves the org onto the tier, in one
// transaction. The caller has already checked the user is an owner of OrgID.
func (s *Service) Claim(ctx context.Context, in ClaimInput) (ClaimResult, error) {
	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return ClaimResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	key, err := storageappsumo.ConsumeRedemptionTx(ctx, tx, hashToken(in.Token), in.UserID, s.now())
	if err != nil {
		return ClaimResult{}, err
	}
	lic, err := storageappsumo.LockByKeyTx(ctx, tx, key)
	if err != nil {
		return ClaimResult{}, err
	}
	switch {
	case lic.Status == "deactivated":
		return ClaimResult{}, ErrLicenseDeactivated
	case lic.OrgID.Valid || lic.SupersededBy.Valid:
		return ClaimResult{}, ErrAlreadyLinked
	case !lic.Tier.Valid:
		return ClaimResult{}, ErrTierUnknown
	}
	res, err := s.bindIntoOrgTx(ctx, tx, lic, in.OrgID, in.UserID)
	if err != nil {
		return ClaimResult{}, err
	}
	if in.RecordAuditTx != nil {
		if err := in.RecordAuditTx(tx, auditlog.Details("plan_code", res.PlanCode.String(), "tier", res.Tier,
			"cancelled_unpaid_checkouts", res.CancelledUnpaid), key); err != nil {
			return ClaimResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ClaimResult{}, fmt.Errorf("commit appsumo claim: %w", err)
	}
	return res, nil
}

// bindIntoOrgTx attaches an unbound, locked license to orgID and moves the org onto its tier. Shared by
// Claim and the super-admin rebind.
func (s *Service) bindIntoOrgTx(ctx context.Context, tx *sql.Tx, lic storageappsumo.License, orgID, userID int64) (ClaimResult, error) {
	key := lic.LicenseKey
	in := struct{ OrgID, UserID int64 }{orgID, userID}
	plan, err := license.TierPlan(int(lic.Tier.Int64))
	if err != nil {
		return ClaimResult{}, ErrTierUnknown
	}

	currentPlan, err := storagelicense.EnsureAndLockOrgBillingStateTx(ctx, tx, in.OrgID)
	if err != nil {
		return ClaimResult{}, err
	}
	if license.PlanType(currentPlan).IsAppSumo() {
		return ClaimResult{}, ErrOrgHasLicense
	}
	if _, err := storageappsumo.GetBoundByOrg(ctx, tx, in.OrgID); err == nil {
		return ClaimResult{}, ErrOrgHasLicense
	} else if !errors.Is(err, storageappsumo.ErrLicenseNotFound) {
		return ClaimResult{}, err
	}

	blocking, unpaid, err := storageappsumo.OrgRazorpayStateTx(ctx, tx, in.OrgID)
	if err != nil {
		return ClaimResult{}, err
	}
	if len(blocking) > 0 {
		return ClaimResult{}, &BlockedError{Reasons: blocking}
	}
	for _, sub := range unpaid {
		if s.cancelRazorpay == nil {
			return ClaimResult{}, ErrRazorpayCancel
		}
		if err := s.cancelRazorpay(ctx, sub.RazorpaySubscriptionID); err != nil {
			log.Printf("[WARN] [AppSumo] cancelling unpaid Razorpay checkout %s for org %d failed: %v", sub.RazorpaySubscriptionID, in.OrgID, err)
			return ClaimResult{}, ErrRazorpayCancel
		}
		if err := storageappsumo.MarkSubscriptionCancelledTx(ctx, tx, sub.ID); err != nil {
			return ClaimResult{}, err
		}
	}

	if err := storageappsumo.BindTx(ctx, tx, key, in.OrgID, in.UserID); err != nil {
		return ClaimResult{}, err
	}
	if err := s.changePlanTx(ctx, tx, in.OrgID, plan, "appsumo_claimed", "appsumo-claim:"+key, in.UserID); err != nil {
		return ClaimResult{}, err
	}
	// The one-time free allowance on our model, and the managed connector that serves it.
	if err := storageappsumo.InitManagedAllowanceTx(ctx, tx, in.OrgID, license.AppSumoManagedLOCAllowance); err != nil {
		return ClaimResult{}, err
	}
	if err := storageaiconnectors.EnsureManagedConnector(tx, in.OrgID, aidefault.ProviderName, "leader"); err != nil {
		return ClaimResult{}, err
	}
	return ClaimResult{PlanCode: plan, Tier: int(lic.Tier.Int64), MonthlyLOCLimit: plan.GetLimits().MonthlyLOCLimit, CancelledUnpaid: len(unpaid)}, nil
}

// ---------------------------------------------------------------- org view

type OrgLicenseView struct {
	Linked             bool
	Tier               int
	PlanCode           license.PlanType
	Status             string
	ChangePlanURL      string
	ManagedAllowance   int64
	ManagedRemaining   int64
	ManagedAllowanceOn bool
}

func (s *Service) OrgLicense(ctx context.Context, orgID int64) (OrgLicenseView, error) {
	view := OrgLicenseView{}
	lic, err := s.store.GetBoundByOrg(ctx, orgID)
	if err != nil && !errors.Is(err, storageappsumo.ErrLicenseNotFound) {
		return view, err
	}
	if err == nil {
		view.Linked = true
		view.Status = lic.Status
		view.ChangePlanURL = lic.ChangePlanURL.String
		if lic.Tier.Valid {
			view.Tier = int(lic.Tier.Int64)
			view.PlanCode, _ = license.TierPlan(view.Tier)
		}
	}
	allowance, remaining, granted, err := ManagedAllowanceRemaining(ctx, s.db, orgID)
	if err != nil {
		return view, err
	}
	view.ManagedAllowanceOn, view.ManagedAllowance, view.ManagedRemaining = granted, allowance, remaining
	return view, nil
}

// ManagedAllowanceRemaining reports the org's one-time allowance on our model and what is left of it.
func ManagedAllowanceRemaining(ctx context.Context, db *sql.DB, orgID int64) (allowance, remaining int64, granted bool, err error) {
	a, used, err := storageappsumo.ManagedAllowance(ctx, db, orgID)
	if err != nil || !a.Valid {
		return 0, 0, false, err
	}
	remaining = a.Int64 - used
	if remaining < 0 {
		remaining = 0
	}
	return a.Int64, remaining, true, nil
}

// ---------------------------------------------------------------- super-admin support actions

// AdminAuditTx writes an admin action's audit row inside its transaction (fail-closed). orgID is the
// org the action affected (0 when none).
type AdminAuditTx func(tx *sql.Tx, orgID int64, details auditlog.Fields) error

func (s *Service) ListLicenses(ctx context.Context, limit, offset int) ([]storageappsumo.AdminLicenseRow, int64, error) {
	rows, err := s.store.ListLicenses(ctx, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.store.CountLicenses(ctx)
	return rows, total, err
}

// AdminUnbind detaches a license from its org and moves that org to Free (for example when the org was
// deactivated, or support needs to move a license). The license itself stays valid and claimable.
func (s *Service) AdminUnbind(ctx context.Context, key string, actorUserID int64, audit AdminAuditTx) error {
	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	lic, err := storageappsumo.LockByKeyTx(ctx, tx, key)
	if err != nil {
		return err
	}
	if !lic.IsBound() {
		return ErrNotBound
	}
	orgID := lic.OrgID.Int64
	if err := s.leaveAppSumoTx(ctx, tx, orgID, "appsumo_admin_unbound",
		fmt.Sprintf("appsumo-admin-unbind:%s:%d", key, s.now().UnixMilli()), actorUserID); err != nil {
		return err
	}
	if err := storageappsumo.UnbindTx(ctx, tx, key); err != nil {
		return err
	}
	if audit != nil {
		if err := audit(tx, orgID, auditlog.Details("plan_code", license.PlanFree30K.String())); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AdminRebind attaches a license to newOrgID, first moving its current org (if any) to Free. The new org
// goes through the same checks as a claim (no existing license, no blocking Razorpay billing).
func (s *Service) AdminRebind(ctx context.Context, key string, newOrgID, actorUserID int64, audit AdminAuditTx) (ClaimResult, error) {
	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return ClaimResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	lic, err := storageappsumo.LockByKeyTx(ctx, tx, key)
	if err != nil {
		return ClaimResult{}, err
	}
	if lic.Status == "deactivated" || lic.SupersededBy.Valid {
		return ClaimResult{}, ErrLicenseDeactivated
	}
	if !lic.Tier.Valid {
		return ClaimResult{}, ErrTierUnknown
	}
	// The admin types the org ID by hand, so a wrong one is an expected input, not a server error.
	exists, err := storageappsumo.OrgExistsTx(ctx, tx, newOrgID)
	if err != nil {
		return ClaimResult{}, err
	}
	if !exists {
		return ClaimResult{}, ErrOrgNotFound
	}
	if lic.OrgID.Valid {
		if lic.OrgID.Int64 == newOrgID {
			return ClaimResult{}, ErrAlreadyLinked
		}
		if err := s.leaveAppSumoTx(ctx, tx, lic.OrgID.Int64, "appsumo_admin_unbound",
			fmt.Sprintf("appsumo-admin-rebind-from:%s:%d", key, s.now().UnixMilli()), actorUserID); err != nil {
			return ClaimResult{}, err
		}
		if err := storageappsumo.UnbindTx(ctx, tx, key); err != nil {
			return ClaimResult{}, err
		}
		lic.OrgID = sql.NullInt64{}
	}
	res, err := s.bindIntoOrgTx(ctx, tx, lic, newOrgID, actorUserID)
	if err != nil {
		return ClaimResult{}, err
	}
	if audit != nil {
		if err := audit(tx, newOrgID, auditlog.Details("plan_code", res.PlanCode.String(), "tier", res.Tier)); err != nil {
			return ClaimResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ClaimResult{}, err
	}
	return res, nil
}

// AdminSetTier corrects a license's tier; a bound org moves to the matching plan in the same transaction.
func (s *Service) AdminSetTier(ctx context.Context, key string, tier int, actorUserID int64, audit AdminAuditTx) error {
	plan, err := license.TierPlan(tier)
	if err != nil {
		return err
	}
	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	lic, err := storageappsumo.LockByKeyTx(ctx, tx, key)
	if err != nil {
		return err
	}
	if err := storageappsumo.SetTierTx(ctx, tx, key, tier); err != nil {
		return err
	}
	var orgID int64
	if lic.IsBound() {
		orgID = lic.OrgID.Int64
		if err := s.changePlanTx(ctx, tx, orgID, plan, "appsumo_admin_tier_set",
			fmt.Sprintf("appsumo-admin-tier:%s:%d", key, s.now().UnixMilli()), actorUserID); err != nil {
			return err
		}
	}
	if audit != nil {
		if err := audit(tx, orgID, auditlog.Details("tier", tier, "plan_code", plan.String())); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// KeyRef is the short, non-secret reference to a license key used in audit rows and logs.
func KeyRef(key string) string {
	key = strings.TrimSpace(key)
	if len(key) <= 8 {
		return key
	}
	return "…" + key[len(key)-8:]
}
