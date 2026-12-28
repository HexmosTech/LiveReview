package commentpolicy

import (
	"strings"
	"testing"

	"github.com/livereview/pkg/models"
)

func intPtr(v int) *int { return &v }

func TestDefaultPolicyDisabledPostsAll(t *testing.T) {
	p := DefaultPolicy()
	comments := []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Category: "Maintainability", Severity: "info"},
		{FilePath: "b.go", Line: 2, Category: "Security", Severity: "critical"},
	}
	post, withheld := p.Apply(comments, "sast", 0)
	if len(post) != 2 || len(withheld) != 0 {
		t.Fatalf("expected all comments posted when disabled, got post=%d withheld=%d", len(post), len(withheld))
	}
}

func TestSourceFiltering(t *testing.T) {
	p := DefaultPolicy()
	p.Enabled = true
	p.Source = SourceSAST
	p.Cap = intPtr(1)

	aiComments := []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Category: "Maintainability", Severity: "info"},
		{FilePath: "b.go", Line: 2, Category: "Cost", Severity: "info"},
	}
	post, withheld := p.Apply(aiComments, "ai", 0)
	if len(post) != 2 || len(withheld) != 0 {
		t.Fatalf("expected ai comments untouched when source=sast, got post=%d withheld=%d", len(post), len(withheld))
	}
}

func TestPriorityOrderAndRepeatableRules(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceSAST,
		Cap:     intPtr(2),
		Mode:    ModeSimple,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"critical"}},
			{Category: "Correctness", Severities: []string{"warning", "critical"}},
			{Category: "Security", Severities: []string{"info"}},
		},
	}

	comments := []*models.ReviewComment{
		{FilePath: "sec_info.go", Line: 10, Category: "Security", Severity: "info"},
		{FilePath: "corr_warn.go", Line: 20, Category: "Correctness", Severity: "warning"},
		{FilePath: "sec_crit.go", Line: 30, Category: "Security", Severity: "critical"},
		{FilePath: "style.go", Line: 40, Category: "Maintainability", Severity: "info"},
	}

	post, withheld := p.Apply(comments, "sast", 0)
	if len(post) != 2 {
		t.Fatalf("expected 2 posted, got %d", len(post))
	}
	if post[0].FilePath != "sec_crit.go" || post[1].FilePath != "corr_warn.go" {
		t.Fatalf("unexpected order: %s, %s", post[0].FilePath, post[1].FilePath)
	}
	if len(withheld) != 2 {
		t.Fatalf("expected 2 withheld, got %d", len(withheld))
	}
}

func TestAdvancedModeMatchesConfidence(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceBoth,
		Cap:     nil, // no limit
		Mode:    ModeAdvanced,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"warning", "critical"}, Confidences: []string{"high"}},
		},
	}

	comments := []*models.ReviewComment{
		{FilePath: "low.go", Line: 1, Category: "Security", Severity: "critical", Confidence: "low"},
		{FilePath: "high.go", Line: 2, Category: "Security", Severity: "warning", Confidence: "high"},
	}

	post, withheld := p.Apply(comments, "sast", 0)
	if len(post) != 1 || post[0].FilePath != "high.go" {
		t.Fatalf("expected only high confidence posted, got %v", post)
	}
	if len(withheld) != 1 || withheld[0].FilePath != "low.go" {
		t.Fatalf("expected low confidence withheld, got %v", withheld)
	}
}

func TestBothSourcesSubtractAlreadyPosted(t *testing.T) {
	p := DefaultPolicy()
	p.Enabled = true
	p.Source = SourceBoth
	p.Cap = intPtr(3)

	sastComments := []*models.ReviewComment{
		{FilePath: "1.go", Line: 1, Category: "Security", Severity: "critical"},
		{FilePath: "2.go", Line: 2, Category: "Security", Severity: "warning"},
	}
	post, withheld := p.Apply(sastComments, "sast", 2)
	if len(post) != 1 || len(withheld) != 1 {
		t.Fatalf("expected 1 posted and 1 withheld after subtracting 2, got post=%d withheld=%d", len(post), len(withheld))
	}
}

func TestSASTOnlySubtractsAlreadyPostedAcrossTools(t *testing.T) {
	p := DefaultPolicy()
	p.Enabled = true
	p.Source = SourceSAST
	p.Cap = intPtr(10)

	toolTwoComments := []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Category: "Security", Severity: "critical", ToolName: "gitleaks"},
		{FilePath: "b.go", Line: 2, Category: "Security", Severity: "warning", ToolName: "gitleaks"},
		{FilePath: "c.go", Line: 3, Category: "Security", Severity: "warning", ToolName: "gitleaks"},
	}
	post, withheld := p.Apply(toolTwoComments, "sast", 9)
	if len(post) != 1 || len(withheld) != 2 {
		t.Fatalf("expected 1 posted and 2 withheld for source=sast with 9 already posted, got post=%d withheld=%d", len(post), len(withheld))
	}

	post, withheld = p.Apply(toolTwoComments, "sast", 10)
	if len(post) != 0 || len(withheld) != 3 {
		t.Fatalf("expected 0 posted and 3 withheld when cap reached, got post=%d withheld=%d", len(post), len(withheld))
	}
}

func TestValidateAndNormalize(t *testing.T) {
	zero := 0
	if _, err := ValidateAndNormalize(Policy{Enabled: true, Source: SourceSAST, Cap: &zero, Rules: DefaultRules()}); err == nil {
		t.Fatal("expected error for cap < 1")
	}

	got, err := ValidateAndNormalize(Policy{
		Enabled: true,
		Source:  SourceBoth,
		Cap:     nil,
		Mode:    ModeAdvanced,
		Rules: []Rule{
			{Category: "security", Severities: []string{"Critical", "critical"}, Confidences: []string{"HIGH"}},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Rules[0].Category != "Security" || len(got.Rules[0].Severities) != 1 || got.Rules[0].Confidences[0] != "high" {
		t.Fatalf("unexpected normalized rule: %+v", got.Rules[0])
	}
}

func TestFormatWithheldSummary(t *testing.T) {
	withheld := []*models.ReviewComment{
		{FilePath: "a.go", Line: 12, Category: "Performance", Severity: "warning", ToolName: "semgrep"},
		{FilePath: "b.go", Line: 34, Category: "Security", Severity: "warning", Source: "ai"},
		{FilePath: "c.go", Line: 56, Category: "Cost", Severity: "info", ToolName: "gitleaks"},
	}
	out := FormatWithheldSummaryWithOptions(withheld, SummaryOptions{
		ReviewID:      "20707",
		ReviewURL:     "https://example.com/#/reviews/20707",
		TotalFindings: 13,
		PostedInline:  10,
		PostedAI:      6,
		PostedSAST:    4,
	})
	if !strings.Contains(out, "Posted 10 of 13 comments inline · 3 withheld\n") {
		t.Fatalf("missing status line: %s", out)
	}
	if !strings.Contains(out, "<details>\n<summary>View withheld comments (3)</summary>") {
		t.Fatalf("missing collapsed details arrow: %s", out)
	}
	if !strings.Contains(out, "These comments were withheld from code lines based on your organization's PR comment rules. Showing all 3.") {
		t.Fatalf("missing explanation text: %s", out)
	}
	linksIdx := strings.Index(out, "🔍 [View all 3 withheld comments](https://example.com/#/reviews/20707?hide=0.w)")
	tableIdx := strings.Index(out, "| Source | Line | Category | Severity |")
	if linksIdx < 0 || tableIdx < 0 || linksIdx < tableIdx {
		t.Fatalf("expected links below table inside details: %s", out)
	}

	truncated := FormatWithheldSummaryWithOptions(withheld, SummaryOptions{
		ReviewID:      "20707",
		ReviewURL:     "https://example.com/#/reviews/20707",
		TotalFindings: 13,
		PostedInline:  10,
		MaxRows:       2,
	})
	if !strings.Contains(truncated, "Showing the top 2 of 3.") {
		t.Fatalf("missing truncated explanation text: %s", truncated)
	}
	if !strings.Contains(truncated, "| … | +1 more withheld comment | | |") {
		t.Fatalf("missing plain more-withheld row: %s", truncated)
	}
	if strings.Contains(truncated, "?hide=0.w.2") {
		t.Fatalf("unexpected skip link in truncated table row: %s", truncated)
	}

	single := FormatWithheldSummaryWithOptions(withheld[:1], SummaryOptions{
		ReviewID:      "20707",
		ReviewURL:     "https://example.com/#/reviews/20707",
		TotalFindings: 1,
		PostedInline:  0,
	})
	if !strings.Contains(single, "Posted 0 of 1 comment inline · 1 withheld\n") {
		t.Fatalf("missing singular status line: %s", single)
	}
	if !strings.Contains(single, "<summary>View withheld comment (1)</summary>") {
		t.Fatalf("missing singular details summary: %s", single)
	}
	if !strings.Contains(single, "This comment was withheld from code lines based on your organization's PR comment rules.") {
		t.Fatalf("missing singular explanation text: %s", single)
	}
	if !strings.Contains(single, "[View 1 withheld comment](https://example.com/#/reviews/20707?hide=0.w)") {
		t.Fatalf("missing singular view link: %s", single)
	}
	if !strings.Contains(single, "[Post remaining comment](https://example.com/#/reviews/20707?action=post-remaining)") {
		t.Fatalf("missing singular post link: %s", single)
	}

	collapsed := FormatCollapsedReviewSummary("20706", "12 Dec 2026", 12, 3, out)
	if !strings.Contains(collapsed, "<summary>Review #20706 (12 Dec 2026 · 12 inline · 3 extra)</summary>") {
		t.Fatalf("missing collapsed header: %s", collapsed)
	}
}

func TestDictionaryPrioritySort_SeverityAndConfidenceWithinSameRule(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceBoth,
		Cap:     intPtr(4),
		Mode:    ModeAdvanced,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"info", "warning", "critical"}, Confidences: []string{"low", "medium", "high"}},
			{Category: "Maintainability", Severities: []string{"critical"}, Confidences: []string{"high"}},
		},
	}

	comments := []*models.ReviewComment{
		{FilePath: "sec_warn_low.go", Line: 1, Category: "Security", Severity: "warning", Confidence: "low"},
		{FilePath: "maint_crit_high.go", Line: 2, Category: "Maintainability", Severity: "critical", Confidence: "high"},
		{FilePath: "sec_warn_high.go", Line: 3, Category: "Security", Severity: "warning", Confidence: "high"},
		{FilePath: "sec_crit_med.go", Line: 4, Category: "Security", Severity: "critical", Confidence: "medium"},
		{FilePath: "sec_info_high.go", Line: 5, Category: "Security", Severity: "info", Confidence: "high"},
	}

	post, withheld := p.Apply(comments, "sast", 0)
	if len(post) != 4 || len(withheld) != 1 {
		t.Fatalf("expected 4 posted and 1 withheld, got post=%d withheld=%d", len(post), len(withheld))
	}

	wantOrder := []string{"sec_crit_med.go", "sec_warn_high.go", "sec_warn_low.go", "sec_info_high.go"}
	for i, want := range wantOrder {
		if post[i].FilePath != want {
			t.Fatalf("post[%d] = %s, want %s (full order: %v)", i, post[i].FilePath, want, []string{post[0].FilePath, post[1].FilePath, post[2].FilePath, post[3].FilePath})
		}
		if post[i].DeliveryStatus != "posted" {
			t.Fatalf("post[%d].DeliveryStatus = %q, want posted", i, post[i].DeliveryStatus)
		}
	}
	if withheld[0].FilePath != "maint_crit_high.go" || withheld[0].DeliveryStatus != "withheld" {
		t.Fatalf("unexpected withheld[0]: %+v", withheld[0])
	}
}

func TestDictionaryPrioritySort_EdgeCases(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceSAST,
		Cap:     intPtr(10),
		Mode:    ModeAdvanced,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"warning", "critical"}, Confidences: []string{"low", "medium", "high"}},
		},
	}

	comments := []*models.ReviewComment{
		nil,
		{FilePath: "empty_conf.go", Line: 1, Category: "  security ", Severity: "WARNING", Confidence: ""},
		{FilePath: "low_conf_1.go", Line: 2, Category: "Security", Severity: "warning", Confidence: "low"},
		{FilePath: "low_conf_2.go", Line: 3, Category: "Security", Severity: "warning", Confidence: "low"},
		{FilePath: "unknown_cat.go", Line: 4, Category: "UnknownCat", Severity: "critical", Confidence: "high"},
		{FilePath: "unmatched_sev.go", Line: 5, Category: "Security", Severity: "info", Confidence: "high"},
		nil,
	}

	post, withheld := p.Apply(comments, "sast", 0)
	if len(post) != 3 {
		t.Fatalf("expected 3 posted, got %d", len(post))
	}
	// low_conf_1 and low_conf_2 tie and preserve input order; empty_conf ranks after low.
	if post[0].FilePath != "low_conf_1.go" || post[1].FilePath != "low_conf_2.go" || post[2].FilePath != "empty_conf.go" {
		t.Fatalf("unexpected post order: %s, %s, %s", post[0].FilePath, post[1].FilePath, post[2].FilePath)
	}
	if len(withheld) != 2 || withheld[0].FilePath != "unknown_cat.go" || withheld[1].FilePath != "unmatched_sev.go" {
		t.Fatalf("unexpected withheld: %+v", withheld)
	}
}

func TestDictionaryPrioritySort_CapExhausted(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceSAST,
		Cap:     intPtr(2),
		Mode:    ModeSimple,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"critical"}},
		},
	}
	comments := []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Category: "Security", Severity: "critical"},
		{FilePath: "b.go", Line: 2, Category: "Security", Severity: "critical"},
	}
	post, withheld := p.Apply(comments, "sast", 2)
	if len(post) != 0 || len(withheld) != 2 {
		t.Fatalf("expected 0 posted and 2 withheld when cap already exhausted, got post=%d withheld=%d", len(post), len(withheld))
	}
}

func TestApplyMerged_BothSourcesShareSingleCapInGlobalPriorityOrder(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceBoth,
		Cap:     intPtr(2),
		Mode:    ModeAdvanced,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"warning", "critical"}, Confidences: []string{"medium", "high"}},
			{Category: "Maintainability", Severities: []string{"warning", "critical"}, Confidences: []string{"medium", "high"}},
		},
	}

	merged := []*models.ReviewComment{
		nil,
		{FilePath: "ai_maint.go", Line: 1, Source: "ai", Category: "Maintainability", Severity: "critical", Confidence: "high"},
		{FilePath: "sast_sec_warn.go", Line: 2, Source: "tool", ToolName: "semgrep", Category: "Security", Severity: "warning", Confidence: "high"},
		{FilePath: "ai_sec_crit.go", Line: 3, Source: "ai", Category: "Security", Severity: "critical", Confidence: "medium"},
		{FilePath: "sast_unmatched.go", Line: 4, Source: "tool", ToolName: "eslint", Category: "Cost", Severity: "info", Confidence: "low"},
	}

	ordered, toPost, withheld := p.ApplyMerged(merged)
	if len(toPost) != 2 || len(withheld) != 2 || len(ordered) != 4 {
		t.Fatalf("unexpected counts: ordered=%d toPost=%d withheld=%d", len(ordered), len(toPost), len(withheld))
	}
	if toPost[0].FilePath != "ai_sec_crit.go" || toPost[1].FilePath != "sast_sec_warn.go" {
		t.Fatalf("expected global AI+SAST priority order, got %s, %s", toPost[0].FilePath, toPost[1].FilePath)
	}
	if toPost[0].DeliveryStatus != "posted" || toPost[1].DeliveryStatus != "posted" {
		t.Fatalf("expected posted delivery_status on toPost")
	}
	if withheld[0].FilePath != "ai_maint.go" || withheld[1].FilePath != "sast_unmatched.go" {
		t.Fatalf("expected cap-exceeded then unmatched in withheld, got %s, %s", withheld[0].FilePath, withheld[1].FilePath)
	}
	if ordered[0].FilePath != "ai_sec_crit.go" || ordered[1].FilePath != "sast_sec_warn.go" ||
		ordered[2].FilePath != "ai_maint.go" || ordered[3].FilePath != "sast_unmatched.go" {
		t.Fatalf("unexpected ordered slice: %+v", ordered)
	}
}

func TestApplyMerged_SingleSourceLeavesOtherSourceEligible(t *testing.T) {
	p := Policy{
		Enabled: true,
		Source:  SourceSAST,
		Cap:     intPtr(1),
		Mode:    ModeSimple,
		Rules: []Rule{
			{Category: "Security", Severities: []string{"critical"}},
		},
	}

	merged := []*models.ReviewComment{
		{FilePath: "ai_maint.go", Line: 1, Source: "ai", Category: "Maintainability", Severity: "info"},
		{FilePath: "sast_maint.go", Line: 2, Source: "tool", ToolName: "eslint", Category: "Maintainability", Severity: "info"},
		{FilePath: "sast_sec_1.go", Line: 3, Source: "tool", ToolName: "bandit", Category: "Security", Severity: "critical"},
		{FilePath: "sast_sec_2.go", Line: 4, Source: "tool", ToolName: "semgrep", Category: "Security", Severity: "critical"},
	}

	ordered, toPost, withheld := p.ApplyMerged(merged)
	if len(ordered) != 4 || len(toPost) != 2 || len(withheld) != 2 {
		t.Fatalf("unexpected counts: ordered=%d toPost=%d withheld=%d", len(ordered), len(toPost), len(withheld))
	}
	if toPost[0].FilePath != "sast_sec_1.go" || toPost[1].FilePath != "ai_maint.go" {
		t.Fatalf("expected governed top SAST + ungoverned AI posted, got %s, %s", toPost[0].FilePath, toPost[1].FilePath)
	}
	if withheld[0].FilePath != "sast_sec_2.go" || withheld[1].FilePath != "sast_maint.go" {
		t.Fatalf("expected cap-withheld then unmatched SAST, got %s, %s", withheld[0].FilePath, withheld[1].FilePath)
	}
}

func TestApplyMerged_DisabledPreservesAllAndOrder(t *testing.T) {
	p := Policy{Enabled: false, Source: SourceBoth, Cap: intPtr(1), Mode: ModeSimple}
	merged := []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Source: "ai"},
		{FilePath: "b.go", Line: 2, Source: "tool", ToolName: "ruff"},
	}
	ordered, toPost, withheld := p.ApplyMerged(merged)
	if len(ordered) != 2 || len(toPost) != 2 || len(withheld) != 0 {
		t.Fatalf("expected all comments preserved and posted when disabled, got ordered=%d toPost=%d withheld=%d", len(ordered), len(toPost), len(withheld))
	}
	if ordered[0].FilePath != "a.go" || ordered[1].FilePath != "b.go" {
		t.Fatalf("expected order preserved when disabled")
	}
}
