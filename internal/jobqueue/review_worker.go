package jobqueue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/livereview/internal/aiselection"
	"github.com/livereview/internal/blobstore"
	"github.com/livereview/internal/blastradius/crossrepolink"
	"github.com/livereview/internal/diffutil"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/logging"
	"github.com/livereview/internal/lrcconfig"
	"github.com/livereview/internal/secretbox"
	"github.com/livereview/internal/securitystandards"
	"github.com/livereview/internal/lrcfetch"
	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/review"
	reviewprocessor "github.com/livereview/internal/review_processor"
	"github.com/livereview/pkg/models"
	"github.com/riverqueue/river"
	"github.com/rs/zerolog/log"
)

// WebhookReviewJobArgs represents the arguments for an asynchronous webhook review job.
type WebhookReviewJobArgs struct {
	OrgID        int64  `json:"org_id"`
	ConnectorID  int64  `json:"connector_id"`
	EventJSON    string `json:"event_json"`
	ScenarioType string `json:"scenario_type"`
}

// Kind returns the job kind for River routing.
func (WebhookReviewJobArgs) Kind() string {
	return "webhook_review"
}

// WebhookReviewWorker handles async webhook reviews.
type WebhookReviewWorker struct {
	river.WorkerDefaults[WebhookReviewJobArgs]
	jq *JobQueue
}

// Timeout overrides the default River 60s timeout to allow longer AI reviews.
func (w *WebhookReviewWorker) Timeout(job *river.Job[WebhookReviewJobArgs]) time.Duration {
	return w.jq.reviewJobTimeout()
}

// Work implements the River Worker interface.
func (w *WebhookReviewWorker) Work(ctx context.Context, job *river.Job[WebhookReviewJobArgs]) error {
	args := job.Args
	if w.jq == nil || w.jq.db == nil {
		log.Error().Msg("[review_worker] Database connection not available on JobQueue")
		return fmt.Errorf("database connection not available")
	}
	return reviewprocessor.ProcessWebhookReview(ctx, w.jq.db, args.OrgID, args.ConnectorID, args.EventJSON, args.ScenarioType)
}

// ManualReviewJobArgs represents the arguments for an asynchronous manual dashboard review job.
type ManualReviewJobArgs struct {
	OrgID       int64  `json:"org_id"`
	PlanCode    string `json:"plan_code"`
	ActorUserID *int64 `json:"actor_user_id,omitempty"`
	ActorEmail  string `json:"actor_email"`
	ReviewID    int64  `json:"review_id"`
	RequestJSON string `json:"request_json"`
}

// Kind returns the job kind for River routing.
func (ManualReviewJobArgs) Kind() string {
	return "manual_review"
}

// ManualReviewWorker handles async manual reviews.
type ManualReviewWorker struct {
	river.WorkerDefaults[ManualReviewJobArgs]
	jq *JobQueue
}

// Timeout overrides the default River 60s timeout to allow longer AI reviews and inline tools.
func (w *ManualReviewWorker) Timeout(job *river.Job[ManualReviewJobArgs]) time.Duration {
	return w.jq.reviewJobTimeout()
}

// Work implements the River Worker interface.
func (w *ManualReviewWorker) Work(ctx context.Context, job *river.Job[ManualReviewJobArgs]) error {
	args := job.Args
	if w.jq == nil || w.jq.db == nil {
		log.Error().Msg("[review_worker] Database connection not available on JobQueue")
		return fmt.Errorf("database connection not available")
	}
	if err := secretbox.DecryptFields(&args.RequestJSON); err != nil {
		return fmt.Errorf("decrypt manual review request: %w", err)
	}

	var toolsHandle *ToolsRunHandle
	defer func() {
		if toolsHandle != nil {
			toolsHandle.Cancel()
			_ = toolsHandle.Wait()
		}
	}()

	var toolsOpts *reviewprocessor.ManualToolsOptions

	// 1. Unmarshal review request, extract changed files, and start SAST tools concurrently.
	var req review.ReviewRequest
	if err := json.Unmarshal([]byte(args.RequestJSON), &req); err != nil {
		log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] Failed to unmarshal request_json in ManualReviewWorker")
	} else {
		changes, lrcBundle, postingID := w.extractChangesAndLRC(ctx, &req)
		if ignorePatterns, _ := lrcconfig.LoadIgnorePatterns(lrcBundle); len(ignorePatterns) > 0 && len(changes) > 0 {
			changes, _ = lrcconfig.FilterCodeDiffs(changes, ignorePatterns)
		}
		if len(changes) > 0 {
			// Update req.PreloadedChanges so ProcessManualReview reuses hunks without refetching
			if len(req.PreloadedChanges) == 0 {
				req.PreloadedChanges = changes
				updatedJSON, err := json.Marshal(req)
				if err == nil {
					args.RequestJSON = string(updatedJSON)
				} else {
					log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] Failed to marshal updated review request")
				}
			}

			localDiffs := diffutil.ConvertModelDiffsToLocal(changes)
			repoID := resolvePRRepositoryID(ctx, w.jq.db, args.OrgID, args.ReviewID, req.URL)
			eventSink := reviewprocessor.NewDatabaseEventSink(w.jq.db)
			startedHandle, dispatchErr := w.jq.StartToolsAsync(ctx, ToolDispatchParams{
				OrgID:          args.OrgID,
				RepositoryID:   repoID,
				ReviewID:       args.ReviewID,
				PlanCode:       args.PlanCode,
				LocalDiffs:     localDiffs,
				ChangedDiffs:   changes,
				LRCBundle:      lrcBundle,
				EventSink:      eventSink,
				ProviderConfig: &req.Provider,
				PostingID:      postingID,
			})
			if dispatchErr != nil {
				log.Warn().Err(dispatchErr).Int64("review_id", args.ReviewID).Msg("[review_worker] ManualReviewWorker: failed to start inline tools")
			} else {
				toolsHandle = startedHandle
				toolsCfg, _ := w.jq.ensureToolsRuntime()
				providerCfgCopy := req.Provider
				toolsOpts = &reviewprocessor.ManualToolsOptions{
					WaitForTools: func(waitCtx context.Context) []*models.ReviewComment {
						return toolsHandle.Wait()
					},
					PostConfig: reviewprocessor.ToolPostConfig{
						ProviderConfig: &providerCfgCopy,
						PostingID:      postingID,
						ReviewURL:      req.URL,
						ChangedDiffs:   changes,
						PacingDelay:    toolsCfg.PostPacingDelay,
						MaxRetries:     toolsCfg.PostMaxRetries,
					},
				}
			}
		}
	}

	err := reviewprocessor.ProcessManualReviewWithTools(ctx, w.jq.db, args.OrgID, args.PlanCode, args.ActorUserID, args.ActorEmail, args.ReviewID, args.RequestJSON, toolsOpts,
		func(ctx context.Context, model string, batch license.QuotaBatchInput, extraMeta map[string]interface{}) error {
			operationID := fmt.Sprintf("manual-review:%d", args.ReviewID)
			idempotencyKey := operationID
			return w.jq.QueueUpdateOrgUsageJob(ctx, UpdateOrgUsageJobArgs{
				OrgID:          args.OrgID,
				ReviewID:       &args.ReviewID,
				ActorUserID:    args.ActorUserID,
				ActorEmail:     args.ActorEmail,
				OperationType:  "manual_review",
				TriggerSource:  "manual",
				OperationID:    operationID,
				IdempotencyKey: idempotencyKey,
				Provider:       batch.Provider,
				Model:          model,
				Batch:          batch,
				ExtraMeta:      extraMeta,
			})
		},
	)
	if err == nil {
		if qErr := w.jq.QueuePRPolicyCheckIfFlagged(ctx, args.OrgID, args.ReviewID); qErr != nil {
			log.Warn().Err(qErr).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to queue PR policy check")
		}
	}
	return err
}

// extractChangesAndLRC resolves the changed files from PreloadedChanges or PR diff and returns postingID.
func (w *ManualReviewWorker) extractChangesAndLRC(ctx context.Context, req *review.ReviewRequest) ([]*models.CodeDiff, lrcconfig.Bundle, string) {
	if req == nil {
		return nil, lrcconfig.Bundle{}, ""
	}

	var bundle lrcconfig.Bundle

	if len(req.PreloadedChanges) > 0 {
		postingID := resolvePostingID(req, nil)
		return req.PreloadedChanges, bundle, postingID
	}

	if req.Provider.Type == "" || req.URL == "" {
		return nil, bundle, ""
	}

	var repoFullName, ref string
	var provider interface{}
	providerFactory := review.NewStandardProviderFactory()
	if createdProvider, err := providerFactory.CreateProvider(ctx, req.Provider); err != nil {
		log.Warn().Err(err).Str("provider_type", req.Provider.Type).Msg("[review_worker] extractChangesAndLRC: failed to create provider")
		return nil, bundle, resolvePostingID(req, nil)
	} else {
		provider = createdProvider
	}

	p, ok := provider.(providers.Provider)
	if !ok {
		log.Warn().Str("provider_type", req.Provider.Type).Msg("[review_worker] extractChangesAndLRC: provider does not implement providers.Provider")
		return nil, bundle, resolvePostingID(req, nil)
	}

	mrDetails, err := p.GetMergeRequestDetails(ctx, req.URL)
	if err != nil {
		log.Warn().Err(err).Str("url", req.URL).Msg("[review_worker] extractChangesAndLRC: failed to get MR details")
		return nil, bundle, resolvePostingID(req, nil)
	}

	prID := providers.ResolveMRID(mrDetails)
	changes, err := p.GetMergeRequestChanges(ctx, prID)
	if err != nil {
		log.Warn().Err(err).Str("pr_id", prID).Msg("[review_worker] extractChangesAndLRC: failed to get MR changes")
		return nil, bundle, prID
	}

	if rcp, ok := provider.(lrcfetch.Provider); ok && mrDetails != nil {
		ref = mrDetails.DiffRefs.HeadSHA
		if ref == "" {
			ref = mrDetails.SourceBranch
		}
		if ref == "" {
			ref = mrDetails.TargetBranch
		}
		repoFullName = review.ExtractRepoFullName(mrDetails.RepositoryURL)
		if repoFullName != "" && ref != "" {
			lrcFiles, found, lrcErr := rcp.GetRepoConfigFiles(ctx, repoFullName, ref)
			if lrcErr != nil {
				log.Warn().Err(lrcErr).Str("repo", repoFullName).Str("ref", ref).Msg("[review_worker] extractChangesAndLRC: failed to fetch .lrc repo config files")
			} else if found {
				bundle = lrcconfig.BundleFromFiles(lrcFiles)
			}
		}
	}

	// Also extract or overlay any .lrc files modified or added directly within the PR diff.
	inPRFiles := extractLRCFromDiffs(changes)
	if len(inPRFiles) > 0 {
		if bundle.Files == nil {
			bundle.Files = make(map[string][]byte)
		}
		for k, v := range inPRFiles {
			bundle.Files[k] = v
		}
	}

	if policyRelPath, hasPolicy := lrcconfig.ResolveToolsPolicyPath(bundle); hasPolicy {
		var policyTS time.Time
		if tsp, ok := provider.(lrcfetch.PolicyTimestampProvider); ok && repoFullName != "" && ref != "" {
			ts, tsOK, tsErr := tsp.GetRepoFileLastModified(ctx, repoFullName, ref, ".lrc/"+policyRelPath)
			if tsErr != nil {
				log.Warn().Err(tsErr).Str("repo", repoFullName).Str("ref", ref).Str("path", ".lrc/"+policyRelPath).Msg("[review_worker] extractChangesAndLRC: failed to fetch .lrc policy commit timestamp")
			} else if tsOK {
				policyTS = ts
			}
		}
		// If the PR modifies .lrc/policy/sast.toml (or legacy tools.toml) directly and
		// no commit timestamp was resolved, treat the in-PR edit as current.
		if policyTS.IsZero() && (len(inPRFiles["policy/sast.toml"]) > 0 || len(inPRFiles["sast.toml"]) > 0 || len(inPRFiles["policy/tools.toml"]) > 0 || len(inPRFiles["tools.toml"]) > 0) {
			policyTS = time.Now().UTC()
		}
		bundle.PolicyUpdatedAt = policyTS
	}

	return changes, bundle, prID
}

// resolvePRRepositoryID maps a PR/MR review back to public.repositories.id (org-scoped)
// so per-repository static analysis tool settings apply to PR reviews only.
// Non-PR trigger types (cli_diff, scheduled) always return 0.
func resolvePRRepositoryID(ctx context.Context, db *sql.DB, orgID, reviewID int64, requestURL string) int64 {
	if db == nil || orgID <= 0 || reviewID <= 0 {
		return 0
	}

	var repoID, connectorID sql.NullInt64
	var prURL, repositoryCol, triggerType string
	err := db.QueryRowContext(ctx, `
		SELECT pr.repository_id, r.connector_id, COALESCE(r.pr_mr_url, ''), COALESCE(r.repository, ''), COALESCE(r.trigger_type, '')
		FROM public.reviews r
		LEFT JOIN public.pull_requests pr ON pr.id = r.pull_request_id AND pr.org_id = r.org_id
		WHERE r.id = $1 AND r.org_id = $2
	`, reviewID, orgID).Scan(&repoID, &connectorID, &prURL, &repositoryCol, &triggerType)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Warn().Err(err).Int64("review_id", reviewID).Int64("org_id", orgID).Msg("resolvePRRepositoryID: review lookup failed")
		}
		return 0
	}
	if triggerType == "cli_diff" || triggerType == "scheduled" {
		return 0
	}
	if repoID.Valid && repoID.Int64 > 0 {
		return repoID.Int64
	}

	candidateURL := strings.TrimSpace(prURL)
	if candidateURL == "" {
		candidateURL = strings.TrimSpace(requestURL)
	}

	var repoWebURL, repoFullName string
	if cloneURL, _, parseErr := parsePRURL(candidateURL); parseErr == nil {
		repoWebURL = strings.TrimSuffix(cloneURL, ".git")
		repoFullName = review.ExtractRepoFullName(repoWebURL)
	}
	if repoFullName == "" && strings.Contains(repositoryCol, "/") {
		repoFullName = review.ExtractRepoFullName(repositoryCol)
		if repoFullName == "" && !strings.Contains(repositoryCol, "://") {
			repoFullName = strings.Trim(repositoryCol, "/")
		}
	}
	if repoWebURL == "" && repoFullName == "" {
		return 0
	}

	var matchedID int64
	if connectorID.Valid && connectorID.Int64 > 0 {
		err = db.QueryRowContext(ctx, `
			SELECT id FROM public.repositories
			WHERE org_id = $1 AND connector_id = $2
			  AND (($3 <> '' AND LOWER(full_name) = LOWER($3))
			       OR ($4 <> '' AND LOWER(TRIM(TRAILING '/' FROM web_url)) = LOWER(TRIM(TRAILING '/' FROM $4))))
			ORDER BY id DESC
			LIMIT 1
		`, orgID, connectorID.Int64, repoFullName, repoWebURL).Scan(&matchedID)
		if err == nil && matchedID > 0 {
			return matchedID
		}
	}

	if repoWebURL != "" {
		err = db.QueryRowContext(ctx, `
			SELECT id FROM public.repositories
			WHERE org_id = $1
			  AND LOWER(TRIM(TRAILING '/' FROM web_url)) = LOWER(TRIM(TRAILING '/' FROM $2))
			ORDER BY id DESC
			LIMIT 1
		`, orgID, repoWebURL).Scan(&matchedID)
		if err == nil && matchedID > 0 {
			return matchedID
		}
	}
	return 0
}

// resolvePostingID determines the provider-appropriate MR/PR identifier for posting review comments.
func resolvePostingID(req *review.ReviewRequest, mrDetails *providers.MergeRequestDetails) string {
	if mrDetails != nil {
		return providers.ResolveMRID(mrDetails)
	}
	if req == nil || req.URL == "" {
		return ""
	}
	u, err := neturl.Parse(req.URL)
	if err != nil {
		return ""
	}
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case strings.HasPrefix(req.Provider.Type, "github"):
		if len(segments) >= 4 && segments[2] == "pull" {
			return segments[0] + "/" + segments[1] + "/" + segments[3]
		}
	case strings.HasPrefix(req.Provider.Type, "bitbucket"):
		if len(segments) >= 4 && segments[2] == "pull-requests" {
			return segments[0] + "/" + segments[1] + "/" + segments[3]
		}
	case strings.HasPrefix(req.Provider.Type, "gitlab"):
		for i, p := range segments {
			if p == "merge_requests" && i+1 < len(segments) {
				return segments[i+1]
			}
		}
	case strings.HasPrefix(req.Provider.Type, "gitea"):
		if len(segments) >= 4 && (segments[2] == "pulls" || segments[2] == "pull") {
			return segments[0] + "/" + segments[1] + "/" + segments[3]
		}
	case strings.HasPrefix(req.Provider.Type, "azuredevops"):
		// /{org}/{project}/_git/{repo}/pullrequest/{id}
		if len(segments) >= 6 && segments[2] == "_git" && segments[4] == "pullrequest" {
			return segments[0] + "/" + segments[1] + "/" + segments[3] + "/" + segments[5]
		}
	}
	return ""
}

// extractLRCFromDiffs extracts files under .lrc/ that are added or modified in the PR diff.
func extractLRCFromDiffs(changes []*models.CodeDiff) map[string][]byte {
	files := make(map[string][]byte)
	for _, diff := range changes {
		if diff == nil || diff.IsDeleted {
			continue
		}
		cleanPath := strings.TrimPrefix(diff.FilePath, "/")
		if !strings.HasPrefix(cleanPath, ".lrc/") {
			continue
		}
		relPath := strings.TrimPrefix(cleanPath, ".lrc/")

		var content string
		if diff.NewContent != "" {
			content = diff.NewContent
		} else {
			var b strings.Builder
			for _, hunk := range diff.Hunks {
				lines := strings.Split(hunk.Content, "\n")
				for i, line := range lines {
					if i == len(lines)-1 && line == "" {
						continue
					}
					if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
						b.WriteString(line[1:])
						b.WriteString("\n")
					} else if strings.HasPrefix(line, " ") {
						b.WriteString(line[1:])
						b.WriteString("\n")
					}
				}
			}
			content = b.String()
		}
		if strings.TrimSpace(content) != "" {
			files[relPath] = []byte(content)
		}
	}
	return files
}

// DiffReviewJobArgs represents the arguments for an asynchronous diff review job.
// The raw base64 ZIP payload is passed directly in the job args and stored in
// PostgreSQL via River's TOAST storage, avoiding bloating the reviews table.
type DiffReviewJobArgs struct {
	ReviewID      int64  `json:"review_id"`
	OrgID         int64  `json:"org_id"`
	PlanCode      string `json:"plan_code"`
	ActorUserID   int64  `json:"actor_user_id"`
	ActorEmail    string `json:"actor_email"`
	RepoName      string `json:"repo_name"`
	DiffZipBase64 string `json:"diff_zip_base64"`
	TriggerSource string `json:"trigger_source"`
}

// Kind returns the job kind for River routing.
func (DiffReviewJobArgs) Kind() string {
	return "diff_review"
}

// DiffReviewWorker handles async diff review jobs picked from the "review" queue.
type DiffReviewWorker struct {
	river.WorkerDefaults[DiffReviewJobArgs]
	db   *sql.DB
	pool *pgxpool.Pool
	jq   *JobQueue
}

// Timeout overrides the default River 60s timeout to allow longer AI reviews and inline tools.
func (w *DiffReviewWorker) Timeout(job *river.Job[DiffReviewJobArgs]) time.Duration {
	return w.jq.reviewJobTimeout()
}

// Work implements the River Worker interface to execute the full review pipeline.
func (w *DiffReviewWorker) Work(ctx context.Context, job *river.Job[DiffReviewJobArgs]) error {
	args := job.Args

	// 1. Initialize logger with event sink for UI polling stream
	logger, err := logging.StartReviewLoggingWithIDs(fmt.Sprintf("%d", args.ReviewID), args.ReviewID, args.OrgID)
	if err != nil {
		log.Error().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] Failed to start logging for review")
	}

	eventSink := reviewprocessor.NewDatabaseEventSink(w.db)
	if logger != nil {
		logger.SetEventSink(eventSink)
		defer logger.Close()
		logger.LogSection("CLI DIFF REVIEW STARTED")
		logger.Log("Review ID: %d", args.ReviewID)
		logger.Log("Organization ID: %d", args.OrgID)
		logger.Log("Processing diff from CLI...")
	}

	// 2. Decode and parse base64 ZIP payload
	if logger != nil {
		logger.Log("Decompressing and parsing diff files...")
	}
	localDiffs, lrcBundle, err := diffutil.ParseDiffZipBase64(args.DiffZipBase64)
	if err != nil {
		w.handleFailure(ctx, args, logger, eventSink, fmt.Sprintf("failed to parse diff: %v", err), "failed_to_parse_zip", 0)
		return nil // Return nil so River marks job succeeded; business-level failure already handled.
	}

	// 2b. Apply .lrc/ignore (if present) before computing billable LOC, so
	// ignored files affect neither the AI input nor billing.
	var excludedFiles []string
	ignorePatterns, ignoreIssues := lrcconfig.LoadIgnorePatterns(lrcBundle)
	if len(ignoreIssues) > 0 && logger != nil {
		logger.Log("[WARN] .lrc/ignore: %v", ignoreIssues)
	}
	if len(ignorePatterns) > 0 {
		filtered, excluded := lrcconfig.FilterDiffs(localDiffs, ignorePatterns)
		localDiffs = filtered
		excludedFiles = excluded
		if len(excluded) > 0 && logger != nil {
			logger.Log("Excluded %d files by .lrc/ignore: %v", len(excluded), excluded)
		}
	}

	// 2c. Build the Repository Rules bundle for prompt injection, truncating
	// (with a warning) rather than failing the review if oversized.
	repoRules, rulesCharCount, rulesIssues := lrcconfig.BuildRulesBundle(lrcBundle)
	if rulesCharCount > lrcconfig.CharLimit {
		if logger != nil {
			logger.Log("[WARN] .lrc rules bundle (%d chars) exceeds limit (%d), truncating: %v", rulesCharCount, lrcconfig.CharLimit, rulesIssues)
		}
		repoRules = lrcconfig.TruncateAtLineBoundary(repoRules, lrcconfig.CharLimit)
	}

	// 3. Calculate Lines of Code
	billableLOC := diffutil.CalculateEffectiveDiffLOCFromLocalDiffs(localDiffs)

	// 5. Convert diffs and persist to blob storage (blast radius pattern)
	modelDiffs := diffutil.ConvertLocalDiffs(localDiffs)
	modelDiffsPayload, err := json.Marshal(modelDiffs)
	if err != nil {
		w.handleFailure(ctx, args, logger, eventSink, fmt.Sprintf("failed to marshal diffs: %v", err), "failed_to_marshal_diffs", 0)
		return nil
	}

	savedToBlob := false
	if err := blobstore.SaveArtifact(ctx, w.db, args.OrgID, args.ReviewID, blobstore.ArtifactPreloadedChanges, modelDiffsPayload); err != nil {
		log.Warn().Err(err).Int64("review_id", args.ReviewID).Int64("org_id", args.OrgID).Str("fallback_key", blobstore.ArtifactPreloadedChanges).Msg("[review_worker] Failed to store diff artifact in blob storage. Preserving in Postgres metadata fallback.")
	} else {
		savedToBlob = true
		log.Info().Int64("review_id", args.ReviewID).Int64("org_id", args.OrgID).Msg("[review_worker] Successfully persisted diff artifact to blob storage")
	}

	metaUpdates := map[string]interface{}{
		"operation_billable_loc": billableLOC,
		"excluded_files":         excludedFiles,
	}
	if !savedToBlob {
		// Safety fallback: if blob storage write failed, preserve diff in metadata
		metaUpdates[blobstore.ArtifactPreloadedChanges] = modelDiffs
	}

	rm := reviewprocessor.NewReviewManager(w.db)
	if err := rm.MergeReviewMetadata(args.ReviewID, metaUpdates); err != nil {
		log.Error().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] Failed to persist review metadata")
	}

	// If .lrc/ignore excluded every changed file, there's nothing for the AI
	// to review — complete immediately rather than running an empty review.
	if len(localDiffs) == 0 && len(excludedFiles) > 0 {
		summary := fmt.Sprintf("All %d changed file(s) excluded by .lrc/ignore: %s",
			len(excludedFiles), diffutil.FormatExcludedFiles(excludedFiles))
		if err := rm.MergeReviewMetadata(args.ReviewID, map[string]interface{}{
			"review_result": map[string]interface{}{
				"summary":  summary,
				"comments": nil,
			},
		}); err != nil {
			log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to store review_result")
		}
		if err := rm.UpdateReviewStatus(args.ReviewID, "completed"); err != nil {
			log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to mark review completed")
		}
		if logger != nil {
			logger.Log("All files ignored. Completed review immediately.")
		}
		return nil
	}

	// 4. Quota Preflight Check
	planCode := license.PlanType(args.PlanCode)
	if planCode == "" {
		planCode = license.PlanFree30K
	}

	quotaModule := license.NewQuotaModule(w.db)
	preflightResult, err := quotaModule.PreflightCheck(ctx, license.QuotaPreflightInput{
		OrgID:       args.OrgID,
		RequiredLOC: billableLOC,
		PlanCode:    planCode,
	})
	if err != nil {
		w.handleFailure(ctx, args, logger, eventSink, fmt.Sprintf("failed quota preflight: %v", err), "failed_quota_preflight", 0)
		return nil
	}

	if preflightResult.Blocked {
		errorCode := "quota_exceeded"
		nextStep := "Upgrade your plan to continue."
		if planCode.IsAppSumo() {
			// AppSumo tiers change on AppSumo, not through our checkout.
			nextStep = "Change your tier on AppSumo, or wait for the monthly reset on the 1st."
		}
		errorMessage := fmt.Sprintf("Operation requires %d LOC, but you only have %d remaining this month. %s",
			billableLOC, preflightResult.LOCRemainingMonth, nextStep)
		if preflightResult.BlockReason == "trial_readonly" {
			errorCode = "trial_readonly"
			errorMessage = "Trial period ended; review operations are read-only until plan update"
		}
		w.handleFailure(ctx, args, logger, eventSink, errorMessage, errorCode, 0)
		return nil
	}

	// 6. Transition status to in_progress
	_ = rm.UpdateReviewStatus(args.ReviewID, "in_progress")

	// 6b. Start Static Analysis Tools asynchronously (runs concurrently with AI review inside this job)
	var toolsHandle *ToolsRunHandle
	if w.jq != nil {
		var cliRepoID int64
		if resolvedRepo, _, reason, rErr := crossrepolink.ResolveReviewRepository(ctx, w.db, args.OrgID, args.ReviewID); rErr != nil {
			log.Warn().Err(rErr).Int64("review_id", args.ReviewID).Int64("org_id", args.OrgID).Msg("[review_worker] failed to resolve CLI repository for SAST settings")
		} else if reason == "" && resolvedRepo.ID > 0 {
			cliRepoID = resolvedRepo.ID
		}

		var dispatchErr error
		toolsHandle, dispatchErr = w.jq.StartToolsAsync(ctx, ToolDispatchParams{
			OrgID:         args.OrgID,
			RepositoryID:  cliRepoID,
			ReviewID:      args.ReviewID,
			PlanCode:      string(planCode),
			DiffZipBase64: args.DiffZipBase64,
			LocalDiffs:    localDiffs,
			LRCBundle:     lrcBundle,
			EventSink:     eventSink,
		})
		if dispatchErr != nil {
			log.Warn().Err(dispatchErr).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to start inline static analysis tools")
		}
	} else {
		log.Warn().Int64("review_id", args.ReviewID).Msg("[review_worker] JobQueue is nil; skipping tool dispatch")
	}
	defer func() {
		if toolsHandle != nil {
			toolsHandle.Cancel()
			_ = toolsHandle.Wait()
		}
	}()

	// 7. Load AI Configuration
	selection, err := aiselection.GetReviewAISelection(ctx, w.db, args.OrgID, planCode)
	if err != nil {
		var toolComments []*models.ReviewComment
		if toolsHandle != nil {
			toolComments = toolsHandle.Wait()
		}
		mergedTools := reviewprocessor.MergeAndDedupeReviewComments(nil, toolComments)
		if len(mergedTools) > 0 {
			failReason := fmt.Sprintf("failed to load AI config: %v", err)
			w.persistDiffReviewResult(ctx, args.ReviewID, "", mergedTools, nil, nil, failReason)
		}
		w.handleFailure(ctx, args, logger, eventSink, fmt.Sprintf("failed to load AI config: %v", err), "failed_to_load_ai_config", len(mergedTools))
		return nil
	}

	securityCtx, secErr := securitystandards.ContextForRepo(ctx, w.db, args.OrgID, args.RepoName)
	if secErr != nil {
		log.Warn().Err(secErr).Int64("review_id", args.ReviewID).Msg("[review_worker] security standards unavailable; continuing without")
	}

	reviewRequest := review.ReviewRequest{
		Security:         securityCtx,
		URL:              fmt.Sprintf("cli-diff:%s", args.RepoName),
		ReviewID:         fmt.Sprintf("%d", args.ReviewID),
		Provider:         review.ProviderConfig{Type: "cli", URL: "", Token: "", Config: map[string]interface{}{}},
		AI:               selection.Leader,
		HelperAI:         selection.Helper,
		HelperEnabled:    selection.HelperEnabled,
		HelperMode:       selection.HelperMode,
		PreloadedChanges: modelDiffs,
		RepoRules:        repoRules,
	}
	// Record which AI runs this review now, not only on success: a failed review is where the UI most needs to
	// name the model (e.g. when the provider is overloaded).
	if err := rm.MergeReviewMetadata(args.ReviewID, queuedReviewStartAIMetadata(&reviewRequest)); err != nil {
		log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to persist AI selection metadata")
	}

	if logger != nil {
		logger.LogSection("PROCESSING REVIEW")
		logger.Log("Analyzing changes and generating comments...")
	}

	// 8. Execute AI Review Engine
	var aiFactory review.AIProviderFactory = review.NewStandardAIProviderFactory()
	if mockFactory, ok := getMockAIFactory(); ok {
		aiFactory = mockFactory
	}

	reviewConfig := review.DefaultReviewConfig()
	reviewConfig.MaxConcurrentBatches = selection.EffectiveMaxConcurrentBatches
	reviewConfig.ReviewTimeout = time.Duration(selection.EffectiveReviewTimeoutSeconds) * time.Second

	result := review.NewService(
		review.NewStandardProviderFactory(),
		aiFactory,
		reviewConfig,
	).ProcessReview(ctx, reviewRequest)

	status := "failed"
	summary := ""
	var comments []*models.ReviewComment
	var quiz []models.QuizQuestion
	var diffClassification *models.DiffClassification
	failureReason := ""

	if result != nil {
		if result.Success {
			status = "completed"
			if err := rm.MergeReviewMetadata(args.ReviewID, buildQueuedReviewAIMetadata(&reviewRequest, result)); err != nil {
				log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to persist AI stage metadata")
			}
			resolvedReviewID := args.ReviewID
			operationID := fmt.Sprintf("diff-review:%d", args.ReviewID)
			idempotencyKey := operationID
			var actorUserIDPtr *int64
			if args.ActorUserID > 0 {
				resolvedActorUserID := args.ActorUserID
				actorUserIDPtr = &resolvedActorUserID
			}

			// Queue the billing update, batch recording, and AI stage metadata asynchronously.
			extraMeta := buildQueuedReviewAIMetadata(&reviewRequest, result)

			err = w.jq.QueueUpdateOrgUsageJob(ctx, UpdateOrgUsageJobArgs{
				OrgID:          args.OrgID,
				ReviewID:       &resolvedReviewID,
				ActorUserID:    actorUserIDPtr,
				ActorEmail:     strings.TrimSpace(args.ActorEmail),
				OperationType:  "diff_review",
				TriggerSource:  args.TriggerSource,
				OperationID:    operationID,
				IdempotencyKey: idempotencyKey,
				Provider:       result.Provider,
				Model:          result.Model,
				Batch: license.QuotaBatchInput{
					PlanCode:                 planCode,
					Provider:                 result.Provider,
					RawLOCBatch:              billableLOC,
					ProviderTotalInputTokens: result.InputTokens,
					OutputTokensBatch:        result.OutputTokens,
				},
				ExtraMeta: extraMeta,
			})
			if err != nil {
				log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to queue billing finalization")
			}

			if logger != nil {
				logger.LogSection("REVIEW COMPLETED")
				logger.Log("Review ID: %d", args.ReviewID)
				logger.Log("Successfully generated %d comments", len(result.Comments))
			}
		} else {
			if result.Error != nil {
				failureReason = result.Error.Error()
			}
			if failureReason == "" {
				failureReason = "review processing encountered errors"
			}
			if logger != nil {
				logger.LogSection("REVIEW FAILED")
				logger.Log("Review processing encountered errors: %s", failureReason)
			}
		}
		summary = result.Summary
		comments = result.Comments
		quiz = result.Quiz
		diffClassification = result.DiffClassification
		if result.Success && securityCtx != nil {
			if err := securitystandards.PersistFindings(ctx, w.db, args.OrgID, args.ReviewID, securityCtx, result.Comments); err != nil {
				log.Warn().Err(err).Int64("review_id", args.ReviewID).Msg("[review_worker] failed to persist security findings")
			}
		}
	} else {
		failureReason = "review processing returned no result"
		if logger != nil {
			logger.LogSection("REVIEW FAILED")
			logger.Log("Review processing returned no result")
		}
	}

	// 10. Await inline tools (always preserving tool findings even if AI failed),
	// merge once in memory, persist review_result, and finalize cleanly.
	var toolComments []*models.ReviewComment
	if toolsHandle != nil {
		toolComments = toolsHandle.Wait()
	}
	comments = reviewprocessor.MergeAndDedupeReviewComments(comments, toolComments)

	finalStatus := status
	if failureReason != "" && finalStatus != "failed" {
		finalStatus = "failed"
	}

	if w.persistDiffReviewResultWithStatus(ctx, args.ReviewID, summary, comments, quiz, diffClassification, failureReason, finalStatus) {
		totalComments := len(comments)
		_ = eventSink.EmitCompletionEvent(ctx, args.ReviewID, args.OrgID, summary, totalComments, failureReason)
	}

	return nil
}

func (w *DiffReviewWorker) persistDiffReviewResult(
	ctx context.Context,
	reviewID int64,
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
) {
	w.persistDiffReviewResultWithStatus(ctx, reviewID, summary, comments, quiz, diffClassification, failureReason, "")
}

func (w *DiffReviewWorker) persistDiffReviewResultWithStatus(
	ctx context.Context,
	reviewID int64,
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
	targetStatus string,
) bool {
	payload := map[string]interface{}{
		"summary":            summary,
		"comments":           comments,
		"quiz":               quiz,
		"diffClassification": diffClassification,
	}
	meta := map[string]interface{}{
		"review_result":  payload,
		"ai_review_done": true,
	}
	if failureReason != "" {
		meta["failure_reason"] = failureReason
	}
	if summary != "" {
		title := extractFirstHeading(summary)
		if title != "" {
			meta["ai_summary_title"] = title
		}
	}

	metaBytes, mErr := json.Marshal(meta)
	if mErr != nil {
		log.Warn().Err(mErr).Int64("review_id", reviewID).Msg("[review_worker] failed to marshal review metadata")
		return false
	}
	if targetStatus != "" {
		var transitioned bool
		updErr := w.db.QueryRowContext(ctx, `
			WITH prev AS (
				SELECT status FROM public.reviews WHERE id = $2
			),
			upd AS (
				UPDATE public.reviews
				SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb,
					status = CASE WHEN status NOT IN ('completed', 'failed') THEN $3 ELSE status END,
					completed_at = CASE WHEN status NOT IN ('completed', 'failed') THEN NOW() ELSE completed_at END
				WHERE id = $2
				RETURNING status
			)
			SELECT COALESCE((SELECT prev.status NOT IN ('completed', 'failed') FROM prev), false)
		`, metaBytes, reviewID, targetStatus).Scan(&transitioned)
		if updErr != nil {
			log.Warn().Err(updErr).Int64("review_id", reviewID).Msg("[review_worker] failed to update review metadata and status")
			return false
		}
		return transitioned
	}
	if _, updErr := w.db.ExecContext(ctx, `
		UPDATE public.reviews
		SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb
		WHERE id = $2
	`, metaBytes, reviewID); updErr != nil {
		log.Warn().Err(updErr).Int64("review_id", reviewID).Msg("[review_worker] failed to update review metadata")
	}
	return false
}

// handleFailure marks the review as failed and emits failure events.
func (w *DiffReviewWorker) handleFailure(ctx context.Context, args DiffReviewJobArgs, logger *logging.ReviewLogger, eventSink logging.EventSink, failureReason string, errorCode string, commentCount int) {
	if logger != nil {
		logger.LogSection("REVIEW FAILED")
		logger.Log("Review processing encountered errors: %s", failureReason)
	}

	rm := reviewprocessor.NewReviewManager(w.db)
	_ = rm.UpdateReviewStatus(args.ReviewID, "failed")
	_ = rm.MergeReviewMetadata(args.ReviewID, map[string]interface{}{
		"failure_reason": failureReason,
		"error_code":     errorCode,
	})

	_ = eventSink.EmitCompletionEvent(ctx, args.ReviewID, args.OrgID, "", commentCount, failureReason)
}

func buildQueuedReviewAIMetadata(request *review.ReviewRequest, result *review.ReviewResult) map[string]interface{} {
	if request == nil || result == nil {
		return map[string]interface{}{}
	}

	meta := map[string]interface{}{
		"helper_enabled": request.HelperEnabled,
		"helper_mode":    strings.TrimSpace(request.HelperMode),
	}

	stages := make([]map[string]interface{}, 0, 2)
	if result.LeaderUsage != nil {
		stages = append(stages, queuedStageUsageToMetadata(result.LeaderUsage))
	}
	if result.HelperUsage != nil {
		stages = append(stages, queuedStageUsageToMetadata(result.HelperUsage))
	}
	if len(stages) > 0 {
		meta["stage_breakdown"] = stages
	}

	for k, v := range queuedAIExecutionMetadataForRole("leader", request.AI) {
		meta[k] = v
	}
	if request.HelperAI != nil {
		for k, v := range queuedAIExecutionMetadataForRole("helper", *request.HelperAI) {
			meta[k] = v
		}
	}

	return meta
}

// queuedReviewStartAIMetadata is the leader's (and helper's) <role>_ai_* metadata, known before the review runs.
func queuedReviewStartAIMetadata(request *review.ReviewRequest) map[string]interface{} {
	meta := queuedAIExecutionMetadataForRole("leader", request.AI)
	if request.HelperAI != nil {
		for k, v := range queuedAIExecutionMetadataForRole("helper", *request.HelperAI) {
			meta[k] = v
		}
	}
	return meta
}

func queuedStageUsageToMetadata(usage *review.AIStageUsage) map[string]interface{} {
	meta := map[string]interface{}{
		"stage":           usage.Stage,
		"provider":        usage.Provider,
		"model":           usage.Model,
		"pricing_version": usage.PricingVersion,
	}
	if usage.InputTokens != nil {
		meta["input_tokens"] = *usage.InputTokens
	}
	if usage.OutputTokens != nil {
		meta["output_tokens"] = *usage.OutputTokens
	}
	if usage.CostUSD != nil {
		meta["cost_usd"] = *usage.CostUSD
	}
	return meta
}

// queuedAIExecutionMetadataForRole records where a role's AI came from, and its model, as <role>_ai_* review metadata.
func queuedAIExecutionMetadataForRole(role string, ai review.AIConfig) map[string]interface{} {
	meta := map[string]interface{}{}
	config := ai.Config
	if len(config) == 0 && strings.TrimSpace(ai.Model) == "" {
		return meta
	}
	prefix := strings.TrimSpace(role)
	if prefix == "" {
		prefix = "ai"
	} else {
		prefix = prefix + "_ai"
	}
	if mode, ok := config["ai_execution_mode"].(string); ok && strings.TrimSpace(mode) != "" {
		meta[prefix+"_execution_mode"] = strings.TrimSpace(mode)
	}
	if source, ok := config["ai_execution_source"].(string); ok && strings.TrimSpace(source) != "" {
		meta[prefix+"_execution_source"] = strings.TrimSpace(source)
	}
	if provider, ok := config["provider_name"].(string); ok && strings.TrimSpace(provider) != "" {
		meta[prefix+"_provider_name"] = strings.TrimSpace(provider)
	}
	if connectorName, ok := config["connector_name"].(string); ok && strings.TrimSpace(connectorName) != "" {
		meta[prefix+"_connector_name"] = strings.TrimSpace(connectorName)
	}
	// Shown to the user when the provider fails the review (e.g. "gemini-3-flash has higher traffic than usual").
	if model := strings.TrimSpace(ai.Model); model != "" {
		meta[prefix+"_model"] = model
	}
	return meta
}

// --- Small utility helpers ---

func aiExecutionMetadataFromConfig(config map[string]interface{}) map[string]interface{} {
	meta := map[string]interface{}{}
	if len(config) == 0 {
		return meta
	}
	if mode, ok := config["ai_execution_mode"].(string); ok && strings.TrimSpace(mode) != "" {
		meta["ai_execution_mode"] = strings.TrimSpace(mode)
	}
	if source, ok := config["ai_execution_source"].(string); ok && strings.TrimSpace(source) != "" {
		meta["ai_execution_source"] = strings.TrimSpace(source)
	}
	if provider, ok := config["provider_name"].(string); ok && strings.TrimSpace(provider) != "" {
		meta["ai_provider_name"] = strings.TrimSpace(provider)
	}
	if connectorName, ok := config["connector_name"].(string); ok && strings.TrimSpace(connectorName) != "" {
		meta["ai_connector_name"] = strings.TrimSpace(connectorName)
	}
	return meta
}

func extractFirstHeading(markdown string) string {
	lines := strings.Split(markdown, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			return strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		}
	}
	return ""
}
