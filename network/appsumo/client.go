// Package appsumo holds every outbound HTTP call to AppSumo (Cloud only): the OAuth code exchange, the
// OAuth license lookup, and the Licensing API. No database access belongs here. Tokens, codes and keys
// are never logged, and URLs that carry an access token are never included in errors.
package appsumo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultOAuthBaseURL     = "https://appsumo.com"
	defaultLicensingBaseURL = "https://api.licensing.appsumo.com"
	requestTimeout          = 10 * time.Second
	maxResponseBytes        = 1 << 20
)

// Client talks to AppSumo. The base URLs are fields so tests can point them at an httptest server.
type Client struct {
	HTTP             *http.Client
	OAuthBaseURL     string
	LicensingBaseURL string
}

func NewClient() *Client {
	return &Client{
		HTTP:             &http.Client{Timeout: requestTimeout},
		OAuthBaseURL:     defaultOAuthBaseURL,
		LicensingBaseURL: defaultLicensingBaseURL,
	}
}

type OAuthCredentials struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Error        string `json:"error"`
}

type OAuthLicense struct {
	LicenseKey string   `json:"license_key"`
	Status     string   `json:"status"`
	Scopes     []string `json:"scopes"`
}

type License struct {
	LicenseKey           string `json:"license_key"`
	Status               string `json:"status"`
	Tier                 int    `json:"tier"`
	LicenseChangePlanURL string `json:"license_change_plan_url"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
}

// UpdatedAtMs parses updated_at (ISO 8601) into Unix milliseconds; 0 when absent or unparseable.
func (l License) UpdatedAtMs() int64 {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, strings.TrimSpace(l.UpdatedAt)); err == nil {
			return t.UTC().UnixMilli()
		}
	}
	return 0
}

func (c *Client) do(req *http.Request, what string, out interface{}) error {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		// Never wrap err: *url.Error would print the request URL, which can carry the access token.
		return fmt.Errorf("appsumo %s: request failed", what)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("appsumo %s: read response: %w", what, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &StatusError{What: what, StatusCode: resp.StatusCode}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("appsumo %s: decode response: %w", what, err)
	}
	return nil
}

// StatusError is a non-2xx answer from AppSumo. The body is deliberately not kept.
type StatusError struct {
	What       string
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("appsumo %s: HTTP %d", e.What, e.StatusCode)
}

// ExchangeCode trades a single-use OAuth code for tokens (POST /openid/token/, form-encoded).
func (c *Client) ExchangeCode(ctx context.Context, creds OAuthCredentials, code string) (TokenResponse, error) {
	form := url.Values{}
	form.Set("client_id", creds.ClientID)
	form.Set("client_secret", creds.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", creds.RedirectURI)
	form.Set("grant_type", "authorization_code")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.OAuthBaseURL, "/")+"/openid/token/", strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, fmt.Errorf("appsumo token exchange: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out TokenResponse
	if err := c.do(req, "token exchange", &out); err != nil {
		return TokenResponse{}, err
	}
	if out.AccessToken == "" {
		return TokenResponse{}, fmt.Errorf("appsumo token exchange: no access token in response")
	}
	return out, nil
}

// FetchOAuthLicense reads the license the buyer just authorized (GET /openid/license_key/).
func (c *Client) FetchOAuthLicense(ctx context.Context, accessToken string) (OAuthLicense, error) {
	u := strings.TrimRight(c.OAuthBaseURL, "/") + "/openid/license_key/?access_token=" + url.QueryEscape(accessToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return OAuthLicense{}, fmt.Errorf("appsumo license lookup: build request failed")
	}
	req.Header.Set("Accept", "application/json")
	var out OAuthLicense
	if err := c.do(req, "license lookup", &out); err != nil {
		return OAuthLicense{}, err
	}
	if out.LicenseKey == "" {
		return OAuthLicense{}, fmt.Errorf("appsumo license lookup: no license key in response")
	}
	return out, nil
}

// GetLicense reads a license from the Licensing API (GET /v2/licenses/:key, X-AppSumo-Licensing-Key).
// It is called only from the redemption callback and admin tools, never on page loads.
func (c *Client) GetLicense(ctx context.Context, apiKey, licenseKey string) (License, error) {
	u := strings.TrimRight(c.LicensingBaseURL, "/") + "/v2/licenses/" + url.PathEscape(licenseKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return License{}, fmt.Errorf("appsumo licensing api: build request: %w", err)
	}
	req.Header.Set("X-AppSumo-Licensing-Key", apiKey)
	req.Header.Set("Accept", "application/json")
	var out License
	if err := c.do(req, "licensing api", &out); err != nil {
		return License{}, err
	}
	return out, nil
}
