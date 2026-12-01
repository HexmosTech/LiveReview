package appsumo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testClient(srv *httptest.Server) *Client {
	c := NewClient()
	c.OAuthBaseURL = srv.URL
	c.LicensingBaseURL = srv.URL
	return c
}

func TestExchangeCodeSendsFormAndParses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/openid/token/" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("content type %q", ct)
		}
		_ = r.ParseForm()
		for k, v := range map[string]string{"client_id": "cid", "client_secret": "sec", "code": "abc", "redirect_uri": "https://x/cb", "grant_type": "authorization_code"} {
			if got := r.PostForm.Get(k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"bearer","expires_in":3600,"refresh_token":"r","id_token":"i","error":""}`))
	}))
	defer srv.Close()
	got, err := testClient(srv).ExchangeCode(context.Background(), OAuthCredentials{"cid", "sec", "https://x/cb"}, "abc")
	if err != nil || got.AccessToken != "tok" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestFetchOAuthLicenseNeverLeaksTokenInErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := testClient(srv).FetchOAuthLicense(context.Background(), "SECRET-TOKEN")
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("error must exist and not contain the token: %v", err)
	}
	// A transport failure must not leak it either (url.Error prints the URL).
	srv.Close()
	_, err = testClient(srv).FetchOAuthLicense(context.Background(), "SECRET-TOKEN")
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("transport error leaked the token: %v", err)
	}
}

func TestGetLicenseSendsKeyHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/licenses/k-1" || r.Header.Get("X-AppSumo-Licensing-Key") != "api-key" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"license_key":"k-1","status":"active","tier":3,"license_change_plan_url":"https://appsumo.com/x","updated_at":"2026-11-28T10:00:00Z"}`))
	}))
	defer srv.Close()
	got, err := testClient(srv).GetLicense(context.Background(), "api-key", "k-1")
	if err != nil || got.Tier != 3 || got.Status != "active" || got.UpdatedAtMs() == 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
}
