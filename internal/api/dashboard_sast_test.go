package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/livereview/storage/dashboard"
)

func TestDeriveSastToolsPeriods_RespectsCalendarCutoffs(t *testing.T) {
	today := "2026-12-29"
	jsonRawMap := map[string]json.RawMessage{
		"2026-12-29": json.RawMessage(`{"sast_tools":{"ruff":{"runs":2,"findings":5,"credits":2.0},"gitleaks":{"runs":1,"findings":0,"credits":3.0}}}`),
		"2026-12-25": json.RawMessage(`{"sast_tools":{"ruff":{"runs":1,"findings":2,"credits":1.0}}}`),  // within 7d
		"2026-12-10": json.RawMessage(`{"sast_tools":{"semgrep":{"runs":3,"findings":7,"credits":9.0}}}`), // within 30d, outside 7d
		"2026-10-01": json.RawMessage(`{"sast_tools":{"trivy":{"runs":4,"findings":1,"credits":12.0}}}`),  // all-time only
	}
	catMap := map[string]string{
		"ruff":     "Code Quality",
		"gitleaks": "Secret Scanning",
		"semgrep":  "Security Scanning",
		"trivy":    "Dependency Vulnerabilities",
	}

	periods := deriveSastToolsPeriods(jsonRawMap, today, catMap)

	if got := periods["day"]; got.TotalRuns != 3 || got.TotalFindings != 5 || got.TotalCredits != 5.0 {
		t.Fatalf("day mismatch: %+v", got)
	}
	if got := periods["week"]; got.TotalRuns != 4 || got.TotalFindings != 7 || got.TotalCredits != 6.0 {
		t.Fatalf("week mismatch (expected 12-29 + 12-25 only): %+v", got)
	}
	if got := periods["month"]; got.TotalRuns != 7 || got.TotalFindings != 14 || got.TotalCredits != 15.0 {
		t.Fatalf("month mismatch: %+v", got)
	}
	if got := periods["all"]; got.TotalRuns != 11 || got.TotalFindings != 15 || got.TotalCredits != 27.0 {
		t.Fatalf("all mismatch: %+v", got)
	}
	if len(periods["week"].Tools) == 0 || periods["week"].Tools[0].Tool != "ruff" || periods["week"].Tools[0].Category != "Code Quality" {
		t.Fatalf("expected ruff first with Code Quality category, got %+v", periods["week"].Tools)
	}
}

func TestBuildSastToolsCacheRow_PreservesSiblingKeys(t *testing.T) {
	today := "2026-12-29"
	existing := dashboard.CacheRow{
		OrgID:     7,
		JSONRaw:   json.RawMessage(`{"2026-12-29":{"review_layers":{"mr-pr":{"reviews_run":3,"issues_found":9}}},"2026-12-20":{"issue_treemap":{"Security":{"Auth":4}}}}`),
		FinalJSON: json.RawMessage(`{"review_layers":{"day":[]},"system_overview":{"git_hosts":{"all":2}}}`),
	}
	dayUpdates := map[string]sastDayAgg{
		today: {"ruff": {Runs: 2, Findings: 4, Credits: 2.0}},
	}
	staticState := orgSastStaticState{
		TotalTools:      15,
		EnabledCount:    1,
		TotalMultiplier: 1.0,
		Tools: []sastToolSummaryRow{
			{ID: 1, Name: "ruff", Category: "Code Quality", Multiplier: 1.0, Enabled: true},
		},
	}

	row, err := buildSastToolsCacheRow(7, existing, dayUpdates, staticState, map[string]string{"ruff": "Code Quality"}, today, time.Now().UTC())
	if err != nil {
		t.Fatalf("buildSastToolsCacheRow failed: %v", err)
	}

	var rawOut map[string]map[string]json.RawMessage
	if err := json.Unmarshal(row.JSONRaw, &rawOut); err != nil {
		t.Fatalf("unmarshal json_raw: %v", err)
	}
	if len(rawOut[today]["review_layers"]) == 0 || len(rawOut[today]["sast_tools"]) == 0 {
		t.Fatalf("expected both review_layers and sast_tools in today's json_raw, got %+v", rawOut[today])
	}
	if len(rawOut["2026-12-20"]["issue_treemap"]) == 0 {
		t.Fatalf("expected older issue_treemap key preserved")
	}

	var finalOut map[string]json.RawMessage
	if err := json.Unmarshal(row.FinalJSON, &finalOut); err != nil {
		t.Fatalf("unmarshal final_json: %v", err)
	}
	if len(finalOut["review_layers"]) == 0 || len(finalOut["system_overview"]) == 0 || len(finalOut["sast_tools"]) == 0 {
		t.Fatalf("expected review_layers, system_overview, and sast_tools in final_json, got %+v", finalOut)
	}
}

func TestSastTools_SkippedWhenNotCloud(t *testing.T) {
	dm := &DashboardManager{isCloud: false}
	data := &DashboardData{}

	if err := dm.collectSastTools(t.Context(), data, 1); err != nil {
		t.Fatalf("collectSastTools non-cloud error: %v", err)
	}
	if len(data.SastTools) != 0 {
		t.Fatalf("expected no SAST tools data in non-cloud mode, got %s", data.SastTools)
	}
	if err := dm.refreshAllSastTools(t.Context(), []int64{1}); err != nil {
		t.Fatalf("refreshAllSastTools non-cloud error: %v", err)
	}
	snap, err := dm.RefreshOrgSastTools(t.Context(), 1)
	if err != nil {
		t.Fatalf("RefreshOrgSastTools non-cloud error: %v", err)
	}
	if snap.TotalTools != 0 || len(snap.Tools) != 0 {
		t.Fatalf("expected empty snapshot in non-cloud mode, got %+v", snap)
	}
}
