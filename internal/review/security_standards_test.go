package review

import (
	"strings"
	"testing"

	"github.com/livereview/pkg/models"
)

func testSC() *models.SecurityContext {
	return &models.SecurityContext{
		Standards: []models.SecurityStandardInfo{{ID: 1, Name: "OWASP Top 10", Version: "2021"}, {ID: 2, Name: "PCI DSS", Version: "4.0.1"}},
		MapCWE: func(cwe int) []models.SecurityRef {
			if cwe != 89 {
				return nil
			}
			return []models.SecurityRef{
				{StandardID: 1, StandardName: "OWASP Top 10", ControlID: 10, ControlRef: "A03:2021", SourceURL: "https://top10.owasp.org/2021/A03_2021-Injection/", Basis: "official"},
				{StandardID: 2, StandardName: "PCI DSS", ControlID: 20, ControlRef: "6.2.4", Basis: "derived"},
			}
		},
	}
}

func TestEnrichSecurityRefs(t *testing.T) {
	res := &models.ReviewResult{
		Summary: "Summary.",
		Comments: []*models.ReviewComment{
			{Content: "sqli", CWE: []int{89}},
			{Content: "unknown", CWE: []int{99999}},
			{Content: "style"},
		},
	}
	enrichSecurityRefs(res, testSC())

	if len(res.Comments[0].SecurityRefs) != 2 {
		t.Fatalf("want 2 refs, got %d", len(res.Comments[0].SecurityRefs))
	}
	if len(res.Comments[1].SecurityRefs) != 0 {
		t.Fatal("unmapped CWE must make no standards claim")
	}
	for _, want := range []string{"### Security standards", "OWASP Top 10 2021 | **1 potential violation(s)**", "PCI DSS 4.0.1 | **1 potential violation(s)**", "not a compliance certification"} {
		if !strings.Contains(res.Summary, want) {
			t.Errorf("summary missing %q:\n%s", want, res.Summary)
		}
	}

	posted := withStandardsFootnotes(res.Comments)
	if !strings.Contains(posted[0].Content, "OWASP Top 10 A03:2021") || !strings.Contains(posted[0].Content, "PCI DSS 6.2.4 (derived)") || !strings.Contains(posted[0].Content, "CWE-89") {
		t.Errorf("footnote missing: %s", posted[0].Content)
	}
	if res.Comments[0].Content != "sqli" {
		t.Error("original comment must not be mutated")
	}
	if posted[2].Content != "style" {
		t.Error("non-security comment must be unchanged")
	}
}

func TestEnrichNoStandardsNoop(t *testing.T) {
	res := &models.ReviewResult{Summary: "S", Comments: []*models.ReviewComment{{CWE: []int{89}}}}
	enrichSecurityRefs(res, nil)
	enrichSecurityRefs(res, &models.SecurityContext{})
	if res.Summary != "S" || len(res.Comments[0].SecurityRefs) != 0 {
		t.Fatal("must be a no-op with no standards enabled")
	}
}
