package jobqueue

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/livereview/internal/securitystandards"
	"log"
	"strings"
	"time"

	"github.com/livereview/internal/aiselection"
	"github.com/livereview/internal/githubapp"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/logging"
	"github.com/livereview/internal/naming"
	"github.com/livereview/internal/providers"
	githubprovider "github.com/livereview/internal/providers/github"
	"github.com/livereview/internal/review"
	reviewprocessor "github.com/livereview/internal/review_processor"
	"github.com/livereview/internal/secretbox"
	"github.com/livereview/pkg/models"
	storagelicense "github.com/livereview/storage/license"
	scheduledreviewstore "github.com/livereview/storage/scheduledreview"
	"github.com/riverqueue/river"
)

// ScheduledReviewJobArgs represents the arguments for an asynchronous scheduled-review run.
type ScheduledReviewJobArgs struct {
	ConfigID int64 `json:"config_id"`
}

// Kind returns the job kind for River routing.
func (ScheduledReviewJobArgs) Kind() string {
	return "scheduled_review"
}

// ScheduledReviewWorker diffs a repo's default branch since the last checkpoint and runs it through the standard AI review engine; unlike other review flows it never persists the diff itself, only comments and the SHA checkpoint.
type ScheduledReviewWorker struct {
	river.WorkerDefaults[ScheduledReviewJobArgs]
	db *sql.DB
	jq *JobQueue
}

func checkpointOrWarn(ctx context.Context, store *scheduledreviewstore.Store, configID int64, defaultBranch, lastSyncedSHA string, lastRunAt, nextRunAt time.Time) {
	if err := store.UpdateCheckpoint(ctx, configID, defaultBranch, lastSyncedSHA, lastRunAt, nextRunAt); err != nil {
		log.Printf("[WARN] ScheduledReviewWorker: failed to update checkpoint for config %d: %v", configID, err)
	}
}

// Timeout overrides the default River 60s timeout to allow longer AI reviews.
func (w *ScheduledReviewWorker) Timeout(job *river.Job[ScheduledReviewJobArgs]) time.Duration {
	return 10 * time.Minute
}

// Work implements the River Worker interface.
func (w *ScheduledReviewWorker) Work(ctx context.Context, job *river.Job[ScheduledReviewJobArgs]) error {
	args := job.Args
	if w.db == nil {
		return fmt.Errorf("database connection not available")
	}
	store := scheduledreviewstore.NewStore(w.db)

	cfg, err := store.GetByID(ctx, args.ConfigID)
	if err != nil {
		log.Printf("[ERROR] ScheduledReviewWorker: config %d not found: %v", args.ConfigID, err)
		return nil // config may have been deleted since the job was queued; don't retry.
	}
	if !cfg.Enabled {
		return nil
	}

	// Records one row in scheduled_review_runs for this attempt no matter which path below returns - defaults to "failed" so a path that returns without explicitly setting run.Outcome still leaves an accurate (if terse) trace rather than none at all.
	run := scheduledreviewstore.InsertRunParams{ConfigID: cfg.ID, Outcome: scheduledreviewstore.RunOutcomeFailed, StartedAt: time.Now()}
	defer func() {
		run.CompletedAt = time.Now()
		if err := store.InsertRun(ctx, run); err != nil {
			log.Printf("[WARN] ScheduledReviewWorker: failed to record run history for config %d: %v", cfg.ID, err)
		}
	}()

	nextRunAt, err := scheduledreviewstore.NextRunAfter(cfg.CronExpression, time.Now())
	if err != nil {
		log.Printf("[ERROR] ScheduledReviewWorker: config %d has invalid cron_expression %q: %v", cfg.ID, cfg.CronExpression, err)
		run.ErrorMessage = err.Error()
		return nil // needs a user fix via the API, not a retry
	}

	// For fatal authentication or missing-token errors, back off at least 24h to avoid tight failure loops.
	authBackoffRunAt := time.Now().Add(24 * time.Hour)
	if nextRunAt.After(authBackoffRunAt) {
		authBackoffRunAt = nextRunAt
	}

	var provider, providerURL, patToken, tokenType string
	err = w.db.QueryRowContext(ctx, `SELECT provider, provider_url, pat_token, COALESCE(token_type, '') FROM integration_tokens WHERE id = $1`, cfg.ConnectorID).
		Scan(&provider, &providerURL, &patToken, &tokenType)
	if err == nil {
		err = secretbox.DecryptFields(&patToken)
	}
	if err != nil {
		log.Printf("[ERROR] ScheduledReviewWorker: failed to load integration token %d for config %d: %v", cfg.ConnectorID, cfg.ID, err)
		run.ErrorMessage = err.Error()
		if err == sql.ErrNoRows {
			checkpointOrWarn(ctx, store, cfg.ID, cfg.DefaultBranch.String, cfg.LastSyncedSHA.String, time.Now(), authBackoffRunAt)
			return river.JobCancel(fmt.Errorf("integration token %d not found: %w", cfg.ConnectorID, err))
		}
		return fmt.Errorf("failed to load integration token: %w", err)
	}
	if !strings.HasPrefix(provider, "github") {
		log.Printf("[WARN] ScheduledReviewWorker: config %d has unsupported provider %q; skipping", cfg.ID, provider)
		run.Outcome = scheduledreviewstore.RunOutcomeSkippedUnsupportedProvider
		run.Branch = cfg.DefaultBranch.String
		run.ErrorMessage = fmt.Sprintf("unsupported provider %q", provider)
		return store.UpdateCheckpoint(ctx, cfg.ID, cfg.DefaultBranch.String, cfg.LastSyncedSHA.String, time.Now(), nextRunAt)
	}

	parts := strings.SplitN(cfg.ProjectFullName, "/", 2)
	if len(parts) != 2 {
		log.Printf("[ERROR] ScheduledReviewWorker: invalid project_full_name %q for config %d; disabling", cfg.ProjectFullName, cfg.ID)
		run.ErrorMessage = fmt.Sprintf("invalid project_full_name %q", cfg.ProjectFullName)
		if err := store.Disable(ctx, cfg.ID); err != nil {
			log.Printf("[WARN] ScheduledReviewWorker: failed to disable config %d: %v", cfg.ID, err)
		}
		return nil
	}
	owner, repo := parts[0], parts[1]

	// GitHub App connectors cache an installation token that lasts an hour; resolve a valid one for this run.
	if patToken, err = githubapp.ResolveIfApp(ctx, w.db, cfg.ConnectorID, tokenType, patToken); err != nil {
		run.ErrorMessage = err.Error()
		if providers.IsAuthError(err) {
			log.Printf("[WARN] ScheduledReviewWorker: auth error resolving GitHub app token for config %d: %v; cancelling job", cfg.ID, err)
			checkpointOrWarn(ctx, store, cfg.ID, cfg.DefaultBranch.String, cfg.LastSyncedSHA.String, time.Now(), authBackoffRunAt)
			return river.JobCancel(fmt.Errorf("failed to resolve GitHub token for connector %d: %w", cfg.ConnectorID, err))
		}
		return fmt.Errorf("failed to resolve GitHub token for connector %d: %w", cfg.ConnectorID, err)
	}
	if strings.TrimSpace(patToken) == "" {
		run.ErrorMessage = "connector access token is missing"
		log.Printf("[WARN] ScheduledReviewWorker: connector %d has empty access token; cancelling job", cfg.ConnectorID)
		checkpointOrWarn(ctx, store, cfg.ID, cfg.DefaultBranch.String, cfg.LastSyncedSHA.String, time.Now(), authBackoffRunAt)
		return river.JobCancel(fmt.Errorf("access token is missing for connector %d", cfg.ConnectorID))
	}
	ghProvider := githubprovider.NewGitHubProvider(patToken)

	branch := cfg.DefaultBranch.String
	if branch == "" {
		branch, err = ghProvider.GetDefaultBranch(ctx, owner, repo)
		if err != nil {
			run.ErrorMessage = err.Error()
			if providers.IsAuthError(err) {
				log.Printf("[WARN] ScheduledReviewWorker: auth error resolving default branch for %s (config %d): %v; cancelling job", cfg.ProjectFullName, cfg.ID, err)
				checkpointOrWarn(ctx, store, cfg.ID, cfg.DefaultBranch.String, cfg.LastSyncedSHA.String, time.Now(), authBackoffRunAt)
				return river.JobCancel(fmt.Errorf("failed to resolve default branch for %s: %w", cfg.ProjectFullName, err))
			}
			return fmt.Errorf("failed to resolve default branch for %s: %w", cfg.ProjectFullName, err)
		}
	}
	run.Branch = branch

	headSHA, err := ghProvider.GetBranchHeadSHA(ctx, owner, repo, branch)
	if err != nil {
		run.ErrorMessage = err.Error()
		if providers.IsAuthError(err) {
			log.Printf("[WARN] ScheduledReviewWorker: auth error resolving branch head for %s (config %d): %v; cancelling job", cfg.ProjectFullName, cfg.ID, err)
			checkpointOrWarn(ctx, store, cfg.ID, branch, cfg.LastSyncedSHA.String, time.Now(), authBackoffRunAt)
			return river.JobCancel(fmt.Errorf("failed to resolve branch head for %s: %w", cfg.ProjectFullName, err))
		}
		return fmt.Errorf("failed to resolve branch head for %s: %w", cfg.ProjectFullName, err)
	}
	run.HeadSHA = headSHA

	baseSHA := cfg.LastSyncedSHA.String
	if baseSHA == "" {
		lookbackInterval, intervalErr := scheduledreviewstore.ApproxInterval(cfg.CronExpression, time.Now())
		if intervalErr != nil {
			log.Printf("[WARN] ScheduledReviewWorker: config %d could not estimate lookback interval, defaulting to 24h: %v", cfg.ID, intervalErr)
			lookbackInterval = 24 * time.Hour
		}
		lookback := time.Now().Add(-lookbackInterval)
		baseSHA, err = ghProvider.GetCommitBefore(ctx, owner, repo, branch, lookback)
		if err != nil {
			run.ErrorMessage = err.Error()
			if providers.IsAuthError(err) {
				log.Printf("[WARN] ScheduledReviewWorker: auth error resolving lookback commit for %s (config %d): %v; cancelling job", cfg.ProjectFullName, cfg.ID, err)
				checkpointOrWarn(ctx, store, cfg.ID, branch, headSHA, time.Now(), authBackoffRunAt)
				return river.JobCancel(fmt.Errorf("failed to resolve lookback commit for %s: %w", cfg.ProjectFullName, err))
			}
			return fmt.Errorf("failed to resolve lookback commit for %s: %w", cfg.ProjectFullName, err)
		}
	}
	run.BaseSHA = baseSHA

	// Nothing changed (or no history before the lookback window yet) — just checkpoint.
	if baseSHA == "" || baseSHA == headSHA {
		run.Outcome = scheduledreviewstore.RunOutcomeNoChanges
		return store.UpdateCheckpoint(ctx, cfg.ID, branch, headSHA, time.Now(), nextRunAt)
	}

	diffs, commitSHAs, err := ghProvider.GetCompareChanges(ctx, owner, repo, baseSHA, headSHA)
	if err != nil {
		run.ErrorMessage = err.Error()
		if providers.IsAuthError(err) {
			log.Printf("[WARN] ScheduledReviewWorker: auth error fetching compare diff for %s (config %d): %v; cancelling job", cfg.ProjectFullName, cfg.ID, err)
			checkpointOrWarn(ctx, store, cfg.ID, branch, headSHA, time.Now(), authBackoffRunAt)
			return river.JobCancel(fmt.Errorf("failed to fetch compare diff for %s (%s...%s): %w", cfg.ProjectFullName, baseSHA, headSHA, err))
		}
		return fmt.Errorf("failed to fetch compare diff for %s (%s...%s): %w", cfg.ProjectFullName, baseSHA, headSHA, err)
	}
	run.CommitCount = len(commitSHAs)
	if len(diffs) == 0 {
		run.Outcome = scheduledreviewstore.RunOutcomeNoChanges
		return store.UpdateCheckpoint(ctx, cfg.ID, branch, headSHA, time.Now(), nextRunAt)
	}

	planCode, err := resolveOrgPlanCode(ctx, w.db, cfg.OrgID)
	if err != nil {
		run.ErrorMessage = err.Error()
		return fmt.Errorf("failed to resolve plan for org %d: %w", cfg.OrgID, err)
	}

	// Coarse safety gate: don't let the scheduler keep spending AI budget silently once the org is blocked.
	quotaModule := license.NewQuotaModule(w.db)
	preflight, err := quotaModule.PreflightCheck(ctx, license.QuotaPreflightInput{OrgID: cfg.OrgID, RequiredLOC: 0, PlanCode: planCode})
	if err == nil && preflight.Blocked {
		log.Printf("[WARN] ScheduledReviewWorker: org %d is over quota; skipping scheduled review for %s", cfg.OrgID, cfg.ProjectFullName)
		run.Outcome = scheduledreviewstore.RunOutcomeQuotaBlocked
		return store.UpdateCheckpoint(ctx, cfg.ID, branch, headSHA, time.Now(), nextRunAt)
	}

	selection, err := aiselection.GetReviewAISelection(ctx, w.db, cfg.OrgID, planCode)
	if err != nil {
		run.ErrorMessage = err.Error()
		return fmt.Errorf("failed to load AI config for org %d: %w", cfg.OrgID, err)
	}

	friendlyName := naming.GenerateFriendlyName()
	connectorID := cfg.ConnectorID
	rm := reviewprocessor.NewReviewManager(w.db)
	initialMeta := map[string]interface{}{
		"source":         "scheduled",
		"connector_id":   cfg.ConnectorID,
		"repo_full_name": cfg.ProjectFullName,
		"branch":         branch,
		"base_sha":       baseSHA,
		"head_sha":       headSHA,
	}
	// Record where the leader's AI comes from, as the other review paths do: the AppSumo free allowance is
	// counted from leader_ai_execution_source, so without it scheduled reviews would never use it up.
	for k, v := range queuedAIExecutionMetadataForRole("leader", selection.Leader) {
		initialMeta[k] = v
	}
	reviewRecord, err := rm.CreateReviewWithOrg(cfg.ProjectFullName, branch, headSHA, "", "scheduled", "", provider, &connectorID, initialMeta, cfg.OrgID, friendlyName, "", "", nil)
	if err != nil {
		run.ErrorMessage = err.Error()
		return fmt.Errorf("failed to create review record: %w", err)
	}
	run.ReviewID = &reviewRecord.ID
	_ = rm.UpdateReviewStatus(reviewRecord.ID, "in_progress")

	commitRefs := make([]reviewprocessor.CommitRef, 0, len(commitSHAs))
	for _, sha := range commitSHAs {
		commitRefs = append(commitRefs, reviewprocessor.CommitRef{Ref: sha, Type: "commit"})
	}
	if err := reviewprocessor.InsertReviewCommits(ctx, w.db, reviewRecord.ID, cfg.OrgID, &cfg.RepositoryID, commitRefs); err != nil {
		log.Printf("[WARN] ScheduledReviewWorker: failed to persist review_commits for review %d: %v", reviewRecord.ID, err)
	}

	// Registers this review with the package-level logger registry that review.Service looks itself up from (GetLoggerByReviewID) - without this, ProcessReview's event emission silently no-ops.
	reviewIDStr := fmt.Sprintf("%d", reviewRecord.ID)
	logger, loggerErr := logging.StartReviewLoggingWithIDs(reviewIDStr, reviewRecord.ID, cfg.OrgID)
	if loggerErr != nil {
		log.Printf("[WARN] ScheduledReviewWorker: failed to start event logging for review %d: %v", reviewRecord.ID, loggerErr)
	} else {
		logger.SetEventSink(reviewprocessor.NewDatabaseEventSink(w.db))
		defer logger.Close()
	}

	securityCtx, secErr := securitystandards.BuildContext(ctx, w.db, cfg.OrgID, cfg.RepositoryID)
	if secErr != nil {
		log.Printf("[WARN] ScheduledReviewWorker: security standards unavailable for review %d: %v", reviewRecord.ID, secErr)
	}

	reviewRequest := review.ReviewRequest{
		Security:         securityCtx,
		URL:              fmt.Sprintf("scheduled:%s@%s", cfg.ProjectFullName, headSHA),
		ReviewID:         reviewIDStr,
		Provider:         review.ProviderConfig{Type: "cli", Config: map[string]interface{}{}}, // "cli" skips posting comments back — there's no PR to comment on.
		AI:               selection.Leader,
		HelperAI:         selection.Helper,
		HelperEnabled:    selection.HelperEnabled,
		HelperMode:       selection.HelperMode,
		PreloadedChanges: diffs,
	}

	reviewConfig := review.DefaultReviewConfig()
	reviewConfig.MaxConcurrentBatches = selection.EffectiveMaxConcurrentBatches
	reviewConfig.ReviewTimeout = time.Duration(selection.EffectiveReviewTimeoutSeconds) * time.Second

	result := review.NewService(
		review.NewStandardProviderFactory(),
		review.NewStandardAIProviderFactory(),
		reviewConfig,
	).ProcessReview(ctx, reviewRequest)

	status := "failed"
	summary := ""
	failureReason := ""
	var comments []*models.ReviewComment
	var quiz []models.QuizQuestion
	if result != nil {
		summary = result.Summary
		comments = result.Comments
		quiz = result.Quiz
		if result.Success && securityCtx != nil {
			if err := securitystandards.PersistFindings(ctx, w.db, cfg.OrgID, reviewRecord.ID, securityCtx, result.Comments); err != nil {
				log.Printf("[WARN] ScheduledReviewWorker: failed to persist security findings for review %d: %v", reviewRecord.ID, err)
			}
		}
		if result.Success {
			status = "completed"
		} else if result.Error != nil {
			failureReason = result.Error.Error()
		} else {
			failureReason = "review processing encountered errors"
		}
	} else {
		failureReason = "review processing returned no result"
	}

	if status == "completed" {
		run.Outcome = scheduledreviewstore.RunOutcomeReviewed
	} else {
		run.Outcome = scheduledreviewstore.RunOutcomeFailed
		run.ErrorMessage = failureReason
	}

	reviewResult := map[string]interface{}{
		"summary":  summary,
		"comments": comments,
	}
	if len(quiz) > 0 {
		reviewResult["quiz"] = quiz
	}
	// Deliberately no "preloaded_changes" key here — the diff itself is never persisted.
	resultMeta := map[string]interface{}{
		"review_result": reviewResult,
	}
	if failureReason != "" {
		resultMeta["failure_reason"] = failureReason
	}
	if err := rm.MergeReviewMetadata(reviewRecord.ID, resultMeta); err != nil {
		log.Printf("[WARN] ScheduledReviewWorker: failed to persist review_result for review %d: %v", reviewRecord.ID, err)
	}
	if err := rm.UpdateReviewStatus(reviewRecord.ID, status); err != nil {
		log.Printf("[WARN] ScheduledReviewWorker: failed to update status for review %d: %v", reviewRecord.ID, err)
	}

	if status == "completed" && result.BillableLOC > 0 && w.jq != nil {
		operationID := fmt.Sprintf("scheduled-review:%d", reviewRecord.ID)
		resolvedReviewID := reviewRecord.ID
		if err := w.jq.QueueUpdateOrgUsageJob(ctx, UpdateOrgUsageJobArgs{
			OrgID:          cfg.OrgID,
			ReviewID:       &resolvedReviewID,
			OperationType:  "scheduled_review",
			TriggerSource:  "scheduled",
			OperationID:    operationID,
			IdempotencyKey: operationID,
			Provider:       result.Provider,
			Model:          result.Model,
			Batch: license.QuotaBatchInput{
				PlanCode:                 planCode,
				Provider:                 result.Provider,
				RawLOCBatch:              result.BillableLOC,
				ProviderTotalInputTokens: result.InputTokens,
				OutputTokensBatch:        result.OutputTokens,
			},
		}); err != nil {
			log.Printf("[WARN] ScheduledReviewWorker: failed to queue billing finalization for review %d: %v", reviewRecord.ID, err)
		}
	}

	if err := store.UpdateCheckpoint(ctx, cfg.ID, branch, headSHA, time.Now(), nextRunAt); err != nil {
		log.Printf("[WARN] ScheduledReviewWorker: failed to update checkpoint for config %d: %v", cfg.ID, err)
	}

	return nil
}

// resolveOrgPlanCode looks up the org's current billing plan, defaulting new orgs to Free.
func resolveOrgPlanCode(ctx context.Context, db *sql.DB, orgID int64) (license.PlanType, error) {
	store := storagelicense.NewPlanChangeStore(db)
	if err := store.EnsureOrgBillingState(ctx, orgID, license.PlanFree30K.String()); err != nil {
		return "", fmt.Errorf("failed to ensure billing state for org=%d: %w", orgID, err)
	}
	state, err := store.GetOrgBillingState(ctx, orgID)
	if err != nil {
		return "", fmt.Errorf("failed to resolve current plan for org=%d: %w", orgID, err)
	}
	resolved := license.PlanType(strings.TrimSpace(state.CurrentPlanCode))
	if !resolved.IsValid() {
		return "", fmt.Errorf("invalid current plan code for org=%d", orgID)
	}
	return resolved, nil
}
