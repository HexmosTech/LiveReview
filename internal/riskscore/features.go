// Package riskscore implements the trained risk model behind the auto-approve
// policy engine: feature extraction, an online-learning logistic regression
// (goml's linear.Logistic for batch gradient ascent, plus a custom
// prior-anchored regularizer and category-level weight overrides), and the
// percentile calibration that turns a per-org risk_threshold_percentile into a
// concrete cutoff. See docs/risk-policy-engine.md §3 for the design.
package riskscore

import (
	"context"
	"database/sql"
	"math"
	"strings"

	"github.com/livereview/internal/canonicaldoc"
	"github.com/livereview/pkg/models"
)

// FeatureSpec describes one model feature. The slice is append-only: never
// reorder or remove entries, because old model versions keep scoring with the
// same indices (a feature a model predates simply reads as 0).
type FeatureSpec struct {
	Name     string
	Category string // override category; "" means no category-level override applies
}

// FeatureSpecs is the canonical feature vector. goml adds its own bias term, so
// the feature vector itself carries no intercept; weights are stored as
// [bias, w0, w1, ...] where w_i corresponds to FeatureSpecs[i].
var FeatureSpecs = []FeatureSpec{
	{"br_sum", "blast_radius"},
	{"br_max", "blast_radius"},
	{"br_weighted_avg", "blast_radius"},
	{"br_high_count", "blast_radius"},
	{"critical_count", "critical_findings"},
	{"warning_count", ""},
	{"security_count", "security"},
	{"files_changed", "diff_size"},
	{"lines_added", "diff_size"},
	{"llm_class_risk", ""},
	// Per-taxonomy-category finding counts (internal/prompts/templates.go's
	// TaxonomyClassificationRules is the canonical 10-category list; "security"
	// above already covers that category, these add the other 9). Appended
	// rather than inserted so old model_versions rows keep scoring correctly
	// (Score/scoreRaw/OnlineStep all stop at len(w), reading a historical,
	// shorter weight vector as if these simply weren't there yet).
	{"reliability_count", "reliability"},
	{"correctness_count", "correctness"},
	{"performance_count", "performance"},
	{"scalability_count", "scalability"},
	{"compliance_governance_count", "compliance_governance"},
	{"maintainability_count", "maintainability"},
	{"architecture_count", "architecture"},
	{"developer_experience_count", "developer_experience"},
	{"cost_count", "cost"},
	// Sentry production-signals features (docs/sentry-signals plan): derived
	// from sentry_file_signals rows matched against this review's touched
	// files (see LoadSentrySignals in sentry_features.go). An org with no
	// Sentry integration configured, or a review touching no file Sentry has
	// signals for, reads all-zero here - never risk, matching BlastStats'
	// "no data means no signal" convention.
	{"sentry_error_density", "sentry_signals"},
	{"sentry_blast_radius", "sentry_signals"},
	{"sentry_regression_flag", "sentry_signals"},
	{"sentry_seer_fixability", "sentry_signals"},
	{"sentry_breadcrumb_depth", "sentry_signals"},
	// New Relic production-signals features (docs/newrelic-signals plan):
	// derived from newrelic_signals rows, rolled up into 8 category-level
	// features rather than one per signal_type (see NewRelicAggregate in
	// newrelic_features.go) since most orgs will only have a few signal
	// types populated. An org with no New Relic integration configured
	// reads all-zero here, same "no data means no signal" convention as
	// every other production-signals feature above.
	{"newrelic_error_density", "newrelic_signals"},
	{"newrelic_apdex_deficit", "newrelic_signals"},
	{"newrelic_latency_regression", "newrelic_signals"},
	{"newrelic_infra_saturation", "newrelic_signals"},
	{"newrelic_synthetic_failure_rate", "newrelic_signals"},
	{"newrelic_deploy_regression_flag", "newrelic_signals"},
	{"newrelic_alert_violation_count", "newrelic_signals"},
	{"newrelic_performance_risk_score", "newrelic_signals"},
	// Datadog production-signals features (docs/datadog-signals plan):
	// derived from datadog_signals rows. Appended strictly after the New
	// Relic block - old model_versions rows keep scoring correctly because
	// Score/scoreRaw/OnlineStep stop at len(w), reading a historical,
	// shorter weight vector as if these simply weren't there yet. The
	// correlation level is carried on every signal row, not baked into a
	// feature: service/dependency evidence contributes here, but only
	// file-level rows are ever attached to a specific hunk.
	{"datadog_error_density", "datadog_signals"},
	{"datadog_service_error_rate", "datadog_signals"},
	{"datadog_latency_regression", "datadog_signals"},
	{"datadog_apdex_deficit", "datadog_signals"},
	{"datadog_infra_saturation", "datadog_signals"},
	{"datadog_deploy_regression_flag", "datadog_signals"},
	{"datadog_alert_violation_count", "datadog_signals"},
	{"datadog_slo_burn", "datadog_signals"},
	{"datadog_dependency_errors", "datadog_signals"},
}

// OverrideCategories returns every distinct non-empty category string used by
// FeatureSpecs — i.e. every category a Settings UI slider can target — in
// FeatureSpecs order with duplicates removed. Single source of truth so the
// API/UI never drifts from what scoring actually applies overrides to.
func OverrideCategories() []string {
	seen := make(map[string]bool, len(FeatureSpecs))
	out := make([]string, 0, len(FeatureSpecs))
	for _, f := range FeatureSpecs {
		if f.Category == "" || seen[f.Category] {
			continue
		}
		seen[f.Category] = true
		out = append(out, f.Category)
	}
	return out
}

// FeatureCount returns the number of model features (excluding goml's bias).
func FeatureCount() int { return len(FeatureSpecs) }

// BlastStats is the diff-level blast-radius aggregate the feature extractor
// consumes, loaded from blast_radius_hunks. Zero values mean "no blast radius
// data" (CLI review, disabled cache, or the scoring job hasn't finished yet);
// the policy engine treats that as zeros rather than risk.
type BlastStats struct {
	Sum         float64
	Max         float64
	WeightedAvg float64
	HighCount   int
	FileCount   int
	LinesAdded  int
	// Files is the distinct set of file paths touched by this review's
	// blast-radius hunks, added for the Sentry-signals lookup
	// (riskStage loads this and matches it against sentry_file_signals -
	// see LoadSentrySignals in sentry_features.go). Populated by a
	// follow-up query rather than widening LoadBlastStats' existing
	// single-row aggregate SELECT.
	Files []string
}

// LoadBlastStats reads the blast-radius aggregates for a review from
// blast_radius_hunks, scoped to orgID.
func LoadBlastStats(ctx context.Context, db *sql.DB, orgID, reviewID int64) (BlastStats, error) {
	var br BlastStats
	err := db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(combined), 0),
			COALESCE(MAX(combined), 0),
			COALESCE(SUM(combined * new_lines) / NULLIF(SUM(new_lines), 0), 0),
			COALESCE(COUNT(*) FILTER (WHERE tier = 'blast-radius-high'), 0),
			COALESCE(COUNT(DISTINCT file_path), 0),
			COALESCE(SUM(new_lines), 0)
		FROM blast_radius_hunks
		WHERE review_id = $1 AND org_id = $2`, reviewID, orgID).
		Scan(&br.Sum, &br.Max, &br.WeightedAvg, &br.HighCount, &br.FileCount, &br.LinesAdded)
	if err != nil {
		return br, err
	}

	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT file_path FROM blast_radius_hunks WHERE review_id = $1 AND org_id = $2`, reviewID, orgID)
	if err != nil {
		// Files is purely additive context for the Sentry-signals lookup;
		// never fail the whole (already-successful) blast-stats load over it.
		return br, nil
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		if scanErr := rows.Scan(&f); scanErr == nil {
			br.Files = append(br.Files, f)
		}
	}
	return br, nil
}

// ExtractFeatures builds the length-FeatureCount() feature vector from blast
// radius aggregates, finding-severity counts from the canonical review doc, and
// (when present) the diff-level semantic classification. Feature values are
// lightly bounded/compressed (log1p on counts) so no single feature dominates
// the dot product.
// log1p'd features: every count/sum that is structurally unbounded (grows with
// diff size or finding volume, not capped to a known range) is compressed with
// math.Log1p before it reaches the dot product. br_sum is the feature that
// actually saturated production (a raw SUM(combined) across every blast-radius
// hunk in the diff, real values 1700-4840, against a weight calibrated for an
// assumed 0-100 range) - but every count feature here shares the identical
// structural flaw once a diff/review has enough findings (production data
// already shows warning_count up to 37, critical_count up to 12, both alone
// enough to saturate at their un-compressed weights). br_max, br_weighted_avg
// stay raw because they're genuinely bounded (a MAX or a weighted AVERAGE of a
// per-hunk score can't runaway the way a SUM or a COUNT can); llm_class_risk
// stays raw because it's already a bounded ordinal (0/0.5/1).
func ExtractFeatures(br BlastStats, doc *canonicaldoc.ReviewDoc, sentry SentryAggregate, newrelic NewRelicAggregate, datadog DatadogAggregate) []float64 {
	f := make([]float64, FeatureCount())
	f[0] = math.Log1p(br.Sum)
	f[1] = br.Max
	f[2] = br.WeightedAvg
	f[3] = math.Log1p(float64(br.HighCount))
	if doc != nil {
		f[4] = math.Log1p(float64(doc.Counts.BySeverity["critical"]))
		f[5] = math.Log1p(float64(doc.Counts.BySeverity["warning"]))
		f[6] = math.Log1p(float64(doc.Counts.ByCategory["security"]))
	}
	f[7] = math.Log1p(float64(br.FileCount))
	f[8] = math.Log1p(float64(br.LinesAdded))
	if doc != nil {
		f[9] = classRisk(doc.DiffClassification)
		// doc.Counts.ByCategory keys are the taxonomy labels lower-cased as-is
		// (canonicaldoc.Build), so "Compliance & Governance"/"Developer
		// Experience" keep their space/"&" rather than becoming snake_case.
		f[10] = math.Log1p(float64(doc.Counts.ByCategory["reliability"]))
		f[11] = math.Log1p(float64(doc.Counts.ByCategory["correctness"]))
		f[12] = math.Log1p(float64(doc.Counts.ByCategory["performance"]))
		f[13] = math.Log1p(float64(doc.Counts.ByCategory["scalability"]))
		f[14] = math.Log1p(float64(doc.Counts.ByCategory["compliance & governance"]))
		f[15] = math.Log1p(float64(doc.Counts.ByCategory["maintainability"]))
		f[16] = math.Log1p(float64(doc.Counts.ByCategory["architecture"]))
		f[17] = math.Log1p(float64(doc.Counts.ByCategory["developer experience"]))
		f[18] = math.Log1p(float64(doc.Counts.ByCategory["cost"]))
	}
	f[19] = math.Log1p(sentry.ErrorDensity)
	f[20] = math.Log1p(sentry.BlastRadius)
	if sentry.RegressionFlag {
		f[21] = 1
	}
	f[22] = sentry.SeerFixability
	f[23] = math.Log1p(sentry.AvgBreadcrumbDepth)
	f[24] = newrelic.ErrorDensity
	f[25] = newrelic.ApdexDeficit
	f[26] = newrelic.LatencyRegression
	f[27] = newrelic.InfraSaturation
	f[28] = newrelic.SyntheticFailureRate
	if newrelic.DeployRegressionFlag {
		f[29] = 1
	}
	f[30] = newrelic.AlertViolationCount
	f[31] = newrelic.PerformanceRiskScore
	f[32] = datadog.ErrorDensity
	f[33] = datadog.ServiceErrorRate
	f[34] = datadog.LatencyRegression
	f[35] = datadog.ApdexDeficit
	f[36] = datadog.InfraSaturation
	if datadog.DeployRegressionFlag {
		f[37] = 1
	}
	f[38] = datadog.AlertViolationCount
	f[39] = datadog.SLOBurn
	f[40] = datadog.DependencyErrors
	return f
}

// classRisk maps the diff-level semantic classification to a coarse risk
// ordinal (0 safe, 0.5 mixed, 1 risky). Absent/unknown classification reads 0.
func classRisk(dc *models.DiffClassification) float64 {
	if dc == nil {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(dc.Class)) {
	case "logic-change", "security-sensitive":
		return 1
	case "config-change", "dependency-change", "data-migration":
		return 0.5
	default: // refactor-only, dead-code-removal, docs-only, test-only, unknown
		return 0
	}
}
