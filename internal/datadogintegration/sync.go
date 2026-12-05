package datadogintegration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/livereview/internal/datadogclient"
	"github.com/livereview/internal/riskscore"
)

// correlationLookback mirrors the New Relic integration's window: how far
// after a deploy a signal spike still counts as a post-deploy regression.
const correlationLookback = 48 * time.Hour

// Correlation levels. These are the honesty markers the UI and risk model
// rely on: only 'file' evidence may be attached to a specific hunk.
const (
	CorrelationFile       = "file"
	CorrelationService    = "service"
	CorrelationDependency = "dependency"
)

// Signal is one row destined for datadog_signals.
type Signal struct {
	ServiceName      string
	SignalType       string
	FilePath         string
	FunctionName     string
	PeerService      string
	CorrelationLevel string
	Value            float64
	EventCount       int
	DetailURL        string
}

// SyncResult summarizes one SyncOrg/BackfillRepo run.
type SyncResult struct {
	ServicesSynced int
	EventsImported int
	PRsMatched     int
	Errors         []string
}

// SyncOrg runs the org-wide discovery sweep before pulling fresh signals
// for every enabled service link. Best-effort per link.
func SyncOrg(ctx context.Context, db *sql.DB, orgID int64, lookbackDays int) (*SyncResult, error) {
	storage := NewStorage(db)
	cfg, err := storage.GetConfig(ctx, orgID)
	if err != nil {
		if err == sql.ErrNoRows {
			return &SyncResult{}, nil
		}
		return nil, fmt.Errorf("failed to load datadog config for org %d: %w", orgID, err)
	}
	if !cfg.Enabled {
		return &SyncResult{}, nil
	}
	// A crashed process leaves its in-flight links on "running" forever (the
	// goroutine is gone, so nothing will ever write the terminal state). The
	// backfill budget is 20 minutes, so anything older than 30 is definitely
	// dead - surface it as a retryable error instead of an eternal spinner.
	if res, recoverErr := db.ExecContext(ctx, `
		UPDATE datadog_service_links
		SET backfill_status = 'error',
		    backfill_error = 'import stalled (process restarted or exceeded its deadline); retry',
		    backfill_stage = 'failed',
		    backfill_finished_at = NOW()
		WHERE org_id = $1
		  AND backfill_status = 'running'
		  AND COALESCE(backfill_started_at, created_at) < NOW() - INTERVAL '30 minutes'`, orgID); recoverErr != nil {
		log.Printf("[WARN] datadog sync: failed to recover stalled imports for org %d: %v", orgID, recoverErr)
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[INFO] datadog sync: marked %d stalled import(s) as failed for org %d", n, orgID)
	}
	if lookbackDays <= 0 {
		lookbackDays = cfg.LookbackDays
	}
	if lookbackDays <= 0 {
		lookbackDays = 30
	}

	client := datadogclient.NewClient(cfg.APIKey, cfg.AppKey, datadogclient.Site(cfg.Site))

	if discoverErr := runDiscoverySweep(ctx, db, storage, client, orgID); discoverErr != nil {
		log.Printf("[WARN] datadog sync: discovery sweep failed for org %d: %v", orgID, discoverErr)
	}

	links, err := storage.ListEnabledServiceLinksForOrg(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to load datadog service links for org %d: %w", orgID, err)
	}

	result := &SyncResult{}
	since := time.Now().AddDate(0, 0, -lookbackDays)
	if cfg.LastSyncedAt != nil && cfg.LastSyncedAt.After(since) {
		since = *cfg.LastSyncedAt
	}

	for _, link := range links {
		if link.BackfillStatus == "pending" {
			l := link
			backfillNewLink(ctx, db, storage, orgID, &l)
			continue
		}

		imported, matched, pullErr := pullAndUpsert(ctx, db, client, orgID, link, since, nil)
		if pullErr != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("service %s: %v", link.ServiceName, pullErr))
			continue
		}
		result.ServicesSynced++
		result.EventsImported += imported
		result.PRsMatched += matched

		if err := storage.UpdateBackfillCounters(ctx, link.RepositoryID, link.ServiceName, link.Environment,
			link.EventsImported+imported, link.PRsMatched+matched); err != nil {
			log.Printf("[WARN] datadog sync: failed to update counters for service %s: %v", link.ServiceName, err)
		}
	}

	if err := storage.UpdateLastSyncedAt(ctx, orgID, time.Now()); err != nil {
		log.Printf("[WARN] datadog sync: failed to update last_synced_at for org %d: %v", orgID, err)
	}

	if _, err := db.ExecContext(ctx, `
		DELETE FROM datadog_signals
		WHERE org_id = $1 AND window_end < NOW() - ($2 || ' days')::interval`,
		orgID, lookbackDays); err != nil {
		log.Printf("[WARN] datadog sync: failed to prune old signal windows for org %d: %v", orgID, err)
	}

	return result, nil
}

// BackfillRepo runs a one-off historical pull for a single service link and
// triggers a risk-model refit at the end.
func BackfillRepo(ctx context.Context, db *sql.DB, orgID, repositoryID int64, serviceName, environment string, days int) (result *SyncResult, err error) {
	storage := NewStorage(db)

	cfg, err := storage.GetConfig(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to load datadog config for org %d: %w", orgID, err)
	}
	link, err := storage.GetServiceLink(ctx, repositoryID, serviceName, environment)
	if err != nil {
		return nil, fmt.Errorf("failed to load datadog service link for repo %d service %s: %w", repositoryID, serviceName, err)
	}
	if days <= 0 {
		days = 90
	}
	if environment == "" {
		environment = link.Environment
	}

	startedAt := time.Now()
	if upErr := storage.UpdateBackfillStatus(ctx, repositoryID, serviceName, environment, "running", "", &startedAt, nil, link.EventsImported, link.PRsMatched); upErr != nil {
		log.Printf("[WARN] datadog backfill: failed to mark service %s running: %v", serviceName, upErr)
	}
	_ = storage.UpdateBackfillProgress(ctx, repositoryID, serviceName, environment, 1, "starting")

	result = &SyncResult{}
	// Every API call has its own 45s timeout, but a 90-day backfill is a long
	// sequence of them. Cap the whole run so a pathological service can't sit
	// on "Importing..." indefinitely; the deferred status write then records a
	// retryable error instead.
	const backfillTimeout = 20 * time.Minute
	runCtx, cancelRun := context.WithTimeout(ctx, backfillTimeout)
	defer cancelRun()

	defer func() {
		// Status writes must survive runCtx's cancellation/deadline, and the
		// context they use is created here (not at function start) so it is
		// still fresh when a 20-minute run finally exits.
		finalCtx, cancelFinal := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancelFinal()
		finishedAt := time.Now()
		if r := recover(); r != nil {
			msg := fmt.Sprintf("panic: %v", r)
			_ = storage.UpdateBackfillStatus(finalCtx, repositoryID, serviceName, environment, "error", msg, nil, &finishedAt, result.EventsImported, result.PRsMatched)
			err = fmt.Errorf("datadog backfill panicked: %v", r)
			return
		}
		if err != nil {
			_ = storage.UpdateBackfillStatus(finalCtx, repositoryID, serviceName, environment, "error", err.Error(), nil, &finishedAt, result.EventsImported, result.PRsMatched)
			log.Printf("[WARN] datadog backfill: repo %d service %s failed after %s: %v", repositoryID, serviceName, time.Since(startedAt).Round(time.Second), err)
			return
		}
		_ = storage.UpdateBackfillStatus(finalCtx, repositoryID, serviceName, environment, "done", "", nil, &finishedAt, result.EventsImported, result.PRsMatched)
		log.Printf("[INFO] datadog backfill: repo %d service %s finished in %s (%d signals, %d PRs)",
			repositoryID, serviceName, time.Since(startedAt).Round(time.Second), result.EventsImported, result.PRsMatched)
	}()

	client := datadogclient.NewClient(cfg.APIKey, cfg.AppKey, datadogclient.Site(cfg.Site))
	since := time.Now().AddDate(0, 0, -days)

	// Coarse progress for the UI. Ignore duplicate percentages and never let a
	// progress-write error abort the import itself.
	lastProgress := -1
	progress := func(pct int, stage string) {
		if pct == lastProgress {
			return
		}
		lastProgress = pct
		if upErr := storage.UpdateBackfillProgress(runCtx, repositoryID, serviceName, environment, pct, stage); upErr != nil {
			log.Printf("[WARN] datadog backfill: failed to record progress %d%% (%s) for service %s: %v", pct, stage, serviceName, upErr)
		}
	}

	imported, matched, pullErr := pullAndUpsert(runCtx, db, client, orgID, *link, since, progress)
	if pullErr != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("import timed out after %s; retry with a shorter lookback or check Datadog query latency", backfillTimeout)
		} else {
			err = pullErr
		}
		return result, err
	}
	result.ServicesSynced = 1
	result.EventsImported = imported
	result.PRsMatched = matched
	_ = storage.UpdateBackfillProgress(runCtx, repositoryID, serviceName, environment, 95, "refitting risk model")

	if _, refitErr := riskscore.NewStore(db).Refit(runCtx, orgID); refitErr != nil {
		log.Printf("[WARN] datadog backfill: refit failed for org %d: %v", orgID, refitErr)
	}

	return result, nil
}

// pullAndUpsert pulls every signal category for one service link, merges
// duplicate (file, function, signal_type) rows within the pull, upserts
// datadog_signals, and correlates deployment change events against
// reviews.
func pullAndUpsert(ctx context.Context, db *sql.DB, client *datadogclient.Client, orgID int64, link ServiceLink, since time.Time, progress func(pct int, stage string)) (eventsImported, prsMatched int, err error) {
	step := func(pct int, stage string) {
		if progress != nil {
			progress(pct, stage)
		}
	}

	windowStart := since
	windowEnd := time.Now()
	env := link.Environment
	if env == "" {
		env = "prod"
	}
	svc := link.ServiceName
	serviceURL := client.ServiceURL(svc, env)

	agg := map[string]*Signal{}
	add := func(sig Signal) {
		if sig.ServiceName == "" {
			sig.ServiceName = svc
		}
		if sig.DetailURL == "" {
			sig.DetailURL = serviceURL
		}
		key := strings.Join([]string{sig.SignalType, sig.FilePath, sig.FunctionName, sig.PeerService, sig.CorrelationLevel}, "|")
		if existing, ok := agg[key]; ok {
			switch sig.SignalType {
			case "datadog_error_count", "datadog_dependency_errors", "datadog_pod_restarts":
				existing.Value += sig.Value
				existing.EventCount += sig.EventCount
			default:
				if sig.Value > existing.Value {
					existing.Value = sig.Value
					existing.EventCount = sig.EventCount
				}
			}
			return
		}
		cp := sig
		agg[key] = &cp
	}

	// --- Level 1: Error Tracking issues (file/function resolved) ---
	step(5, "error tracking")
	if issues, issueErr := client.ListErrorIssues(ctx, "service:"+svc, since, windowEnd, 200); issueErr == nil {
		for _, issue := range issues {
			file := normalizeFilePath(issue.FilePath)
			fn := normalizeFunction(issue.FunctionName)
			level := CorrelationFile
			if file == "" {
				level = CorrelationService
			}
			add(Signal{
				SignalType:       "datadog_error_count",
				FilePath:         file,
				FunctionName:     fn,
				CorrelationLevel: level,
				Value:            float64(issue.Count),
				EventCount:       issue.Count,
				DetailURL:        client.ErrorTrackingURLFor(svc, env, file, fn),
			})
		}
	} else {
		log.Printf("[WARN] datadog sync: error tracking pull failed for %s: %v", svc, issueErr)
	}

	// --- Level 1: error spans + latency spans (code.filepath) ---
	step(18, "spans")
	if buckets, e := client.SpanErrorBuckets(ctx, svc, env, since, windowEnd); e == nil {
		for _, b := range buckets {
			if b.Count <= 0 {
				continue
			}
			add(Signal{
				SignalType:       "datadog_error_count",
				FilePath:         normalizeFilePath(b.FilePath),
				FunctionName:     normalizeFunction(b.FunctionName),
				CorrelationLevel: CorrelationFile,
				Value:            float64(b.Count),
				EventCount:       b.Count,
				DetailURL:        client.ErrorTrackingURLFor(svc, env, normalizeFilePath(b.FilePath), normalizeFunction(b.FunctionName)),
			})
		}
	}
	if buckets, e := client.SpanLatencyBuckets(ctx, svc, env, since, windowEnd); e == nil {
		for _, b := range buckets {
			if b.P95Ms <= 0 {
				continue
			}
			add(Signal{
				SignalType:       "datadog_p95_latency_ms",
				FilePath:         normalizeFilePath(b.FilePath),
				FunctionName:     normalizeFunction(b.FunctionName),
				CorrelationLevel: CorrelationFile,
				Value:            b.P95Ms,
				DetailURL:        client.TraceURLFor(svc, env, normalizeFilePath(b.FilePath), normalizeFunction(b.FunctionName)),
			})
		}
	}

	// --- Level 3: dependency errors (peer.service) ---
	step(28, "dependencies")
	if buckets, e := client.SpanDependencyErrors(ctx, svc, env, since, windowEnd); e == nil {
		for _, b := range buckets {
			if b.Count <= 0 || b.PeerService == "" {
				continue
			}
			add(Signal{
				SignalType:       "datadog_dependency_errors",
				PeerService:      b.PeerService,
				CorrelationLevel: CorrelationDependency,
				Value:            float64(b.Count),
				EventCount:       b.Count,
			})
		}
	}

	// --- Level 1: error logs (code.filepath), corroborating ---
	step(38, "logs")
	if buckets, e := client.LogErrorBuckets(ctx, svc, env, "prodwatch", since, windowEnd); e == nil {
		for _, b := range buckets {
			if b.Count <= 0 {
				continue
			}
			add(Signal{
				SignalType:       "datadog_error_count",
				FilePath:         normalizeFilePath(b.FilePath),
				FunctionName:     normalizeFunction(b.FunctionName),
				CorrelationLevel: CorrelationFile,
				Value:            float64(b.Count),
				EventCount:       b.Count,
				DetailURL:        client.ErrorTrackingURLFor(svc, env, normalizeFilePath(b.FilePath), normalizeFunction(b.FunctionName)),
			})
		}
	}

	// --- Level 2: service-level metrics ---
	step(50, "metrics")
	metricSince := since
	if windowEnd.Sub(metricSince) > 24*time.Hour {
		metricSince = windowEnd.Add(-24 * time.Hour) // metric retention is short; latest window is the meaningful one
	}
	p95 := maxMetric(ctx, client, "avg:prodwatch.request.latency_p95_ms{service:"+svc+"}", metricSince, windowEnd)
	errCount := sumMetric(ctx, client, "sum:prodwatch.request.errors{service:"+svc+"}.as_count()", metricSince, windowEnd)
	reqCount := sumMetric(ctx, client, "sum:prodwatch.request.count{service:"+svc+"}.as_count()", metricSince, windowEnd)
	dbP95 := maxMetric(ctx, client, "avg:prodwatch.db.query.p95_ms{service:"+svc+"}", metricSince, windowEnd)
	cpu := maxMetric(ctx, client, "avg:prodwatch.cpu.saturation{service:"+svc+"}", metricSince, windowEnd)
	mem := maxMetric(ctx, client, "avg:prodwatch.memory.saturation{service:"+svc+"}", metricSince, windowEnd)
	restarts := sumMetric(ctx, client, "sum:prodwatch.pod.restarts{service:"+svc+"}.as_count()", metricSince, windowEnd)

	if p95 > 0 {
		add(Signal{SignalType: "datadog_p95_latency_ms", CorrelationLevel: CorrelationService, Value: p95})
		// Latency-derived Apdex proxy: Datadog APM's own apdex series is not
		// guaranteed to exist for every service, so derive a bounded 0..1
		// deficit from the observed p95 against a 500ms "tolerating" mark.
		if deficit := clamp01((p95 - 500) / 1500); deficit > 0 {
			add(Signal{SignalType: "datadog_apdex_deficit", CorrelationLevel: CorrelationService, Value: deficit})
		}
	}
	if reqCount > 0 {
		add(Signal{SignalType: "datadog_error_rate", CorrelationLevel: CorrelationService, Value: clamp01(errCount / reqCount)})
	}
	if dbP95 > 0 {
		add(Signal{SignalType: "datadog_db_query_time_ms", CorrelationLevel: CorrelationService, Value: dbP95})
	}
	if saturation := math.Max(cpu, mem); saturation > 0 {
		add(Signal{SignalType: "datadog_infra_saturation", CorrelationLevel: CorrelationService, Value: saturation})
	}
	if restarts > 0 {
		add(Signal{SignalType: "datadog_pod_restarts", CorrelationLevel: CorrelationService, Value: restarts, EventCount: int(math.Round(restarts))})
	}

	// --- Level 2: monitors / SLOs / incidents ---
	step(62, "monitors, SLOs and incidents")
	if monitors, e := client.ListMonitors(ctx); e == nil {
		alerts := 0
		for _, m := range monitors {
			if tagValue(m.Tags, "service") != svc {
				continue
			}
			if m.OverallState == "Alert" || m.OverallState == "No Data" {
				alerts++
			}
		}
		if alerts > 0 {
			add(Signal{SignalType: "datadog_alert_violations", CorrelationLevel: CorrelationService, Value: float64(alerts), EventCount: alerts})
		}
	}
	if slos, e := client.ListSLOs(ctx); e == nil {
		for _, slo := range slos {
			if tagValue(slo.Tags, "service") != svc {
				continue
			}
			sli, state, hErr := client.SLOHistory(ctx, slo.ID, since, windowEnd)
			if hErr != nil {
				continue
			}
			burn := 0.0
			if slo.TargetThreshold > 0 && sli < slo.TargetThreshold {
				burn = clamp01((slo.TargetThreshold - sli) / slo.TargetThreshold)
			}
			if burn > 0 || state == "breached" {
				if burn == 0 && state == "breached" {
					burn = 1
				}
				add(Signal{SignalType: "datadog_slo_burn", CorrelationLevel: CorrelationService, Value: burn})
			}
		}
	}
	if incidents, e := client.ListIncidents(ctx); e == nil {
		count := 0
		for _, inc := range incidents {
			if inc.State == "resolved" {
				continue
			}
			if incidentMatchesService(inc.Title, svc) {
				count++
			}
		}
		if count > 0 {
			add(Signal{SignalType: "datadog_incident_count", CorrelationLevel: CorrelationService, Value: float64(count), EventCount: count})
		}
	}

	step(78, "storing signals")
	for _, sig := range agg {
		if upsertErr := upsertSignal(ctx, db, orgID, link.RepositoryID, windowStart, windowEnd, *sig); upsertErr != nil {
			log.Printf("[WARN] datadog sync: failed to upsert signal %s for service %s: %v", sig.SignalType, svc, upsertErr)
			continue
		}
		eventsImported++
	}

	// --- Deployments ---
	step(90, "deployments")
	deployments, depErr := client.ListDeployments(ctx, svc, since, windowEnd)
	if depErr != nil {
		log.Printf("[WARN] datadog sync: failed to list deployments for service %s: %v", svc, depErr)
		return eventsImported, prsMatched, nil
	}
	for _, dep := range deployments {
		matched, regressed, correlateErr := correlateDeployment(ctx, db, client, orgID, link.RepositoryID, svc, env, dep)
		if correlateErr != nil {
			log.Printf("[WARN] datadog sync: failed to correlate deployment %q for service %s: %v", dep.Version, svc, correlateErr)
			continue
		}
		prsMatched += matched
		if regressed {
			if uErr := upsertSignal(ctx, db, orgID, link.RepositoryID, windowStart, windowEnd, Signal{
				ServiceName:      svc,
				SignalType:       "datadog_deploy_regression",
				CorrelationLevel: CorrelationService,
				Value:            1,
				EventCount:       1,
				DetailURL:        serviceURL,
			}); uErr == nil {
				eventsImported++
			}
		}
	}

	return eventsImported, prsMatched, nil
}

func upsertSignal(ctx context.Context, db *sql.DB, orgID, repositoryID int64, windowStart, windowEnd time.Time, sig Signal) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO datadog_signals (
			org_id, repository_id, service_name, signal_type, file_path, function_name, peer_service,
			correlation_level, window_start, window_end, value, event_count, detail_url, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW())
		ON CONFLICT (repository_id, service_name, signal_type,
		             (COALESCE(file_path, '')), (COALESCE(function_name, '')), (COALESCE(peer_service, '')), window_start)
		DO UPDATE SET
			correlation_level = EXCLUDED.correlation_level,
			window_end = EXCLUDED.window_end,
			value = EXCLUDED.value,
			event_count = EXCLUDED.event_count,
			detail_url = EXCLUDED.detail_url,
			updated_at = NOW()`,
		orgID, repositoryID, sig.ServiceName, sig.SignalType,
		nullableString(sig.FilePath), nullableString(sig.FunctionName), nullableString(sig.PeerService),
		sig.CorrelationLevel, windowStart, windowEnd, sig.Value, sig.EventCount, nullableString(sig.DetailURL),
	)
	return err
}

// correlateDeployment matches a Datadog deployment's commit against a
// review's head commit (same two-source lookup the Sentry/New Relic
// integrations use) and records a 'datadog' review_outcomes row for any
// match showing a post-deploy regression.
func correlateDeployment(ctx context.Context, db *sql.DB, client *datadogclient.Client, orgID, repositoryID int64, service, env string, dep datadogclient.Deployment) (matched int, regressed bool, err error) {
	if dep.Commit == "" {
		return 0, false, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT r.id
		FROM reviews r
		JOIN pull_requests pr ON pr.id = r.pull_request_id
		WHERE pr.repository_id = $1 AND r.org_id = $2
		  AND r.commit_hash IS NOT NULL AND r.commit_hash <> ''
		  AND ($3 LIKE '%' || r.commit_hash || '%')
		UNION
		SELECT rc.review_id
		FROM review_commits rc
		WHERE rc.repository_id = $1 AND rc.org_id = $2
		  AND ($3 LIKE '%' || rc.ref || '%')`,
		repositoryID, orgID, dep.Commit)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()

	var reviewIDs []int64
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr != nil {
			return 0, false, scanErr
		}
		reviewIDs = append(reviewIDs, id)
	}
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	if len(reviewIDs) == 0 {
		return 0, false, nil
	}

	regressed, signalType, value := postDeployRegression(ctx, client, service, env, dep.Timestamp)
	if !regressed {
		return len(reviewIDs), false, nil
	}

	for _, reviewID := range reviewIDs {
		detail := map[string]interface{}{
			"service":        service,
			"deploy_version": dep.Version,
			"signal_type":    signalType,
			"value":          value,
			"correlation":    CorrelationService,
		}
		reason := fmt.Sprintf("post-deploy regression detected (%s = %.2f) after deploy %s", signalType, value, dep.Version)
		if insErr := insertDatadogOutcome(ctx, db, orgID, reviewID, "incident", reason, detail); insErr != nil {
			log.Printf("[WARN] datadog sync: failed to record outcome for review %d: %v", reviewID, insErr)
		}
	}
	return len(reviewIDs), true, nil
}

// postDeployRegression compares error-rate and p95 latency in the window
// after a deploy against the preceding baseline window. Returns the first
// breached signal.
func postDeployRegression(ctx context.Context, client *datadogclient.Client, service, env string, deployedAt time.Time) (bool, string, float64) {
	if deployedAt.IsZero() {
		return false, "", 0
	}
	now := time.Now()
	postEnd := deployedAt.Add(correlationLookback)
	if postEnd.After(now) {
		postEnd = now
	}
	preStart := deployedAt.Add(-24 * time.Hour)
	if postEnd.Sub(deployedAt) < 10*time.Minute {
		return false, "", 0
	}

	postErr := sumMetric(ctx, client, "sum:prodwatch.request.errors{service:"+service+"}.as_count()", deployedAt, postEnd)
	postReq := sumMetric(ctx, client, "sum:prodwatch.request.count{service:"+service+"}.as_count()", deployedAt, postEnd)
	preErr := sumMetric(ctx, client, "sum:prodwatch.request.errors{service:"+service+"}.as_count()", preStart, deployedAt)
	preReq := sumMetric(ctx, client, "sum:prodwatch.request.count{service:"+service+"}.as_count()", preStart, deployedAt)

	postRate, preRate := 0.0, 0.0
	if postReq > 0 {
		postRate = postErr / postReq
	}
	if preReq > 0 {
		preRate = preErr / preReq
	}
	if postRate >= 0.02 && postRate >= preRate*2 {
		return true, "datadog_error_rate", clamp01(postRate)
	}

	postP95 := maxMetric(ctx, client, "avg:prodwatch.request.latency_p95_ms{service:"+service+"}", deployedAt, postEnd)
	preP95 := maxMetric(ctx, client, "avg:prodwatch.request.latency_p95_ms{service:"+service+"}", preStart, deployedAt)
	if postP95 >= 500 && postP95 >= preP95*1.5 {
		return true, "datadog_p95_latency_ms", postP95
	}
	return false, "", 0
}

// insertDatadogOutcome inserts a review_outcomes row with source='datadog'
// and applies the online-learning nudge, de-duplicated on
// (review_id, service, signal_type).
func insertDatadogOutcome(ctx context.Context, db *sql.DB, orgID, reviewID int64, outcomeType, reason string, detail map[string]interface{}) error {
	service, _ := detail["service"].(string)
	signalType, _ := detail["signal_type"].(string)
	if service != "" && signalType != "" {
		var exists bool
		if err := db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM review_outcomes
				WHERE review_id = $1 AND source = 'datadog'
				  AND detail->>'service' = $2 AND detail->>'signal_type' = $3)`,
			reviewID, service, signalType).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
	}

	detailJSON, err := json.Marshal(detail)
	if err != nil {
		detailJSON = []byte("{}")
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO review_outcomes (review_id, org_id, outcome_type, source, reason, detail)
		VALUES ($1, $2, $3, 'datadog', $4, $5)`,
		reviewID, orgID, outcomeType, reason, detailJSON); err != nil {
		return err
	}
	if err := riskscore.NewStore(db).ApplyOutcome(ctx, orgID, reviewID, outcomeType); err != nil {
		log.Printf("[WARN] datadog sync: ApplyOutcome failed for review %d: %v", reviewID, err)
	}
	return nil
}

// runDiscoverySweep implements mapping tiers 1-2: service-name match (a
// repo named "ProdWatch" matching Datadog services "prodwatch-auth", ...)
// and deploy-marker commit match. Every auto-created link gets its history
// backfilled in the background.
func runDiscoverySweep(ctx context.Context, db *sql.DB, storage *Storage, client *datadogclient.Client, orgID int64) error {
	repos, err := listRepoCandidates(ctx, db, orgID)
	if err != nil {
		return err
	}
	if len(repos) == 0 {
		return nil
	}

	services, err := client.ListServices(ctx, time.Now().AddDate(0, 0, -30), time.Now())
	if err != nil {
		return err
	}

	for _, svc := range services {
		if repo, ok := matchByServiceName(svc, repos); ok {
			if el, upErr := storage.UpsertServiceLink(ctx, orgID, repo.id, svc, "prod", "tag_match", true); upErr != nil {
				log.Printf("[WARN] datadog discovery: failed to auto-link service %s via name match: %v", svc, upErr)
			} else {
				backfillNewLink(ctx, db, storage, orgID, el)
			}
			continue
		}

		deployments, depErr := client.ListDeployments(ctx, svc, time.Now().AddDate(0, 0, -30), time.Now())
		if depErr != nil {
			continue
		}
		if repo, ok := matchByDeployCommit(ctx, db, orgID, deployments, repos); ok {
			if el, upErr := storage.UpsertServiceLink(ctx, orgID, repo.id, svc, "prod", "deploy_match", true); upErr != nil {
				log.Printf("[WARN] datadog discovery: failed to auto-link service %s via deploy match: %v", svc, upErr)
			} else {
				backfillNewLink(ctx, db, storage, orgID, el)
			}
		}
	}
	return nil
}

// backfillNewLink pulls full history for a link the discovery sweep just
// auto-created, asynchronously.
func backfillNewLink(ctx context.Context, db *sql.DB, storage *Storage, orgID int64, el *ServiceLink) {
	if el == nil || el.BackfillStatus != "pending" {
		return
	}
	runningAt := time.Now()
	if err := storage.UpdateBackfillStatus(ctx, el.RepositoryID, el.ServiceName, el.Environment, "running", "", &runningAt, nil, el.EventsImported, el.PRsMatched); err != nil {
		log.Printf("[WARN] datadog discovery: failed to mark service %s running for repo %d: %v", el.ServiceName, el.RepositoryID, err)
		return
	}
	_ = storage.UpdateBackfillProgress(ctx, el.RepositoryID, el.ServiceName, el.Environment, 1, "starting")
	repositoryID, serviceName, environment := el.RepositoryID, el.ServiceName, el.Environment
	go func() {
		if _, err := BackfillRepo(context.Background(), db, orgID, repositoryID, serviceName, environment, 90); err != nil {
			log.Printf("[WARN] datadog discovery: auto-backfill failed for repo %d service %s: %v", repositoryID, serviceName, err)
		}
	}()
}

type repoCandidate struct {
	id       int64
	name     string
	fullName string
	cloneURL string
}

func listRepoCandidates(ctx context.Context, db *sql.DB, orgID int64) ([]repoCandidate, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name, full_name, COALESCE(clone_url, '') FROM repositories WHERE org_id = $1`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var repos []repoCandidate
	for rows.Next() {
		var r repoCandidate
		if scanErr := rows.Scan(&r.id, &r.name, &r.fullName, &r.cloneURL); scanErr != nil {
			return nil, scanErr
		}
		repos = append(repos, r)
	}
	return repos, rows.Err()
}

// matchByServiceName matches a Datadog service name ("prodwatch-auth")
// against a repository ("ProdWatch", "shrijith/ProdWatch") using the repo
// name (or the last segment of its full name) as a case-insensitive prefix.
// Also accepts a full clone URL containing the service name. Mirrors the
// UI's datadogMatch.ts so background discovery and the settings suggestions
// agree on what an obvious match is.
func matchByServiceName(service string, repos []repoCandidate) (repoCandidate, bool) {
	svc := strings.ToLower(strings.TrimSpace(service))
	if svc == "" {
		return repoCandidate{}, false
	}
	for _, repo := range repos {
		for _, alias := range repoNameAliases(repo) {
			if len(alias) < 3 {
				continue
			}
			if svc == alias || strings.HasPrefix(svc, alias+"-") || strings.HasPrefix(svc, alias+"_") {
				return repo, true
			}
		}
		if repo.cloneURL != "" && strings.Contains(strings.ToLower(repo.cloneURL), svc) {
			return repo, true
		}
	}
	return repoCandidate{}, false
}

// repoNameAliases returns the names a Datadog service name might encode: the
// repository's own name and the last path segment of its full name.
func repoNameAliases(repo repoCandidate) []string {
	seen := map[string]bool{}
	var aliases []string
	add := func(value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		aliases = append(aliases, value)
	}
	add(repo.name)
	if repo.fullName != "" {
		parts := strings.Split(repo.fullName, "/")
		add(parts[len(parts)-1])
	}
	return aliases
}

func matchByDeployCommit(ctx context.Context, db *sql.DB, orgID int64, deployments []datadogclient.Deployment, repos []repoCandidate) (repoCandidate, bool) {
	for _, dep := range deployments {
		if dep.Commit == "" {
			continue
		}
		for _, repo := range repos {
			var exists bool
			if err := db.QueryRowContext(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM reviews r JOIN pull_requests pr ON pr.id = r.pull_request_id
					WHERE pr.repository_id = $1 AND r.org_id = $2 AND r.commit_hash IS NOT NULL
					  AND ($3 LIKE '%' || r.commit_hash || '%')
					UNION
					SELECT 1 FROM review_commits rc
					WHERE rc.repository_id = $1 AND rc.org_id = $2 AND ($3 LIKE '%' || rc.ref || '%'))`,
				repo.id, orgID, dep.Commit).Scan(&exists); err == nil && exists {
				return repo, true
			}
		}
	}
	return repoCandidate{}, false
}

// --- helpers ---

func maxMetric(ctx context.Context, client *datadogclient.Client, query string, from, to time.Time) float64 {
	points, err := client.QueryMetric(ctx, query, from, to)
	if err != nil {
		return 0
	}
	out := 0.0
	for _, p := range points {
		if p.Value > out {
			out = p.Value
		}
	}
	return out
}

func sumMetric(ctx context.Context, client *datadogclient.Client, query string, from, to time.Time) float64 {
	points, err := client.QueryMetric(ctx, query, from, to)
	if err != nil {
		return 0
	}
	var out float64
	for _, p := range points {
		out += p.Value
	}
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func normalizeFilePath(p string) string {
	if p == "" {
		return ""
	}
	for _, marker := range []string{"/internal/", "/cmd/", "/scripts/", "/pkg/", "/ui/", "/src/"} {
		if idx := strings.Index(p, marker); idx >= 0 {
			return p[idx+1:]
		}
	}
	return strings.TrimPrefix(p, "/")
}

func normalizeFunction(name string) string {
	if name == "" {
		return ""
	}
	if idx := strings.LastIndex(name, "."); idx >= 0 && idx < len(name)-1 {
		return name[idx+1:]
	}
	return name
}

func tagValue(tags []string, key string) string {
	prefix := key + ":"
	for _, t := range tags {
		if strings.HasPrefix(t, prefix) {
			return strings.TrimPrefix(t, prefix)
		}
	}
	return ""
}

// incidentMatchesService is a best-effort match for incidents, which
// Datadog does not consistently tag with service:<name>. Titles in the
// seeded/demo account read like "[ProdWatch] Auth error rate elevated", so
// match the full service name first, then its short suffix ("auth").
func incidentMatchesService(title, service string) bool {
	t := strings.ToLower(title)
	s := strings.ToLower(service)
	if s != "" && strings.Contains(t, s) {
		return true
	}
	_, suffix := datadogclient.SplitServiceName(service)
	return suffix != "" && strings.Contains(t, strings.ToLower(suffix))
}

func nullableString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
