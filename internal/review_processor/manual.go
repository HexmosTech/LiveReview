package reviewprocessor

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/livereview/internal/license"
	"github.com/livereview/internal/logging"
	reviewpkg "github.com/livereview/internal/review"
	"github.com/livereview/internal/securitystandards"
)

// ProcessManualReview runs a manual code review task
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

	if logger != nil {
		eventSink := NewDatabaseEventSink(db)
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

	// Call ProcessReview
	result := reviewService.ProcessReview(ctx, request)

	if logger != nil {
		logger.LogSection("REVIEW COMPLETION CALLBACK")
		logger.Log("Review processing completed")
	}

	if result != nil && result.Success {
		if err := rm.MergeReviewMetadata(reviewID, buildQueuedReviewAIMetadata(&request, result)); err != nil {
			log.Printf("[WARN] failed to persist AI stage metadata for review %d: %v", reviewID, err)
		}

		// Same review_result shape the CLI path writes (summary + comments, no diff content) — this is what the dashboard and taxonomy reports both read.
		// Written BEFORE the status flips to "completed" below: a caller polling
		// (e.g. the CI/CD gate's /evaluate endpoint) treats status=="completed" as
		// the signal that findings are ready, so writing review_result first closes
		// the race where a poll could see "completed" with no findings yet and
		// wrongly allow a build that actually has critical findings.
		if result.CommentsNotPosted != "" {
			// The findings are stored below and shown in LiveReview; this tells the UI why nothing is on the PR.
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
		if err := rm.MergeReviewMetadata(reviewID, map[string]interface{}{
			"review_result": map[string]interface{}{
				"summary":  result.Summary,
				"comments": result.Comments,
				"quiz":     result.Quiz,
				// Read by the auto-approve policy's LLM classification stage.
				"diffClassification": result.DiffClassification,
			},
		}); err != nil {
			log.Printf("[WARN] failed to persist review_result for review %d: %v", reviewID, err)
		}

		if request.Security != nil {
			if err := securitystandards.PersistFindings(ctx, db, orgID, reviewID, request.Security, result.Comments); err != nil {
				log.Printf("[WARN] failed to persist security findings for review %d: %v", reviewID, err)
			}
		}

		_ = rm.UpdateReviewStatus(reviewID, "completed")

		if result.BillableLOC > 0 && onSuccess != nil {
			extraMeta := buildQueuedReviewAIMetadata(&request, result)
			batchInput := license.QuotaBatchInput{
				PlanCode:                 license.PlanType(planCode),
				Provider:                 result.Provider,
				RawLOCBatch:              result.BillableLOC,
				ProviderTotalInputTokens: result.InputTokens,
				OutputTokensBatch:        result.OutputTokens,
			}
			if err := onSuccess(ctx, result.Model, batchInput, extraMeta); err != nil {
				log.Printf("[WARN] Manual review accounting callback failed: %v", err)
			}
		}
	} else {
		_ = rm.UpdateReviewStatus(reviewID, "failed")
	}

	if logger != nil {
		logger.Log("=== Background processing completed ===")
		logger.Close()
	}

	return nil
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
