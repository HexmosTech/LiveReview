package riskscore

import (
	"context"
	"database/sql"
	"math"
)

// NewRelicAggregate is the New Relic production-signals summary for one
// review, rolling newrelic_signals up into 8 category-level features
// (not one per signal_type - most orgs will only have a few types
// populated, see the New Relic integration plan's taxonomy). Zero value
// means "no New Relic data" (no integration configured, no entity
// linked, or nothing matched) - ExtractFeatures reads that as zeros,
// the same convention SentryAggregate{}/BlastStats{} already use.
type NewRelicAggregate struct {
	ErrorDensity         float64 // log1p(sum of error_group_count/browser_js_error_rate/mobile_crash_rate/span_error_rate across matched files)
	ApdexDeficit         float64 // max(apdex_deficit) across linked APM entities - bounded 0..1
	LatencyRegression    float64 // log1p(max(p95_latency_ms, synthetic_latency_ms) across linked entities)
	InfraSaturation      float64 // log1p(max(host_cpu_saturation, host_memory_saturation, pod_restart_count, pod_oom_killed_count))
	SyntheticFailureRate float64 // max(synthetic_failure_rate) across linked synthetic monitors - bounded 0..1
	DeployRegressionFlag bool    // true if any linked entity has a deploy_regression_flag signal set
	AlertViolationCount  float64 // log1p(sum of alert_violation_count)
	PerformanceRiskScore float64 // max(performance_risk_score) - 0 when the account lacks Advanced Compute
}

// FileAttributableSignalTypes are the signal_type values that carry a
// real file_path/function_name (error-type and span-error signals,
// see the integration's mapping mechanism) - these join against the
// review's touched files. apdex_deficit/p95_latency_ms/db_query_time_ms
// join in here too: Transaction events carry no file attribute of their
// own, but pullAndUpsert (internal/newrelicintegration/sync.go) backfills
// their file_path from an error-type signal for the same function within
// the same pull, when one exists - so a function that has errored before
// gets its performance signals file-attributed too, while one that never
// has stays correctly file_path NULL and falls through to entity-scoped
// aggregation below. Every other signal_type is entity-scoped (no code
// location, by design) and is instead aggregated across every entity
// linked to the repository, regardless of touched files. Exported so
// internal/policyengine/engine.go's blast-radius enrichment query can use
// the exact same list this aggregate does.
var FileAttributableSignalTypes = []string{
	"error_group_count", "browser_js_error_rate", "mobile_crash_rate", "span_error_rate", "log_error_count",
	"apdex_deficit", "p95_latency_ms", "db_query_time_ms",
}

// LoadNewRelicSignals aggregates newrelic_signals rows into a single
// NewRelicAggregate for the risk model: file-attributable signal types
// join on the review's touched files (file_path = ANY(files)),
// entity-scoped signal types join on every entity linked to the
// repository regardless of file. Returns a zero NewRelicAggregate
// (never an error) when repositoryID is 0 or no matching rows exist -
// a missing New Relic integration must never fail or distort scoring.
func LoadNewRelicSignals(ctx context.Context, db *sql.DB, orgID, repositoryID int64, files []string) (NewRelicAggregate, error) {
	var agg NewRelicAggregate
	if repositoryID == 0 {
		return agg, nil
	}

	var errorSum float64
	var maxApdexDeficit, maxLatency, maxInfra, maxSynthetic, maxPerfRisk float64
	var alertSum float64
	var deployRegressed bool

	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT ON (entity_guid, signal_type, COALESCE(file_path, ''), COALESCE(function_name, ''))
			signal_type, value
		FROM newrelic_signals
		WHERE org_id = $1 AND repository_id = $2
		  AND (
		    (signal_type = ANY($3) AND file_path = ANY($4))
		    OR signal_type != ALL($3)
		  )
		ORDER BY entity_guid, signal_type, COALESCE(file_path, ''), COALESCE(function_name, ''), window_start DESC`,
		orgID, repositoryID, FileAttributableSignalTypes, files)
	if err != nil {
		return NewRelicAggregate{}, nil
	}
	defer rows.Close()

	for rows.Next() {
		var signalType string
		var value float64
		if scanErr := rows.Scan(&signalType, &value); scanErr != nil {
			continue
		}
		switch signalType {
		case "error_group_count", "browser_js_error_rate", "mobile_crash_rate", "span_error_rate", "log_error_count":
			errorSum += value
		case "apdex_deficit":
			maxApdexDeficit = math.Max(maxApdexDeficit, value)
		case "p95_latency_ms", "synthetic_latency_ms":
			maxLatency = math.Max(maxLatency, value)
		case "host_cpu_saturation", "host_memory_saturation", "pod_restart_count", "pod_oom_killed_count":
			maxInfra = math.Max(maxInfra, value)
		case "synthetic_failure_rate":
			maxSynthetic = math.Max(maxSynthetic, value)
		case "deploy_regression_flag":
			if value > 0 {
				deployRegressed = true
			}
		case "alert_violation_count":
			alertSum += value
		case "performance_risk_score":
			maxPerfRisk = math.Max(maxPerfRisk, value)
		}
	}

	agg.ErrorDensity = math.Log1p(errorSum)
	agg.ApdexDeficit = clampUnit(maxApdexDeficit)
	agg.LatencyRegression = math.Log1p(maxLatency)
	agg.InfraSaturation = math.Log1p(maxInfra)
	agg.SyntheticFailureRate = clampUnit(maxSynthetic)
	agg.DeployRegressionFlag = deployRegressed
	agg.AlertViolationCount = math.Log1p(alertSum)
	agg.PerformanceRiskScore = maxPerfRisk
	return agg, nil
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
