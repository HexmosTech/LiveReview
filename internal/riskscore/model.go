package riskscore

import (
	"encoding/json"
	"io"
	"math"

	"github.com/cdipaolo/goml/base"
	"github.com/cdipaolo/goml/linear"
)

// Weights is one model's weight vector, laid out exactly as goml's
// Logistic.Parameters: index 0 is the bias, index i+1 is the weight for
// FeatureSpecs[i]. A row in risk_model_versions.weights_json is a []float64 of
// length FeatureCount()+1.
type Weights []float64

// AnchorLambda is the prior-anchor strength constant. The effective anchor on a
// batch refit is AnchorStrength(n) = lambda / (lambda + n), so with no labeled
// outcomes the fitted model stays at the common-sense prior, and by a few
// hundred outcomes the prior's pull is negligible.
const AnchorLambda = 1.0

// Prior returns the hand-set common-sense seed weights (docs/risk-policy-engine.md
// §3 "Cold start"). Blast-radius magnitude and critical-finding count dominate,
// security findings are weighted up, info-level findings and small diffs are
// weighted near zero. This is the starting point every org's model begins from
// and is anchored back to.
//
// Every count/sum feature below is log1p-compressed by ExtractFeatures (see its
// doc comment) except br_max/br_weighted_avg (genuinely bounded already) and
// llm_class_risk (already a bounded ordinal). These weights are retuned to that
// compressed scale: for each, `new_weight = intended_contribution_at_reference /
// log1p(reference)`, where `reference` is that feature's realistic high end
// (informed by real production data - e.g. warning_count observed up to 37,
// critical_count up to 12, br_sum up to ~4840 - rounded up for headroom) and
// `intended_contribution_at_reference` preserves the old weight's relative
// priority (critical dominates > security weighted up > correctness/reliability
// > performance > the rest modest), just evaluated at the reference instead of
// at the raw (unbounded) value. This replaces the previous br_sum weight, which
// assumed a 0-100 range for what is actually an unbounded sum across every
// blast-radius hunk in the diff - real values reaching into the thousands fed
// the sigmoid a z far past the ~37 threshold where float64 can no longer
// represent 1+exp(-z) as anything but exactly 1.0, pinning every sufficiently
// large review's score to a literal, indistinguishable ceiling (see the
// production investigation that found this: org 3's entire score history was
// exactly 1.0). Score/scoreRaw additionally clamp the final z to [-zClampAbs,
// zClampAbs] as a hard backstop independent of these weights ever being wrong
// again.
func Prior() Weights {
	w := make(Weights, FeatureCount()+1)
	w[0] = -0.5  // bias: slight default toward "safe"
	w[1] = 0.24  // br_sum, log1p'd (reference ~5000; preserves the old design's intended "fully maxed assumed-0-100-range" contribution of 2.0)
	w[2] = 0.01  // br_max (unchanged - a MAX can't run away the way a SUM/COUNT can)
	w[3] = 0.01  // br_weighted_avg (unchanged - same reasoning as br_max)
	w[4] = 0.42  // br_high_count, log1p'd (reference 10)
	w[5] = 1.6   // critical_count, log1p'd (reference 15; dominates)
	w[6] = 0.24  // warning_count, log1p'd (reference 40)
	w[7] = 1.0   // security_count, log1p'd (reference 15; weighted up)
	w[8] = 0.10  // files_changed (already log1p'd, unchanged)
	w[9] = 0.05  // lines_added   (already log1p'd, unchanged)
	w[10] = 0.30 // llm_class_risk (already a bounded ordinal, unchanged)
	// Per-taxonomy-category counts, log1p'd (reference 15 each): correctness/
	// reliability findings matter almost as much as security, performance
	// next, the rest start modest — the same ladder the UI's default category
	// multipliers (below) express.
	w[11] = 0.54 // reliability_count
	w[12] = 0.54 // correctness_count
	w[13] = 0.36 // performance_count
	w[14] = 0.22 // scalability_count
	w[15] = 0.22 // compliance_governance_count
	w[16] = 0.18 // maintainability_count
	w[17] = 0.18 // architecture_count
	w[18] = 0.18 // developer_experience_count
	w[19] = 0.18 // cost_count
	// Sentry production-signals features (docs/sentry-signals plan),
	// appended strictly after w[19] - never touching the 19 weights above.
	// Deliberately conservative seeds: this is a brand-new, mostly-empty
	// signal for most orgs (no Sentry integration configured yet), so each
	// weight stays well below the established findings-based weights above
	// until real labeled outcomes correct them via refit/online learning.
	w[20] = 0.30 // sentry_error_density, log1p'd (reference ~15 errors across touched files)
	w[21] = 0.20 // sentry_blast_radius, log1p'd (reference ~15 affected users)
	w[22] = 0.40 // sentry_regression_flag (bounded 0/1 - a known post-release regression on a touched file is a meaningful signal)
	w[23] = 0.20 // sentry_seer_fixability (already a bounded 0-1 Seer score, unchanged)
	w[24] = 0.10 // sentry_breadcrumb_depth, log1p'd (reference ~20 breadcrumbs; weakest signal of the five, kept modest)
	// New Relic production-signals features (docs/newrelic-signals plan),
	// appended strictly after w[24] - never touching the weights above.
	// Same deliberately conservative posture as the Sentry weights: a
	// brand-new, mostly-empty signal for most orgs until real labeled
	// outcomes correct them via refit/online learning.
	w[25] = 0.30 // newrelic_error_density, log1p'd (reference ~15 errors/crashes across touched files, same reference as sentry_error_density)
	w[26] = 0.35 // newrelic_apdex_deficit (already bounded 0-1 - a fully-frustrated Apdex on a touched service is a meaningful signal, weighted close to sentry_regression_flag)
	w[27] = 0.20 // newrelic_latency_regression, log1p'd (reference ~2000ms p95)
	w[28] = 0.15 // newrelic_infra_saturation, log1p'd (reference ~90% CPU/mem, or ~10 pod restarts)
	w[29] = 0.15 // newrelic_synthetic_failure_rate (already bounded 0-1)
	w[30] = 0.40 // newrelic_deploy_regression_flag (bounded 0/1 - same weight class as sentry_regression_flag)
	w[31] = 0.10 // newrelic_alert_violation_count, log1p'd (reference ~5 open violations)
	w[32] = 0.05 // newrelic_performance_risk_score - sparse by default (paid "Advanced Compute" add-on), kept small since most orgs read 0
	// Datadog production-signals features (docs/datadog-signals plan),
	// appended strictly after w[32] - never touching the weights above.
	// Same deliberately conservative posture as Sentry/New Relic.
	w[33] = 0.30 // datadog_error_density, log1p'd (reference ~15 file-level errors across touched files)
	w[34] = 0.25 // datadog_service_error_rate (already bounded 0-1)
	w[35] = 0.20 // datadog_latency_regression, log1p'd (reference ~2000ms p95)
	w[36] = 0.35 // datadog_apdex_deficit (already bounded 0-1)
	w[37] = 0.15 // datadog_infra_saturation, log1p'd (reference ~90% CPU/mem or ~10 restarts)
	w[38] = 0.40 // datadog_deploy_regression_flag (bounded 0/1 - same weight class as sentry/newrelic regression flags)
	w[39] = 0.10 // datadog_alert_violation_count, log1p'd (reference ~5 alerts/incidents)
	w[40] = 0.25 // datadog_slo_burn (already bounded 0-1)
	w[41] = 0.10 // datadog_dependency_errors, log1p'd (Level-3 evidence, kept modest)
	return w
}

// AnchorStrength returns the blend factor toward the prior for n labeled
// outcomes: 1.0 with no data (fully prior), decaying as n grows.
func AnchorStrength(n int) float64 {
	return AnchorLambda / (AnchorLambda + float64(n))
}

// zClampAbs bounds the weighted sum fed to sigmoid. float64 can no longer
// represent 1+exp(-z) as anything but exactly 1.0 once |z| passes roughly 36-37
// (exp(-37) ≈ 8.5e-17, below float64's ~2.22e-16 epsilon relative to 1.0) — that
// is the real danger zone this clamp exists to stay well clear of. 25 leaves a
// wide safety margin below it (sigmoid(25) ≈ 0.99999999986, still 11 nines of
// real precision, nowhere near collapsing to literally 1.0) while leaving
// enough headroom that real, differentiated high-risk reviews don't collapse
// into each other at the clamp boundary the way the original br_sum bug did at
// the sigmoid's true ceiling — confirmed against the real production feature
// vectors in saturation_test.go, where the most extreme real review observed
// still lands comfortably under this clamp. This is a hard backstop against
// any future weight, category-override (sliders go 0-10x), or feature-scale
// mistake ever again producing a score pinned to a literal ceiling/floor —
// independent of whether Prior()'s tuning is ever imperfect. See Prior()'s doc
// comment for the production bug this guards against.
const zClampAbs = 25.0

func clampZ(z float64) float64 {
	if z > zClampAbs {
		return zClampAbs
	}
	if z < -zClampAbs {
		return -zClampAbs
	}
	return z
}

func sigmoid(z float64) float64 {
	if z >= 0 {
		zExp := math.Exp(-z)
		return 1 / (1 + zExp)
	}
	zExp := math.Exp(z)
	return zExp / (1 + zExp)
}

// DefaultCategoryMultiplier is the starting weight-multiplier for a finding
// category before an org has set its own override: blast radius is weighted
// highest of all, since how far a change's effects reach is the strongest
// single risk signal the model has — it applies regardless of finding
// category and often catches what per-category counts miss. Security is
// weighted up next since teams tend to take it most seriously, correctness
// and reliability next, performance next, and everything else neutral (1x).
// An explicit risk_factor_overrides row always takes priority over this.
func DefaultCategoryMultiplier(category string) float64 {
	switch category {
	case "blast_radius":
		return 2.0
	case "security":
		return 1.5
	case "correctness", "reliability":
		return 1.25
	case "performance":
		return 1.1
	default:
		return 1
	}
}

// categoryOverride returns the multiplier for a weight index (0 = bias, no
// category), falling back to DefaultCategoryMultiplier when no explicit
// override is set.
func categoryOverride(overrides map[string]float64, weightIndex int) float64 {
	if weightIndex == 0 {
		return 1
	}
	spec := FeatureSpecs[weightIndex-1]
	if spec.Category == "" {
		return 1
	}
	if overrides != nil {
		if m, ok := overrides[spec.Category]; ok && m > 0 {
			return m
		}
	}
	return DefaultCategoryMultiplier(spec.Category)
}

// Score computes sigmoid(bias + Σ effective_w_i * x_i), where
// effective_w_i = w_i * override_multiplier[category(i)]. A single dot product.
func Score(w Weights, x []float64, overrides map[string]float64) float64 {
	var z float64
	if len(w) > 0 {
		z = w[0] // bias has no category override
	}
	for i := 0; i < len(x) && i+1 < len(w); i++ {
		z += w[i+1] * categoryOverride(overrides, i+1) * x[i]
	}
	return sigmoid(clampZ(z))
}

// scoreRaw is the raw dot product (no overrides), used during training and AUC.
// Clamped the same way as Score so a fit can't learn weights that only behave
// correctly within the clamped regime inconsistently with inference.
func scoreRaw(w Weights, x []float64) float64 {
	var z float64
	if len(w) > 0 {
		z = w[0]
	}
	for i := 0; i < len(x) && i+1 < len(w); i++ {
		z += w[i+1] * x[i]
	}
	return sigmoid(clampZ(z))
}

// BatchFit fits a fresh logistic model over (X, Y) using goml's batch gradient
// ascent (regularization disabled inside goml; the prior anchor is applied as a
// post-fit blend toward the common-sense prior). With no training data it
// returns the prior unchanged.
func BatchFit(X [][]float64, Y []float64, prior Weights, sampleCount int, maxIter int) Weights {
	if len(X) == 0 || len(X) != len(Y) {
		return cloneWeights(prior)
	}
	if maxIter <= 0 {
		maxIter = 200
	}

	model := linear.NewLogistic(base.BatchGA, 1e-3, 0, maxIter, X, Y, FeatureCount())
	model.Output = io.Discard
	if err := model.Learn(); err != nil {
		// goml failed (diverged / bad input): keep the prior rather than a broken model.
		return cloneWeights(prior)
	}

	fitted := Weights(model.Parameters)
	a := AnchorStrength(sampleCount)
	out := make(Weights, len(fitted))
	for i := range fitted {
		out[i] = (1-a)*fitted[i] + a*prior[i]
	}
	return out
}

// OnlineStep applies one stochastic gradient ascent step for a single labeled
// example (the real-time nudge fired when a review_outcomes row lands),
// shrinking toward the prior so a single noisy example can't swing the weights
// away from common sense. Returns a new weight vector (the old one is not
// mutated).
func OnlineStep(w Weights, x []float64, y float64, prior Weights, sampleCount int, alpha float64) Weights {
	if alpha <= 0 {
		alpha = 0.01
	}

	p := scoreRaw(w, x)
	err := y - p

	// Per-step anchor: strong when data is scarce, negligible once calibrated.
	shrink := AnchorLambda / (1 + float64(sampleCount))

	out := cloneWeights(w)
	// bias term (x_0 = 1)
	if len(out) > 0 {
		out[0] += alpha * (err*1 - shrink*(out[0]-prior[0]))
	}
	for i := 0; i < len(x) && i+1 < len(out); i++ {
		out[i+1] += alpha * (err*x[i] - shrink*(out[i+1]-prior[i+1]))
	}
	return out
}

func cloneWeights(w Weights) Weights {
	out := make(Weights, len(w))
	copy(out, w)
	return out
}

// MarshalWeights encodes a weight vector for risk_model_versions.weights_json.
func MarshalWeights(w Weights) ([]byte, error) {
	return json.Marshal([]float64(w))
}

// UnmarshalWeights decodes a weights_json value.
func UnmarshalWeights(raw []byte) (Weights, error) {
	var w Weights
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	return w, nil
}
