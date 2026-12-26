package review

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"time"

	neturl "net/url"
	"strings"

	"github.com/livereview/internal/ai"
	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/batch"
	"github.com/livereview/internal/commentpolicy"
	"github.com/livereview/internal/logging"
	"github.com/livereview/internal/lrcconfig"
	"github.com/livereview/internal/lrcfetch"
	"github.com/livereview/internal/prompts"
	"github.com/livereview/internal/providers"
	"github.com/livereview/pkg/models"
)

// Helper function for minimum of two integers
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Service represents the review orchestration service
type Service struct {
	providers   ProviderFactory
	aiProviders AIProviderFactory
	config      Config
	logger      *logging.ReviewLogger // Logger for this review instance
}

// Config holds the review service configuration
type Config struct {
	ReviewTimeout time.Duration
	DefaultAI     string
	DefaultModel  string
	Temperature   float64

	// MaxConcurrentBatches bounds how many of a review's batches run at once
	// (tier 1 of the two-tier concurrency model - see
	// internal/llm/adaptivelimiter for tier 2, the process-wide per-connector
	// limiter). Zero means "use batch.DefaultMaxConcurrentBatches" - see
	// createBatchProcessor below. Callers that resolved an org/system value
	// via internal/aiselection.Selection should set this explicitly instead
	// of leaving it at the zero-value default.
	MaxConcurrentBatches int
}

// ReviewRequest contains all the information needed to perform a review
type ReviewRequest struct {
	URL              string
	ReviewID         string
	Provider         ProviderConfig
	AI               AIConfig
	HelperAI         *AIConfig
	HelperEnabled    bool
	HelperMode       string
	PreloadedChanges []*models.CodeDiff
	// RepoRules holds the concatenated .lrc/rules/*.md instruction bundle
	// (see internal/lrcconfig) to inject into the AI prompt as a
	// "# Repository Rules" section. Empty when the repo has no .lrc/rules.
	// Callers don't need to pre-trim this: prompts.BuildRepoRulesSection
	// trims it (and omits the section entirely if it's blank).
	RepoRules string
	// Security carries the security standards enabled for this review's
	// org/repo and a CWE->controls resolver (see internal/securitystandards).
	// Nil means no standards checks.
	Security *models.SecurityContext `json:"-"`

	// DeferCompletionEvents skips emitting terminal completion events from ProcessReview when
	// an outer orchestrator (ProcessManualReviewWithTools) awaits inline SAST tools first.
	DeferCompletionEvents bool `json:"-"`

	// DeferInlinePosting skips posting inline comments inside ProcessReview so the outer
	// orchestrator can merge AI + SAST findings, apply the withholding policy once, save in
	// priority order, and post up to cap in a single pass.
	DeferInlinePosting bool `json:"-"`

	// CommentPolicy controls PR inline comment withholding for this review.
	// Nil disables withholding.
	CommentPolicy *commentpolicy.Policy `json:"-"`

	// LiveReviewBaseURL is the frontend base URL used to link withheld findings back to LiveReview.
	LiveReviewBaseURL string `json:"-"`
}

type AIStageUsage struct {
	Stage          string
	Provider       string
	Model          string
	PricingVersion string
	InputTokens    *int64
	OutputTokens   *int64
	CostUSD        *float64
}

// ProviderConfig contains provider-specific configuration
type ProviderConfig struct {
	Type   string
	URL    string
	Token  string
	Config map[string]interface{}
}

// AIConfig contains AI provider-specific configuration
type AIConfig struct {
	Type        string
	APIKey      string
	Model       string
	Temperature float64
	Config      map[string]interface{}
}

// ReviewResult contains the results of a review process
type ReviewResult struct {
	ReviewID      string
	Success       bool
	Error         error
	Summary       string
	CommentsCount int
	Comments      []*models.ReviewComment // Added to track actual comment details
	// CommentsNotPosted is set when the review itself succeeded but some or all of its comments could not be posted to
	// the PR (no permission, a rate limit that outlasted the retries, a provider error). The findings are still
	// returned and stored so they can be shown in LiveReview; it holds the reason. Posting never fails a review.
	CommentsNotPosted string
	// CommentsNotPostedKind is "permission", "partial" or "failed" (see PostingError.Kind).
	CommentsNotPostedKind string
	// CommentsNotPostedReason is a short, user-readable reason (see PostingReason).
	CommentsNotPostedReason string
	// CommentsPosted and CommentsTotal count inline comments when CommentsNotPosted is set.
	CommentsPosted     int
	CommentsTotal      int
	Quiz               []models.QuizQuestion      // Optional comprehension quiz for this review, nil if none generated
	DiffClassification *models.DiffClassification // Diff-level semantic classification (docs/risk-policy-engine.md §5)
	BillableLOC        int64
	Provider           string
	Model              string
	PricingVersion     string
	InputTokens        *int64
	OutputTokens       *int64
	CostUSD            *float64
	LeaderUsage        *AIStageUsage
	HelperUsage        *AIStageUsage
	Duration           time.Duration
}

// ReviewWorkflowResult contains the full workflow result including MR details
type ReviewWorkflowResult struct {
	MRDetails   *providers.MergeRequestDetails
	Result      *models.ReviewResult
	BillableLOC int64
}

// ProviderFactory creates provider instances
type ProviderFactory interface {
	CreateProvider(ctx context.Context, config ProviderConfig) (providers.Provider, error)
	SupportsProvider(providerType string) bool
}

// AIProviderFactory creates AI provider instances
type AIProviderFactory interface {
	CreateAIProvider(ctx context.Context, config AIConfig, logger *logging.ReviewLogger) (ai.Provider, error)
	SupportsAIProvider(aiType string) bool
}

// NewService creates a new review service
func NewService(providers ProviderFactory, aiProviders AIProviderFactory, config Config) *Service {
	return &Service{
		providers:   providers,
		aiProviders: aiProviders,
		config:      config,
		logger:      nil, // Will be set when ProcessReview is called
	}
}

// ProcessReview orchestrates the entire review process
func (s *Service) ProcessReview(ctx context.Context, request ReviewRequest) *ReviewResult {
	start := time.Now()
	result := &ReviewResult{
		ReviewID: request.ReviewID,
	}

	// Get the logger for this review (should be set by caller)
	s.logger = logging.GetLoggerByReviewID(request.ReviewID)
	if s.logger != nil {
		s.logger.LogSection("REVIEW PROCESS ORCHESTRATION")
		s.logger.EmitStageStarted("Preparation")
		s.logger.Log("Starting review process for URL: %s", request.URL)
		s.logger.Log("Review ID: %s", request.ReviewID)
		s.logger.Log("Provider: %s", request.Provider.Type)

		// Log the actual AI connector being used, not just "langchain"
		aiConnectorName := "unknown"
		if providerName, ok := request.AI.Config["provider_name"].(string); ok && providerName != "" {
			aiConnectorName = providerName
		} else {
			aiConnectorName = request.AI.Type
		}
		if aiConnectorName == aidefault.ProviderName {
			s.logger.Log("AI Provider: %s", aiConnectorName)
		} else {
			s.logger.Log("AI Provider: %s (model: %s)", aiConnectorName, request.AI.Model)
		}
		s.logger.Log("Start time: %s", start.Format("2006-01-02 15:04:05.000"))
	}

	log.Printf("[INFO] Starting review process for %s (ReviewID: %s)", request.URL, request.ReviewID)

	// Create timeout context
	reviewCtx, cancel := context.WithTimeout(ctx, s.config.ReviewTimeout)
	defer cancel()

	// Step 1: Create provider if provider is configured and not CLI (or if preloaded changes are missing)
	var provider providers.Provider
	shouldCreateProvider := request.Provider.Type != "" && request.Provider.Type != "cli"
	if shouldCreateProvider || request.PreloadedChanges == nil {
		if s.logger != nil {
			s.logger.LogSection("PROVIDER CREATION")
			s.logger.Log("Creating %s provider...", request.Provider.Type)
		}
		var err error
		provider, err = s.providers.CreateProvider(reviewCtx, request.Provider)
		if err != nil {
			if s.logger != nil {
				s.logger.LogError("Provider creation failed", err)
				s.logger.EmitStageError("Preparation", err)
				if !request.DeferCompletionEvents {
					s.logger.EmitReviewFailure(err)
				}
			}
			result.Error = fmt.Errorf("failed to create provider: %w", err)
			result.Duration = time.Since(start)
			return result
		}
		if s.logger != nil {
			s.logger.Log("✓ %s provider created successfully", request.Provider.Type)
		}
	} else if s.logger != nil {
		s.logger.LogSection("PROVIDER CREATION")
		s.logger.Log("Skipping provider creation: using preloaded changes")
	}

	// Step 2: Create AI provider
	if s.logger != nil {
		s.logger.LogSection("AI PROVIDER CREATION")
		s.logger.Log("Creating %s AI provider...", request.AI.Type)
	}
	aiProvider, err := s.aiProviders.CreateAIProvider(reviewCtx, request.AI, s.logger)
	if err != nil {
		if s.logger != nil {
			s.logger.LogError("AI provider creation failed", err)
			s.logger.EmitStageError("Preparation", err)
			if !request.DeferCompletionEvents {
				s.logger.EmitReviewFailure(err)
			}
		}
		result.Error = fmt.Errorf("failed to create AI provider: %w", err)
		result.Duration = time.Since(start)
		return result
	}
	if s.logger != nil {
		s.logger.Log("✓ %s AI provider created successfully", request.AI.Type)
		s.logger.EmitStageCompleted("Preparation", "Providers initialized and configured")
	}

	// Step 3: Execute review workflow
	if s.logger != nil {
		s.logger.LogSection("REVIEW WORKFLOW EXECUTION")
		s.logger.EmitStageStarted("Analysis")
		s.logger.Log("Executing review workflow...")
	}
	reviewData, err := s.executeReviewWorkflow(reviewCtx, provider, aiProvider, request)
	if err != nil {
		if s.logger != nil {
			s.logger.LogError("Review workflow execution failed", err)
			s.logger.EmitStageError("Analysis", err)
			if !request.DeferCompletionEvents {
				s.logger.EmitReviewFailure(err)
			}
		}
		result.Error = err
		result.Duration = time.Since(start)
		return result
	}
	if s.logger != nil {
		s.logger.Log("✓ Review workflow executed successfully")
		s.logger.Log("  Generated %d comments", len(reviewData.Result.Comments))
		s.logger.Log("  Summary length: %d characters", len(reviewData.Result.Summary))
		s.logger.EmitStageCompleted("Analysis", fmt.Sprintf("Workflow completed with %d comments", len(reviewData.Result.Comments)))
	}

	leaderUsage := buildEstimatedStageUsage("leader", request.AI, reviewData.BillableLOC, reviewData.Result)
	var helperUsage *AIStageUsage
	// The helper stage only ever polishes wording on top of a review the
	// leader already produced. If it's misconfigured or fails at runtime, we
	// fall back to the leader's own output rather than failing the whole
	// review — a working leader-only review beats no review. Note this means
	// the leader's comment text may stay in the terse form WithConciseMode
	// asked for below, since there's no expansion step to un-compress it.
	if request.HelperEnabled && request.HelperAI == nil {
		log.Printf("[WARN] helper model enabled but not configured for review %s; falling back to leader-only", request.ReviewID)
		if s.logger != nil {
			s.logger.Log("⚠ Helper model enabled but not configured; continuing with leader-only output")
		}
	} else if request.HelperEnabled {
		if s.logger != nil {
			s.logger.LogSection("HELPER MODEL POST-PROCESSING")
			s.logger.Log("Applying helper mode: %s", request.HelperMode)
		}
		transformedResult, transformedUsage, err := s.applyHelperStage(reviewCtx, *request.HelperAI, request.HelperMode, reviewData.Result)
		if err != nil {
			log.Printf("[WARN] helper model post-processing failed for review %s, falling back to leader-only: %v", request.ReviewID, err)
			if s.logger != nil {
				s.logger.LogError("Helper model post-processing failed; continuing with leader-only output", err)
			}
		} else {
			reviewData.Result = transformedResult
			helperUsage = transformedUsage
			if s.logger != nil {
				s.logger.Log("✓ Helper model post-processing complete")
			}
		}
	}

	// Step 4: Post results (Artifact Generation stage)
	if request.Provider.Type == "cli" {
		if s.logger != nil {
			s.logger.LogSection("RESULTS POSTING")
			s.logger.EmitStageStarted("Artifact Generation")
			s.logger.Log("Skipping external provider posting for CLI diffs")
			s.logger.EmitStageCompleted("Artifact Generation", "Results stored for CLI diff review")
		}
	} else if request.DeferInlinePosting {
		if s.logger != nil {
			s.logger.LogSection("RESULTS POSTING")
			s.logger.EmitStageStarted("Artifact Generation")
			s.logger.Log("Deferring inline PR posting until AI and SAST comments are merged")
			s.logger.EmitStageCompleted("Artifact Generation", "Waiting to merge AI and SAST results before posting")
		}
	} else {
		if s.logger != nil {
			s.logger.LogSection("RESULTS POSTING")
			s.logger.EmitStageStarted("Artifact Generation")
			s.logger.Log("Posting review results...")
			s.logger.Log("  MR ID: %s", reviewData.MRDetails.ID)
			s.logger.Log("  MR Title: %s", reviewData.MRDetails.Title)
			s.logger.Log("  Provider type: %s", reviewData.MRDetails.ProviderType)
		}

		// For GitHub/Bitbucket, we need to convert the MR ID to owner/repo/number format for posting comments
		postingID := providers.ResolveMRID(reviewData.MRDetails)
		if s.logger != nil {
			s.logger.Log("Using posting ID: %s", postingID)
		}
		if provider == nil {
			err := fmt.Errorf("provider is nil; cannot post results")
			if s.logger != nil && !request.DeferCompletionEvents {
				s.logger.EmitReviewFailure(err)
			}
			result.Error = err
			result.Duration = time.Since(start)
			return result
		}
		// Five minutes leaves room for rate-limit waits (the review job itself has ten).
		postCtx, postCancel := context.WithTimeout(ctx, 5*time.Minute)
		defer postCancel()
		if perr := s.postReviewResults(postCtx, provider, postingID, reviewData.Result, request.CommentPolicy, request.ReviewID, request.LiveReviewBaseURL, request.DeferCompletionEvents); perr != nil {
			// The review is done; only delivery to the PR fell short. Keep the findings (shown in LiveReview) instead
			// of throwing the whole review away as failed: a failed first review is the worst first impression.
			result.CommentsNotPosted = perr.Error()
			result.CommentsNotPostedKind = perr.Kind()
			result.CommentsNotPostedReason = PostingReason(perr.First)
			result.CommentsPosted = perr.Posted
			result.CommentsTotal = perr.Total
			if s.logger != nil {
				s.logger.Log("⚠ Not everything was posted to the merge request: %v", perr)
				s.logger.EmitStageCompleted("Artifact Generation", perr.StageMessage())
			}
		} else if s.logger != nil {
			s.logger.Log("✓ Results posted successfully")
			s.logger.EmitStageCompleted("Artifact Generation", fmt.Sprintf("Posted %d comments to merge request", len(reviewData.Result.Comments)))
		}
	}

	// Step 5: Finalization
	if s.logger != nil {
		s.logger.LogSection("REVIEW FINALIZATION")
		s.logger.EmitStageStarted("Finalization")
		s.logger.Log("Finalizing review process...")
	}

	// Success
	result.Success = true
	result.Summary = reviewData.Result.Summary
	result.CommentsCount = len(reviewData.Result.Comments)
	result.Comments = reviewData.Result.Comments // Include actual comment details
	result.Quiz = reviewData.Result.Quiz
	result.DiffClassification = reviewData.Result.DiffClassification
	result.BillableLOC = reviewData.BillableLOC
	providerName := strings.TrimSpace(request.AI.Type)
	if configuredProvider, ok := request.AI.Config["provider_name"].(string); ok && strings.TrimSpace(configuredProvider) != "" {
		providerName = strings.TrimSpace(configuredProvider)
	}
	result.Provider = providerName
	result.Model = request.AI.Model
	result.LeaderUsage = leaderUsage
	result.HelperUsage = helperUsage
	result.PricingVersion = "v2_stage_estimated"
	inputTokens, outputTokens, costUSD := sumStageUsage(leaderUsage, helperUsage)
	result.InputTokens = &inputTokens
	result.OutputTokens = &outputTokens
	result.CostUSD = &costUSD
	result.Duration = time.Since(start)

	if s.logger != nil {
		s.logger.Log("✓ Review finalization complete")
		s.logger.Log("  Total duration: %v", result.Duration)
		s.logger.Log("  Comments posted: %d", result.CommentsCount)
		s.logger.Log("  Summary: %s", result.Summary[:minInt(100, len(result.Summary))]+"...")
		s.logger.EmitStageCompleted("Finalization", "Review process completed successfully")
		if !request.DeferCompletionEvents {
			s.logger.EmitReviewCompletion(result.CommentsCount, fmt.Sprintf("Review finalized successfully • Posted %d comments", result.CommentsCount))
		}
	}

	log.Printf("[INFO] Review completed successfully for %s (ReviewID: %s) in %v",
		request.URL, request.ReviewID, result.Duration)

	return result
}

// executeReviewWorkflow handles the core review logic
func (s *Service) executeReviewWorkflow(
	ctx context.Context,
	provider providers.Provider,
	aiProvider ai.Provider,
	request ReviewRequest,
) (*ReviewWorkflowResult, error) {

	if strings.TrimSpace(request.RepoRules) != "" {
		ctx = prompts.WithRepoRules(ctx, request.RepoRules)
	}
	if request.Security != nil {
		ctx = prompts.WithSecurityContext(ctx, request.Security)
	}
	if request.HelperEnabled {
		// Assumes the helper stage will expand this concise output later. If
		// the helper is misconfigured or fails at runtime, ProcessReview
		// falls back to posting this concise text as-is rather than failing
		// the review — an accepted tradeoff (terse comments beat no review).
		ctx = prompts.WithConciseMode(ctx, true)
	}

	var mrDetails *providers.MergeRequestDetails
	var changes []*models.CodeDiff

	isCLIReview := request.Provider.Type == "" || request.Provider.Type == "cli"
	if request.PreloadedChanges != nil && isCLIReview {
		// CLI / scheduled diff review path - no external PR/MR exists
		if s.logger != nil {
			s.logger.LogSection("MERGE REQUEST DETAILS")
			s.logger.Log("Using preloaded CLI diff - skipping external MR fetch")
			s.logger.Log("✓ CLI diff details retrieved successfully")
			s.logger.Log("  Review ID: %s", request.ReviewID)
			s.logger.Log("  Type: CLI Diff Review")
			s.logger.Log("  Provider: %s", request.Provider.Type)
			s.logger.LogSection("CODE CHANGES RETRIEVAL")
			s.logger.Log("Using %d preloaded code diffs from uploaded diff", len(request.PreloadedChanges))
			s.logger.Log("✓ Code changes retrieved successfully")
		}
		m := &providers.MergeRequestDetails{
			ID:           request.ReviewID,
			Title:        "CLI Diff Review",
			ProviderType: request.Provider.Type,
			URL:          request.URL,
		}
		mrDetails = m
		changes = request.PreloadedChanges
	} else {
		if provider == nil {
			return nil, fmt.Errorf("provider is required when preloaded changes are not supplied")
		}
		// Always load MR/PR details (including when PreloadedChanges were prefetched for parallel SAST tools)
		// so provider state (e.g. GitLab projectID) and canonical PR/MR IDs remain intact for Step 5 posting.
		if s.logger != nil {
			s.logger.LogSection("MERGE REQUEST DETAILS")
			s.logger.Log("Fetching merge request details for URL: %s", request.URL)
		}
		log.Printf("[DEBUG] Fetching merge request details for URL: %s", request.URL)
		var err error
		mrDetails, err = provider.GetMergeRequestDetails(ctx, request.URL)
		if err != nil {
			if s.logger != nil {
				s.logger.LogError("Failed to get merge request details", err)
			}
			return nil, fmt.Errorf("failed to get merge request details: %w", err)
		}
		if s.logger != nil {
			s.logger.Log("✓ MR details retrieved successfully")
			s.logger.Log("  ID: %s", mrDetails.ID)
			s.logger.Log("  Title: %s", mrDetails.Title)
			s.logger.Log("  Provider: %s", mrDetails.ProviderType)
			s.logger.Log("  URL: %s", mrDetails.URL)
		}
		log.Printf("[DEBUG] Retrieved MR details successfully. ID: %s, Title: %s", mrDetails.ID, mrDetails.Title)

		if request.PreloadedChanges != nil {
			if s.logger != nil {
				s.logger.LogSection("CODE CHANGES RETRIEVAL")
				s.logger.Log("Reusing %d preloaded code diffs from PR/MR prefetch", len(request.PreloadedChanges))
				s.logger.Log("✓ Code changes ready")
			}
			changes = request.PreloadedChanges
		} else {
			// Get MR changes
			if s.logger != nil {
				s.logger.LogSection("CODE CHANGES RETRIEVAL")
				s.logger.Log("Fetching merge request changes for MR ID: %s", mrDetails.ID)
			}
			log.Printf("[DEBUG] Fetching merge request changes for MR ID: %s", mrDetails.ID)
			prID := providers.ResolveMRID(mrDetails)
			if s.logger != nil {
				s.logger.Log("Using PR ID for changes API: %s", prID)
			}
			log.Printf("[DEBUG] Using PR ID for GetMergeRequestChanges: %s", prID)
			changes, err = provider.GetMergeRequestChanges(ctx, prID)
			if err != nil {
				if s.logger != nil {
					s.logger.LogError("Failed to get code changes", err)
					s.logger.EmitStageError("Analysis", err)
				}
				return nil, fmt.Errorf("failed to get code changes: %w", err)
			}
			if s.logger != nil {
				s.logger.Log("✓ Retrieved %d changed files", len(changes))
				for i, change := range changes {
					hunkCount := len(change.Hunks)
					totalLines := 0
					for _, hunk := range change.Hunks {
						totalLines += len(strings.Split(hunk.Content, "\n"))
					}
					s.logger.Log("  File %d: %s (%d hunks, ~%d lines)", i+1, change.FilePath, hunkCount, totalLines)
				}
			}
			log.Printf("[DEBUG] Retrieved %d changed files", len(changes))
			if s.logger != nil {
				s.logger.EmitStageCompleted("Analysis", fmt.Sprintf("Retrieved %d changed files from merge request", len(changes)))
			}
		}

		// Fetch .lrc/ rules from the target branch and inject into the AI prompt.
		// Uses target branch (not source) so PR authors cannot inject arbitrary
		// instructions via their feature branch.
		if strings.TrimSpace(request.RepoRules) == "" {
			if rcp, ok := provider.(lrcfetch.Provider); ok {
				ref := mrDetails.TargetBranch
				if ref == "" {
					ref = mrDetails.SourceBranch
				}
				repoFullName := extractRepoFullName(mrDetails.RepositoryURL)
				if repoFullName != "" && ref != "" {
					lrcFiles, found, lrcErr := rcp.GetRepoConfigFiles(ctx, repoFullName, ref)
					if lrcErr != nil {
						log.Printf("[WARN] .lrc fetch failed for %s@%s: %v", mrDetails.RepositoryURL, ref, lrcErr)
					} else if found {
						bundle := lrcconfig.BundleFromFiles(lrcFiles)
						patterns, _ := lrcconfig.LoadIgnorePatterns(bundle)
						if len(patterns) > 0 {
							changes, _ = lrcconfig.FilterCodeDiffs(changes, patterns)
						}
						rulesText, _, _ := lrcconfig.BuildRulesBundle(bundle)
						ctx = prompts.WithRepoRules(ctx, rulesText)
						if s.logger != nil {
							s.logger.Log("✓ Loaded .lrc rules from %s@%s", repoFullName, ref)
						}
					}
				}
			}
		}
	}

	// Check if there are no changes to review
	if len(changes) == 0 {
		if s.logger != nil {
			s.logger.Log("⚠ No changes found - skipping AI review")
		}
		log.Printf("[DEBUG] No changes found, returning early")

		// Return a simple success result for empty changes
		return &ReviewWorkflowResult{
			MRDetails: mrDetails,
			Result: &models.ReviewResult{
				Summary:          "# No Changes Detected (LiveReview)\n\nNo changes were found in this pull request.",
				Comments:         []*models.ReviewComment{},
				InternalComments: []*models.ReviewComment{},
			},
		}, nil
	}

	// Compute billable LOC before AI providers format hunk content for prompting.
	// Some providers rewrite hunk content in-place into table formats that are not
	// suitable for unified-diff prefix counting.
	billableLOC := calculateBillableLOCFromDiffs(changes)

	// Review code using batching, structured output, and retry
	if s.logger != nil {
		s.logger.LogSection("AI CODE REVIEW")
		s.logger.EmitStageStarted("Review")
		s.logger.Log("Sending code to AI for review (batching enabled)")
		s.logger.Log("  Total files: %d", len(changes))
	}
	log.Printf("[DEBUG] Sending code to AI for review (batching enabled), total files: %d", len(changes))
	batchProcessor := s.createBatchProcessor(aiProvider)
	result, err := aiProvider.ReviewCodeWithBatching(ctx, changes, batchProcessor)
	if err != nil {
		if s.logger != nil {
			s.logger.LogError("AI review failed", err)
			s.logger.EmitStageError("Review", err)
		}
		return nil, fmt.Errorf("failed to review code (batching): %w", err)
	}
	if s.logger != nil {
		s.logger.Log("✓ AI Review completed successfully")
		s.logger.Log("  Generated %d comments", len(result.Comments))
		s.logger.Log("  Internal comments: %d", len(result.InternalComments))
		s.logger.Log("  Summary length: %d characters", len(result.Summary))
		s.logger.EmitStageCompleted("Review", fmt.Sprintf("Generated %d comments and summary", len(result.Comments)))
	}
	log.Printf("[DEBUG] AI Review (batching) completed successfully with %d comments", len(result.Comments))
	enrichSecurityRefs(result, request.Security)

	return &ReviewWorkflowResult{
		MRDetails:   mrDetails,
		Result:      result,
		BillableLOC: billableLOC,
	}, nil
}

func calculateBillableLOCFromDiffs(diffs []*models.CodeDiff) int64 {
	var total int64
	for _, diff := range diffs {
		if diff == nil {
			continue
		}
		for _, hunk := range diff.Hunks {
			for _, line := range strings.Split(hunk.Content, "\n") {
				if len(line) == 0 {
					continue
				}
				if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "@@") {
					continue
				}
				if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
					total++
				}
			}
		}
	}
	return total
}

// perMillionTokenRates mirrors the provider rates seeded into quota_policy_catalog
// (db/migrations/20260411170000_create_quota_policy_and_settlements.sql and
// 20260622180000_seed_enterprise_quota_policy.sql). Stage-level cost estimates use
// these so the "Model Breakdown" panel is priced consistently with the deterministic
// ledger total shown in the Accounting panel, instead of one flat rate for every provider.
// gemini/googleai rate is Gemini 3.6 Flash's promotional rate, valid through
// 2026-12-31 (db/migrations/20260905010000_update_gemini_flash_pricing.sql) — revisit after.
var perMillionTokenRates = map[string][2]float64{
	"default":    {5.0, 15.0},
	"openai":     {5.0, 15.0},
	"gemini":     {0.75, 3.75},
	"googleai":   {0.75, 3.75},
	"claude":     {15.0, 75.0},
	"anthropic":  {15.0, 75.0},
	"deepseek":   {1.0, 2.0},
	"openrouter": {1.0, 2.0},
	"local":      {0.0, 0.0},
	"ollama":     {0.0, 0.0},
	"atlas":      {1.0, 2.0},
}

// flashLiteRate is Gemini 3.5 Flash-Lite's own per-million-token rate
// (db/migrations/20260905030000_update_gemini_flash_lite_pricing.sql). The base
// "gemini"/"googleai" rows in perMillionTokenRates price Flash, not
// Flash-Lite, so a Gemini/GoogleAI call also needs its model name checked to
// catch Flash-Lite.
var flashLiteRate = [2]float64{0.30, 2.50}

func ratesPerTokenForProvider(provider, model string) (inputRate, outputRate float64) {
	key := strings.ToLower(strings.TrimSpace(provider))
	if (key == "gemini" || key == "googleai") && strings.Contains(strings.ToLower(model), "flash-lite") {
		return flashLiteRate[0] / 1e6, flashLiteRate[1] / 1e6
	}
	rates, ok := perMillionTokenRates[key]
	if !ok {
		rates = perMillionTokenRates["default"]
	}
	return rates[0] / 1e6, rates[1] / 1e6
}

func estimateUsageFromReviewResult(billableLOC int64, result *models.ReviewResult, provider, model string) (int64, int64, float64) {
	inputTokens := billableLOC*6 + 220
	if inputTokens < 0 {
		inputTokens = 0
	}

	var outputTokens int64 = 80
	if result != nil {
		outputTokens += int64(len(result.Comments) * 120)
		outputTokens += int64(len(result.Summary) / 4)
	}
	if outputTokens < 0 {
		outputTokens = 0
	}

	inputRate, outputRate := ratesPerTokenForProvider(provider, model)
	costUSD := (float64(inputTokens) * inputRate) + (float64(outputTokens) * outputRate)
	costUSD = math.Round(costUSD*1e6) / 1e6

	return inputTokens, outputTokens, costUSD
}

func buildEstimatedStageUsage(stage string, config AIConfig, billableLOC int64, result *models.ReviewResult) *AIStageUsage {
	providerName := strings.TrimSpace(config.Type)
	if configuredProvider, ok := config.Config["provider_name"].(string); ok && strings.TrimSpace(configuredProvider) != "" {
		providerName = strings.TrimSpace(configuredProvider)
	}
	inputTokens, outputTokens, costUSD := estimateUsageFromReviewResult(billableLOC, result, providerName, config.Model)
	return &AIStageUsage{
		Stage:          stage,
		Provider:       providerName,
		Model:          config.Model,
		PricingVersion: "v1_estimated",
		InputTokens:    &inputTokens,
		OutputTokens:   &outputTokens,
		CostUSD:        &costUSD,
	}
}

func estimateUsageFromPromptExchange(prompt string, response string, provider, model string) (int64, int64, float64) {
	inputTokens := int64(len(prompt) / 4)
	outputTokens := int64(len(response) / 4)
	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	inputRate, outputRate := ratesPerTokenForProvider(provider, model)
	costUSD := (float64(inputTokens) * inputRate) + (float64(outputTokens) * outputRate)
	costUSD = math.Round(costUSD*1e6) / 1e6
	return inputTokens, outputTokens, costUSD
}

func sumStageUsage(usages ...*AIStageUsage) (int64, int64, float64) {
	var inputTokens int64
	var outputTokens int64
	var costUSD float64
	for _, usage := range usages {
		if usage == nil {
			continue
		}
		if usage.InputTokens != nil {
			inputTokens += *usage.InputTokens
		}
		if usage.OutputTokens != nil {
			outputTokens += *usage.OutputTokens
		}
		if usage.CostUSD != nil {
			costUSD += *usage.CostUSD
		}
	}
	costUSD = math.Round(costUSD*1e6) / 1e6
	return inputTokens, outputTokens, costUSD
}

// createBatchProcessor returns a batch processor with recommended settings for batching and retry
// and respects provider-specific token limits with a safety buffer for prompt overhead.
func (s *Service) createBatchProcessor(provider ai.Provider) *batch.BatchProcessor {
	processor := batch.DefaultBatchProcessor()

	maxTokens := processor.MaxBatchTokens
	if provider != nil {
		if providerLimit := provider.MaxTokensPerBatch(); providerLimit > 0 && providerLimit < maxTokens {
			maxTokens = providerLimit
		}
	}

	const promptOverheadTokens = 1500
	if maxTokens > promptOverheadTokens {
		maxTokens -= promptOverheadTokens // Leave headroom for system prompts and metadata
	}
	if maxTokens <= 0 {
		maxTokens = processor.MaxBatchTokens // Fallback to default if everything else fails
	}

	processor.MaxBatchTokens = maxTokens
	// Configure retry logic (3 retries, 2s delay)
	processor.TaskQueueConfig.MaxRetries = 3
	processor.TaskQueueConfig.RetryDelay = 2 * time.Second
	// Per-review concurrency ceiling (tier 1 - see internal/batch/task_queue.go).
	// s.config.MaxConcurrentBatches is 0 unless a caller explicitly resolved
	// an org/system value via internal/aiselection.Selection, in which case
	// ConfigureTaskQueue below (via DefaultConfig's MaxWorkers) is overridden.
	if s.config.MaxConcurrentBatches > 0 {
		processor.TaskQueueConfig.MaxWorkers = s.config.MaxConcurrentBatches
	}
	return processor
}

// postReviewResults posts the summary and then every inline comment to the PR. It never stops at the first failure:
// it returns nil when everything was posted and a *PostingError describing what wasn't otherwise.
func (s *Service) postReviewResults(
	ctx context.Context,
	provider providers.Provider,
	mrID string,
	result *models.ReviewResult,
	policy *commentpolicy.Policy,
	reviewID string,
	baseURL string,
	deferSummary bool,
) *PostingError {

	if s.logger != nil {
		s.logger.Log("Posting review results to MR ID: %s", mrID)
		s.logger.Log("  Summary length: %d characters", len(result.Summary))
		s.logger.Log("  Individual comments: %d", len(result.Comments))
	}

	toPost := result.Comments
	var withheld []*models.ReviewComment
	if policy != nil {
		toPost, withheld = policy.Apply(result.Comments, "ai", 0)
		if s.logger != nil && len(withheld) > 0 {
			s.logger.Log("Withholding %d AI inline comment(s) from PR code lines (posting %d)", len(withheld), len(toPost))
		}
	}

	outcome := &PostingError{Total: len(toPost)}

	// Post the summary as a general comment unless deferred until SAST tools finish.
	if !deferSummary {
		if s.logger != nil {
			s.logger.Log("Creating and posting summary comment...")
		}
		summaryContent := result.Summary
		if len(withheld) > 0 {
			reviewLink := ""
			if trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmedBase != "" && strings.TrimSpace(reviewID) != "" {
				reviewLink = fmt.Sprintf("%s/#/reviews/%s", trimmedBase, strings.TrimSpace(reviewID))
			}
			summaryContent += commentpolicy.FormatWithheldSummaryWithOptions(withheld, commentpolicy.SummaryOptions{
				ReviewID:      reviewID,
				ReviewURL:     reviewLink,
				TotalFindings: len(result.Comments),
				PostedInline:  len(toPost),
				PostedAI:      len(toPost),
				MaxRows:       commentpolicy.DefaultMaxSummaryRows,
			})
		}
		summaryComment := &models.ReviewComment{
			FilePath: "",
			Line:     0,
			Content:  summaryContent,
			Severity: "", // Summary doesn't need a severity header
			Category: "summary",
		}
		summaryComment.Content = appendLearningAcknowledgment(summaryComment.Content)

		if err := provider.PostComment(ctx, mrID, summaryComment); err != nil {
			outcome.SummaryFailed = true
			outcome.SummaryErr = fmt.Errorf("failed to post summary comment: %w", err)
			if s.logger != nil {
				s.logger.LogError("Failed to post summary comment", err)
			}
		} else if s.logger != nil {
			s.logger.Log("✓ Summary comment posted successfully")
		}
	}

	// Post specific comments
	if len(toPost) > 0 {
		for _, comment := range toPost {
			comment.Content = appendLearningAcknowledgment(comment.Content)
		}
		if outcome.SummaryErr != nil && providers.IsStopPostingError(outcome.SummaryErr) {
			// Rate limited or not allowed to comment: every inline comment would be refused the same way, and
			// sending them anyway only adds load to a limit the provider asked us to respect.
			outcome.CommentsErr = outcome.SummaryErr
			if s.logger != nil {
				s.logger.Log("Skipping %d individual comments: %v", len(toPost), outcome.SummaryErr)
			}
		} else {
			if s.logger != nil {
				s.logger.Log("Posting %d individual comments...", len(toPost))
				for i, comment := range toPost {
					s.logger.Log("  Comment %d: %s:%d (%s) - %s",
						i+1, comment.FilePath, comment.Line, comment.Severity,
						comment.Content[:minInt(50, len(comment.Content))]+"...")
				}
			}
			err := provider.PostComments(ctx, mrID, withStandardsFootnotes(toPost))
			var partial *providers.CommentPostError
			switch {
			case err == nil:
				outcome.Posted = len(toPost)
			case errors.As(err, &partial):
				outcome.Posted = partial.Posted
			default:
				// A provider that doesn't report counts: assume none made it.
				outcome.Posted = 0
			}
			if err != nil {
				outcome.CommentsErr = err
				if s.logger != nil {
					s.logger.LogError("Failed to post some individual comments", err)
				}
			} else if s.logger != nil {
				s.logger.Log("✓ All %d individual comments posted successfully", len(toPost))
			}
		}
	}

	if outcome.SummaryErr == nil && outcome.CommentsErr == nil {
		return nil
	}
	// The reason shown to the user: the inline comments' error when some of those failed (they are most of what
	// the user expects on the PR), otherwise the summary's.
	outcome.First = outcome.CommentsErr
	if outcome.First == nil {
		outcome.First = outcome.SummaryErr
	}
	return outcome
}

// PostingError describes what part of a finished review could not be posted to the PR.
type PostingError struct {
	SummaryFailed bool
	SummaryErr    error
	// CommentsErr is the inline comments' error (or the summary's, when they were skipped because of it).
	CommentsErr error
	// Total and Posted count inline comments.
	Total  int
	Posted int
	// First is the error the reason is taken from (see postReviewResults).
	First error
}

func (e *PostingError) Error() string {
	switch {
	case e.Total == 0:
		return fmt.Sprintf("the summary comment could not be posted: %v", e.SummaryErr)
	case e.Posted == e.Total:
		return fmt.Sprintf("all %d comments were posted, but the summary comment could not be: %v", e.Total, e.SummaryErr)
	case e.Posted == 0:
		return fmt.Sprintf("none of the %d comments could be posted: %v", e.Total, e.First)
	default:
		return fmt.Sprintf("%d of %d comments could not be posted: %v", e.Total-e.Posted, e.Total, e.First)
	}
}

func (e *PostingError) Unwrap() error { return e.First }

// Kind classifies the failure for the message shown in LiveReview:
//   - "partial": some of it reached the PR (some comments, or the summary but not the comments, or the comments but
//     not the summary);
//   - "permission": nothing reached the PR and every failure says the token may not comment there;
//   - "failed": nothing reached the PR for another reason (rate limit, provider error, timeout), or mixed reasons.
func (e *PostingError) Kind() string {
	if e.Posted > 0 || (!e.SummaryFailed && e.Total > 0) {
		return "partial"
	}
	errs := []error{e.SummaryErr, e.CommentsErr}
	found := false
	for _, err := range errs {
		if err == nil {
			continue
		}
		found = true
		if !isPostingPermissionError(err) {
			return "failed"
		}
	}
	if found {
		return "permission"
	}
	return "failed"
}

// StageMessage is the Artifact Generation stage text for this outcome.
func (e *PostingError) StageMessage() string {
	switch e.Kind() {
	case "permission":
		return "Comments not posted: no permission to comment on this repository. Findings are available in LiveReview."
	case "partial":
		if e.Total > 0 && e.Posted == e.Total {
			return fmt.Sprintf("Posted all %d comments, but not the summary (%s). The summary is available in LiveReview.", e.Total, PostingReason(e.SummaryErr))
		}
		return fmt.Sprintf("Posted %d of %d comments to merge request (%s). Findings are available in LiveReview.", e.Posted, e.Total, PostingReason(e.First))
	default:
		return fmt.Sprintf("Comments not posted (%s). Findings are available in LiveReview.", PostingReason(e.First))
	}
}

// PostingReason turns a posting error into a short reason a user can read.
func PostingReason(err error) string {
	if err == nil {
		return "unknown error"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case providers.IsRateLimitMessage(msg):
		return "the Git provider's rate limit"
	case isPostingPermissionError(err):
		return "no permission to comment on this repository"
	case strings.Contains(msg, "timed out") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "timeout"):
		return "the Git provider took too long to respond"
	}
	return "the Git provider returned an error"
}

// ProcessReviewAsync processes a review asynchronously in a goroutine
func (s *Service) ProcessReviewAsync(ctx context.Context, request ReviewRequest, callback func(*ReviewResult)) {
	go func() {
		result := s.ProcessReview(ctx, request)
		if callback != nil {
			callback(result)
		}
	}()
}

// ExtractRepoFullName parses "owner/repo" from a git host URL.
// Works for GitHub, GitLab, Bitbucket, and Gitea URL shapes.
// Returns "" when the URL cannot be parsed.
func ExtractRepoFullName(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return ""
	}
	// RepositoryURL is already the project root (no trailing path segments like
	// /pulls or /-/merge_requests). Return the full path so nested GitLab group
	// paths like "group/subgroup/project" are preserved correctly.
	path := strings.Trim(u.Path, "/")
	if !strings.Contains(path, "/") {
		return ""
	}
	return path
}

func extractRepoFullName(rawURL string) string {
	return ExtractRepoFullName(rawURL)
}

// isPostingPermissionError reports whether the provider refused to accept comments because the token has no
// permission on the repository (HTTP 403 Forbidden, or GitHub's "Resource not accessible by integration"). Other
// failures (network, 5xx, bad request) still fail the review: they are worth retrying or fixing.
func isPostingPermissionError(err error) bool {
	if err == nil {
		return false
	}
	// GitHub answers 403 for rate limits too; those only need a slower retry, not new permissions.
	return providers.IsPermissionMessage(err.Error())
}

// FormatDiffs converts a slice of CodeDiff objects into a unified diff string.
func FormatDiffs(diffs []*models.CodeDiff) string {
	var b strings.Builder
	for _, d := range diffs {
		if d == nil {
			continue
		}
		b.WriteString(fmt.Sprintf("diff --git a/%s b/%s\n", d.FilePath, d.FilePath))
		if d.IsNew {
			b.WriteString("new file mode 100644\n")
		} else if d.IsDeleted {
			b.WriteString("deleted file mode 100644\n")
		}
		for _, hunk := range d.Hunks {
			b.WriteString(fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", hunk.OldStartLine, hunk.OldLineCount, hunk.NewStartLine, hunk.NewLineCount))
			b.WriteString(hunk.Content)
			if !strings.HasSuffix(hunk.Content, "\n") {
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}
