package reviewprocessor

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/livereview/internal/commentpolicy"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/logging"
	reviewpkg "github.com/livereview/internal/review"
	"github.com/livereview/internal/securitystandards"
	"github.com/livereview/pkg/models"
	cpstore "github.com/livereview/storage/commentpolicy"
)

// ManualToolsOptions coordinates inline static analysis tool execution with ProcessManualReview.
type ManualToolsOptions struct {
	WaitForTools func(ctx context.Context) []*models.ReviewComment
	PostConfig   ToolPostConfig
}

// ProcessManualReview runs a manual code review task without inline tool callbacks.
func ProcessManualReview(
	ctx context.Context,
	db *sql.DB,
	orgID int64,
	planCode string,
	actorUserID *int64,
	actorEmail string,
	reviewID int64,
	requestJSON string,
	onSuccess func(ctx context.Context, model string, batch license.QuotaBatchInput, extraMeta map[string]interface{}) error,
) error {
	return ProcessManualReviewWithTools(ctx, db, orgID, planCode, actorUserID, actorEmail, reviewID, requestJSON, nil, onSuccess)
}

// ProcessManualReviewWithTools runs a manual code review task, awaiting any inline
// static analysis tool goroutines before persisting the combined result and completing the review.
func ProcessManualReviewWithTools(
	ctx context.Context,
	db *sql.DB,
	orgID int64,
	planCode string,
	actorUserID *int64,
	actorEmail string,
	reviewID int64,
	requestJSON string,
	toolsOpts *ManualToolsOptions,
	onSuccess func(ctx context.Context, model string, batch license.QuotaBatchInput, extraMeta map[string]interface{}) error,
) error {
	var request reviewpkg.ReviewRequest
	if err := json.Unmarshal([]byte(requestJSON), &request); err != nil {
		log.Printf("[ERROR] ProcessManualReview: Failed to unmarshal review request: %v", err)
		return fmt.Errorf("failed to unmarshal review request: %w", err)
	}

	// Resolve the security standards enabled for this org/repo. The request
	// arrives as JSON so the (non-serializable) context is attached here.
	var repoFullName string
	_ = db.QueryRowContext(ctx, `SELECT repository FROM reviews WHERE id = $1 AND org_id = $2`, reviewID, orgID).Scan(&repoFullName)
	if sc, serr := securitystandards.ContextForRepo(ctx, db, orgID, repoFullName); serr != nil {
		log.Printf("[WARN] ProcessManualReview: security standards unavailable for review %d: %v", reviewID, serr)
	} else {
		request.Security = sc
	}

	// Re-attach the org's pr_comments withholding policy (tagged json:"-" on ReviewRequest).
	var loadedPolicy *commentpolicy.Policy
	if policy, pErr := cpstore.GetOrgPolicy(ctx, db, orgID); pErr != nil {
		log.Printf("[WARN] ProcessManualReview: pr_comments policy unavailable for org %d (review %d): %v", orgID, reviewID, pErr)
	} else {
		loadedPolicy = &policy
	}

	// Recreate reviewService instance
	providerFactory := reviewpkg.NewStandardProviderFactory()
	aiProviderFactory := reviewpkg.NewStandardAIProviderFactory()
	reviewConfig := reviewpkg.DefaultReviewConfig()
	reviewService := reviewpkg.NewService(providerFactory, aiProviderFactory, reviewConfig)

	reviewIDStr := fmt.Sprintf("%d", reviewID)
	logger, err := logging.StartReviewLoggingWithIDs(reviewIDStr, reviewID, orgID)
	if err != nil {
		log.Printf("[WARN] ProcessManualReview: Failed to start logging: %v", err)
	}

	eventSink := NewDatabaseEventSink(db)
	if logger != nil {
		logger.SetEventSink(eventSink)
		logger.LogSection("REVIEW PROCESSING STARTED VIA QUEUE")
		logger.Log("Review ID: %d", reviewID)
		logger.Log("Organization ID: %d", orgID)
	}

	// Update review status to in_progress
	rm := NewReviewManager(db)
	_ = rm.UpdateReviewStatus(reviewID, "in_progress")
	// Record which AI runs this review now, not only on success: a failed review is where the UI most needs to
	// name the model (e.g. when the provider is overloaded).
	if err := rm.MergeReviewMetadata(reviewID, queuedReviewStartAIMetadata(&request)); err != nil {
		log.Printf("[WARN] failed to persist AI selection metadata for review %d: %v", reviewID, err)
	}

	hasInlinePostTarget := toolsOpts != nil &&
		toolsOpts.PostConfig.ProviderConfig != nil &&
		toolsOpts.PostConfig.ProviderConfig.Type != "" &&
		toolsOpts.PostConfig.ProviderConfig.Type != "cli" &&
		toolsOpts.PostConfig.PostingID != ""

	if toolsOpts != nil {
		request.DeferCompletionEvents = true
	}
	if hasInlinePostTarget {
		// Defer inline posting so AI + SAST are merged first, policy.ApplyMerged runs ONCE,
		// and comments are saved in priority order before posting up to cap.
		request.DeferInlinePosting = true
		request.CommentPolicy = nil
	} else {
		request.CommentPolicy = loadedPolicy
	}

	// Call ProcessReview (runs concurrently with any inline SAST tool goroutines).
	result := reviewService.ProcessReview(ctx, request)

	if logger != nil {
		logger.LogSection("REVIEW COMPLETION CALLBACK")
		logger.Log("Review processing completed")
	}

	// Persist AI metadata + review_result immediately (same durability as master) BEFORE awaiting
	// SAST tools or posting to the Git provider, so an interrupted worker never drops AI findings.
	if result != nil && result.Success {
		persistCtx, persistCancel := persistenceGraceContext(ctx, 10*time.Second)
		if err := rm.MergeReviewMetadata(reviewID, buildQueuedReviewAIMetadata(&request, result)); err != nil {
			log.Printf("[WARN] failed to persist AI stage metadata for review %d: %v", reviewID, err)
		}
		if result.CommentsNotPosted != "" {
			if err := rm.MergeReviewMetadata(reviewID, map[string]interface{}{
				"comments_not_posted": map[string]interface{}{
					"reason":       result.CommentsNotPosted,
					"kind":         result.CommentsNotPostedKind,
					"short_reason": result.CommentsNotPostedReason,
					"posted":       result.CommentsPosted,
					"total":        result.CommentsTotal,
				},
			}); err != nil {
				log.Printf("[WARN] failed to persist comments_not_posted for review %d: %v", reviewID, err)
			}
		}
		if err := PersistAIReviewResultIncremental(persistCtx, db, reviewID, result.Summary, result.Comments, result.Quiz, result.DiffClassification); err != nil {
			log.Printf("[WARN] failed to incrementally persist AI review_result for review %d: %v", reviewID, err)
		}
		persistCancel()
	}

	var toolComments []*models.ReviewComment
	if toolsOpts != nil && toolsOpts.WaitForTools != nil {
		toolComments = toolsOpts.WaitForTools(ctx)
	}

	if result != nil && result.Success {
		// Dedup against AI comments BEFORE applying policy, saving, and posting so the PR
		// never receives a tool comment on a line AI already covered.
		_, mergedComments := DedupeToolCommentsAgainstAI(result.Comments, toolComments)

		// Apply withholding policy ONCE across merged AI + SAST comments when we own posting.
		var toPost []*models.ReviewComment
		if hasInlinePostTarget {
			if loadedPolicy != nil {
				var withheld []*models.ReviewComment
				mergedComments, toPost, withheld = loadedPolicy.ApplyMerged(mergedComments)
				if len(withheld) > 0 && eventSink != nil {
					_ = eventSink.EmitLogEvent(ctx, reviewID, orgID, "info",
						fmt.Sprintf("Withheld %d findings from PR code lines per org policy (posting %d)", len(withheld), len(toPost)), "")
				}
			} else {
				toPost = mergedComments
			}
		}

		// Save combined AI + SAST review_result (already in priority order with delivery_status)
		// BEFORE posting to the Git provider so every finding stays visible in the UI.
		prePostCtx, prePostCancel := persistenceGraceContext(ctx, 10*time.Second)
		if !persistManualReviewResultDBWithStatus(prePostCtx, db, reviewID, result.Summary, mergedComments, result.Quiz, result.DiffClassification, "", "") {
			log.Printf("[WARN] ProcessManualReview: failed pre-post persistence of merged review_result for review %d", reviewID)
		}
		prePostCancel()

		if toolsOpts != nil {
			postCfg := toolsOpts.PostConfig
			postCfg.DeferWithheldSummary = true
			postCfg.SkipPolicy = true
			if len(postCfg.ChangedDiffs) == 0 && len(request.PreloadedChanges) > 0 {
				postCfg.ChangedDiffs = request.PreloadedChanges
			}
			postCtx, postCancel := boundedPostContext(ctx, 2*time.Second)
			if hasInlinePostTarget && len(toPost) > 0 {
				var aiToPost []*models.ReviewComment
				var sastToPost []*models.ReviewComment
				for _, c := range toPost {
					if c == nil {
						continue
					}
					if strings.EqualFold(strings.TrimSpace(c.Source), "tool") || strings.TrimSpace(c.ToolName) != "" {
						sastToPost = append(sastToPost, c)
					} else {
						aiToPost = append(aiToPost, c)
					}
				}
				if len(aiToPost) > 0 {
					if prov, pErr := providerFactory.CreateProvider(postCtx, *postCfg.ProviderConfig); pErr != nil {
						log.Printf("[WARN] ProcessManualReview: failed to create provider to post AI comments for review %d: %v", reviewID, pErr)
					} else if err := prov.PostComments(postCtx, postCfg.PostingID, aiToPost); err != nil {
						log.Printf("[WARN] ProcessManualReview: failed to post AI inline comments for review %d: %v", reviewID, err)
					}
				}
				if len(sastToPost) > 0 {
					PostToolCommentsToProvider(postCtx, db, orgID, reviewID, sastToPost, postCfg, eventSink)
				}
			}
			PostCombinedSummaryComment(postCtx, db, reviewID, postCfg, result.Summary, mergedComments)
			postCancel()
		}

		// Preserve DB persistence budget even if PR posting consumed the job deadline.
		persistCtx, persistCancel := persistenceGraceContext(ctx, 10*time.Second)
		defer persistCancel()

		pendingTools := 0
		if toolsOpts == nil {
			// Legacy compatibility path when ProcessManualReview is invoked without inline toolsOpts.
			// Acquire FOR UPDATE on the review row BEFORE computing pendingTools so a sibling
			// ToolReviewWorker cannot finish in between and leave the review stuck in_progress.
			tx, txErr := db.BeginTx(persistCtx, nil)
			if txErr != nil {
				log.Printf("[WARN] ProcessManualReview: failed to begin tx for review %d: %v", reviewID, txErr)
			} else {
				defer func() {
					if rErr := tx.Rollback(); rErr != nil && rErr != sql.ErrTxDone {
						log.Printf("[WARN] ProcessManualReview: failed to rollback tx for review %d: %v", reviewID, rErr)
					}
				}()

				var existingCommentsJSON []byte
				var toolsDispatchedTotal int
				scanErr := tx.QueryRowContext(persistCtx, `
					SELECT 
						COALESCE(metadata->'review_result'->'comments', '[]'::jsonb),
						COALESCE((metadata->>'tools_dispatched')::int, 0)
					FROM public.reviews WHERE id = $1 FOR UPDATE
				`, reviewID).Scan(&existingCommentsJSON, &toolsDispatchedTotal)

				if scanErr == nil && len(existingCommentsJSON) > 0 {
					var existingToolComments []*models.ReviewComment
					if unmarshalErr := json.Unmarshal(existingCommentsJSON, &existingToolComments); unmarshalErr == nil {
						var existingToolsOnly []*models.ReviewComment
						for _, tc := range existingToolComments {
							if tc != nil && (tc.Source == "tool" || tc.ToolName != "") {
								existingToolsOnly = append(existingToolsOnly, tc)
							}
						}
						mergedComments = MergeAndDedupeReviewComments(mergedComments, existingToolsOnly)
					}
				}

				var completedTools int
				_ = tx.QueryRowContext(persistCtx, `SELECT COUNT(DISTINCT data->>'tool_name') FROM public.review_events WHERE review_id = $1 AND event_type = 'tool_result'`, reviewID).Scan(&completedTools)
				if toolsDispatchedTotal > 0 {
					pendingTools = max(toolsDispatchedTotal-completedTools, 0)
				} else {
					_ = tx.QueryRowContext(persistCtx, `
						SELECT COUNT(*) FROM public.review_events
						WHERE review_id = $1 AND event_type = 'tool_dispatch' AND data->>'tool_name' NOT IN (
							SELECT data->>'tool_name' FROM public.review_events WHERE review_id = $1 AND event_type = 'tool_result'
						)`, reviewID).Scan(&pendingTools)
				}

				targetStatus := ""
				if pendingTools == 0 {
					targetStatus = "completed"
				}
				persistManualReviewResultTxWithStatus(persistCtx, tx, reviewID, result.Summary, mergedComments, result.Quiz, result.DiffClassification, "", targetStatus)
			}
		} else {
			if persistManualReviewResultDBWithStatus(persistCtx, db, reviewID, result.Summary, mergedComments, result.Quiz, result.DiffClassification, "", "completed") {
				_ = eventSink.EmitCompletionEvent(persistCtx, reviewID, orgID, result.Summary, len(mergedComments), "")
			}
		}

		if request.Security != nil {
			if err := securitystandards.PersistFindings(persistCtx, db, orgID, reviewID, request.Security, mergedComments); err != nil {
				log.Printf("[WARN] failed to persist security findings for review %d: %v", reviewID, err)
			}
		}

		if pendingTools == 0 {
			if eventSink != nil {
				_ = eventSink.EmitCompletionEvent(persistCtx, reviewID, orgID, result.Summary, len(mergedComments), "")
			}
		} else {
			if logger != nil {
				logger.Log("AI review portion completed (%d comments). Waiting for %d pending static analysis tool(s)...", len(mergedComments), pendingTools)
			}
			log.Printf("[INFO] ProcessManualReview: review=%d AI review completed (%d comments), waiting for %d pending tool(s)", reviewID, len(mergedComments), pendingTools)
		}

		if result.BillableLOC > 0 && onSuccess != nil {
			extraMeta := buildQueuedReviewAIMetadata(&request, result)
			batchInput := license.QuotaBatchInput{
				PlanCode:                 license.PlanType(planCode),
				Provider:                 result.Provider,
				RawLOCBatch:              result.BillableLOC,
				ProviderTotalInputTokens: result.InputTokens,
				OutputTokensBatch:        result.OutputTokens,
			}
			if err := onSuccess(persistCtx, result.Model, batchInput, extraMeta); err != nil {
				log.Printf("[WARN] Manual review accounting callback failed: %v", err)
			}
		}
	} else {
		// On AI failure, preserve merged tool findings in LiveReview's review_result
		// but do NOT post tool comments onto the pull request.
		failReason := "review processing encountered errors"
		if result != nil && result.Error != nil {
			failReason = result.Error.Error()
		}
		persistCtx, persistCancel := persistenceGraceContext(ctx, 10*time.Second)
		defer persistCancel()

		mergedToolComments := MergeAndDedupeReviewComments(nil, toolComments)
		if len(mergedToolComments) > 0 {
			summary := ""
			if result != nil {
				summary = result.Summary
			}
			persistManualReviewResultDBWithStatus(persistCtx, db, reviewID, summary, mergedToolComments, nil, nil, failReason, "failed")
		} else {
			_, _ = db.ExecContext(persistCtx, `
				UPDATE public.reviews
				SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb,
					status = 'failed',
					completed_at = NOW()
				WHERE id = $2
			`, mustMarshalFailureMeta(failReason), reviewID)
		}
		_ = eventSink.EmitCompletionEvent(persistCtx, reviewID, orgID, "", len(mergedToolComments), failReason)
	}

	if logger != nil {
		logger.Log("=== Background processing completed ===")
		logger.Close()
	}

	return nil
}

func persistManualReviewResultTx(
	ctx context.Context,
	tx *sql.Tx,
	reviewID int64,
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
) {
	persistManualReviewResultTxWithStatus(ctx, tx, reviewID, summary, comments, quiz, diffClassification, failureReason, "")
}

func persistManualReviewResultTxWithStatus(
	ctx context.Context,
	tx *sql.Tx,
	reviewID int64,
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
	targetStatus string,
) {
	metaBytes, mErr := marshalManualReviewResultMeta(summary, comments, quiz, diffClassification, failureReason)
	if mErr != nil {
		log.Printf("[WARN] ProcessManualReview: failed to marshal review %d result: %v", reviewID, mErr)
		_ = tx.Rollback()
		return
	}
	var updErr error
	if targetStatus != "" {
		_, updErr = tx.ExecContext(ctx, `
			UPDATE public.reviews
			SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb,
				status = CASE WHEN status NOT IN ('completed', 'failed') THEN $3 ELSE status END,
				completed_at = CASE WHEN status NOT IN ('completed', 'failed') THEN NOW() ELSE completed_at END
			WHERE id = $2
		`, metaBytes, reviewID, targetStatus)
	} else {
		_, updErr = tx.ExecContext(ctx, `
			UPDATE public.reviews
			SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb
			WHERE id = $2
		`, metaBytes, reviewID)
	}
	if updErr != nil {
		log.Printf("[WARN] ProcessManualReview: failed to update review %d metadata: %v", reviewID, updErr)
		_ = tx.Rollback()
		return
	}
	if commitErr := tx.Commit(); commitErr != nil {
		log.Printf("[WARN] ProcessManualReview: failed to commit review %d metadata tx: %v", reviewID, commitErr)
		_ = tx.Rollback()
	}
}

func persistManualReviewResultDB(
	ctx context.Context,
	db *sql.DB,
	reviewID int64,
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
) {
	persistManualReviewResultDBWithStatus(ctx, db, reviewID, summary, comments, quiz, diffClassification, failureReason, "")
}

func persistManualReviewResultDBWithStatus(
	ctx context.Context,
	db *sql.DB,
	reviewID int64,
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
	targetStatus string,
) bool {
	metaBytes, mErr := marshalManualReviewResultMeta(summary, comments, quiz, diffClassification, failureReason)
	if mErr != nil {
		log.Printf("[WARN] ProcessManualReview: failed to marshal review %d result: %v", reviewID, mErr)
		return false
	}
	if targetStatus != "" {
		res, updErr := db.ExecContext(ctx, `
			UPDATE public.reviews
			SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb,
				status = CASE WHEN status NOT IN ('completed', 'failed') THEN $3 ELSE status END,
				completed_at = CASE WHEN status NOT IN ('completed', 'failed') THEN NOW() ELSE completed_at END
			WHERE id = $2
		`, metaBytes, reviewID, targetStatus)
		if updErr != nil {
			log.Printf("[WARN] ProcessManualReview: failed to update review %d metadata and status: %v", reviewID, updErr)
			return false
		}
		rows, _ := res.RowsAffected()
		return rows > 0
	}
	res, updErr := db.ExecContext(ctx, `
		UPDATE public.reviews
		SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb
		WHERE id = $2
	`, metaBytes, reviewID)
	if updErr != nil {
		log.Printf("[WARN] ProcessManualReview: failed to update review %d metadata: %v", reviewID, updErr)
		return false
	}
	rows, _ := res.RowsAffected()
	return rows > 0
}

type reviewResultBlob struct {
	Summary            string                     `json:"summary"`
	Comments           []*models.ReviewComment    `json:"comments"`
	Quiz               []models.QuizQuestion      `json:"quiz"`
	DiffClassification *models.DiffClassification `json:"diffClassification"`
}

func splitReviewCommentsByOrigin(comments []*models.ReviewComment) (aiComments, toolComments []*models.ReviewComment) {
	for _, c := range comments {
		if c == nil {
			continue
		}
		if c.Source == "tool" || strings.TrimSpace(c.ToolName) != "" {
			toolComments = append(toolComments, c)
		} else {
			aiComments = append(aiComments, c)
		}
	}
	return aiComments, toolComments
}

// PersistAIReviewResultIncremental persists the AI review summary/comments into reviews.metadata.review_result
// inside a row-locked transaction while preserving any SAST tool comments already stored concurrently.
func PersistAIReviewResultIncremental(
	ctx context.Context,
	db *sql.DB,
	reviewID int64,
	summary string,
	aiComments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
) error {
	return mergeReviewResultLocked(ctx, db, reviewID, true, summary, aiComments, quiz, diffClassification)
}

// MergeToolCommentsIntoReviewResult merges a finished SAST tool's comments into reviews.metadata.review_result
// inside a row-locked transaction so findings stay visible in the UI even if later stages fail or restart.
func MergeToolCommentsIntoReviewResult(ctx context.Context, db *sql.DB, reviewID int64, toolComments []*models.ReviewComment) error {
	if len(toolComments) == 0 {
		return nil
	}
	return mergeReviewResultLocked(ctx, db, reviewID, false, "", toolComments, nil, nil)
}

func mergeReviewResultLocked(
	ctx context.Context,
	db *sql.DB,
	reviewID int64,
	hasAI bool,
	summary string,
	incoming []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
) error {
	if db == nil || reviewID <= 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx for review %d incremental merge: %w", reviewID, err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && rErr != sql.ErrTxDone {
			log.Printf("[WARN] incremental review_result merge rollback for review %d: %v", reviewID, rErr)
		}
	}()

	var rawResult []byte
	if scanErr := tx.QueryRowContext(ctx, `
		SELECT COALESCE(metadata->'review_result', '{}'::jsonb)
		FROM public.reviews
		WHERE id = $1
		FOR UPDATE
	`, reviewID).Scan(&rawResult); scanErr != nil {
		return fmt.Errorf("lock review %d for review_result merge: %w", reviewID, scanErr)
	}

	var existing reviewResultBlob
	if len(rawResult) > 0 {
		_ = json.Unmarshal(rawResult, &existing)
	}
	existingAI, existingTools := splitReviewCommentsByOrigin(existing.Comments)

	var aiList, toolList []*models.ReviewComment
	outSummary := existing.Summary
	outQuiz := existing.Quiz
	outClass := existing.DiffClassification
	if hasAI {
		aiList = incoming
		toolList = existingTools
		outSummary = summary
		outQuiz = quiz
		outClass = diffClassification
	} else {
		aiList = existingAI
		toolList = MergeAndDedupeReviewComments(existingTools, incoming)
	}

	_, merged := DedupeToolCommentsAgainstAI(aiList, toolList)
	payloadBytes, err := json.Marshal(reviewResultBlob{
		Summary:            outSummary,
		Comments:           merged,
		Quiz:               outQuiz,
		DiffClassification: outClass,
	})
	if err != nil {
		return fmt.Errorf("marshal review_result for review %d: %w", reviewID, err)
	}

	if hasAI {
		if _, err := tx.ExecContext(ctx, `
			UPDATE public.reviews
			SET metadata = jsonb_set(COALESCE(metadata, '{}'::jsonb), '{review_result}', $1::jsonb, true)
			               || '{"ai_review_done":true}'::jsonb
			WHERE id = $2
		`, payloadBytes, reviewID); err != nil {
			return fmt.Errorf("update AI review_result for review %d: %w", reviewID, err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE public.reviews
			SET metadata = jsonb_set(COALESCE(metadata, '{}'::jsonb), '{review_result}', $1::jsonb, true)
			WHERE id = $2
		`, payloadBytes, reviewID); err != nil {
			return fmt.Errorf("update tool review_result for review %d: %w", reviewID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit review_result merge for review %d: %w", reviewID, err)
	}
	return nil
}

func marshalManualReviewResultMeta(
	summary string,
	comments []*models.ReviewComment,
	quiz []models.QuizQuestion,
	diffClassification *models.DiffClassification,
	failureReason string,
) ([]byte, error) {
	reviewResultPayload := map[string]interface{}{
		"summary":            summary,
		"comments":           comments,
		"quiz":               quiz,
		"diffClassification": diffClassification,
	}
	meta := map[string]interface{}{
		"review_result":  reviewResultPayload,
		"ai_review_done": true,
	}
	if failureReason != "" {
		meta["failure_reason"] = failureReason
	}
	return json.Marshal(meta)
}

func mustMarshalFailureMeta(failReason string) []byte {
	b, _ := json.Marshal(map[string]interface{}{
		"ai_review_done": true,
		"failure_reason": failReason,
	})
	return b
}

func boundedPostContext(ctx context.Context, reserve time.Duration) (context.Context, context.CancelFunc) {
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		return context.WithTimeout(ctx, 2*time.Minute)
	}
	budget := time.Until(deadline) - reserve
	if budget < time.Second {
		budget = time.Second
	}
	return context.WithTimeout(ctx, budget)
}

func persistenceGraceContext(ctx context.Context, fallbackTimeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), fallbackTimeout)
}

func buildQueuedReviewAIMetadata(request *reviewpkg.ReviewRequest, result *reviewpkg.ReviewResult) map[string]interface{} {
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
func queuedReviewStartAIMetadata(request *reviewpkg.ReviewRequest) map[string]interface{} {
	meta := queuedAIExecutionMetadataForRole("leader", request.AI)
	if request.HelperAI != nil {
		for k, v := range queuedAIExecutionMetadataForRole("helper", *request.HelperAI) {
			meta[k] = v
		}
	}
	return meta
}

func queuedStageUsageToMetadata(usage *reviewpkg.AIStageUsage) map[string]interface{} {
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
func queuedAIExecutionMetadataForRole(role string, ai reviewpkg.AIConfig) map[string]interface{} {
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
