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
	rules := make([]Rule, len(CanonicalCategories))
	for i, cat := range CanonicalCategories {
		rules[i] = Rule{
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

		normalized[i] = Rule{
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

var severityRankMap = map[string]int{
	"critical": 0,
	"warning":  1,
	"info":     2,
}

var confidenceRankMap = map[string]int{
	"high":   0,
	"medium": 1,
	"low":    2,
	"":       3,
}

func rankOrDefault(dict map[string]int, key string, fallback int) int {
	if r, ok := dict[key]; ok {
		return r
	}
	return fallback
}

type rankedComment struct {
	ruleIdx  int
	sevRank  int
	confRank int
	origIdx  int
	comment  *models.ReviewComment
}

// buildRuleLookup builds a dictionary mapping normalized comment attributes to the
// lowest-index (highest-priority) matching rule in p.Rules.
func (p *Policy) buildRuleLookup() map[string]int {
	lookup := make(map[string]int, len(p.Rules)*6)
	setIfAbsent := func(key string, idx int) {
		if _, exists := lookup[key]; !exists {
			lookup[key] = idx
		}
	}

	for i, r := range p.Rules {
		cat := strings.ToLower(strings.TrimSpace(r.Category))
		for _, rawSev := range r.Severities {
			sev := strings.ToLower(strings.TrimSpace(rawSev))
			if p.Mode != ModeAdvanced {
				setIfAbsent(cat+"|"+sev, i)
				continue
			}
			// Empty confidence on a finding matches the first rule matching category+severity.
			setIfAbsent(cat+"|"+sev+"|", i)
			for _, rawConf := range r.Confidences {
				conf := strings.ToLower(strings.TrimSpace(rawConf))
				setIfAbsent(cat+"|"+sev+"|"+conf, i)
			}
		}
	}
	return lookup
}

func commentSourceKind(c *models.ReviewComment) string {
	if c != nil && (strings.EqualFold(strings.TrimSpace(c.Source), "tool") || strings.TrimSpace(c.ToolName) != "") {
		return "sast"
	}
	return "ai"
}

// ApplyMerged orders and applies the policy ONCE across a merged AI + SAST comment slice.
// Governed comments are ranked in O(1) via dictionary lookups and share one Cap budget;
// non-governed comments remain eligible to post without consuming Cap.
// Returned ordered slice holds posted governed comments, ungoverned comments,
// cap-withheld governed comments, and unmatched-withheld governed comments in that order.
func (p *Policy) ApplyMerged(comments []*models.ReviewComment) (ordered []*models.ReviewComment, toPost []*models.ReviewComment, withheld []*models.ReviewComment) {
	if len(comments) == 0 {
		return nil, nil, nil
	}
	if p == nil || !p.Enabled {
		for _, c := range comments {
			if c == nil {
				continue
			}
			c.DeliveryStatus = "posted"
			ordered = append(ordered, c)
			toPost = append(toPost, c)
		}
		return ordered, toPost, nil
	}

	var governed []*models.ReviewComment
	var ungoverned []*models.ReviewComment
	for _, c := range comments {
		if c == nil {
			continue
		}
		if p.AppliesToSource(commentSourceKind(c)) {
			governed = append(governed, c)
		} else {
			c.DeliveryStatus = "posted"
			ungoverned = append(ungoverned, c)
		}
	}

	govPost, govWithheld := p.rankAndCap(governed, 0)

	ordered = make([]*models.ReviewComment, 0, len(govPost)+len(ungoverned)+len(govWithheld))
	ordered = append(ordered, govPost...)
	ordered = append(ordered, ungoverned...)
	ordered = append(ordered, govWithheld...)

	toPost = make([]*models.ReviewComment, 0, len(govPost)+len(ungoverned))
	toPost = append(toPost, govPost...)
	toPost = append(toPost, ungoverned...)

	return ordered, toPost, govWithheld
}

// Apply splits comments into (post, withheld) using O(1) dictionary lookups for
// rule priority, severity rank (critical > warning > info), confidence rank
// (high > medium > low), and remaining cap budget.
// sourceKind is "ai" or "sast". alreadyPostedCount is subtracted from Cap.
func (p *Policy) Apply(
	comments []*models.ReviewComment,
	sourceKind string,
	alreadyPostedCount int,
) (post []*models.ReviewComment, withheld []*models.ReviewComment) {
	if len(comments) == 0 || !p.AppliesToSource(sourceKind) {
		return comments, nil
	}
	return p.rankAndCap(comments, alreadyPostedCount)
}

func (p *Policy) rankAndCap(
	comments []*models.ReviewComment,
	alreadyPostedCount int,
) (post []*models.ReviewComment, withheld []*models.ReviewComment) {
	ruleLookup := p.buildRuleLookup()
	var matched []rankedComment
	var unmatched []*models.ReviewComment
	for i, c := range comments {
		if c == nil {
			continue
		}
		cat := strings.ToLower(strings.TrimSpace(c.Category))
		sev := strings.ToLower(strings.TrimSpace(string(c.Severity)))
		conf := strings.ToLower(strings.TrimSpace(c.Confidence))

		key := cat + "|" + sev
		if p.Mode == ModeAdvanced {
			key += "|" + conf
		}
		ruleIdx, ok := ruleLookup[key]
		if !ok {
			c.DeliveryStatus = "withheld"
			unmatched = append(unmatched, c)
			continue
		}
		matched = append(matched, rankedComment{
			ruleIdx:  ruleIdx,
			sevRank:  rankOrDefault(severityRankMap, sev, 3),
			confRank: rankOrDefault(confidenceRankMap, conf, 3),
			origIdx:  i,
			comment:  c,
		})
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].ruleIdx != matched[j].ruleIdx {
			return matched[i].ruleIdx < matched[j].ruleIdx
		}
		if matched[i].sevRank != matched[j].sevRank {
			return matched[i].sevRank < matched[j].sevRank
		}
		if matched[i].confRank != matched[j].confRank {
			return matched[i].confRank < matched[j].confRank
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
	withheld = make([]*models.ReviewComment, 0, (len(matched)-limit)+len(unmatched))
	for i, rc := range matched {
		if i < limit {
			rc.comment.DeliveryStatus = "posted"
			post = append(post, rc.comment)
		} else {
			rc.comment.DeliveryStatus = "withheld"
			withheld = append(withheld, rc.comment)
		}
	}
	// Place unmatched comments after cap-exceeded matched comments.
	withheld = append(withheld, unmatched...)
	return post, withheld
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

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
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

	statusText := fmt.Sprintf("Posted %d of %d %s inline · %d withheld", opts.PostedInline, total, pluralWord(total, "comment", "comments"), len(withheld))
	introText := fmt.Sprintf("These comments were withheld from code lines based on your organization's PR comment rules. Showing the top %d of %d.", shown, len(withheld))
	if shown == len(withheld) {
		if len(withheld) == 1 {
			introText = "This comment was withheld from code lines based on your organization's PR comment rules."
		} else {
			introText = fmt.Sprintf("These comments were withheld from code lines based on your organization's PR comment rules. Showing all %d.", len(withheld))
		}
	}

	var b strings.Builder
	b.WriteString("\n\n---\n")
	b.WriteString(fmt.Sprintf("%s\n\n", statusText))
	b.WriteString(fmt.Sprintf("<details>\n<summary>View withheld %s (%d)</summary>\n\n", pluralWord(len(withheld), "comment", "comments"), len(withheld)))
	b.WriteString(fmt.Sprintf("%s\n\n", introText))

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
		b.WriteString(fmt.Sprintf("| … | +%d more withheld %s | | |\n", more, pluralWord(more, "comment", "comments")))
	}

	if url := strings.TrimSpace(opts.ReviewURL); url != "" {
		withheldURL := fmt.Sprintf("%s?hide=0.w", url)
		postURL := fmt.Sprintf("%s?action=post-remaining", url)
		viewLabel := fmt.Sprintf("View all %d withheld comments", len(withheld))
		postLabel := fmt.Sprintf("Post remaining %d comments", len(withheld))
		if len(withheld) == 1 {
			viewLabel = "View 1 withheld comment"
			postLabel = "Post remaining comment"
		}
		b.WriteString(fmt.Sprintf("\n🔍 [%s](%s)  \n📤 [%s](%s)\n", viewLabel, withheldURL, postLabel, postURL))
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
