package sentryintegration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/livereview/internal/riskscore"
	"github.com/livereview/internal/sentryclient"
)

// maxIssuePages bounds how many pages of issues pullAndUpsert will fetch per
// project per sync, so a very noisy project (or a Sentry pagination bug)
// can't turn one sync tick into an unbounded crawl.
const maxIssuePages = 20

// regressionLookback is how far back from an issue's lastSeen a release must
// have landed for that issue to count as a post-release regression for
// correlation purposes.
const regressionLookback = 48 * time.Hour

// SyncResult summarizes one SyncOrg/BackfillRepo run, returned to the caller
// (worker, CLI, or HTTP handler) for logging/status.
type SyncResult struct {
	ReposSynced    int
	EventsImported int
	PRsMatched     int
	Errors         []string
}

// SyncOrg pulls fresh Sentry data for every enabled project link under org,
// since each link's config's last sync (or lookbackDays on first run), and
// correlates releases against reviews. Best-effort per repo: one repo's
// failure is recorded in the result and doesn't stop the others.
func SyncOrg(ctx context.Context, db *sql.DB, orgID int64, lookbackDays int) (*SyncResult, error) {
	storage := NewStorage(db)
	cfg, err := storage.GetConfig(ctx, orgID)
	if err != nil {
		if err == sql.ErrNoRows {
			return &SyncResult{}, nil
		}
		return nil, fmt.Errorf("failed to load sentry config for org %d: %w", orgID, err)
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

	links, err := storage.ListEnabledProjectLinks(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to load sentry project links for org %d: %w", orgID, err)
	}

	client := sentryclient.NewClient(cfg.SentryOrgSlug, cfg.APIToken)
	result := &SyncResult{}

	for _, link := range links {
		since := time.Now().AddDate(0, 0, -lookbackDays)
		if cfg.LastSyncedAt != nil && cfg.LastSyncedAt.After(since) {
			since = *cfg.LastSyncedAt
		}

		eventsImported, prsMatched, err := pullAndUpsert(ctx, db, client, orgID, link.RepositoryID, link.SentryProjectSlug, since, lookbackDays)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("repo %d: %v", link.RepositoryID, err))
			continue
		}
		result.ReposSynced++
		result.EventsImported += eventsImported
		result.PRsMatched += prsMatched

		if err := storage.UpdateBackfillStatus(ctx, link.RepositoryID, link.BackfillStatus, "", nil, nil,
			link.EventsImported+eventsImported, link.PRsMatched+prsMatched); err != nil {
			log.Printf("[WARN] sentry sync: failed to update counters for repo %d: %v", link.RepositoryID, err)
		}
	}

	if err := storage.UpdateLastSyncedAt(ctx, orgID, time.Now()); err != nil {
		log.Printf("[WARN] sentry sync: failed to update last_synced_at for org %d: %v", orgID, err)
	}

	// Rolling retention: drop windows that have aged out of the lookback.
	if _, err := db.ExecContext(ctx, `
		DELETE FROM sentry_file_signals
		WHERE org_id = $1 AND window_end < NOW() - ($2 || ' days')::interval`,
		orgID, lookbackDays); err != nil {
		log.Printf("[WARN] sentry sync: failed to prune old signal windows for org %d: %v", orgID, err)
	}

	return result, nil
}

// BackfillRepo runs a one-off historical pull for a single repository's
// linked Sentry project, covering the last `days` days, recording
// running/done/error status on the project link throughout, and triggering a
// risk-model refit at the end so the newly-imported signals are reflected in
// scoring without waiting for the next daily refit.
func BackfillRepo(ctx context.Context, db *sql.DB, orgID, repositoryID int64, days int) (result *SyncResult, err error) {
	storage := NewStorage(db)

	cfg, err := storage.GetConfig(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to load sentry config for org %d: %w", orgID, err)
	}
	link, err := storage.GetProjectLink(ctx, repositoryID)
	if err != nil {
		return nil, fmt.Errorf("failed to load sentry project link for repo %d: %w", repositoryID, err)
	}
	if days <= 0 {
		days = 90
	}

	startedAt := time.Now()
	if upErr := storage.UpdateBackfillStatus(ctx, repositoryID, "running", "", &startedAt, nil, link.EventsImported, link.PRsMatched); upErr != nil {
		log.Printf("[WARN] sentry backfill: failed to mark repo %d running: %v", repositoryID, upErr)
	}

	result = &SyncResult{}
	defer func() {
		finishedAt := time.Now()
		if r := recover(); r != nil {
			msg := fmt.Sprintf("panic: %v", r)
			_ = storage.UpdateBackfillStatus(ctx, repositoryID, "error", msg, nil, &finishedAt, result.EventsImported, result.PRsMatched)
			err = fmt.Errorf("sentry backfill panicked: %v", r)
			return
		}
		if err != nil {
			_ = storage.UpdateBackfillStatus(ctx, repositoryID, "error", err.Error(), nil, &finishedAt, result.EventsImported, result.PRsMatched)
			return
		}
		_ = storage.UpdateBackfillStatus(ctx, repositoryID, "done", "", nil, &finishedAt, result.EventsImported, result.PRsMatched)
	}()

	client := sentryclient.NewClient(cfg.SentryOrgSlug, cfg.APIToken)
	since := time.Now().AddDate(0, 0, -days)

	eventsImported, prsMatched, pullErr := pullAndUpsert(ctx, db, client, orgID, repositoryID, link.SentryProjectSlug, since, days)
	if pullErr != nil {
		err = pullErr
		return result, err
	}
	result.ReposSynced = 1
	result.EventsImported = eventsImported
	result.PRsMatched = prsMatched

	if _, refitErr := riskscore.NewStore(db).Refit(ctx, orgID); refitErr != nil {
		// Best-effort: the backfill itself succeeded; a refit failure (e.g.
		// not enough labeled outcomes yet) shouldn't mark it as an error.
		log.Printf("[WARN] sentry backfill: refit failed for org %d: %v", orgID, refitErr)
	}

	return result, nil
}

// pullAndUpsert pulls issues + releases for one project from Sentry, upserts
// sentry_file_signals rows, and correlates releases against matching reviews
// (by exact head-commit match), recording a review_outcomes{source:'sentry'}
// row for any review whose release shows a post-release error spike. Shared
// by SyncOrg and BackfillRepo so both get the same upsert/correlate behavior
// for free.
func pullAndUpsert(ctx context.Context, db *sql.DB, client *sentryclient.Client, orgID, repositoryID int64, projectSlug string, since time.Time, lookbackDays int) (eventsImported, prsMatched int, err error) {
	windowStart := since
	windowEnd := time.Now()

	cursor := ""
	for page := 0; page < maxIssuePages; page++ {
		issues, next, listErr := client.ListIssues(ctx, projectSlug, since, cursor)
		if listErr != nil {
			return eventsImported, prsMatched, fmt.Errorf("failed to list sentry issues: %w", listErr)
		}
		for _, issue := range issues {
			file, function := sentryclient.CulpritFileFunction(issue.Culprit)
			// Go's SDK-derived culprit is "package in function" with no
			// directory or extension - for the common single-package-main
			// layout that bare package name ("main") IS the file's base name
			// ("main.go"). An instrumented "file" tag below is always
			// preferred when present; this is just the best guess otherwise.
			if issue.Platform == "go" && file != "" && !strings.Contains(file, "/") && !strings.Contains(file, ".") {
				file += ".go"
			}

			avgBreadcrumbDepth := 0.0
			if events, evErr := client.GetIssueEvents(ctx, issue.ID); evErr == nil && len(events) > 0 {
				total := 0
				for _, ev := range events {
					total += len(ev.Breadcrumbs.Values)
					// Go's SDK-derived culprit is a bare package.function with
					// no directory info; prefer an instrumented "file" tag
					// (a real repo-relative path) when the app sets one.
					if tagFile := ev.Tag("file"); tagFile != "" {
						file = tagFile
					}
				}
				avgBreadcrumbDepth = float64(total) / float64(len(events))
			}
			if file == "" {
				continue
			}

			hours := windowEnd.Sub(windowStart).Hours()
			errorRate := 0.0
			if hours > 0 {
				errorRate = float64(issue.Count) / hours
			}

			if _, execErr := db.ExecContext(ctx, `
				INSERT INTO sentry_file_signals (
					org_id, repository_id, file_path, function_name, window_start, window_end,
					error_count, error_rate, blast_radius, avg_breadcrumb_depth,
					seer_fixability, seer_priority, regression_flag, sentry_issue_url, updated_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, false, $13, NOW())
				ON CONFLICT (repository_id, file_path, function_name, window_start)
				DO UPDATE SET
					window_end = EXCLUDED.window_end,
					error_count = EXCLUDED.error_count,
					error_rate = EXCLUDED.error_rate,
					blast_radius = EXCLUDED.blast_radius,
					avg_breadcrumb_depth = EXCLUDED.avg_breadcrumb_depth,
					seer_fixability = EXCLUDED.seer_fixability,
					seer_priority = EXCLUDED.seer_priority,
					sentry_issue_url = EXCLUDED.sentry_issue_url,
					updated_at = NOW()`,
				orgID, repositoryID, file, nullableFunction(function), windowStart, windowEnd,
				issue.Count, errorRate, float64(issue.UserCount), avgBreadcrumbDepth,
				issue.SeerFixability, nullableString(issue.SeerPriority), issue.Permalink,
			); execErr != nil {
				log.Printf("[WARN] sentry sync: failed to upsert signal for repo %d file %q: %v", repositoryID, file, execErr)
				continue
			}
			eventsImported++
		}

		if next == "" {
			break
		}
		cursor = next
	}

	releases, relErr := client.ListReleases(ctx, projectSlug)
	if relErr != nil {
		// Releases are best-effort correlation context, not the primary
		// signal import - don't fail the whole pull over them.
		log.Printf("[WARN] sentry sync: failed to list releases for repo %d: %v", repositoryID, relErr)
		return eventsImported, prsMatched, nil
	}

	for _, release := range releases {
		matched, correlateErr := correlateRelease(ctx, db, orgID, repositoryID, release)
		if correlateErr != nil {
			log.Printf("[WARN] sentry sync: failed to correlate release %q for repo %d: %v", release.Version, repositoryID, correlateErr)
			continue
		}
		prsMatched += matched
	}

	return eventsImported, prsMatched, nil
}

// correlateRelease matches a Sentry release's version against a review's
// head commit (reviews.commit_hash - LiveReview has no dedicated "head_sha"
// column; commit_hash is the field the review's PR/MR head commit is stored
// under) for reviews against this repository, and records a 'sentry'
// review_outcomes row for any match showing a post-release error-rate spike
// in sentry_file_signals. Returns the number of reviews matched (regardless
// of whether a spike was found) so callers can report a meaningful
// prs_matched count.
func correlateRelease(ctx context.Context, db *sql.DB, orgID, repositoryID int64, release sentryclient.Release) (int, error) {
	// Two commit-SHA sources need checking: reviews.commit_hash (the legacy/CLI
	// review path) and review_commits.ref (the actual SHA source for
	// webhook-driven GitHub/GitLab PR reviews - confirmed by inspecting real
	// data, where commit_hash is empty for every webhook-driven review).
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
		repositoryID, orgID, release.Version)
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
		spiked, issueURL, errCount, spikeErr := postReleaseSpike(ctx, db, orgID, repositoryID, release.DateCreated)
		if spikeErr != nil {
			log.Printf("[WARN] sentry sync: failed to check post-release spike for review %d: %v", reviewID, spikeErr)
			continue
		}
		if !spiked {
			continue
		}
		detail := map[string]interface{}{
			"sentry_issue_url": issueURL,
			"release_version":  release.Version,
			"error_count":      errCount,
		}
		reason := fmt.Sprintf("post-release error spike detected (%d errors) after release %s", errCount, release.Version)
		if insErr := insertSentryOutcome(ctx, db, orgID, reviewID, "incident", reason, detail); insErr != nil {
			log.Printf("[WARN] sentry sync: failed to record outcome for review %d: %v", reviewID, insErr)
		}
	}
	return len(reviewIDs), nil
}

// spikeErrorThreshold is the minimum error_count in a post-release window
// that counts as a "spike" worth recording as a review_outcomes row. Kept
// deliberately simple (a flat threshold, not a statistical baseline
// comparison) for v1 - see docs/sentry-signals plan's future-work notes.
const spikeErrorThreshold = 5

// postReleaseSpike checks whether any sentry_file_signals window for this
// repo, starting at or after releasedAt and within regressionLookback of it,
// shows at least spikeErrorThreshold errors. Returns the first matching
// issue's URL and error count for the outcome detail.
func postReleaseSpike(ctx context.Context, db *sql.DB, orgID, repositoryID int64, releasedAt time.Time) (spiked bool, issueURL string, errCount int, err error) {
	var url sql.NullString
	row := db.QueryRowContext(ctx, `
		SELECT sentry_issue_url, error_count
		FROM sentry_file_signals
		WHERE org_id = $1 AND repository_id = $2
		  AND window_start >= $3 AND window_start <= $3 + $4::interval
		  AND error_count >= $5
		ORDER BY error_count DESC
		LIMIT 1`,
		orgID, repositoryID, releasedAt, fmt.Sprintf("%d seconds", int(regressionLookback.Seconds())), spikeErrorThreshold)
	scanErr := row.Scan(&url, &errCount)
	if scanErr == sql.ErrNoRows {
		return false, "", 0, nil
	}
	if scanErr != nil {
		return false, "", 0, scanErr
	}
	return true, url.String, errCount, nil
}

// insertSentryOutcome inserts a review_outcomes row with source='sentry' and
// applies the real-time online-learning nudge, mirroring
// (*Server).insertOutcome's non-"manual", non-"test" path
// (internal/api/review_policy_actions.go) - duplicated here rather than
// shared because that method is bound to echo.Context (permission checks on
// the "manual" source) which doesn't apply to this background job.
// De-duplicated on (review_id, sentry_issue_url) so a repeated sync never
// records the same incident twice.
func insertSentryOutcome(ctx context.Context, db *sql.DB, orgID, reviewID int64, outcomeType, reason string, detail map[string]interface{}) error {
	issueURL, _ := detail["sentry_issue_url"].(string)
	if issueURL != "" {
		var exists bool
		if err := db.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM review_outcomes
				WHERE review_id = $1 AND source = 'sentry' AND detail->>'sentry_issue_url' = $2)`,
			reviewID, issueURL).Scan(&exists); err != nil {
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
		VALUES ($1, $2, $3, 'sentry', $4, $5)`,
		reviewID, orgID, outcomeType, reason, detailJSON); err != nil {
		return err
	}

	if err := riskscore.NewStore(db).ApplyOutcome(ctx, orgID, reviewID, outcomeType); err != nil {
		// Never fail the sync over a learning update.
		log.Printf("[WARN] sentry sync: ApplyOutcome failed for review %d: %v", reviewID, err)
	}
	return nil
}

func nullableFunction(f string) interface{} {
	if f == "" {
		return nil
	}
	return f
}

func nullableString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
