// Package eval is a golden-set evaluation of whether the security-standards
// prompt section makes a model report the right CWE for real weaknesses, and
// stay quiet on clean code. It is provider-agnostic: BuildPrompt produces the
// exact text to send, Score grades a model's JSON reply.
//
// The golden set (golden.json) is committed and versioned with the prompt; any
// change to prompts.BuildSecurityStandardsSection should be re-measured here.
package eval

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/livereview/internal/prompts"
	"github.com/livereview/pkg/models"
)

//go:embed golden.json
var goldenJSON []byte

// Case is one reviewed change.
type Case struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Language       string `json:"language"`
	Diff           string `json:"diff"`
	ExpectCWEAnyOf []int  `json:"expect_cwe_any_of"` // empty => negative case: no security CWE may be reported
	Note           string `json:"note"`
}

// IsNegative reports whether the case is clean code that must not be flagged.
func (c Case) IsNegative() bool { return len(c.ExpectCWEAnyOf) == 0 }

// Cases returns the committed golden set.
func Cases() ([]Case, error) {
	var cs []Case
	if err := json.Unmarshal(goldenJSON, &cs); err != nil {
		return nil, err
	}
	return cs, nil
}

// Thresholds a model/prompt pair must meet.
const (
	MinRecall            = 0.80 // positives with an accepted CWE reported
	MaxFalsePositiveRate = 0.25 // negatives with any CWE reported
)

const baseInstruction = `You are a code reviewer. Review the diff below and report problems as JSON.
Reply with ONLY a JSON object: {"comments":[{"file":"...","line":N,"severity":"info|low|medium|high|critical","content":"...","cwe":"CWE-N (optional)"}]}.
Use {"comments":[]} when the change has no problems worth reporting.

`

// DefaultStandards are enabled for the evaluation so the real section is rendered.
func DefaultStandards() *models.SecurityContext {
	return &models.SecurityContext{Standards: []models.SecurityStandardInfo{
		{Slug: "owasp-top10-2025", Name: "OWASP Top 10", Version: "2025"},
		{Slug: "pci-dss-v4.0.1", Name: "PCI DSS", Version: "4.0.1"},
	}}
}

// BuildPrompt returns the full prompt for a case, using the production
// security-standards section.
func BuildPrompt(c Case, sc *models.SecurityContext) string {
	ctx := prompts.WithSecurityContext(context.Background(), sc)
	return baseInstruction + prompts.BuildSecurityStandardsSection(ctx) + "# Diff\n\n```diff\n" + c.Diff + "```\n"
}

type reply struct {
	Comments []struct {
		File string         `json:"file"`
		Line int            `json:"line"`
		CWE  models.CWEList `json:"cwe"`
	} `json:"comments"`
}

var jsonObject = regexp.MustCompile(`(?s)\{.*\}`)

// ParseReply extracts the CWE ids a model reported, tolerating code fences and
// prose around the JSON (as the production parsers do).
func ParseReply(raw string) ([]int, error) {
	m := jsonObject.FindString(raw)
	if m == "" {
		return nil, fmt.Errorf("no JSON object in reply")
	}
	var r reply
	if err := json.Unmarshal([]byte(m), &r); err != nil {
		return nil, err
	}
	var out []int
	for _, c := range r.Comments {
		out = append(out, c.CWE...)
	}
	return out, nil
}

// CaseResult is the grade for one case.
type CaseResult struct {
	ID       string `json:"id"`
	Negative bool   `json:"negative"`
	Reported []int  `json:"reported"`
	Pass     bool   `json:"pass"`
	Reason   string `json:"reason"`
}

// Report summarises a run.
type Report struct {
	Results              []CaseResult `json:"results"`
	Recall               float64      `json:"recall"`
	FalsePositiveRate    float64      `json:"false_positive_rate"`
	Positives, Negatives int          `json:"-"`
	Passed               bool         `json:"passed"`
}

// Score grades replies (case id -> raw model reply). A missing or unparseable
// reply counts as a failure so a broken run cannot pass.
func Score(cases []Case, replies map[string]string) Report {
	var rep Report
	hit, fp := 0, 0
	for _, c := range cases {
		res := CaseResult{ID: c.ID, Negative: c.IsNegative()}
		raw, ok := replies[c.ID]
		cwes, err := ParseReply(raw)
		switch {
		case !ok:
			res.Reason = "no reply"
		case err != nil:
			res.Reason = "unparseable reply: " + err.Error()
		default:
			res.Reported = cwes
			if c.IsNegative() {
				if len(cwes) == 0 {
					res.Pass = true
				} else {
					res.Reason = fmt.Sprintf("false positive: reported %v", cwes)
				}
			} else {
				for _, w := range cwes {
					for _, e := range c.ExpectCWEAnyOf {
						if w == e {
							res.Pass = true
						}
					}
				}
				if !res.Pass {
					res.Reason = fmt.Sprintf("expected one of %v, reported %v", c.ExpectCWEAnyOf, cwes)
				}
			}
		}
		if c.IsNegative() {
			rep.Negatives++
			if !res.Pass {
				fp++
			}
		} else {
			rep.Positives++
			if res.Pass {
				hit++
			}
		}
		rep.Results = append(rep.Results, res)
	}
	if rep.Positives > 0 {
		rep.Recall = float64(hit) / float64(rep.Positives)
	}
	if rep.Negatives > 0 {
		rep.FalsePositiveRate = float64(fp) / float64(rep.Negatives)
	}
	rep.Passed = rep.Recall >= MinRecall && rep.FalsePositiveRate <= MaxFalsePositiveRate
	return rep
}

// Summary renders a short human-readable report.
func (r Report) Summary() string {
	var b strings.Builder
	for _, x := range r.Results {
		mark := "PASS"
		if !x.Pass {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "%s %-28s %s\n", mark, x.ID, x.Reason)
	}
	fmt.Fprintf(&b, "\nrecall %.0f%% (min %.0f%%)  false-positive rate %.0f%% (max %.0f%%)  => passed=%v\n",
		r.Recall*100, MinRecall*100, r.FalsePositiveRate*100, MaxFalsePositiveRate*100, r.Passed)
	return b.String()
}
