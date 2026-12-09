package review

import (
	"fmt"
	"sort"
	"strings"

	"github.com/livereview/pkg/models"
)

// enrichSecurityRefs resolves each comment's model-reported CWEs to standard
// controls (server-side, via sc.MapCWE) and appends a standards summary to the
// review summary. A CWE with no mapping in an enabled standard leaves the
// comment generic: no standards claim is made.
func enrichSecurityRefs(result *models.ReviewResult, sc *models.SecurityContext) {
	if result == nil || sc == nil || len(sc.Standards) == 0 {
		return
	}
	for _, c := range result.Comments {
		if c == nil || len(c.CWE) == 0 || sc.MapCWE == nil {
			continue
		}
		type key struct {
			cwe     int
			control int64
		}
		seen := map[key]bool{}
		for _, cwe := range c.CWE {
			for _, ref := range sc.MapCWE(cwe) {
				k := key{cwe, ref.ControlID}
				if !seen[k] {
					seen[k] = true
					ref.CWE = cwe
					c.SecurityRefs = append(c.SecurityRefs, ref)
				}
			}
		}
	}
	if block := securitySummaryBlock(result.Comments, sc); block != "" {
		result.Summary = strings.TrimRight(result.Summary, "\n") + "\n\n" + block
	}
}

// securitySummaryBlock renders per-standard violation counts. The wording is
// deliberately scoped: "no violations detected" is not a compliance claim.
func securitySummaryBlock(comments []*models.ReviewComment, sc *models.SecurityContext) string {
	counts := map[int64]int{}
	for _, c := range comments {
		if c == nil || c.IsInternal {
			continue
		}
		seen := map[int64]bool{}
		for _, r := range c.SecurityRefs {
			if !seen[r.StandardID] {
				seen[r.StandardID] = true
				counts[r.StandardID]++
			}
		}
	}
	stds := append([]models.SecurityStandardInfo(nil), sc.Standards...)
	sort.Slice(stds, func(i, j int) bool { return stds[i].ID < stds[j].ID })

	var b strings.Builder
	b.WriteString("### Security standards\n\n| Standard | Findings |\n|---|---|\n")
	total := 0
	for _, s := range stds {
		n := counts[s.ID]
		total += n
		status := "none detected"
		if n > 0 {
			status = fmt.Sprintf("**%d potential violation(s)**", n)
		}
		fmt.Fprintf(&b, "| %s %s | %s |\n", s.Name, s.Version, status)
	}
	b.WriteString("\n_Automated AI review of the changed code only; not a compliance certification._\n")
	return b.String()
}

// withStandardsFootnotes returns copies of comments with a standards line
// appended to Content for posting to the provider. Originals are left
// untouched so stored comments keep structured refs without duplicated text.
func withStandardsFootnotes(comments []*models.ReviewComment) []*models.ReviewComment {
	out := make([]*models.ReviewComment, len(comments))
	for i, c := range comments {
		if c == nil || len(c.SecurityRefs) == 0 {
			out[i] = c
			continue
		}
		cp := *c
		cp.Content = c.Content + "\n\n" + standardsFootnote(c)
		out[i] = &cp
	}
	return out
}

func standardsFootnote(c *models.ReviewComment) string {
	parts := make([]string, 0, len(c.SecurityRefs)+len(c.CWE))
	seenControl := map[int64]bool{}
	for _, r := range c.SecurityRefs {
		if seenControl[r.ControlID] {
			continue
		}
		seenControl[r.ControlID] = true
		label := fmt.Sprintf("%s %s", r.StandardName, r.ControlRef)
		if r.Basis == "derived" {
			label += " (derived)"
		}
		if r.SourceURL != "" {
			label = fmt.Sprintf("[%s](%s)", label, r.SourceURL)
		}
		parts = append(parts, label)
	}
	for _, cwe := range c.CWE {
		parts = append(parts, fmt.Sprintf("[CWE-%d](https://cwe.mitre.org/data/definitions/%d.html)", cwe, cwe))
	}
	return "**Security standards:** " + strings.Join(parts, " · ")
}
