package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	_ "github.com/lib/pq"

	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	appsumosvc "github.com/livereview/internal/license/appsumo"
	networkappsumo "github.com/livereview/network/appsumo"
	"github.com/livereview/pkg/models"
)

func appSumoTestHandlers(db *sql.DB, cfg appsumosvc.Config) *appSumoHandlers {
	return &appSumoHandlers{svc: appsumosvc.NewService(db, nil, cfg, auditlog.NewRecorder(db), nil)}
}

func appSumoSign(key, ts, body string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(ts + body))
	return hex.EncodeToString(mac.Sum(nil))
}

func callWebhook(h *appSumoHandlers, body, ts, sig string) *httptest.ResponseRecorder {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/appsumo", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ts != "" {
		req.Header.Set("X-Appsumo-Timestamp", ts)
	}
	if sig != "" {
		req.Header.Set("X-Appsumo-Signature", sig)
	}
	rec := httptest.NewRecorder()
	_ = h.Webhook(e.NewContext(req, rec))
	return rec
}

func TestAppSumoWebhookNotConfiguredReturns503(t *testing.T) {
	h := appSumoTestHandlers(nil, appsumosvc.Config{})
	if rec := callWebhook(h, `{}`, "1", "00"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestAppSumoWebhookBadOrStaleSignatureReturns401(t *testing.T) {
	h := appSumoTestHandlers(nil, appsumosvc.Config{PrivateKeys: []string{"key"}})
	body := `{"license_key":"00000000-aaaa-1111-bbbb-abcdef012345","event":"activate","created_at":1,"tier":1}`
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if rec := callWebhook(h, body, now, appSumoSign("wrong", now, body)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature: status = %d, want 401", rec.Code)
	}
	stale := strconv.FormatInt(time.Now().Add(-10*time.Minute).UnixMilli(), 10)
	if rec := callWebhook(h, body, stale, appSumoSign("key", stale, body)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("stale timestamp: status = %d, want 401", rec.Code)
	}
	if rec := callWebhook(h, body, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing headers: status = %d, want 401", rec.Code)
	}
}

func TestAppSumoWebhookOversizedBodyRejected(t *testing.T) {
	h := appSumoTestHandlers(nil, appsumosvc.Config{PrivateKeys: []string{"key"}})
	body := strings.Repeat("a", appSumoWebhookMaxBody+10)
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if rec := callWebhook(h, body, now, appSumoSign("key", now, body)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

// Anyone can send a request that fails the signature check, so the delivery log keeps only the start of it.
func TestAppSumoWebhookUnverifiedBodyIsCutInDeliveryLog(t *testing.T) {
	db, err := sql.Open("postgres", testDatabaseURL())
	if err != nil || db.Ping() != nil {
		t.Skip("db not reachable")
	}
	t.Cleanup(func() { _ = db.Close() })
	var reg sql.NullString
	if err := db.QueryRow(`SELECT to_regclass('public.appsumo_deliveries')::text`).Scan(&reg); err != nil || !reg.Valid {
		t.Skip("appsumo migrations not applied")
	}
	h := appSumoTestHandlers(db, appsumosvc.Config{PrivateKeys: []string{"key"}})
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	marker := uuid.NewString()
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM appsumo_deliveries WHERE raw_body LIKE $1`, marker+"%") })
	logged := func(status int) (kept, sent int) {
		t.Helper()
		if err := db.QueryRow(`SELECT octet_length(raw_body), (details->>'body_bytes')::int FROM appsumo_deliveries
			WHERE raw_body LIKE $1 AND http_status = $2`, marker+"%", status).Scan(&kept, &sent); err != nil {
			t.Fatalf("read delivery %d: %v", status, err)
		}
		return kept, sent
	}

	body := marker + strings.Repeat("a", 10000)
	if rec := callWebhook(h, body, now, appSumoSign("wrong", now, body)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	if kept, sent := logged(http.StatusUnauthorized); kept != 2048 || sent != len(body) {
		t.Fatalf("bad signature: kept %d of %d", kept, sent)
	}
	huge := marker + strings.Repeat("a", appSumoWebhookMaxBody)
	if rec := callWebhook(h, huge, now, "00"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
	if kept, _ := logged(http.StatusRequestEntityTooLarge); kept != 2048 {
		t.Fatalf("too large: kept %d", kept)
	}
	// A signed request stays whole, even when its payload is then rejected.
	signed := marker + strings.Repeat("b", 5000)
	if rec := callWebhook(h, signed, now, appSumoSign("key", now, signed)); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if kept, _ := logged(http.StatusBadRequest); kept != len(signed) {
		t.Fatalf("signed: kept %d of %d", kept, len(signed))
	}
}

// A signed test webhook (sent when the URL is saved in the portal) must get 200 {"success":true}.
func TestAppSumoWebhookSignedTestEventReturns200(t *testing.T) {
	db, err := sql.Open("postgres", testDatabaseURL())
	if err != nil || db.Ping() != nil {
		t.Skip("db not reachable")
	}
	defer db.Close()
	var reg sql.NullString
	if err := db.QueryRow(`SELECT to_regclass('public.appsumo_webhook_events')::text`).Scan(&reg); err != nil || !reg.Valid {
		t.Skip("appsumo migrations not applied")
	}
	key := "00000000-aaaa-1111-bbbb-" + strconv.FormatInt(time.Now().UnixNano()%1_000_000_000_000, 10)
	for len(key) < 36 {
		key += "0"
	}
	defer db.Exec(`DELETE FROM appsumo_webhook_events WHERE license_key = $1`, key)
	h := appSumoTestHandlers(db, appsumosvc.Config{PrivateKeys: []string{"key"}})
	body := `{"license_key":"` + key + `","event":"activate","created_at":1,"tier":1,"test":true}`
	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	rec := callWebhook(h, body, now, appSumoSign("key", now, body))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"success":true`) {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestAppSumoOAuthCallbackWithoutCodeReturns200(t *testing.T) {
	h := appSumoTestHandlers(nil, appsumosvc.Config{})
	e := echo.New()
	rec := httptest.NewRecorder()
	_ = h.OAuthCallback(e.NewContext(httptest.NewRequest(http.MethodGet, "/api/v1/appsumo/oauth/callback", nil), rec))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (AppSumo URL validation)", rec.Code)
	}
	rec = httptest.NewRecorder()
	_ = h.OAuthCallback(e.NewContext(httptest.NewRequest(http.MethodGet, "/api/v1/appsumo/oauth/callback?code=abc", nil), rec))
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "error=not_configured") {
		t.Fatalf("unconfigured callback: status = %d location = %q", rec.Code, rec.Header().Get("Location"))
	}
}

// fakeAppSumoNet answers the OAuth exchange for one license.
type fakeAppSumoNet struct{ key string }

func (f fakeAppSumoNet) ExchangeCode(context.Context, networkappsumo.OAuthCredentials, string) (networkappsumo.TokenResponse, error) {
	return networkappsumo.TokenResponse{AccessToken: "a"}, nil
}

func (f fakeAppSumoNet) FetchOAuthLicense(context.Context, string) (networkappsumo.OAuthLicense, error) {
	return networkappsumo.OAuthLicense{LicenseKey: f.key, Status: "active"}, nil
}

func (f fakeAppSumoNet) GetLicense(context.Context, string, string) (networkappsumo.License, error) {
	return networkappsumo.License{Status: "active", Tier: 1}, nil
}

// The redeem page may activate without a click only in the browser that came through the OAuth callback.
func TestAppSumoLookupSameBrowser(t *testing.T) {
	db, err := sql.Open("postgres", testDatabaseURL())
	if err != nil || db.Ping() != nil {
		t.Skip("db not reachable")
	}
	t.Cleanup(func() { _ = db.Close() })
	var reg sql.NullString
	if err := db.QueryRow(`SELECT to_regclass('public.appsumo_redemptions')::text`).Scan(&reg); err != nil || !reg.Valid {
		t.Skip("appsumo migrations not applied")
	}
	key := uuid.NewString()
	t.Cleanup(func() {
		for _, table := range []string{"appsumo_redemptions", "appsumo_deliveries", "appsumo_webhook_events", "appsumo_licenses"} {
			_, _ = db.Exec(`DELETE FROM `+table+` WHERE license_key = $1`, key)
		}
	})
	cfg := appsumosvc.Config{PrivateKeys: []string{"key"}, ClientID: "id", ClientSecret: "secret", RedirectURI: "https://x/cb"}
	h := &appSumoHandlers{s: &Server{db: db}, svc: appsumosvc.NewService(db, fakeAppSumoNet{key: key}, cfg, auditlog.NewRecorder(db), nil)}
	e := echo.New()

	redirect := httptest.NewRecorder()
	_ = h.OAuthCallback(e.NewContext(httptest.NewRequest(http.MethodGet, "/api/v1/appsumo/oauth/callback?code=abc", nil), redirect))
	location := redirect.Header().Get("Location")
	_, query, _ := strings.Cut(location, "redeem?")
	values, err := url.ParseQuery(query)
	token := values.Get("token")
	if err != nil || token == "" {
		t.Fatalf("callback did not issue a token: %q", location)
	}
	cookies := redirect.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge != 1800 ||
		cookies[0].Value == token || cookies[0].Path != "/api/v1/appsumo/redemptions" {
		t.Fatalf("binding cookie wrong: %+v", cookies)
	}

	lookup := func(cookie *http.Cookie) bool {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/appsumo/redemptions/lookup", strings.NewReader(`{"token":"`+token+`"}`))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.Set(string(auth.UserContextKey), &models.User{ID: -1})
		_ = h.LookupRedemption(c)
		var body struct {
			SameBrowser *bool `json:"same_browser"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.SameBrowser == nil {
			t.Fatalf("lookup: status %d body %s", rec.Code, rec.Body.String())
		}
		return *body.SameBrowser
	}
	if !lookup(cookies[0]) {
		t.Fatal("same browser: want true")
	}
	if lookup(nil) {
		t.Fatal("no cookie (token sent in a link): want false")
	}
	if lookup(&http.Cookie{Name: cookies[0].Name, Value: appsumosvc.TokenHash("another token")}) {
		t.Fatal("cookie for another token: want false")
	}
}

func TestAppSumoRoutesNotRegisteredOnSelfHosted(t *testing.T) {
	s := &Server{echo: echo.New(), deploymentConfig: &DeploymentConfig{IsCloud: false}}
	v1 := s.echo.Group("/api/v1")
	s.registerAppSumoRoutes(v1, nil)
	for _, r := range s.echo.Routes() {
		if strings.Contains(r.Path, "appsumo") {
			t.Fatalf("self-hosted registered AppSumo route %s %s", r.Method, r.Path)
		}
	}
}
