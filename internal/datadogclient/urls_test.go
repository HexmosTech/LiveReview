package datadogclient

import (
	"net/url"
	"strings"
	"testing"
)

// decodeQuery pulls the raw (unescaped) query parameter out of a generated
// link so tests assert on what Datadog will actually parse.
func decodeQuery(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u.Query().Get("query")
}

func TestErrorTrackingWebURL_IsNarrowedToCodeLocation(t *testing.T) {
	raw := ErrorTrackingWebURL("datadoghq.eu", "prodwatch-auth", "prod", "internal/simmodules/auth.go", "LoginUser")

	if !strings.HasPrefix(raw, "https://app.datadoghq.eu/error-tracking?query=") {
		t.Fatalf("unexpected base/environment in %q", raw)
	}
	q := decodeQuery(t, raw)
	for _, want := range []string{"service:prodwatch-auth", "env:prod", `"LoginUser"`} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %q missing %q", q, want)
		}
	}
}

func TestErrorTrackingWebURL_FallsBackToFileBaseName(t *testing.T) {
	q := decodeQuery(t, ErrorTrackingWebURL("datadoghq.com", "svc", "", "internal/simmodules/billing.go", ""))
	if !strings.Contains(q, `"billing.go"`) {
		t.Fatalf("expected a file-base-name free-text term, got %q", q)
	}
	if strings.Contains(q, "env:") {
		t.Fatalf("empty env should be omitted, got %q", q)
	}
}

func TestTraceWebURL_UsesCodeLocationFacets(t *testing.T) {
	raw := TraceWebURL("us3.datadoghq.com", "prodwatch-billing", "prod", "internal/simmodules/billing.go", "ChargeCard")
	if !strings.HasPrefix(raw, "https://app.us3.datadoghq.com/apm/traces?query=") {
		t.Fatalf("unexpected base in %q", raw)
	}
	q := decodeQuery(t, raw)
	for _, want := range []string{
		"service:prodwatch-billing",
		"env:prod",
		"@code.filepath:internal/simmodules/billing.go",
		"@code.function:ChargeCard",
	} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %q missing %q", q, want)
		}
	}
}

func TestServiceWebURL_DefaultsToUS1AndEncodesService(t *testing.T) {
	if got := ServiceWebURL("", "prodwatch-auth", "prod"); got != "https://app.datadoghq.com/apm/services/prodwatch-auth?env=prod" {
		t.Fatalf("ServiceWebURL = %q", got)
	}
}

// Site bases must be fixed literals, never interpolated from the configured
// site, so an unvalidated value cannot redirect authenticated Datadog
// requests (and their API keys) at an arbitrary host.
func TestSiteBasesAreFixedHosts(t *testing.T) {
	cases := map[Site]struct{ api, app string }{
		SiteUS1: {"https://api.datadoghq.com", "https://app.datadoghq.com"},
		SiteEU:  {"https://api.datadoghq.eu", "https://app.datadoghq.eu"},
		SiteUS3: {"https://api.us3.datadoghq.com", "https://app.us3.datadoghq.com"},
		SiteUS5: {"https://api.us5.datadoghq.com", "https://app.us5.datadoghq.com"},
		SiteAP1: {"https://api.ap1.datadoghq.com", "https://app.ap1.datadoghq.com"},
	}
	for site, want := range cases {
		if got := site.apiBase(); got != want.api {
			t.Errorf("%q apiBase = %q, want %q", site, got, want.api)
		}
		if got := site.appBase(); got != want.app {
			t.Errorf("%q appBase = %q, want %q", site, got, want.app)
		}
	}

	for _, arbitrary := range []Site{"", "evil.example.com", "datadoghq.com.evil.example.com"} {
		if got := arbitrary.apiBase(); got != "https://api.datadoghq.com" {
			t.Errorf("%q apiBase = %q, want US1 fallback", arbitrary, got)
		}
		if got := arbitrary.appBase(); got != "https://app.datadoghq.com" {
			t.Errorf("%q appBase = %q, want US1 fallback", arbitrary, got)
		}
	}
}
