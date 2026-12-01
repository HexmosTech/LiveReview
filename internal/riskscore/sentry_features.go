package riskscore

import (
	"context"
	"database/sql"
	"math"
)

// SentryAggregate is the Sentry production-signals summary for one review's
// touched files, aggregated across whichever sentry_file_signals rows match
// (most recent window per file). Zero value means "no Sentry data for any
// touched file" (no integration configured, no project link, or none of the
// touched files have ever errored) - ExtractFeatures reads that as zeros,
// never as risk, the same convention BlastStats{} uses for CLI reviews with
// no blast-radius cache.
type SentryAggregate struct {
	ErrorDensity       float64 // sum of error_count across matched files
	BlastRadius        float64 // max blast_radius across matched files
	RegressionFlag     bool    // true if any matched file has regression_flag set
	SeerFixability     float64 // max seer_fixability across matched files
	AvgBreadcrumbDepth float64 // average of avg_breadcrumb_depth across matched files
}

// LoadSentrySignals aggregates the most recent sentry_file_signals window
// per touched file (file_path = ANY(files), scoped to repositoryID) into a
// single SentryAggregate for the risk model. Returns a zero SentryAggregate
// (never an error) when repositoryID is 0, files is empty, or no matching
// rows exist - a missing Sentry integration must never fail or distort
// scoring.
func LoadSentrySignals(ctx context.Context, db *sql.DB, orgID, repositoryID int64, files []string) (SentryAggregate, error) {
	var agg SentryAggregate
	if repositoryID == 0 || len(files) == 0 {
		return agg, nil
	}

	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT ON (file_path, COALESCE(function_name, ''))
			file_path, error_count, blast_radius, regression_flag, seer_fixability, avg_breadcrumb_depth
		FROM sentry_file_signals
		WHERE org_id = $1 AND repository_id = $2 AND file_path = ANY($3)
		ORDER BY file_path, COALESCE(function_name, ''), window_start DESC`,
		orgID, repositoryID, files)
	if err != nil {
		return SentryAggregate{}, nil
	}
	defer rows.Close()

	var breadcrumbSum float64
	var matched int
	for rows.Next() {
		var filePath string
		var errorCount int
		var blastRadius, seerFixability, avgBreadcrumbDepth float64
		var regressionFlag bool
		if scanErr := rows.Scan(&filePath, &errorCount, &blastRadius, &regressionFlag, &seerFixability, &avgBreadcrumbDepth); scanErr != nil {
			continue
		}
		agg.ErrorDensity += float64(errorCount)
		agg.BlastRadius = math.Max(agg.BlastRadius, blastRadius)
		agg.RegressionFlag = agg.RegressionFlag || regressionFlag
		agg.SeerFixability = math.Max(agg.SeerFixability, seerFixability)
		breadcrumbSum += avgBreadcrumbDepth
		matched++
	}
	if matched > 0 {
		agg.AvgBreadcrumbDepth = breadcrumbSum / float64(matched)
	}
	return agg, nil
}
