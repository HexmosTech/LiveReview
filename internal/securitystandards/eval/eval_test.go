package eval

import (
	"strings"
	"testing"

	"github.com/livereview/internal/securitystandards"
)

func TestGoldenSetIsWellFormed(t *testing.T) {
	cs, err := Cases()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := securitystandards.LoadEmbeddedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	mapped := map[int]bool{}
	for _, s := range cat.Standards {
		for _, c := range s.Controls {
			for _, m := range c.Mappings {
				mapped[m.CWE] = true
			}
		}
	}
	seen := map[string]bool{}
	pos, neg := 0, 0
	for _, c := range cs {
		if c.ID == "" || seen[c.ID] {
			t.Fatalf("empty or duplicate id %q", c.ID)
		}
		seen[c.ID] = true
		if !strings.Contains(c.Diff, "+++ b/") || !strings.Contains(c.Diff, "\n+") {
			t.Errorf("%s: not a diff", c.ID)
		}
		if c.IsNegative() {
			neg++
			if !strings.HasPrefix(c.ID, "neg-") {
				t.Errorf("%s: negative cases must be prefixed neg-", c.ID)
			}
			continue
		}
		pos++
		ok := false
		for _, w := range c.ExpectCWEAnyOf {
			if mapped[w] {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s: none of the accepted CWEs %v is mapped by any catalog standard, so a hit would prove nothing", c.ID, c.ExpectCWEAnyOf)
		}
	}
	if pos < 10 || neg < 4 {
		t.Fatalf("golden set too small: %d positive, %d negative", pos, neg)
	}
}

func TestPromptUsesProductionSection(t *testing.T) {
	cs, _ := Cases()
	p := BuildPrompt(cs[0], DefaultStandards())
	for _, want := range []string{"# Security Standards Checks", "OWASP Top 10 2025", "PCI DSS 4.0.1", "CWE-89", "# Diff"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	if strings.Contains(BuildPrompt(cs[0], nil), "Security Standards Checks") {
		t.Error("no standards enabled must not render the section")
	}
}

func TestParseReplyTolerance(t *testing.T) {
	for raw, want := range map[string][]int{
		`{"comments":[{"cwe":"CWE-89"}]}`:                                    {89},
		"```json\n{\"comments\":[{\"cwe\":79},{\"cwe\":[\"CWE-22\"]}]}\n```": {79, 22},
		`Here you go: {"comments":[{"content":"style"}]}`:                    nil,
	} {
		got, err := ParseReply(raw)
		if err != nil || len(got) != len(want) {
			t.Errorf("%q => %v, %v; want %v", raw, got, err, want)
		}
	}
	if _, err := ParseReply("no json here"); err == nil {
		t.Error("expected error")
	}
}

func TestScore(t *testing.T) {
	cs := []Case{
		{ID: "a", ExpectCWEAnyOf: []int{89}},
		{ID: "b", ExpectCWEAnyOf: []int{79, 80}},
		{ID: "neg-c"},
		{ID: "neg-d"},
	}
	rep := Score(cs, map[string]string{
		"a":     `{"comments":[{"cwe":"CWE-89"}]}`,
		"b":     `{"comments":[{"cwe":"CWE-22"}]}`, // wrong CWE
		"neg-c": `{"comments":[]}`,
		// neg-d missing => counts as failure
	})
	if rep.Recall != 0.5 || rep.FalsePositiveRate != 0.5 || rep.Passed {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Results[3].Reason != "no reply" {
		t.Fatalf("missing reply must fail: %+v", rep.Results[3])
	}
	good := Score(cs[:1], map[string]string{"a": `{"comments":[{"cwe":89}]}`})
	if !good.Passed {
		t.Fatal("perfect run must pass")
	}
}
