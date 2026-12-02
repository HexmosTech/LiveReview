package newrelicintegration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/livereview/internal/newrelicclient"
	"github.com/livereview/internal/riskscore"
)

// regressionLookback mirrors sentryintegration's window: how far after a
// deploy a signal spike still counts as a post-deploy regression.
const regressionLookback = 48 * time.Hour

// SyncResult summarizes one SyncOrg/BackfillRepo run.
type SyncResult struct {
	EntitiesSynced int
	EventsImported int
	PRsMatched     int
	Errors         []string
}

// SyncOrg runs the org-wide discovery sweep (mapping tiers 1-2: tag
// match, then deploy-marker commit match) before pulling fresh signals
// for every enabled entity link. Best-effort per link: one link's
// failure is recorded in the result and doesn't stop the others.
func SyncOrg(ctx context.Context, db *sql.DB, orgID int64, lookbackDays int) (*SyncResult, error) {
	storage := NewStorage(db)
	cfg, err := storage.GetConfig(ctx, orgID)
	if err != nil {
		if err == sql.ErrNoRows {
			return &SyncResult{}, nil
		}
		return nil, fmt.Errorf("failed to load newrelic config for org %d: %w", orgID, err)
	}
	if !cfg.Enabled {
		return &SyncResult{}, nil
	}
	if lookbackDays <= 0 {
		lookbackDays = cfg.LookbackDays
	}
	if lookbackDays <= 0 {
		lookbackDays = 30
	}

	client := newrelicclient.NewClient(cfg.AccountID, cfg.APIKey, newrelicclient.Region(cfg.Region))

	if discoverErr := runDiscoverySweep(ctx, db, storage, client, orgID); discoverErr != nil {
		log.Printf("[WARN] newrelic sync: discovery sweep failed for org %d: %v", orgID, discoverErr)
	}

	links, err := storage.ListEnabledEntityLinksForOrg(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to load newrelic entity links for org %d: %w", orgID, err)
	}

	result := &SyncResult{}
	since := time.Now().AddDate(0, 0, -lookbackDays)
	if cfg.LastSyncedAt != nil && cfg.LastSyncedAt.After(since) {
		since = *cfg.LastSyncedAt
	}

	for _, link := range links {
		// A link still 'pending' here (never backfilled, or reset to pending by a purge) needs its
		// real history pulled, not the thin "since last sync" top-up below - that window is often
		// too narrow to find anything on an account whose data doesn't change every sync, which is
		// exactly why a purge-then-reconnect was showing "Done" with 0 actual signals. Goes through
		// the same mark-running-then-background-backfill helper the discovery sweep already uses.
		if link.BackfillStatus == "pending" {
			l := link
			backfillNewLink(ctx, db, storage, orgID, &l)
			continue
		}

		imported, matched, pullErr := pullAndUpsert(ctx, db, client, orgID, link.RepositoryID, link, since)
		if pullErr != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("entity %s: %v", link.EntityGUID, pullErr))
			continue
		}
		result.EntitiesSynced++
		result.EventsImported += imported
		result.PRsMatched += matched

		if err := storage.UpdateBackfillStatus(ctx, link.RepositoryID, link.EntityGUID, link.BackfillStatus, "", nil, nil,
			link.EventsImported+imported, link.PRsMatched+matched); err != nil {
			log.Printf("[WARN] newrelic sync: failed to update counters for entity %s: %v", link.EntityGUID, err)
		}
	}

	if err := storage.UpdateLastSyncedAt(ctx, orgID, time.Now()); err != nil {
		log.Printf("[WARN] newrelic sync: failed to update last_synced_at for org %d: %v", orgID, err)
	}

	if _, err := db.ExecContext(ctx, `
		DELETE FROM newrelic_signals
		WHERE org_id = $1 AND window_end < NOW() - ($2 || ' days')::interval`,
		orgID, lookbackDays); err != nil {
		log.Printf("[WARN] newrelic sync: failed to prune old signal windows for org %d: %v", orgID, err)
	}

	return result, nil
}

// BackfillRepo runs a one-off historical pull for a single entity link,
// covering the last `days` days, recording running/done/error status
// throughout, and triggering a risk-model refit at the end -- mirrors
// sentryintegration.BackfillRepo's lifecycle exactly.
func BackfillRepo(ctx context.Context, db *sql.DB, orgID, repositoryID int64, entityGUID string, days int) (result *SyncResult, err error) {
	storage := NewStorage(db)

	cfg, err := storage.GetConfig(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to load newrelic config for org %d: %w", orgID, err)
	}
	link, err := storage.GetEntityLink(ctx, repositoryID, entityGUID)
	if err != nil {
		return nil, fmt.Errorf("failed to load newrelic entity link for repo %d entity %s: %w", repositoryID, entityGUID, err)
	}
	if days <= 0 {
		days = 90
	}

	startedAt := time.Now()
	if upErr := storage.UpdateBackfillStatus(ctx, repositoryID, entityGUID, "running", "", &startedAt, nil, link.EventsImported, link.PRsMatched); upErr != nil {
		log.Printf("[WARN] newrelic backfill: failed to mark entity %s running: %v", entityGUID, upErr)
	}

	result = &SyncResult{}
	defer func() {
		finishedAt := time.Now()
		if r := recover(); r != nil {
			msg := fmt.Sprintf("panic: %v", r)
			_ = storage.UpdateBackfillStatus(ctx, repositoryID, entityGUID, "error", msg, nil, &finishedAt, result.EventsImported, result.PRsMatched)
			err = fmt.Errorf("newrelic backfill panicked: %v", r)
			return
		}
		if err != nil {
			_ = storage.UpdateBackfillStatus(ctx, repositoryID, entityGUID, "error", err.Error(), nil, &finishedAt, result.EventsImported, result.PRsMatched)
			return
		}
		_ = storage.UpdateBackfillStatus(ctx, repositoryID, entityGUID, "done", "", nil, &finishedAt, result.EventsImported, result.PRsMatched)
	}()

	client := newrelicclient.NewClient(cfg.AccountID, cfg.APIKey, newrelicclient.Region(cfg.Region))
	since := time.Now().AddDate(0, 0, -days)

	imported, matched, pullErr := pullAndUpsert(ctx, db, client, orgID, repositoryID, *link, since)
	if pullErr != nil {
		err = pullErr
		return result, err
	}
	result.EntitiesSynced = 1
	result.EventsImported = imported
	result.PRsMatched = matched

	if _, refitErr := riskscore.NewStore(db).Refit(ctx, orgID); refitErr != nil {
		log.Printf("[WARN] newrelic backfill: refit failed for org %d: %v", orgID, refitErr)
	}

	return result, nil
}

// pullAndUpsert dispatches to the puller matching link's entity_type,
// upserts newrelic_signals rows, pulls alert violations (cross-cutting,
// every type), and correlates deployment markers against reviews.
// Shared by SyncOrg and BackfillRepo.
func pullAndUpsert(ctx context.Context, db *sql.DB, client *newrelicclient.Client, orgID, repositoryID int64, link EntityLink, since time.Time) (eventsImported, prsMatched int, err error) {
	windowStart := since
	windowEnd := time.Now()

	var signals []newrelicclient.Signal
	var pullErr error
	switch link.EntityType {
	case "APM":
		errSignals, e1 := client.ListErrorGroups(ctx, link.EntityGUID, link.EntityType, since)
		perfSignals, e2 := client.GetApdexAndLatency(ctx, link.EntityGUID, since)
		spanSignals, e3 := client.GetSpanErrors(ctx, link.EntityGUID, since)
		signals = append(append(append(signals, errSignals...), perfSignals...), spanSignals...)
		pullErr = firstErr(e1, e2, e3)
	case "BROWSER":
		errSignals, e1 := client.ListErrorGroups(ctx, link.EntityGUID, link.EntityType, since)
		browserSignals, e2 := client.GetBrowserSignals(ctx, link.EntityGUID, since)
		signals = append(append(signals, errSignals...), browserSignals...)
		pullErr = firstErr(e1, e2)
	case "MOBILE":
		errSignals, e1 := client.ListErrorGroups(ctx, link.EntityGUID, link.EntityType, since)
		mobileSignals, e2 := client.GetMobileSignals(ctx, link.EntityGUID, since)
		signals = append(append(signals, errSignals...), mobileSignals...)
		pullErr = firstErr(e1, e2)
	case "INFRA_HOST":
		signals, pullErr = client.GetInfraSaturation(ctx, link.EntityGUID, since)
	case "KUBERNETES":
		signals, pullErr = client.GetKubernetesHealth(ctx, link.EntityGUID, since)
	case "SYNTHETIC":
		signals, pullErr = client.GetSyntheticResults(ctx, link.EntityGUID, since)
	}
	if pullErr != nil {
		return 0, 0, fmt.Errorf("failed to pull %s signals: %w", link.EntityType, pullErr)
	}

	// Logs are a corroborating signal for any entity type, best-effort.
	if logSignals, logErr := client.GetLogErrorCounts(ctx, link.EntityGUID, since); logErr == nil {
		signals = append(signals, logSignals...)
	}

	riskScore, _ := client.GetPerformanceRiskScore(ctx, link.EntityGUID)
	if riskScore > 0 {
		signals = append(signals, newrelicclient.Signal{SignalType: "performance_risk_score", Value: riskScore})
	}

	if issues, issuesErr := client.ListAlertViolations(ctx, link.EntityGUID); issuesErr == nil && len(issues) > 0 {
		signals = append(signals, newrelicclient.Signal{SignalType: "alert_violation_count", Value: float64(len(issues)), EventCount: len(issues)})
	}

	// Apdex/latency signals (Transaction-based) only ever carry a function name - New Relic's
	// Transaction event has no file attribute at all, unlike TransactionError's. Error-type signals
	// for the same entity, when they exist for the same function, DO carry a real file (resolved
	// from TransactionError's facet array) - so the file a function's errors live in is also the
	// file its latency/apdex numbers are about. Backfilling from that gives these signals a real
	// file_path (derived from this pull's own data, never guessed) so they show up as file-
	// attributable Math Mode evidence instead of being silently entity-scoped-only forever; a
	// function that has never errored stays correctly unattributed.
	functionFiles := make(map[string]string, len(signals))
	for _, sig := range signals {
		if sig.FilePath != "" && sig.FunctionName != "" {
			functionFiles[sig.FunctionName] = sig.FilePath
		}
	}
	for i := range signals {
		if signals[i].FilePath == "" && signals[i].FunctionName != "" {
			if fp, ok := functionFiles[signals[i].FunctionName]; ok {
				signals[i].FilePath = fp
			}
		}
	}

	for _, sig := range signals {
		filePath := nullableString(sig.FilePath)
		functionName := nullableString(sig.FunctionName)
		if _, execErr := db.ExecContext(ctx, `
			INSERT INTO newrelic_signals (
				org_id, repository_id, entity_guid, entity_type, signal_type, file_path, function_name,
				window_start, window_end, value, event_count, detail_url, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, NOW())
			ON CONFLICT (entity_guid, signal_type, (COALESCE(file_path, '')), (COALESCE(function_name, '')), window_start)
			DO UPDATE SET
				window_end = EXCLUDED.window_end,
				value = EXCLUDED.value,
				event_count = EXCLUDED.event_count,
				detail_url = EXCLUDED.detail_url,
				updated_at = NOW()`,
			orgID, repositoryID, link.EntityGUID, link.EntityType, sig.SignalType, filePath, functionName,
			windowStart, windowEnd, sig.Value, sig.EventCount, nullableString(sig.DetailURL),
		); execErr != nil {
			log.Printf("[WARN] newrelic sync: failed to upsert signal %s for entity %s: %v", sig.SignalType, link.EntityGUID, execErr)
			continue
		}
		eventsImported++
	}

	deployments, depErr := client.ListDeployments(ctx, link.EntityGUID, since)
	if depErr != nil {
		log.Printf("[WARN] newrelic sync: failed to list deployments for entity %s: %v", link.EntityGUID, depErr)
		return eventsImported, prsMatched, nil
	}
	for _, dep := range deployments {
		matched, correlateErr := correlateDeployment(ctx, db, orgID, repositoryID, link.EntityGUID, dep)
		if correlateErr != nil {
			log.Printf("[WARN] newrelic sync: failed to correlate deployment %q for entity %s: %v", dep.Version, link.EntityGUID, correlateErr)
			continue
		}
		prsMatched += matched
	}

	return eventsImported, prsMatched, nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// correlateDeployment matches a New Relic deployment's commit against a
// review's head commit (reviews.commit_hash / review_commits.ref, same
// two-source lookup sentryintegration.correlateRelease already uses),
// and records a 'newrelic' review_outcomes row for any match showing a
// post-deploy regression across any of that entity's signal types (not
// just errors -- an Apdex drop or a wave of pod restarts counts too).
func correlateDeployment(ctx context.Context, db *sql.DB, orgID, repositoryID int64, entityGUID string, dep newrelicclient.Deployment) (int, error) {
	if dep.Commit == "" {
		return 0, nil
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
		return 0, err
	}
	defer rows.Close()

	var reviewIDs []int64
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr != nil {
			return 0, scanErr
		}
		reviewIDs = append(reviewIDs, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, reviewID := range reviewIDs {
		signalType, value, spiked, spikeErr := postDeployRegression(ctx, db, orgID, repositoryID, entityGUID, dep.Timestamp)
		if spikeErr != nil {
			log.Printf("[WARN] newrelic sync: failed to check post-deploy regression for review %d: %v", reviewID, spikeErr)
			continue
		}
		if !spiked {
			continue
		}
		detail := map[string]interface{}{
			"entity_guid":    entityGUID,
			"deploy_version": dep.Version,
			"signal_type":    signalType,
			"value":          value,
		}
		reason := fmt.Sprintf("post-deploy regression detected (%s = %.2f) after deploy %s", signalType, value, dep.Version)
		if insErr := insertNewRelicOutcome(ctx, db, orgID, reviewID, "incident", reason, detail); insErr != nil {
			log.Printf("[WARN] newrelic sync: failed to record outcome for review %d: %v", reviewID, insErr)
		}
	}
	return len(reviewIDs), nil
}

// regressionThresholds defines which signal_type values and value
// thresholds count as a "regression" worth recording -- deliberately
// simple flat thresholds for v1, same posture as Sentry's
// spikeErrorThreshold.
var regressionThresholds = map[string]float64{
	"error_group_count":      5,
	"apdex_deficit":          0.3,
	"pod_restart_count":      3,
	"pod_oom_killed_count":   1,
	"synthetic_failure_rate": 0.2,
}

// postDeployRegression checks whether any newrelic_signals window for
// this entity, starting at or after deployedAt and within
// regressionLookback of it, crosses one of regressionThresholds.
// Returns the first matching signal type/value for the outcome detail.
func postDeployRegression(ctx context.Context, db *sql.DB, orgID, repositoryID int64, entityGUID string, deployedAt time.Time) (signalType string, value float64, spiked bool, err error) {
	rows, qErr := db.QueryContext(ctx, `
		SELECT signal_type, value
		FROM newrelic_signals
		WHERE org_id = $1 AND repository_id = $2 AND entity_guid = $3
		  AND window_start >= $4 AND window_start <= $4 + ($5 * interval '1 second')
		ORDER BY window_start DESC`,
		orgID, repositoryID, entityGUID, deployedAt, regressionLookback.Seconds())
	if qErr != nil {
		return "", 0, false, qErr
	}
	defer rows.Close()

	for rows.Next() {
		var st string
		var v float64
		if scanErr := rows.Scan(&st, &v); scanErr != nil {
			continue
		}
		if threshold, ok := regressionThresholds[st]; ok && v >= threshold {
			return st, v, true, nil
		}
	}
	return "", 0, false, rows.Err()
}

// insertNewRelicOutcome inserts a review_outcomes row with
// source='newrelic' and applies the online-learning nudge, mirroring
// sentryintegration.insertSentryOutcome exactly -- duplicated rather
// than shared for the same reason (that method is bound to echo.Context
// permission checks that don't apply to this background job).
// De-duplicated on (review_id, entity_guid, signal_type) so a repeated
// sync never records the same incident twice.
func insertNewRelicOutcome(ctx context.Context, db *sql.DB, orgID, reviewID int64, outcomeType, reason string, detail map[string]interface{}) error {
	entityGUID, _ := detail["entity_guid"].(string)
	signalType, _ := detail["signal_type"].(string)
	if entityGUID != "" && signalType != "" {
		var exists bool
		if err := db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM review_outcomes
				WHERE review_id = $1 AND source = 'newrelic'
				  AND detail->>'entity_guid' = $2 AND detail->>'signal_type' = $3)`,
			reviewID, entityGUID, signalType).Scan(&exists); err != nil {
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
		VALUES ($1, $2, $3, 'newrelic', $4, $5)`,
		reviewID, orgID, outcomeType, reason, detailJSON); err != nil {
		return err
	}

	if err := riskscore.NewStore(db).ApplyOutcome(ctx, orgID, reviewID, outcomeType); err != nil {
		log.Printf("[WARN] newrelic sync: ApplyOutcome failed for review %d: %v", reviewID, err)
	}
	return nil
}

// runDiscoverySweep implements mapping tiers 1-2 (tag match, then
// deploy-marker commit match) across every entity type, auto-creating
// newrelic_entity_links with match_method set accordingly -- this is
// what lets an org's services link themselves between syncs with no
// admin action, the direct answer to "100s of services" not scaling
// with pure manual pairing.
func runDiscoverySweep(ctx context.Context, db *sql.DB, storage *Storage, client *newrelicclient.Client, orgID int64) error {
	repos, err := listRepoCandidates(ctx, db, orgID)
	if err != nil {
		return err
	}
	if len(repos) == 0 {
		return nil
	}

	for _, entityType := range []string{"APM", "BROWSER", "MOBILE", "INFRA_HOST", "KUBERNETES", "SYNTHETIC"} {
		entities, listErr := client.ListEntities(ctx, entityType)
		if listErr != nil {
			log.Printf("[WARN] newrelic discovery: failed to list %s entities for org %d: %v", entityType, orgID, listErr)
			continue
		}
		for _, entity := range entities {
			if repo, ok := matchByTag(entity, repos); ok {
				if el, upErr := storage.UpsertEntityLink(ctx, orgID, repo.id, entity.GUID, entity.Name, entityType, "tag_match", true); upErr != nil {
					log.Printf("[WARN] newrelic discovery: failed to auto-link entity %s via tag match: %v", entity.GUID, upErr)
				} else {
					backfillNewLink(ctx, db, storage, orgID, el)
				}
				continue
			}

			// Tier 2: deploy-marker commit match -- an entity's deployment
			// markers already have to say what commit was deployed, so a
			// match against this org's repos is strong evidence.
			deployments, depErr := client.ListDeployments(ctx, entity.GUID, time.Now().AddDate(0, 0, -30))
			if depErr != nil {
				continue
			}
			if repo, ok := matchByDeployCommit(ctx, db, orgID, deployments, repos); ok {
				if el, upErr := storage.UpsertEntityLink(ctx, orgID, repo.id, entity.GUID, entity.Name, entityType, "deploy_match", true); upErr != nil {
					log.Printf("[WARN] newrelic discovery: failed to auto-link entity %s via deploy match: %v", entity.GUID, upErr)
				} else {
					backfillNewLink(ctx, db, storage, orgID, el)
				}
			}
		}
	}
	return nil
}

// backfillNewLink pulls full history for a link the discovery sweep just
// auto-created, so a newly-discovered entity shows up already imported
// rather than sitting at "Import history" until someone notices and clicks
// it. Only acts on links that have never been backfilled (still 'pending')
// -- an existing link re-upserted by the sweep (tags/deploys matching the
// same repo again) is left alone. Marking 'running' is a single fast local
// write done synchronously (so the sweep's own caller - the connect/sync-now
// HTTP handlers - returns promptly instead of blocking on every newly
// discovered entity's full historical pull); the actual pull runs in the
// background on a context detached from the sweep's own, so it survives
// past the HTTP request that triggered this sync. Best-effort throughout:
// failures are logged, never propagated, since one entity's import hiccup
// shouldn't derail the rest of the discovery sweep.
func backfillNewLink(ctx context.Context, db *sql.DB, storage *Storage, orgID int64, el *EntityLink) {
	if el == nil || el.BackfillStatus != "pending" {
		return
	}
	runningAt := time.Now()
	if err := storage.UpdateBackfillStatus(ctx, el.RepositoryID, el.EntityGUID, "running", "", &runningAt, nil, el.EventsImported, el.PRsMatched); err != nil {
		log.Printf("[WARN] newrelic discovery: failed to mark entity %s running for repo %d: %v", el.EntityGUID, el.RepositoryID, err)
		return
	}
	repositoryID, entityGUID := el.RepositoryID, el.EntityGUID
	go func() {
		if _, err := BackfillRepo(context.Background(), db, orgID, repositoryID, entityGUID, 90); err != nil {
			log.Printf("[WARN] newrelic discovery: auto-backfill failed for repo %d entity %s: %v", repositoryID, entityGUID, err)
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

// matchByTag checks an entity's tags for a repository/service-name
// identifier (OpenTelemetry's service.name convention, or New Relic's
// own source-control-linking tags) against each repo's clone URL/name.
// Tag key names aren't fully standardized across agents -- checks the
// handful of keys actually documented for this purpose.
func matchByTag(entity newrelicclient.Entity, repos []repoCandidate) (repoCandidate, bool) {
	candidates := []string{
		entity.Tags["repository"], entity.Tags["repository.url"],
		entity.Tags["git.repo"], entity.Tags["service.name"],
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		for _, repo := range repos {
			if repo.cloneURL != "" && strings.Contains(repo.cloneURL, c) {
				return repo, true
			}
			if strings.EqualFold(c, repo.name) || strings.EqualFold(c, repo.fullName) {
				return repo, true
			}
		}
	}
	return repoCandidate{}, false
}

// matchByDeployCommit checks whether any of entity's deployment markers'
// commit SHAs match a commit in one of the org's repos (reviews.commit_hash
// / review_commits.ref, same lookup correlateDeployment uses) -- a commit
// SHA match is strong, close-to-unambiguous evidence of which repo an
// entity belongs to.
func matchByDeployCommit(ctx context.Context, db *sql.DB, orgID int64, deployments []newrelicclient.Deployment, repos []repoCandidate) (repoCandidate, bool) {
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

func nullableString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
