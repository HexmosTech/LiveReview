package blastradius

import (
	"strings"
	"testing"
)

func TestDatadogBonus_ZeroWhenNothingToAdd(t *testing.T) {
	if got := DatadogBonus("datadog_error_count", 0, 0); got != 0 {
		t.Fatalf("DatadogBonus(no events) = %v, want 0", got)
	}
	if got := DatadogBonus("datadog_p95_latency_ms", 0, 0); got != 0 {
		t.Fatalf("DatadogBonus(no latency) = %v, want 0", got)
	}
	if got := DatadogBonus("datadog_alert_violations", 4, 1); got != 0 {
		t.Fatalf("non-file-attributable signal type should contribute 0 at the hunk level, got %v", got)
	}
}

func TestDatadogBonus_CountAndMetricAreLogScaledAndCapped(t *testing.T) {
	smallErrors := DatadogBonus("datadog_error_count", 1, 0)
	largeErrors := DatadogBonus("datadog_error_count", 10_000, 0)
	if smallErrors <= 0 {
		t.Fatalf("DatadogBonus(1 error) = %v, want > 0", smallErrors)
	}
	if largeErrors > datadogMaxBonus {
		t.Fatalf("DatadogBonus(10000 errors) = %v, want <= cap %v", largeErrors, datadogMaxBonus)
	}
	if largeErrors <= smallErrors {
		t.Fatalf("more errors should score higher: small=%v large=%v", smallErrors, largeErrors)
	}

	smallLatency := DatadogBonus("datadog_p95_latency_ms", 0, 50)
	largeLatency := DatadogBonus("datadog_p95_latency_ms", 0, 10_000)
	if smallLatency <= 0 {
		t.Fatalf("DatadogBonus(50ms) = %v, want > 0", smallLatency)
	}
	if largeLatency > datadogMaxBonus {
		t.Fatalf("DatadogBonus(10000ms) = %v, want <= cap %v", largeLatency, datadogMaxBonus)
	}
	if largeLatency <= smallLatency {
		t.Fatalf("higher latency should score higher: small=%v large=%v", smallLatency, largeLatency)
	}
}

func TestRecordDatadogSignal_AttachesToMatchingSymbolAndCarriesIssueLink(t *testing.T) {
	r := loadTestReport(t)
	before := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)

	wantBonus := DatadogBonus("datadog_error_count", 25, 0)
	issueURL := "https://app.datadoghq.com/error-tracking?query=service%3Aprodwatch-auth"
	if !RecordDatadogSignal(&r, crossRepoTestFile, "ChatConversation", "datadog_error_count", 25, 0, issueURL) {
		t.Fatal("expected a match")
	}

	after := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	if after.BlastRadiusRaw != before.BlastRadiusRaw+wantBonus {
		t.Fatalf("BlastRadiusRaw = %v, want %v", after.BlastRadiusRaw, before.BlastRadiusRaw+wantBonus)
	}

	var found bool
	for i := range after.Symbols {
		if after.Symbols[i].QualifiedName != crossRepoTestSymbol {
			continue
		}
		for _, s := range after.Symbols[i].Signals {
			if s.Name == DatadogSignalName+" (datadog_error_count)" {
				found = true
				if s.Category != "architecture" {
					t.Fatalf("Category = %q, want architecture", s.Category)
				}
				if s.Points != wantBonus {
					t.Fatalf("Points = %v, want %v", s.Points, wantBonus)
				}
				if !strings.Contains(s.Detail, issueURL) {
					t.Fatalf("Detail %q should carry the Datadog issue link %q", s.Detail, issueURL)
				}
			}
		}
	}
	if !found {
		t.Fatal("expected a Datadog production-errors signal on the matched symbol")
	}
	for _, hs := range after.Signals {
		if hs.Name == DatadogSignalName+" (datadog_error_count)" {
			t.Fatal("signal should be attached to the matching symbol, not duplicated at hunk level")
		}
	}
}

func TestRecordDatadogSignal_FallsBackToHunkLevel(t *testing.T) {
	r := loadTestReport(t)
	before := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	wantBonus := DatadogBonus("datadog_p95_latency_ms", 0, 400)

	if !RecordDatadogSignal(&r, crossRepoTestFile, "someUnrelatedHelper", "datadog_p95_latency_ms", 0, 400, "") {
		t.Fatal("expected a file-level match even with no matching symbol")
	}

	after := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	if after.BlastRadiusRaw != before.BlastRadiusRaw+wantBonus {
		t.Fatalf("BlastRadiusRaw = %v, want %v", after.BlastRadiusRaw, before.BlastRadiusRaw+wantBonus)
	}
	found := false
	for _, s := range after.Signals {
		if s.Name == DatadogSignalName+" (datadog_p95_latency_ms)" && s.Category == "architecture" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected a hunk-level Datadog latency signal")
	}
}

func TestRecordDatadogSignal_NoMatch(t *testing.T) {
	r := loadTestReport(t)
	if RecordDatadogSignal(&r, "no/such/file.go", "NoSuchFunc", "datadog_error_count", 10, 0, "") {
		t.Fatal("expected no match for a nonexistent file")
	}
}

func TestRecordDatadogSignal_IsIdempotent(t *testing.T) {
	r := loadTestReport(t)
	if !RecordDatadogSignal(&r, crossRepoTestFile, "ChatConversation", "datadog_error_count", 4, 0, "") {
		t.Fatal("expected a match")
	}
	first := findHunk(t, r, crossRepoTestFile, crossRepoTestStart).BlastRadiusRaw
	if !RecordDatadogSignal(&r, crossRepoTestFile, "ChatConversation", "datadog_error_count", 9, 0, "") {
		t.Fatal("expected a match on re-run")
	}
	second := findHunk(t, r, crossRepoTestFile, crossRepoTestStart).BlastRadiusRaw

	want := first - DatadogBonus("datadog_error_count", 4, 0) + DatadogBonus("datadog_error_count", 9, 0)
	if second != want {
		t.Fatalf("re-run should replace, not stack: got %v want %v", second, want)
	}
}
