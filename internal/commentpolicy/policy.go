package commentpolicy

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/livereview/pkg/models"
)

// Source selects which comment sources are subject to withholding.
type Source string

const (
	SourceSAST Source = "sast"
	SourceAI   Source = "ai"
	SourceBoth Source = "both"
)

// Mode controls whether Confidence is evaluated alongside Category and Severity.
type Mode string

const (
	ModeSimple   Mode = "simple"
	ModeAdvanced Mode = "advanced"
)

// DefaultCap is the default maximum inline comments posted per PR when enabled.
const DefaultCap = 10

// DefaultMaxSummaryRows is the maximum withheld findings shown in the PR summary table.
const DefaultMaxSummaryRows = 3

// CanonicalCategories lists the 10 standard taxonomy categories in default priority order.
var CanonicalCategories = []string{
	"Security",
	"Correctness",
	"Reliability",
	"Compliance & Governance",
	"Performance",
	"Scalability",
	"Cost",
	"Architecture",
	"Maintainability",
	"Developer Experience",
}

var canonicalCategoryByLower = func() map[string]string {
	m := make(map[string]string, len(CanonicalCategories))
	for _, c := range CanonicalCategories {
		m[strings.ToLower(c)] = c
	}
	return m
}()

var validSeverities = map[string]bool{
	"info":     true,
	"warning":  true,
	"critical": true,
}

var validConfidences = map[string]bool{
	"low":    true,
	"medium": true,
	"high":   true,
}

// Rule defines one priority row. Higher rows (lower index) post first.
type Rule struct {
	RuleID      string   `json:"rule_id"`
	Category    string   `json:"category"`
	Severities  []string `json:"severities"`
	Confidences []string `json:"confidences,omitempty"`
}

// Policy is the organization-level PR comment withholding policy stored in
// public.orgs.settings->'pr_comments'.
type Policy struct {
	Enabled bool   `json:"enabled"`
	Source  Source `json:"source"`
	Cap     *int   `json:"cap"`
	Mode    Mode   `json:"mode"`
	Rules   []Rule `json:"rules"`
}

// DefaultRules returns the 10 default priority rows with right-side two chips selected.
func DefaultRules() []Rule {
	ids := []string{
		"default-security",
		"default-correctness",
		"default-reliability",
		"default-compliance",
		"default-performance",
		"default-scalability",
		"default-cost",
		"default-architecture",
		"default-maintainability",
		"default-devex",
	}
	rules := make([]Rule, len(CanonicalCategories))
	for i, cat := range CanonicalCategories {
		rules[i] = Rule{
			RuleID:      ids[i],
			Category:    cat,
			Severities:  []string{"warning", "critical"},
			Confidences: []string{"medium", "high"},
		}
	}
	return rules
}

// DefaultPolicy returns the safe default policy (disabled).
func DefaultPolicy() Policy {
	c := DefaultCap
	return Policy{
		Enabled: false,
		Source:  SourceSAST,
		Cap:     &c,
		Mode:    ModeSimple,
		Rules:   DefaultRules(),
	}
}

// ValidateAndNormalize checks a policy payload and returns a normalized copy.
func ValidateAndNormalize(in Policy) (Policy, error) {
	out := in

	switch strings.ToLower(strings.TrimSpace(string(out.Source))) {
	case "":
		out.Source = SourceSAST
	case string(SourceSAST):
		out.Source = SourceSAST
	case string(SourceAI):
		out.Source = SourceAI
	case string(SourceBoth):
		out.Source = SourceBoth
	default:
		return Policy{}, fmt.Errorf("invalid source %q: must be sast, ai, or both", out.Source)
	}

	switch strings.ToLower(strings.TrimSpace(string(out.Mode))) {
	case "":
		out.Mode = ModeSimple
	case string(ModeSimple):
		out.Mode = ModeSimple
	case string(ModeAdvanced):
		out.Mode = ModeAdvanced
	default:
		return Policy{}, fmt.Errorf("invalid mode %q: must be simple or advanced", out.Mode)
	}

	if out.Cap != nil && *out.Cap < 1 {
		return Policy{}, fmt.Errorf("cap must be at least 1 or null for no limit")
	}

	if len(out.Rules) == 0 {
		if out.Enabled {
			return Policy{}, fmt.Errorf("at least one priority rule is required")
		}
		out.Rules = DefaultRules()
		return out, nil
	}

	seenIDs := make(map[string]bool, len(out.Rules))
	normalized := make([]Rule, len(out.Rules))
	for i, r := range out.Rules {
		catKey := strings.ToLower(strings.TrimSpace(r.Category))
		canonCat, ok := canonicalCategoryByLower[catKey]
		if !ok {
			return Policy{}, fmt.Errorf("rule %d: invalid category %q", i+1, r.Category)
		}

		sevs, err := normalizeEnumList(r.Severities, validSeverities)
		if err != nil {
			return Policy{}, fmt.Errorf("rule %d (%s) severities: %w", i+1, canonCat, err)
		}
		if len(sevs) == 0 {
			return Policy{}, fmt.Errorf("rule %d (%s): keep at least one severity selected", i+1, canonCat)
		}

		confs, err := normalizeEnumList(r.Confidences, validConfidences)
		if err != nil {
			return Policy{}, fmt.Errorf("rule %d (%s) confidences: %w", i+1, canonCat, err)
		}
		if len(confs) == 0 {
			if out.Mode == ModeAdvanced {
				return Policy{}, fmt.Errorf("rule %d (%s): keep at least one confidence selected", i+1, canonCat)
			}
			confs = []string{"medium", "high"}
		}

		ruleID := strings.TrimSpace(r.RuleID)
		if ruleID == "" || seenIDs[ruleID] {
			ruleID = fmt.Sprintf("rule-%d", i+1)
			for seenIDs[ruleID] {
				ruleID = fmt.Sprintf("%s-dup", ruleID)
			}
		}
		seenIDs[ruleID] = true

		normalized[i] = Rule{
			RuleID:      ruleID,
			Category:    canonCat,
			Severities:  sevs,
			Confidences: confs,
		}
	}
	out.Rules = normalized
	return out, nil
}

func normalizeEnumList(in []string, allowed map[string]bool) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		if !allowed[v] {
			return nil, fmt.Errorf("invalid value %q", raw)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// AppliesToSource reports whether the policy governs the given source ("ai" or "sast").
func (p *Policy) AppliesToSource(sourceKind string) bool {
	if p == nil || !p.Enabled {
		return false
	}
	if p.Source == SourceBoth {
		return true
	}
	return strings.EqualFold(string(p.Source), strings.TrimSpace(sourceKind))
}

type rankedComment struct {
	ruleIdx int
	origIdx int
	comment *models.ReviewComment
}

// Apply splits comments into (post, withheld) according to rule order, severity,
// optional confidence (when Mode == ModeAdvanced), and remaining cap budget.
// sourceKind is "ai" or "sast". alreadyPostedCount is subtracted from Cap.
func (p *Policy) Apply(
	comments []*models.ReviewComment,
	sourceKind string,
	alreadyPostedCount int,
) (post []*models.ReviewComment, withheld []*models.ReviewComment) {
	if len(comments) == 0 || !p.AppliesToSource(sourceKind) {
		return comments, nil
	}

	var matched []rankedComment
	for i, c := range comments {
		if c == nil {
			continue
		}
		ruleIdx := p.matchFirstRule(c)
		if ruleIdx < 0 {
			c.DeliveryStatus = "withheld"
			withheld = append(withheld, c)
			continue
		}
		matched = append(matched, rankedComment{
			ruleIdx: ruleIdx,
			origIdx: i,
			comment: c,
		})
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].ruleIdx != matched[j].ruleIdx {
			return matched[i].ruleIdx < matched[j].ruleIdx
		}
		return matched[i].origIdx < matched[j].origIdx
	})

	limit := len(matched)
	if p.Cap != nil {
		remaining := *p.Cap
		if alreadyPostedCount > 0 {
			remaining -= alreadyPostedCount
		}
		if remaining < 0 {
			remaining = 0
		}
		if remaining < limit {
			limit = remaining
		}
	}

	post = make([]*models.ReviewComment, 0, limit)
	for i, rc := range matched {
		if i < limit {
			rc.comment.DeliveryStatus = "posted"
			post = append(post, rc.comment)
		} else {
			rc.comment.DeliveryStatus = "withheld"
			withheld = append(withheld, rc.comment)
		}
	}
	return post, withheld
}

func (p *Policy) matchFirstRule(c *models.ReviewComment) int {
	cat := strings.ToLower(strings.TrimSpace(c.Category))
	sev := strings.ToLower(strings.TrimSpace(string(c.Severity)))
	conf := strings.ToLower(strings.TrimSpace(c.Confidence))

	for i, r := range p.Rules {
		if !strings.EqualFold(strings.TrimSpace(r.Category), cat) {
			continue
		}
		if !containsFold(r.Severities, sev) {
			continue
		}
		if p.Mode == ModeAdvanced && conf != "" && !containsFold(r.Confidences, conf) {
			continue
		}
		return i
	}
	return -1
}

func containsFold(list []string, target string) bool {
	if target == "" {
		return false
	}
	for _, item := range list {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

// SummaryOptions customizes the withheld-comments summary block.
type SummaryOptions struct {
	ReviewID        string
	ReviewURL       string
	FileLinkBaseURL string // Kept for older collapsed review summaries only.
	TotalFindings   int
	PostedInline    int
	PostedAI        int
	PostedSAST      int
	MaxRows         int
}

// FormatWithheldSummary builds a compact zero-AI Markdown summary block for withheld findings.
func FormatWithheldSummary(withheld []*models.ReviewComment, reviewURL string, maxRows int) string {
	return FormatWithheldSummaryWithOptions(withheld, SummaryOptions{
		ReviewURL: reviewURL,
		MaxRows:   maxRows,
	})
}

// FormatWithheldSummaryWithOptions builds the agreed zero-AI Markdown section:
// a single-row status/links bar plus a closed <details> arrow holding up to MaxRows withheld rows.
func FormatWithheldSummaryWithOptions(withheld []*models.ReviewComment, opts SummaryOptions) string {
	if len(withheld) == 0 {
		return ""
	}

	total := opts.TotalFindings
	if total <= 0 {
		total = opts.PostedInline + len(withheld)
	}
	maxRows := opts.MaxRows
	if maxRows <= 0 {
		maxRows = DefaultMaxSummaryRows
	}
	shown := len(withheld)
	if shown > maxRows {
		shown = maxRows
	}

	statusText := fmt.Sprintf("Posted %d of %d comments inline · %d held back", opts.PostedInline, total, len(withheld))

	var b strings.Builder
	b.WriteString("\n\n---\n")
	b.WriteString(fmt.Sprintf("%s\n\n", statusText))
	b.WriteString(fmt.Sprintf("<details>\n<summary>View withheld comments (%d)</summary>\n\n", len(withheld)))
	b.WriteString(fmt.Sprintf("These comments were held off the code lines based on your organization PR comment rules. Showing the top %d of %d held back.\n\n", shown, len(withheld)))

	b.WriteString("| Source | Line | Category | Severity |\n")
	b.WriteString("| :--- | :--- | :--- | :--- |\n")
	for i := 0; i < shown; i++ {
		c := withheld[i]
		srcLabel := "AI"
		if tn := strings.TrimSpace(c.ToolName); tn != "" {
			srcLabel = fmt.Sprintf("SAST (%s)", tn)
		} else if strings.EqualFold(c.Source, "sast") || strings.EqualFold(c.Source, "tool") {
			srcLabel = "SAST"
		}
		loc := strings.TrimSpace(c.FilePath)
		if c.Line > 0 {
			loc = fmt.Sprintf("%s:%d", loc, c.Line)
		}
		if loc == "" {
			loc = "-"
		}
		locCell := fmt.Sprintf("`%s`", loc)
		if fileBase := strings.TrimRight(strings.TrimSpace(opts.FileLinkBaseURL), "/"); fileBase != "" && strings.TrimSpace(c.FilePath) != "" {
			cleanPath := strings.TrimPrefix(strings.TrimSpace(c.FilePath), "/")
			segments := strings.Split(cleanPath, "/")
			for idx, seg := range segments {
				segments[idx] = url.PathEscape(seg)
			}
			link := fmt.Sprintf("%s/%s", fileBase, strings.Join(segments, "/"))
			if c.Line > 0 {
				link = fmt.Sprintf("%s#L%d", link, c.Line)
			}
			safeLabel := strings.NewReplacer("[", "\\[", "]", "\\]").Replace(loc)
			locCell = fmt.Sprintf("[%s](%s)", safeLabel, link)
		}
		cat := strings.TrimSpace(c.Category)
		if cat == "" {
			cat = "Unclassified"
		}
		sev := strings.ToLower(strings.TrimSpace(string(c.Severity)))
		if sev == "" {
			sev = "-"
		}
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", srcLabel, locCell, cat, sev))
	}

	if more := len(withheld) - shown; more > 0 {
		moreText := fmt.Sprintf("+%d more withheld comments", more)
		if url := strings.TrimSpace(opts.ReviewURL); url != "" {
			moreURL := fmt.Sprintf("%s?view=withheld&skip=%d", url, shown)
			b.WriteString(fmt.Sprintf("| … | [%s](%s) | | |\n", moreText, moreURL))
		} else {
			b.WriteString(fmt.Sprintf("| … | %s | | |\n", moreText))
		}
	}

	if url := strings.TrimSpace(opts.ReviewURL); url != "" {
		withheldURL := fmt.Sprintf("%s?view=withheld", url)
		postURL := fmt.Sprintf("%s?action=post-remaining", url)
		b.WriteString(fmt.Sprintf("\n🔍 [View all %d withheld comments](%s)  \n📤 [Post remaining %d comments](%s)\n", len(withheld), withheldURL, len(withheld), postURL))
	}

	if id := strings.TrimSpace(opts.ReviewID); id != "" {
		b.WriteString(fmt.Sprintf("\nReview #%s\n", id))
	}
	b.WriteString("\n</details>\n")

	return b.String()
}

// FormatCollapsedReviewSummary wraps a previous review summary in a closed
// Markdown <details> block matching the agreed multi-iteration layout.
func FormatCollapsedReviewSummary(reviewID, dateLabel string, inlineCount, extraCount int, innerMarkdown string) string {
	header := fmt.Sprintf("Review #%s (%s · %d inline · %d extra)", strings.TrimSpace(reviewID), strings.TrimSpace(dateLabel), inlineCount, extraCount)
	return fmt.Sprintf("<details>\n<summary>%s</summary>\n\n%s\n\n</details>\n", header, strings.TrimSpace(innerMarkdown))
}
