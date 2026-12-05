package datadogclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestQueryMetricParsesFloatTimestamps guards the Datadog metrics API
// detail that broke the initial integration: pointlist timestamps come back
// as JSON numbers with a trailing ".0" (e.g. 1796448000000.0), which
// json.Number.Int64 rejects. Parsing them as float64 then truncating keeps
// every metric point rather than silently dropping all of them.
func TestQueryMetricParsesFloatTimestamps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"series":[{"pointlist":[[1796448000000.0,98.3],[1796448060000.0,107.38]]}]}`))
	}))
	defer server.Close()

	c := NewClient("api", "app", SiteUS1)
	c.apiBase = server.URL

	points, err := c.QueryMetric(context.Background(), "avg:test.metric", time.Unix(0, 0), time.Now())
	if err != nil {
		t.Fatalf("QueryMetric: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("expected 2 points, got %d", len(points))
	}
	if points[0].Timestamp != 1796448000000 {
		t.Errorf("timestamp = %d, want 1796448000000 (milliseconds)", points[0].Timestamp)
	}
	if points[1].Value != 107.38 {
		t.Errorf("value = %v, want 107.38", points[1].Value)
	}
}

func TestSplitServiceName(t *testing.T) {
	cases := []struct {
		in, prefix, suffix string
	}{
		{"prodwatch-auth", "prodwatch", "auth"},
		{"billing", "", "billing"},
		{"", "", ""},
	}
	for _, c := range cases {
		prefix, suffix := SplitServiceName(c.in)
		if prefix != c.prefix || suffix != c.suffix {
			t.Errorf("SplitServiceName(%q) = (%q,%q), want (%q,%q)", c.in, prefix, suffix, c.prefix, c.suffix)
		}
	}
}

func TestTagValue(t *testing.T) {
	tags := []string{"env:prod", "service:prodwatch-auth", "team:prodwatch"}
	if got := tagValue(tags, "service"); got != "prodwatch-auth" {
		t.Errorf("tagValue = %q, want prodwatch-auth", got)
	}
	if got := tagValue(tags, "missing"); got != "" {
		t.Errorf("tagValue missing = %q, want empty", got)
	}
}
