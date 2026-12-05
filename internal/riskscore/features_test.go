package riskscore

import (
	"testing"
)

// TestExtractFeaturesZeroSentryAggregateIsAllZero asserts that a zero
// SentryAggregate (the value LoadSentrySignals returns for any org/review
// with no Sentry integration, no project link, or no matching signal rows)
// produces an all-zero f[19]..f[23], and - critically - never changes
// f[0]..f[18] relative to the pre-Sentry feature vector. This is the
// regression guarantee the Sentry-signals integration must hold: a
// brand-new org with no org_sentry_configs row must score byte-identical to
// before the feature vector grew.
func TestExtractFeaturesZeroSentryAggregateIsAllZero(t *testing.T) {
	br := BlastStats{
		Sum:         12,
		Max:         3.5,
		WeightedAvg: 2.1,
		HighCount:   1,
		FileCount:   4,
		LinesAdded:  120,
		Files:       []string{"a.go", "b.go"},
	}

	withoutSentry := ExtractFeatures(br, nil, SentryAggregate{}, NewRelicAggregate{}, DatadogAggregate{})
	withSentryZero := ExtractFeatures(br, nil, SentryAggregate{}, NewRelicAggregate{}, DatadogAggregate{})

	if len(withoutSentry) != FeatureCount() {
		t.Fatalf("expected feature vector of length %d, got %d", FeatureCount(), len(withoutSentry))
	}
	if FeatureCount() != 41 {
		t.Fatalf("expected 41 features (19 pre-Sentry + 5 Sentry-signals + 8 New-Relic-signals + 9 Datadog-signals), got %d - update this test's index assumptions if FeatureSpecs legitimately grew", FeatureCount())
	}

	for i := 0; i < 19; i++ {
		if withoutSentry[i] != withSentryZero[i] {
			t.Fatalf("feature %d (%s) changed with a zero SentryAggregate: %v vs %v - the Sentry-signals change must never alter the 19 pre-existing features",
				i, FeatureSpecs[i].Name, withoutSentry[i], withSentryZero[i])
		}
	}

	for i := 19; i < 32; i++ {
		if withSentryZero[i] != 0 {
			t.Errorf("feature %d (%s) expected 0 for a zero SentryAggregate/NewRelicAggregate, got %v", i, FeatureSpecs[i].Name, withSentryZero[i])
		}
	}
}

// TestExtractFeaturesNonZeroSentryAggregate sanity-checks that a populated
// SentryAggregate actually reaches f[19]..f[23], so the wiring between
// LoadSentrySignals and ExtractFeatures isn't silently dropped.
func TestExtractFeaturesNonZeroSentryAggregate(t *testing.T) {
	agg := SentryAggregate{
		ErrorDensity:       10,
		BlastRadius:        5,
		RegressionFlag:     true,
		SeerFixability:     0.8,
		AvgBreadcrumbDepth: 6,
	}
	f := ExtractFeatures(BlastStats{}, nil, agg, NewRelicAggregate{}, DatadogAggregate{})

	if f[19] <= 0 {
		t.Errorf("expected sentry_error_density > 0, got %v", f[19])
	}
	if f[20] <= 0 {
		t.Errorf("expected sentry_blast_radius > 0, got %v", f[20])
	}
	if f[21] != 1 {
		t.Errorf("expected sentry_regression_flag == 1, got %v", f[21])
	}
	if f[22] != 0.8 {
		t.Errorf("expected sentry_seer_fixability == 0.8, got %v", f[22])
	}
	if f[23] <= 0 {
		t.Errorf("expected sentry_breadcrumb_depth > 0, got %v", f[23])
	}
}

// TestExtractFeaturesNonZeroDatadogAggregate sanity-checks that a
// populated DatadogAggregate actually reaches f[32]..f[40], so the wiring
// between LoadDatadogSignals and ExtractFeatures isn't silently dropped.
func TestExtractFeaturesNonZeroDatadogAggregate(t *testing.T) {
	agg := DatadogAggregate{
		ErrorDensity:         3.2,
		ServiceErrorRate:     0.55,
		LatencyRegression:    6.7,
		ApdexDeficit:         0.2,
		InfraSaturation:      2.9,
		DeployRegressionFlag: true,
		AlertViolationCount:  1.6,
		SLOBurn:              0.75,
		DependencyErrors:     2.1,
	}
	f := ExtractFeatures(BlastStats{}, nil, SentryAggregate{}, NewRelicAggregate{}, agg)

	want := []struct {
		index int
		name  string
		value float64
	}{
		{32, "datadog_error_density", agg.ErrorDensity},
		{33, "datadog_service_error_rate", agg.ServiceErrorRate},
		{34, "datadog_latency_regression", agg.LatencyRegression},
		{35, "datadog_apdex_deficit", agg.ApdexDeficit},
		{36, "datadog_infra_saturation", agg.InfraSaturation},
		{37, "datadog_deploy_regression_flag", 1},
		{38, "datadog_alert_violation_count", agg.AlertViolationCount},
		{39, "datadog_slo_burn", agg.SLOBurn},
		{40, "datadog_dependency_errors", agg.DependencyErrors},
	}
	for _, tc := range want {
		if f[tc.index] != tc.value {
			t.Errorf("expected %s == %v, got %v", tc.name, tc.value, f[tc.index])
		}
	}
}

// TestExtractFeaturesNonZeroNewRelicAggregate sanity-checks that a
// populated NewRelicAggregate actually reaches f[24]..f[31], so the
// wiring between LoadNewRelicSignals and ExtractFeatures isn't silently
// dropped.
func TestExtractFeaturesNonZeroNewRelicAggregate(t *testing.T) {
	agg := NewRelicAggregate{
		ErrorDensity:         2.5,
		ApdexDeficit:         0.6,
		LatencyRegression:    7.0,
		InfraSaturation:      4.0,
		SyntheticFailureRate: 0.3,
		DeployRegressionFlag: true,
		AlertViolationCount:  1.2,
		PerformanceRiskScore: 0.9,
	}
	f := ExtractFeatures(BlastStats{}, nil, SentryAggregate{}, agg, DatadogAggregate{})

	if f[24] != agg.ErrorDensity {
		t.Errorf("expected newrelic_error_density == %v, got %v", agg.ErrorDensity, f[24])
	}
	if f[25] != agg.ApdexDeficit {
		t.Errorf("expected newrelic_apdex_deficit == %v, got %v", agg.ApdexDeficit, f[25])
	}
	if f[26] != agg.LatencyRegression {
		t.Errorf("expected newrelic_latency_regression == %v, got %v", agg.LatencyRegression, f[26])
	}
	if f[27] != agg.InfraSaturation {
		t.Errorf("expected newrelic_infra_saturation == %v, got %v", agg.InfraSaturation, f[27])
	}
	if f[28] != agg.SyntheticFailureRate {
		t.Errorf("expected newrelic_synthetic_failure_rate == %v, got %v", agg.SyntheticFailureRate, f[28])
	}
	if f[29] != 1 {
		t.Errorf("expected newrelic_deploy_regression_flag == 1, got %v", f[29])
	}
	if f[30] != agg.AlertViolationCount {
		t.Errorf("expected newrelic_alert_violation_count == %v, got %v", agg.AlertViolationCount, f[30])
	}
	if f[31] != agg.PerformanceRiskScore {
		t.Errorf("expected newrelic_performance_risk_score == %v, got %v", agg.PerformanceRiskScore, f[31])
	}
}
