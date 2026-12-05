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
