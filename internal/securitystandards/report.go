package securitystandards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/lib/pq"
	"sort"
	"time"
)

// ErrReviewNotFound is returned when the review does not exist in the org.
var ErrReviewNotFound = errors.New("review not found")

// Result values for a scan.
const (
	ResultNoViolations = "NO_VIOLATIONS_DETECTED"
	ResultViolations   = "VIOLATIONS_DETECTED"
	ResultNotChecked   = "NOT_CHECKED"
)

// CheckedStandard is a standard that was active when the review ran.
type CheckedStandard struct {
	ID      int64  `json:"id"`
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Violation is one finding mapped to one control.
type Violation struct {
	StandardSlug string `json:"standard_slug"`
	ControlRef   string `json:"control_ref"`
	ControlTitle string `json:"control_title"`
	CWE          int    `json:"cwe"`
	Basis        string `json:"basis"`
	SourceURL    string `json:"source_url"`
	FilePath     string `json:"file_path"`
	Line         int    `json:"line"`
	Severity     string `json:"severity"`
}

// FalsePositive is a finding a named person reviewed and dismissed. It is kept
// (never deleted) so a certificate can show what was detected and who vouched
// that it was not a real problem, and why.
type FalsePositive struct {
	CWE      int    `json:"cwe"`
	FilePath string `json:"file_path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	// Rules are the controls the finding would have counted against.
	Rules    []FalsePositiveRule `json:"rules,omitempty"`
	Reason   string              `json:"reason"`
	MarkedBy TriageActor         `json:"marked_by"`
	MarkedAt string              `json:"marked_at"`
}

// FalsePositiveRule names a control a dismissed finding mapped to.
type FalsePositiveRule struct {
	StandardSlug string `json:"standard_slug"`
	ControlRef   string `json:"control_ref"`
	ControlTitle string `json:"control_title,omitempty"`
}

// TriageActor identifies who triaged a finding.
type TriageActor struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
	Name   string `json:"name,omitempty"`
}

// StandardSummary is the per-standard counter.
type StandardSummary struct {
	CheckedStandard
	Coverage   string `json:"coverage"`
	Violations int    `json:"violations"`
	// Result and ControlsViolated make each standard self-describing in the
	// certificate. omitempty keeps certificates issued before these fields
	// existed hashing identically, so they still verify.
	Result           string   `json:"result,omitempty"`
	ControlsViolated []string `json:"controls_violated,omitempty"`
	// RulesChecked is how many rules of this standard the scan could flag
	// (those LiveReview's catalog maps a weakness to); RulesNoViolation lists
	// the ones where nothing was reported. Titles are kept only for small
	// standards to bound the signed payload.
	RulesChecked     int       `json:"rules_checked,omitempty"`
	RulesNoViolation []RuleRef `json:"rules_no_violation,omitempty"`
}

// RuleRef names a rule (control) of a standard.
type RuleRef struct {
	Ref   string `json:"ref"`
	Title string `json:"title,omitempty"`
}

// smallStandardRules is the largest standard whose rule titles are embedded in a certificate.
const smallStandardRules = 30

// UnmappedWeakness is a CWE finding no enabled standard covers.
type UnmappedWeakness struct {
	CWE      int    `json:"cwe"`
	FilePath string `json:"file_path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
}

// ReviewedCommit is a commit (or range) the review covered. A PR scan covers
// every commit in the PR, which is why a single hash is not enough.
type ReviewedCommit struct {
	Ref  string `json:"ref"`
	Type string `json:"type"` // "commit" | "range"
}

// ReviewReport is the standards view of one review: what was checked, per
// standard counters and every violation. It is the input to certificates.
type ReviewReport struct {
	ReviewID   int64  `json:"review_id"`
	Repository string `json:"repository"`
	// RepositoryID is the LiveReview repository record for this review (nil when it cannot be
	// resolved), so the UI can link to the repository's settings. Not part of certificates.
	RepositoryID *int64             `json:"repository_id,omitempty"`
	CommitHash   string             `json:"commit_hash"`
	Commits      []ReviewedCommit   `json:"commits"`
	PRURL        string             `json:"pr_mr_url"`
	Status       string             `json:"status"`
	CheckedAt    string             `json:"checked_at"`
	Sources      []string           `json:"sources"`
	Result       string             `json:"result"`
	Standards    []StandardSummary  `json:"standards"`
	Violations   []Violation        `json:"violations"`
	Unmapped     []UnmappedWeakness `json:"unmapped_weaknesses"`
	// FalsePositives are findings dismissed by a named person. They are
	// excluded from Violations, Unmapped, counters and Result.
	FalsePositives []FalsePositive `json:"false_positives"`
}

// LoadReviewReport builds the report for a review, scoped to orgID.
func LoadReviewReport(ctx context.Context, db *sql.DB, orgID, reviewID int64) (*ReviewReport, error) {
	r := &ReviewReport{ReviewID: reviewID, Sources: []string{}, Standards: []StandardSummary{}, Violations: []Violation{}, Unmapped: []UnmappedWeakness{}, FalsePositives: []FalsePositive{}}

	var repo, commit, pr, status sql.NullString
	var connectorID sql.NullInt64
	var meta []byte
	err := db.QueryRowContext(ctx, `
		SELECT repository, commit_hash, pr_mr_url, status, connector_id, COALESCE(metadata, '{}'::jsonb)
		FROM reviews WHERE id = $1 AND org_id = $2`, reviewID, orgID).Scan(&repo, &commit, &pr, &status, &connectorID, &meta)
	if err == sql.ErrNoRows {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Repository, r.CommitHash, r.PRURL, r.Status = repo.String, commit.String, pr.String, status.String

	// Best effort: reviews store the repository by name; resolve it within the org (and connector
	// when the review has one) so the UI can link to its settings.
	var repoID sql.NullInt64
	if err := db.QueryRowContext(ctx, `
		SELECT id FROM repositories
		WHERE org_id = $1 AND full_name = $2 AND ($3::bigint IS NULL OR connector_id = $3)
		ORDER BY id LIMIT 1`, orgID, repo.String, connectorID).Scan(&repoID); err == nil && repoID.Valid {
		r.RepositoryID = &repoID.Int64
	}

	crows, err := db.QueryContext(ctx,
		`SELECT ref, ref_type FROM review_commits WHERE org_id = $1 AND review_id = $2 ORDER BY id`, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	defer crows.Close()
	for crows.Next() {
		var c ReviewedCommit
		if err := crows.Scan(&c.Ref, &c.Type); err != nil {
			return nil, err
		}
		r.Commits = append(r.Commits, c)
	}
	if err := crows.Err(); err != nil {
		return nil, err
	}

	var m struct {
		Checked *struct {
			Standards []CheckedStandard `json:"standards"`
			CheckedAt string            `json:"checked_at"`
			Sources   []string          `json:"sources"`
		} `json:"security_standards_checked"`
	}
	if err := json.Unmarshal(meta, &m); err != nil {
		return nil, err
	}
	if m.Checked == nil || len(m.Checked.Standards) == 0 {
		r.Result = ResultNotChecked
		return r, nil
	}
	r.CheckedAt = m.Checked.CheckedAt
	if m.Checked.Sources != nil {
		r.Sources = m.Checked.Sources
	}

	coverage := map[int64]string{}
	crow, err := db.QueryContext(ctx, `SELECT id, coverage FROM security_standards`)
	if err != nil {
		return nil, err
	}
	for crow.Next() {
		var id int64
		var cov string
		if err := crow.Scan(&id, &cov); err != nil {
			crow.Close()
			return nil, err
		}
		coverage[id] = cov
	}
	crow.Close()

	dismissed, err := loadDismissed(ctx, db, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	fpIndex := map[findingKey]int{}

	rows, err := db.QueryContext(ctx, `
		SELECT f.cwe_id, f.file_path, f.line_number, f.severity,
		       st.id, st.slug, c.control_ref, c.title, c.source_url, m.mapping_basis
		FROM review_security_findings f
		LEFT JOIN security_controls c ON c.id = f.control_id
		LEFT JOIN security_standards st ON st.id = f.standard_id
		LEFT JOIN security_cwe_controls m ON m.control_id = f.control_id AND m.cwe_id = f.cwe_id
		WHERE f.org_id = $1 AND f.review_id = $2
		ORDER BY st.id NULLS LAST, c.control_ref, f.file_path, f.line_number, f.cwe_id`, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := map[int64]int{}
	checked := map[int64]bool{}
	for _, s := range m.Checked.Standards {
		checked[s.ID] = true
	}
	for rows.Next() {
		var cwe, line int
		var file, sev string
		var stID sql.NullInt64
		var slug, ref, title, url, basis sql.NullString
		if err := rows.Scan(&cwe, &file, &line, &sev, &stID, &slug, &ref, &title, &url, &basis); err != nil {
			return nil, err
		}
		key := findingKey{file, line, cwe}
		if fp, ok := dismissed[key]; ok {
			// Dismissed by a person: report once per finding, never as a violation.
			idx, seen := fpIndex[key]
			if !seen {
				cp := *fp
				cp.Severity = sev
				r.FalsePositives = append(r.FalsePositives, cp)
				idx = len(r.FalsePositives) - 1
				fpIndex[key] = idx
			}
			if stID.Valid && checked[stID.Int64] {
				r.FalsePositives[idx].Rules = append(r.FalsePositives[idx].Rules,
					FalsePositiveRule{StandardSlug: slug.String, ControlRef: ref.String, ControlTitle: CleanTitle(title.String)})
			}
			continue
		}
		if !stID.Valid {
			r.Unmapped = append(r.Unmapped, UnmappedWeakness{CWE: cwe, FilePath: file, Line: line, Severity: sev})
			continue
		}
		if !checked[stID.Int64] {
			continue // standard no longer part of this scan's snapshot
		}
		counts[stID.Int64]++
		r.Violations = append(r.Violations, Violation{
			StandardSlug: slug.String, ControlRef: ref.String, ControlTitle: CleanTitle(title.String), CWE: cwe,
			Basis: basis.String, SourceURL: url.String, FilePath: file, Line: line, Severity: sev,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	controlsBySlug := map[string][]string{}
	seenControl := map[string]bool{}
	for _, v := range r.Violations {
		k := v.StandardSlug + "\x00" + v.ControlRef
		if !seenControl[k] {
			seenControl[k] = true
			controlsBySlug[v.StandardSlug] = append(controlsBySlug[v.StandardSlug], v.ControlRef)
		}
	}
	// Every rule of each checked standard that the scan could flag.
	stIDs := make([]int64, 0, len(m.Checked.Standards))
	for _, s := range m.Checked.Standards {
		stIDs = append(stIDs, s.ID)
	}
	type ruleRow struct{ ref, title string }
	rulesByStandard := map[int64][]ruleRow{}
	rrows, err := db.QueryContext(ctx, `
		SELECT c.standard_id, c.control_ref, c.title FROM security_controls c
		WHERE c.standard_id = ANY($1)
		  AND EXISTS (SELECT 1 FROM security_cwe_controls m WHERE m.control_id = c.id)
		ORDER BY c.standard_id, c.id`, pq.Array(stIDs))
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	for rrows.Next() {
		var sid int64
		var rr ruleRow
		if err := rrows.Scan(&sid, &rr.ref, &rr.title); err != nil {
			return nil, err
		}
		rulesByStandard[sid] = append(rulesByStandard[sid], rr)
	}
	if err := rrows.Err(); err != nil {
		return nil, err
	}

	for _, s := range m.Checked.Standards {
		sum := StandardSummary{CheckedStandard: s, Coverage: coverage[s.ID], Violations: counts[s.ID], Result: ResultNoViolations}
		if counts[s.ID] > 0 {
			sum.Result = ResultViolations
			sum.ControlsViolated = controlsBySlug[s.Slug]
			sort.Strings(sum.ControlsViolated)
		}
		rules := rulesByStandard[s.ID]
		sum.RulesChecked = len(rules)
		violatedSet := map[string]bool{}
		for _, ref := range sum.ControlsViolated {
			violatedSet[ref] = true
		}
		for _, rr := range rules {
			if violatedSet[rr.ref] {
				continue
			}
			ref := RuleRef{Ref: CleanTitle(rr.ref)}
			if len(rules) <= smallStandardRules {
				ref.Title = CleanTitle(rr.title)
			}
			sum.RulesNoViolation = append(sum.RulesNoViolation, ref)
		}
		r.Standards = append(r.Standards, sum)
	}
	sort.Slice(r.Standards, func(i, j int) bool { return r.Standards[i].ID < r.Standards[j].ID })

	r.Result = ResultNoViolations
	if len(r.Violations) > 0 {
		r.Result = ResultViolations
	}
	if r.CheckedAt == "" {
		r.CheckedAt = time.Time{}.Format(time.RFC3339)
	}
	return r, nil
}
