package jobqueue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/livereview/cmd/mrmodel/lib"
	apimiddleware "github.com/livereview/internal/api/middleware"
	"github.com/livereview/internal/diffutil"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/logging"
	"github.com/livereview/internal/lrcconfig"
	"github.com/livereview/internal/review"
	reviewprocessor "github.com/livereview/internal/review_processor"
	"github.com/livereview/pkg/models"
	storagetools "github.com/livereview/storage/tools"
)

// ToolDispatchParams encapsulates parameters for executing static analysis tools
// concurrently alongside the AI review within a single review worker job.
type ToolDispatchParams struct {
	OrgID int64
	// RepositoryID links both PR reviews and connected CLI (`lrc`) reviews to
	// public.repositories so per-repo UI settings merge with Org Settings and .lrc.
	RepositoryID   int64
	ReviewID       int64
	PlanCode       string
	DiffZipBase64  string
	Truncated      bool
	LocalDiffs     []lib.LocalCodeDiff
	ChangedDiffs   []*models.CodeDiff
	LRCBundle      lrcconfig.Bundle
	Logger         *logging.ReviewLogger
	EventSink      logging.EventSink
	ProviderConfig *review.ProviderConfig
	PostingID      string
}

// ToolsRunHandle coordinates the inline async fan-out of SAST tool goroutines
// started for a single review. Callers must always Cancel/Wait (via defer) so no
// tool goroutines ever outlive the parent River worker invocation.
type ToolsRunHandle struct {
	dispatchedCount int
	cancel          context.CancelFunc
	done            chan struct{}

	mu       sync.Mutex
	comments []*models.ReviewComment
}

func closedToolsRunHandle(dispatchedCount int) *ToolsRunHandle {
	done := make(chan struct{})
	close(done)
	return &ToolsRunHandle{
		dispatchedCount: dispatchedCount,
		done:            done,
	}
}

// DispatchedCount returns the number of enabled tools that matched the diff.
func (h *ToolsRunHandle) DispatchedCount() int {
	if h == nil {
		return 0
	}
	return h.dispatchedCount
}

// Cancel cancels the tool phase context if still running. Safe on nil receiver.
func (h *ToolsRunHandle) Cancel() {
	if h != nil && h.cancel != nil {
		h.cancel()
	}
}

// Wait blocks until every spawned tool goroutine completes (or exits after
// cancellation/panic recovery) and returns all classified tool comments.
func (h *ToolsRunHandle) Wait() []*models.ReviewComment {
	if h == nil || h.done == nil {
		return nil
	}
	<-h.done
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.comments) == 0 {
		return nil
	}
	out := make([]*models.ReviewComment, len(h.comments))
	copy(out, h.comments)
	return out
}

func (h *ToolsRunHandle) appendComments(comments []*models.ReviewComment) {
	if len(comments) == 0 {
		return
	}
	h.mu.Lock()
	h.comments = append(h.comments, comments...)
	h.mu.Unlock()
}

type previousToolRunState struct {
	dispatchedTools      map[string]bool
	succeededToolResults map[string]bool
	completedToolBatches map[string][]*models.ReviewComment
}

func loadPreviousToolRunState(ctx context.Context, db *sql.DB, reviewID, orgID int64) previousToolRunState {
	state := previousToolRunState{
		dispatchedTools:      make(map[string]bool),
		succeededToolResults: make(map[string]bool),
		completedToolBatches: make(map[string][]*models.ReviewComment),
	}
	if db == nil || reviewID <= 0 || orgID <= 0 {
		return state
	}

	rows, err := db.QueryContext(ctx, `
		SELECT event_type, COALESCE(batch_id, ''), data
		FROM public.review_events
		WHERE review_id = $1 AND org_id = $2
		  AND event_type IN ('tool_dispatch', 'tool_result', 'batch')
		ORDER BY ts ASC, id ASC
	`, reviewID, orgID)
	if err != nil {
		log.Printf("[WARN] StartToolsAsync: failed to load prior tool events for review=%d org=%d: %v", reviewID, orgID, err)
		return state
	}
	defer rows.Close()

	for rows.Next() {
		var eventType, batchID string
		var rawData []byte
		if scanErr := rows.Scan(&eventType, &batchID, &rawData); scanErr != nil {
			log.Printf("[WARN] StartToolsAsync: failed to scan prior event row for review=%d org=%d: %v", reviewID, orgID, scanErr)
			continue
		}
		switch eventType {
		case "tool_dispatch":
			var d struct {
				ToolName string `json:"tool_name"`
			}
			if uErr := json.Unmarshal(rawData, &d); uErr != nil {
				log.Printf("[WARN] StartToolsAsync: malformed tool_dispatch event for review=%d: %v", reviewID, uErr)
			} else if strings.TrimSpace(d.ToolName) != "" {
				state.dispatchedTools[strings.ToLower(strings.TrimSpace(d.ToolName))] = true
			}
		case "tool_result":
			var res struct {
				ToolName      string `json:"tool_name"`
				ExitCode      int    `json:"exit_code"`
				FailureReason string `json:"failure_reason"`
			}
			if uErr := json.Unmarshal(rawData, &res); uErr != nil {
				log.Printf("[WARN] StartToolsAsync: malformed tool_result event for review=%d: %v", reviewID, uErr)
			} else if strings.TrimSpace(res.ToolName) != "" {
				key := strings.ToLower(strings.TrimSpace(res.ToolName))
				// Treat exit_code == -1 or non-empty failure_reason as failure so
				// transient Lambda failures are re-run on River job retry.
				state.succeededToolResults[key] = res.ExitCode != -1 && strings.TrimSpace(res.FailureReason) == ""
			}
		case "batch":
			if !strings.HasPrefix(batchID, "tool-") {
				continue
			}
			var batchData struct {
				Status   string                  `json:"status"`
				Comments []*models.ReviewComment `json:"comments"`
			}
			if uErr := json.Unmarshal(rawData, &batchData); uErr != nil {
				log.Printf("[WARN] StartToolsAsync: malformed batch %q event for review=%d: %v", batchID, reviewID, uErr)
			} else if batchData.Status == "completed" {
				toolNameKey := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(batchID, "tool-")))
				if toolNameKey != "" {
					hydrated := make([]*models.ReviewComment, 0, len(batchData.Comments))
					for _, c := range batchData.Comments {
						if c != nil {
							if c.ToolName == "" {
								c.ToolName = strings.TrimPrefix(batchID, "tool-")
							}
							if c.Source == "" {
								c.Source = "tool"
							}
							hydrated = append(hydrated, c)
						}
					}
					state.completedToolBatches[toolNameKey] = hydrated
				}
			}
		}
	}

	return state
}

// DispatchTools starts inline SAST tools and awaits their completion, returning the count
// of matched tools. Retained for backwards compatibility with callers/tests.
func (jq *JobQueue) DispatchTools(ctx context.Context, p ToolDispatchParams) (int, error) {
	handle, err := jq.StartToolsAsync(ctx, p)
	if err != nil {
		return 0, err
	}
	defer handle.Cancel()
	_ = handle.Wait()
	return handle.DispatchedCount(), nil
}

// StartToolsAsync evaluates repo/org tool settings, matches diff rules, deducts
// credits idempotently, records tool_dispatch events, and launches all active SAST
// Lambda calls concurrently inside goroutines bounded by per-review and global
// semaphores. It never enqueues separate River tool_review jobs.
func (jq *JobQueue) StartToolsAsync(ctx context.Context, p ToolDispatchParams) (*ToolsRunHandle, error) {
	if !apimiddleware.IsCloudMode() {
		return closedToolsRunHandle(0), nil
	}

	if jq == nil || jq.db == nil {
		return nil, fmt.Errorf("database connection not available on JobQueue")
	}

	planCode := license.PlanType(p.PlanCode)
	if !license.IsToolsEligible(planCode) {
		return closedToolsRunHandle(0), nil
	}

	logMsg := func(format string, v ...interface{}) {
		if p.Logger != nil {
			p.Logger.Log(format, v...)
		} else {
			log.Printf(format, v...)
		}
	}

	toolsStore := storagetools.NewToolsStore(jq.db)

	var toolRuleConfigs map[string]*lrcconfig.ToolRuleConfig
	policyRelPath, hasPolicyFile := lrcconfig.ResolveToolsPolicyPath(p.LRCBundle)
	var parseErr error
	if hasPolicyFile {
		toolRuleConfigs, parseErr = lrcconfig.ParseToolRuleConfigs(p.LRCBundle)
		if parseErr != nil {
			logMsg("[WARN] Failed to parse tool rule configs from .lrc bundle (%s): %v", policyRelPath, parseErr)
		}
	}

	// 1. Keep org enabled list intact as base, and load optional custom Repo UI overrides.
	usingRepoCustom := false
	var repoCustomTools map[string]storagetools.OrgToolConfig
	var repoUpdatedAt time.Time

	if p.RepositoryID > 0 {
		repoSettings, repoErr := toolsStore.GetRepoToolSettings(ctx, p.OrgID, p.RepositoryID)
		if repoErr != nil {
			if !errors.Is(repoErr, sql.ErrNoRows) {
				logMsg("[WARN] StartToolsAsync: Failed to load repository tool settings (repo=%d org=%d): %v", p.RepositoryID, p.OrgID, repoErr)
			}
		} else if repoSettings.Mode == storagetools.RepoToolModeCustom {
			usingRepoCustom = true
			repoCustomTools = repoSettings.Tools
			repoUpdatedAt = repoSettings.UpdatedAtTime()
		}
	}

	orgTools, orgErr := toolsStore.GetEnabledToolsForOrg(ctx, p.OrgID)
	if orgErr != nil {
		logMsg("[WARN] StartToolsAsync: Failed to fetch enabled tools for org %d: %v", p.OrgID, orgErr)
		if !hasPolicyFile && !usingRepoCustom {
			return nil, fmt.Errorf("failed to fetch enabled tools for org %d: %w", p.OrgID, orgErr)
		}
	}
	orgEnabledMap := make(map[string]bool, len(orgTools))
	for _, t := range orgTools {
		orgEnabledMap[strings.ToLower(t.Name)] = true
	}

	hasValidPolicy := hasPolicyFile && parseErr == nil
	var lrcUpdatedAt time.Time
	var repoWinsConflicts bool

	var candidateTools []plannedToolCandidate
	if !hasPolicyFile && !usingRepoCustom {
		candidateTools = make([]plannedToolCandidate, 0, len(orgTools))
		for _, t := range orgTools {
			candidateTools = append(candidateTools, plannedToolCandidate{tool: t})
		}
	} else {
		// 2. Load the full tools catalog so Org base + Repo UI + .lrc policy can merge cleanly.
		catalog, catErr := toolsStore.LoadCatalog(ctx)
		if catErr != nil {
			logMsg("[WARN] StartToolsAsync: Failed to load tools catalog for org %d: %v", p.OrgID, catErr)
			return nil, fmt.Errorf("failed to load tools catalog for org %d: %w", p.OrgID, catErr)
		}

		lrcUpdatedAt = p.LRCBundle.PolicyUpdatedAt.UTC()
		repoWinsConflicts = repoSettingsNewerThanLRC(repoUpdatedAt, lrcUpdatedAt)
		if usingRepoCustom && hasValidPolicy {
			winner := ".lrc/" + policyRelPath
			if repoWinsConflicts {
				winner = "repository UI settings"
			}
			logMsg("[INFO] StartToolsAsync: merging Org base + Repo UI (updated=%s) + .lrc policy (updated=%s); conflict winner=%s",
				formatOptionalTime(repoUpdatedAt), formatOptionalTime(lrcUpdatedAt), winner)
		}

		// 3. Keep Org enabled list as base; merge Repo UI (custom) and .lrc/policy/sast.toml
		// on top, resolving conflicts in favor of whichever configuration changed most recently.
		for _, t := range catalog {
			shouldRun, cfg := resolveToolRuleForCatalogItem(
				t,
				orgEnabledMap[strings.ToLower(t.Name)],
				usingRepoCustom,
				repoCustomTools,
				hasValidPolicy,
				toolRuleConfigs,
				repoWinsConflicts,
				logMsg,
			)
			if !shouldRun {
				continue
			}
			candidateTools = append(candidateTools, plannedToolCandidate{tool: t, ruleCfg: cfg})
		}
	}

	// Filter diffs per tool and materialize each tool's immutable diff-only zip payload
	// synchronously before any goroutine starts so concurrent tool runs share zero mutable state.
	plannedTools, planErr := buildPlannedToolDispatches(candidateTools, p.ChangedDiffs, p.LocalDiffs, p.DiffZipBase64, logMsg)
	if planErr != nil {
		return nil, planErr
	}

	configSource := buildToolsConfigSourceMetadata(p.RepositoryID, usingRepoCustom, repoUpdatedAt, hasValidPolicy, policyRelPath, lrcUpdatedAt, repoWinsConflicts)

	if len(plannedTools) == 0 {
		persistToolsDispatchMetadata(ctx, jq.db, p.ReviewID, 0, configSource, logMsg)
		return closedToolsRunHandle(0), nil
	}

	breakdown := make([]storagetools.ToolCharge, 0, len(plannedTools))
	for _, pt := range plannedTools {
		breakdown = append(breakdown, storagetools.ToolCharge{
			ToolName:   pt.tool.Name,
			Multiplier: pt.tool.Multiplier,
		})
	}

	creditStore := storagetools.NewCreditStore(jq.db)
	if err := creditStore.DeductCredits(ctx, p.OrgID, p.ReviewID, breakdown, planCode); err != nil {
		logMsg("[WARN] Failed to deduct tool credits for review %d: %v. Proceeding with AI review only.", p.ReviewID, err)
		if p.EventSink != nil {
			_ = p.EventSink.EmitLogEvent(ctx, p.ReviewID, p.OrgID, "warn", fmt.Sprintf("Static analysis skipped due to credit deduction failure: %v", err), "")
		}
		return nil, fmt.Errorf("failed to deduct tool credits: %w", err)
	}

	// Load prior event state so retries hydrate succeeded+classified tools without
	// re-invoking Lambda, while re-running any tool that previously failed or stopped mid-write.
	prevState := loadPreviousToolRunState(ctx, jq.db, p.ReviewID, p.OrgID)

	toolsDispatched := 0
	for _, pt := range plannedTools {
		tool := pt.tool
		toolsDispatched++
		key := strings.ToLower(strings.TrimSpace(tool.Name))
		// Only deduplicate inserting another tool_dispatch event row; execution
		// filtering below still re-runs any tool without a succeeded tool_result.
		if prevState.dispatchedTools[key] {
			continue
		}

		dispatchPayload := map[string]interface{}{
			"tool_id":   tool.ID,
			"tool_name": tool.Name,
			"status":    "pending",
		}
		dispatchJSON, marshalErr := json.Marshal(dispatchPayload)
		if marshalErr != nil {
			logMsg("[WARN] StartToolsAsync: failed to marshal tool_dispatch payload for tool=%s: %v", tool.Name, marshalErr)
			continue
		}

		if _, execErr := jq.db.ExecContext(ctx, `
			INSERT INTO public.review_events (review_id, org_id, event_type, level, data)
			VALUES ($1, $2, 'tool_dispatch', 'info', $3)`,
			p.ReviewID, p.OrgID, dispatchJSON); execErr != nil {
			logMsg("[WARN] StartToolsAsync: failed to insert tool_dispatch event for tool=%s review=%d: %v", tool.Name, p.ReviewID, execErr)
		}
	}

	// Persist tools_dispatched count and active config provenance directly into review metadata
	persistToolsDispatchMetadata(ctx, jq.db, p.ReviewID, toolsDispatched, configSource, logMsg)

	eventSink := p.EventSink
	if eventSink == nil {
		eventSink = reviewprocessor.NewDatabaseEventSink(jq.db)
	}

	toolsCfg, globalSem := jq.ensureToolsRuntime()
	perReviewCap := max(toolsCfg.MaxConcurrentPerReview, 1)
	perReviewSem := make(chan struct{}, perReviewCap)
	awsCfg, region, accountID := loadAWSLambdaConfig(jq.db)

	toolsToRun := make([]plannedToolDispatch, 0, len(plannedTools))
	hydratedTotal := 0
	var initialHydrated []*models.ReviewComment
	for _, pt := range plannedTools {
		key := strings.ToLower(strings.TrimSpace(pt.tool.Name))
		if prevState.succeededToolResults[key] {
			if cachedComments, ok := prevState.completedToolBatches[key]; ok {
				initialHydrated = append(initialHydrated, cachedComments...)
				hydratedTotal++
				continue
			}
		}
		toolsToRun = append(toolsToRun, pt)
	}

	if hydratedTotal > 0 {
		log.Printf("[INFO] StartToolsAsync: review=%d hydrated %d already-completed tool(s) (%d comments) on retry", p.ReviewID, hydratedTotal, len(initialHydrated))
	}

	if len(toolsToRun) == 0 {
		h := closedToolsRunHandle(toolsDispatched)
		h.comments = initialHydrated
		return h, nil
	}

	phaseTimeout := toolsCfg.ToolPhaseTimeout
	if phaseTimeout <= 0 {
		phaseTimeout = DefaultToolPhaseTimeout
	}
	toolPhaseCtx, cancel := context.WithTimeout(ctx, phaseTimeout)
	done := make(chan struct{})
	handle := &ToolsRunHandle{
		dispatchedCount: toolsDispatched,
		cancel:          cancel,
		done:            done,
		comments:        initialHydrated,
	}

	db := jq.db
	invokeOverride := jq.toolInvokeOverride
	classifyOverride := jq.toolClassifyOverride
	planCodeStr := string(planCode)
	orgID := p.OrgID
	reviewID := p.ReviewID
	truncated := p.Truncated

	go func() {
		defer close(done)
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[ERROR] StartToolsAsync coordinator panic recovered for review=%d: %v", reviewID, r)
			}
		}()

		var wg sync.WaitGroup
		for _, pt := range toolsToRun {
			wg.Add(1)
			go func(pt plannedToolDispatch) {
				t := pt.tool
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[ERROR] StartToolsAsync goroutine panic recovered for tool=%s review=%d: %v", t.Name, reviewID, r)
						recordSyntheticToolFailure(db, reviewID, orgID, t.ID, t.Name, eventSink, fmt.Sprintf("internal panic: %v", r))
					}
				}()

				// Always acquire per-review capacity FIRST, then process-wide global capacity,
				// so goroutines waiting on per-review limits do not hold global slots idle.
				select {
				case perReviewSem <- struct{}{}:
					defer func() { <-perReviewSem }()
				case <-toolPhaseCtx.Done():
					recordSyntheticToolFailure(db, reviewID, orgID, t.ID, t.Name, eventSink, fmt.Sprintf("tool execution aborted waiting for per-review slot: %v", toolPhaseCtx.Err()))
					return
				}

				select {
				case globalSem <- struct{}{}:
					defer func() { <-globalSem }()
				case <-toolPhaseCtx.Done():
					recordSyntheticToolFailure(db, reviewID, orgID, t.ID, t.Name, eventSink, fmt.Sprintf("tool execution aborted waiting for global concurrency slot: %v", toolPhaseCtx.Err()))
					return
				}

				comments, ok, execErr := executeSingleToolInvocation(
					toolPhaseCtx,
					db,
					awsCfg,
					region,
					accountID,
					singleToolExecParams{
						ReviewID:     reviewID,
						OrgID:        orgID,
						PlanCode:     planCodeStr,
						ToolID:       t.ID,
						ToolName:     t.Name,
						ToolCategory: t.Category,
						LambdaARN:    t.LambdaARN,
						PayloadBytes: pt.payloadBytes,
						Truncated:    truncated,
						ChangedDiffs: p.ChangedDiffs,
						InvokeFn:     invokeOverride,
						ClassifyFn:   classifyOverride,
					},
					toolsCfg,
					eventSink,
				)
				if execErr != nil {
					log.Printf("[WARN] StartToolsAsync: tool=%s review=%d execution error: %v", t.Name, reviewID, execErr)
					recordSyntheticToolFailure(db, reviewID, orgID, t.ID, t.Name, eventSink, execErr.Error())
					return
				}
				if ok && len(comments) > 0 {
					handle.appendComments(comments)
				}
			}(pt)
		}

		wg.Wait()
	}()

	return handle, nil
}

type plannedToolCandidate struct {
	tool    storagetools.AvailableTool
	ruleCfg *lrcconfig.ToolRuleConfig
}

type plannedToolDispatch struct {
	tool         storagetools.AvailableTool
	payloadBytes []byte
}

func buildDiffZipCacheKey(diffs []*models.CodeDiff) string {
	var b strings.Builder
	for i, d := range diffs {
		if d == nil {
			continue
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(d.FilePath)
		if d.FilePath == "" {
			b.WriteString(d.OldFilePath)
		}
	}
	return b.String()
}

// buildPlannedToolDispatches resolves per-tool diff filters and packages immutable
// diff-only zip payloads synchronously so concurrent tool goroutines share zero mutable state.
func buildPlannedToolDispatches(
	candidates []plannedToolCandidate,
	changedDiffs []*models.CodeDiff,
	localDiffs []lib.LocalCodeDiff,
	fallbackZipBase64 string,
	logMsg func(string, ...interface{}),
) ([]plannedToolDispatch, error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	var fallbackPayload []byte
	ensureFallbackPayload := func() ([]byte, error) {
		if fallbackPayload != nil {
			return fallbackPayload, nil
		}
		b, err := json.Marshal(map[string]interface{}{"zip_file": fallbackZipBase64})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal shared Lambda payload: %w", err)
		}
		fallbackPayload = b
		return fallbackPayload, nil
	}

	planned := make([]plannedToolDispatch, 0, len(candidates))
	if len(changedDiffs) > 0 {
		// Cache strictly within this single-threaded pre-planning pass; never read/written across goroutines.
		zipCache := make(map[string][]byte)
		for _, cand := range candidates {
			matched := lrcconfig.FilterCodeDiffsForToolRule(cand.ruleCfg, changedDiffs)
			if len(matched) == 0 {
				logMsg("Tool %q skipped: no diff files matched trigger rules", cand.tool.Name)
				continue
			}
			cacheKey := buildDiffZipCacheKey(matched)
			payload, cached := zipCache[cacheKey]
			if !cached {
				zipB64, err := diffutil.PackageModelDiffsToZipBase64(matched)
				if err != nil {
					return nil, fmt.Errorf("failed to package diff zip for tool %s: %w", cand.tool.Name, err)
				}
				payload, err = json.Marshal(map[string]interface{}{"zip_file": zipB64})
				if err != nil {
					return nil, fmt.Errorf("failed to marshal Lambda payload for tool %s: %w", cand.tool.Name, err)
				}
				zipCache[cacheKey] = payload
			}
			planned = append(planned, plannedToolDispatch{
				tool:         cand.tool,
				payloadBytes: payload,
			})
		}
		return planned, nil
	}

	for _, cand := range candidates {
		if !lrcconfig.ShouldRunToolRuleForDiff(cand.ruleCfg, localDiffs) {
			logMsg("Tool %q skipped: no diff files matched trigger rules", cand.tool.Name)
			continue
		}
		payload, err := ensureFallbackPayload()
		if err != nil {
			return nil, err
		}
		planned = append(planned, plannedToolDispatch{
			tool:         cand.tool,
			payloadBytes: payload,
		})
	}
	return planned, nil
}

// ToolsConfigSourceMetadata records which SAST configuration layers were merged
// for a review and, when both Repository Settings and .lrc/policy/sast.toml were active,
// which timestamp won conflicts.
type ToolsConfigSourceMetadata struct {
	Sources        []string `json:"sources"`
	ConflictWinner string   `json:"conflict_winner,omitempty"`
	RepoUpdatedAt  string   `json:"repo_updated_at,omitempty"`
	LrcUpdatedAt   string   `json:"lrc_updated_at,omitempty"`
	LrcPolicyPath  string   `json:"lrc_policy_path,omitempty"`
	RepoMatched    bool     `json:"repo_matched"`
	RepositoryID   int64    `json:"repository_id,omitempty"`
}

func buildToolsConfigSourceMetadata(
	repoID int64,
	usingRepoCustom bool,
	repoUpdatedAt time.Time,
	hasValidPolicy bool,
	policyRelPath string,
	lrcUpdatedAt time.Time,
	repoWinsConflicts bool,
) ToolsConfigSourceMetadata {
	sources := []string{"org"}
	if usingRepoCustom {
		sources = append(sources, "repo_ui")
	}
	if hasValidPolicy {
		sources = append(sources, "lrc_policy")
	}

	meta := ToolsConfigSourceMetadata{
		Sources:      sources,
		RepoMatched:  repoID > 0,
		RepositoryID: repoID,
	}
	if hasValidPolicy && policyRelPath != "" {
		meta.LrcPolicyPath = ".lrc/" + strings.TrimPrefix(policyRelPath, ".lrc/")
	}
	if usingRepoCustom && !repoUpdatedAt.IsZero() {
		meta.RepoUpdatedAt = repoUpdatedAt.UTC().Format(time.RFC3339)
	}
	if hasValidPolicy && !lrcUpdatedAt.IsZero() {
		meta.LrcUpdatedAt = lrcUpdatedAt.UTC().Format(time.RFC3339)
	}
	if usingRepoCustom && hasValidPolicy {
		if repoWinsConflicts {
			meta.ConflictWinner = "repo_ui"
		} else {
			meta.ConflictWinner = "lrc_policy"
		}
	}
	return meta
}

func persistToolsDispatchMetadata(
	ctx context.Context,
	db *sql.DB,
	reviewID int64,
	toolsDispatched int,
	configSource ToolsConfigSourceMetadata,
	logMsg func(string, ...interface{}),
) {
	if db == nil || reviewID <= 0 {
		return
	}
	sourceBytes, err := json.Marshal(configSource)
	if err != nil {
		logMsg("[WARN] StartToolsAsync: failed to marshal tools_config_source for review=%d: %v", reviewID, err)
		sourceBytes = []byte(`{"sources":["org"]}`)
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE public.reviews
		SET metadata = COALESCE(metadata, '{}'::jsonb) || jsonb_build_object(
			'tools_dispatched', to_jsonb($1::int),
			'tools_config_source', $3::jsonb
		)
		WHERE id = $2
	`, toolsDispatched, reviewID, sourceBytes); err != nil {
		logMsg("[WARN] StartToolsAsync: failed to persist tools metadata for review=%d: %v", reviewID, err)
	}
}

func formatOptionalTime(ts time.Time) string {
	if ts.IsZero() {
		return "unset"
	}
	return ts.UTC().Format(time.RFC3339)
}

func repoSettingsNewerThanLRC(repoUpdatedAt, lrcUpdatedAt time.Time) bool {
	if repoUpdatedAt.IsZero() {
		return false
	}
	if lrcUpdatedAt.IsZero() {
		return true
	}
	return repoUpdatedAt.After(lrcUpdatedAt)
}

func sanitizeRuleGlobsOnly(cfg *lrcconfig.ToolRuleConfig) *lrcconfig.ToolRuleConfig {
	if cfg == nil || (len(cfg.Include) == 0 && len(cfg.Exclude) == 0) {
		return nil
	}
	return &lrcconfig.ToolRuleConfig{
		Include: cfg.Include,
		Exclude: cfg.Exclude,
	}
}

func parseRepoRuleConfig(toolName string, repoCfg storagetools.OrgToolConfig, logMsg func(string, ...interface{})) *lrcconfig.ToolRuleConfig {
	if len(repoCfg.ConfigJSON) == 0 {
		return nil
	}
	var rule storagetools.RepoToolRuleConfig
	if err := json.Unmarshal(repoCfg.ConfigJSON, &rule); err != nil {
		logMsg("[WARN] StartToolsAsync: invalid config_json for tool %q: %v", toolName, err)
		return nil
	}
	if len(rule.Include) == 0 && len(rule.Exclude) == 0 {
		return nil
	}
	return &lrcconfig.ToolRuleConfig{
		Include: rule.Include,
		Exclude: rule.Exclude,
	}
}

func resolveToolRuleForCatalogItem(
	t storagetools.AvailableTool,
	orgEnabled bool,
	usingRepoCustom bool,
	repoCustomTools map[string]storagetools.OrgToolConfig,
	hasValidPolicy bool,
	toolRuleConfigs map[string]*lrcconfig.ToolRuleConfig,
	repoWinsConflicts bool,
	logMsg func(string, ...interface{}),
) (bool, *lrcconfig.ToolRuleConfig) {
	toolNameLower := strings.ToLower(t.Name)

	var repoCfg storagetools.OrgToolConfig
	var hasRepo bool
	var repoRuleCfg *lrcconfig.ToolRuleConfig
	if usingRepoCustom {
		repoCfg, hasRepo = storagetools.LookupToolConfig(repoCustomTools, t)
		if hasRepo {
			repoRuleCfg = parseRepoRuleConfig(t.Name, repoCfg, logMsg)
		}
	}

	var lrcRuleCfg *lrcconfig.ToolRuleConfig
	var hasLRC bool
	if hasValidPolicy {
		lrcRuleCfg, hasLRC = toolRuleConfigs[toolNameLower]
	}
	lrcEnabled := false
	if hasLRC && lrcRuleCfg != nil {
		if lrcRuleCfg.Enabled != nil {
			lrcEnabled = *lrcRuleCfg.Enabled
		} else {
			lrcEnabled = true
		}
	}
	lrcGlobs := sanitizeRuleGlobsOnly(lrcRuleCfg)

	switch {
	case hasRepo && hasLRC:
		if repoWinsConflicts {
			cfg := repoRuleCfg
			if cfg == nil && repoCfg.Enabled {
				cfg = lrcGlobs
			}
			return repoCfg.Enabled, cfg
		}
		cfg := lrcGlobs
		if cfg == nil && lrcEnabled {
			cfg = repoRuleCfg
		}
		return lrcEnabled, cfg
	case hasRepo:
		return repoCfg.Enabled, repoRuleCfg
	case hasLRC:
		return lrcEnabled, lrcGlobs
	default:
		return orgEnabled, nil
	}
}
