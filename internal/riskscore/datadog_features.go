package riskscore

import (
	"context"
	"database/sql"
	"math"
)

// DatadogAggregate is the Datadog production-signals summary for one
// review, rolling datadog_signals up into category-level features. Zero
// value means "no Datadog data" (no integration configured, no service
// linked, or nothing matched). Unlike the New Relic aggregate this keeps
// file-level and service/dependency-level evidence distinct internally,
// because the correlation level is a first-class part of Datadog's
// production-aware story: only file-level rows are ever attributed to a
// touched file.
type DatadogAggregate struct {
	ErrorDensity         float64 // log1p(sum of file-level datadog_error_count across touched files)
	ServiceErrorRate     float64 // max(datadog_error_rate) across linked services - bounded 0..1
	LatencyRegression    float64 // log1p(max(datadog_p95_latency_ms, datadog_db_query_time_ms))
	ApdexDeficit         float64 // max(datadog_apdex_deficit) - bounded 0..1
	InfraSaturation      float64 // log1p(max(datadog_infra_saturation, datadog_pod_restarts))
	DeployRegressionFlag bool    // true if any datadog_deploy_regression signal is set
	AlertViolationCount  float64 // log1p(sum of datadog_alert_violations and datadog_incident_count)
	SLOBurn              float64 // max(datadog_slo_burn) - bounded 0..1
	DependencyErrors     float64 // log1p(sum of datadog_dependency_errors, Level-3 evidence)
}

// FileAttributableDatadogSignalTypes are the signal_type values that may
// carry a real file_path (correlation_level='file'). Exported so
// internal/policyengine/engine.go's blast-radius/artifact queries use the
// same list this aggregate does.
var FileAttributableDatadogSignalTypes = []string{
	"datadog_error_count", "datadog_p95_latency_ms",
}

// LoadDatadogSignals aggregates datadog_signals rows into a single
// DatadogAggregate for the risk model. File-attributable rows join on the
// review's touched files; service- and dependency-scoped rows join on
// every service linked to the repository regardless of file. Returns a
// zero DatadogAggregate (never an error) when repositoryID is 0 or no
// matching rows exist -- a missing Datadog integration must never fail or
// distort scoring.
func LoadDatadogSignals(ctx context.Context, db *sql.DB, orgID, repositoryID int64, files []string) (DatadogAggregate, error) {
	var agg DatadogAggregate
	if repositoryID == 0 {
		return agg, nil
	}

	var errorSum float64
	var maxErrorRate, maxLatency, maxApdex, maxInfra, maxSLO, maxDependency float64
	var alertSum float64
	var deployRegressed bool

	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT ON (
			service_name, signal_type,
			COALESCE(file_path, ''), COALESCE(function_name, ''), COALESCE(peer_service, '')
		)
			signal_type, correlation_level, value, event_count
		FROM datadog_signals
		WHERE org_id = $1 AND repository_id = $2
		  AND (
		    (correlation_level = 'file' AND signal_type = ANY($3) AND file_path = ANY($4))
		    OR correlation_level IN ('service', 'dependency')
		  )
		ORDER BY
			service_name, signal_type,
			COALESCE(file_path, ''), COALESCE(function_name, ''), COALESCE(peer_service, ''),
			window_start DESC`,
		orgID, repositoryID, FileAttributableDatadogSignalTypes, files)
	if err != nil {
		return DatadogAggregate{}, nil
	}
	defer rows.Close()

	for rows.Next() {
		var signalType, level string
		var value float64
		var eventCount int
		if scanErr := rows.Scan(&signalType, &level, &value, &eventCount); scanErr != nil {
			continue
		}
		switch signalType {
		case "datadog_error_count":
			if level == "file" {
				errorSum += float64(eventCount)
			}
		case "datadog_error_rate":
			maxErrorRate = math.Max(maxErrorRate, value)
		case "datadog_p95_latency_ms", "datadog_db_query_time_ms":
			maxLatency = math.Max(maxLatency, value)
		case "datadog_apdex_deficit":
			maxApdex = math.Max(maxApdex, value)
		case "datadog_infra_saturation", "datadog_pod_restarts":
			maxInfra = math.Max(maxInfra, value)
		case "datadog_deploy_regression":
			if value > 0 {
				deployRegressed = true
			}
		case "datadog_alert_violations", "datadog_incident_count":
			alertSum += value
		case "datadog_slo_burn":
			maxSLO = math.Max(maxSLO, value)
		case "datadog_dependency_errors":
			maxDependency += value
		}
	}

	agg.ErrorDensity = math.Log1p(errorSum)
	agg.ServiceErrorRate = clampUnit(maxErrorRate)
	agg.LatencyRegression = math.Log1p(maxLatency)
	agg.ApdexDeficit = clampUnit(maxApdex)
	agg.InfraSaturation = math.Log1p(maxInfra)
	agg.DeployRegressionFlag = deployRegressed
	agg.AlertViolationCount = math.Log1p(alertSum)
	agg.SLOBurn = clampUnit(maxSLO)
	agg.DependencyErrors = math.Log1p(maxDependency)
	return agg, nil
}
