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
			{RuleID: "r1", Category: "Security", Severities: []string{"critical"}},
			{RuleID: "r2", Category: "Correctness", Severities: []string{"warning", "critical"}},
			{RuleID: "r3", Category: "Security", Severities: []string{"info"}},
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
			{RuleID: "r1", Category: "Security", Severities: []string{"warning", "critical"}, Confidences: []string{"high"}},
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
	if !strings.Contains(out, "Posted 10 of 13 comments inline · 3 held back\n") {
		t.Fatalf("missing status line: %s", out)
	}
	if !strings.Contains(out, "<details>\n<summary>View withheld comments (3)</summary>") {
		t.Fatalf("missing collapsed details arrow: %s", out)
	}
	if !strings.Contains(out, "Showing the top 3 of 3 held back.") {
		t.Fatalf("missing explanation text: %s", out)
	}
	linksIdx := strings.Index(out, "🔍 [View all 3 withheld comments](https://example.com/#/reviews/20707?view=withheld)")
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
	if !strings.Contains(truncated, "| … | [+1 more withheld comments](https://example.com/#/reviews/20707?view=withheld&skip=2) | | |") {
		t.Fatalf("missing linked more-withheld row: %s", truncated)
	}

	collapsed := FormatCollapsedReviewSummary("20706", "12 Dec 2026", 12, 3, out)
	if !strings.Contains(collapsed, "<summary>Review #20706 (12 Dec 2026 · 12 inline · 3 extra)</summary>") {
		t.Fatalf("missing collapsed header: %s", collapsed)
	}
}
