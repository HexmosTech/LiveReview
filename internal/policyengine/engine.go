package policyengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/livereview/internal/blastradius"
	"github.com/livereview/internal/blobstore"
	"github.com/livereview/internal/canonicaldoc"
	"github.com/livereview/internal/datadogclient"
	"github.com/livereview/internal/riskscore"
	storageblastradius "github.com/livereview/storage/blastradius"
)

// ErrPolicyDisabled is returned when no auto-approve policy is configured for
// the review's org/repo (the feature is off).
var ErrPolicyDisabled = errors.New("auto-approve policy not configured")

// StageResult is one funnel stage's outcome, as written to review_policy_log.
type StageResult struct {
	Stage   string                 `json:"stage"`
	Verdict string                 `json:"verdict"`
	Detail  map[string]interface{} `json:"detail"`
}

// FunnelResult is the full outcome of one policy evaluation.
type FunnelResult struct {
	Approved        bool          `json:"approved"`
	Mode            string        `json:"mode"`
	ModeOverride    bool          `json:"mode_override"`
	Stages          []StageResult `json:"stages"`
	Score           float64       `json:"score,omitempty"`
	Percentile      int           `json:"percentile,omitempty"`
	ThresholdCutoff float64       `json:"threshold_cutoff,omitempty"`
	Author          *AuthorInfo   `json:"author,omitempty"`
	// LandingDelaySeconds is the post-approve human-rejection window, copied
	// from the resolved policy so the worker can schedule the delayed publish.
	LandingDelaySeconds int `json:"landing_delay_seconds,omitempty"`
}

// Engine runs the policy funnel against a database.
type Engine struct {
	db     *sql.DB
	scorer *riskscore.Scorer
	store  *riskscore.Store
}

// NewEngine returns an Engine backed by db.
func NewEngine(db *sql.DB) *Engine {
	return &Engine{db: db, scorer: riskscore.NewScorer(db), store: riskscore.NewStore(db)}
}

func (e *Engine) reason(st StageResult) string {
	if r, ok := st.Detail["reason"].(string); ok {
		return r
	}
	return ""
}

func skipStage(stage string) StageResult {
	return StageResult{Stage: stage, Verdict: VerdictSkip, Detail: map[string]interface{}{"reason": "skipped (earlier stage blocked)"}}
}

func skipModeStage(stage string) StageResult {
	return StageResult{Stage: stage, Verdict: VerdictSkip, Detail: map[string]interface{}{"reason": "skipped: mode override"}}
}

// reviewRepositoryID resolves the repository_id for a review (via its linked
// pull request), or 0 when there is none.
func (e *Engine) reviewRepositoryID(ctx context.Context, orgID, reviewID int64) int64 {
	var repoID int64
	err := e.db.QueryRowContext(ctx, `
		SELECT COALESCE(pr.repository_id, 0)
		FROM reviews r LEFT JOIN pull_requests pr ON pr.id = r.pull_request_id
		WHERE r.id = $1 AND r.org_id = $2`, reviewID, orgID).Scan(&repoID)
	if err != nil {
		return 0
	}
	return repoID
}

// Run evaluates the policy funnel for a review. dryRun skips all writes
// (review_policy_log rows and the feature snapshot) for the simulate endpoint.
func (e *Engine) Run(ctx context.Context, orgID, reviewID int64, dryRun bool) (*FunnelResult, error) {
	repoID := e.reviewRepositoryID(ctx, orgID, reviewID)
	p, found, err := ResolvePolicy(ctx, e.db, orgID, repoID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrPolicyDisabled
	}
	return e.runWithPolicy(ctx, orgID, reviewID, p, dryRun)
}

// RunWithPolicy evaluates the funnel against an explicit policy (the simulate
// endpoint's draft policy), bypassing DB resolution. dryRun skips all writes.
func (e *Engine) RunWithPolicy(ctx context.Context, orgID, reviewID int64, p *Policy, dryRun bool) (*FunnelResult, error) {
	return e.runWithPolicy(ctx, orgID, reviewID, p, dryRun)
}

func (e *Engine) runWithPolicy(ctx context.Context, orgID, reviewID int64, p *Policy, dryRun bool) (*FunnelResult, error) {
	res := &FunnelResult{Mode: p.Mode, Stages: []StageResult{}, LandingDelaySeconds: p.LandingDelaySeconds}

	doc, docErr := canonicaldoc.Build(ctx, e.db, orgID, reviewID)

	switch p.Mode {
	case ModeNeverApprove:
		res.ModeOverride = true
		res.Stages = append(res.Stages, StageResult{Stage: StageFinal, Verdict: FinalBlocked,
			Detail: map[string]interface{}{"reason": "mode override: never_approve"}})
		e.persist(ctx, orgID, reviewID, res, dryRun)
		return res, nil

	case ModeAlwaysApprove:
		res.ModeOverride = true
		// The static jq gate still runs even under always_approve: a repo-wide
		// "trust this repo" setting must never silence a secrets-leak detector.
		var staticStage StageResult
		if docErr == nil {
			staticStage = e.staticStage(ctx, orgID, reviewID, p, doc)
		} else {
			staticStage = StageResult{Stage: StageStatic, Verdict: VerdictSkip,
				Detail: map[string]interface{}{"reason": "no findings document"}}
		}
		res.Stages = append(res.Stages, staticStage)
		res.Stages = append(res.Stages, skipModeStage(StageEligibility), skipModeStage(StageRisk), skipModeStage(StageLLM))

		if staticStage.Verdict == VerdictFail {
			res.Approved = false
			res.Stages = append(res.Stages, StageResult{Stage: StageFinal, Verdict: FinalBlocked,
				Detail: map[string]interface{}{"reason": "blocked by static ruleset despite always_approve: " + e.reason(staticStage)}})
		} else {
			res.Approved = true
			res.Stages = append(res.Stages, StageResult{Stage: StageFinal, Verdict: FinalApproved,
				Detail: map[string]interface{}{"reason": "mode override: always_approve"}})
		}
		e.persist(ctx, orgID, reviewID, res, dryRun)
		return res, nil
	}

	// custom (the full funnel)
	author, authStage := e.eligibilityStage(ctx, orgID, reviewID, p)
	res.Author = author
	res.Stages = append(res.Stages, authStage)
	blocked := authStage.Verdict == VerdictFail

	// static
	if !blocked {
		if docErr != nil {
			st := StageResult{Stage: StageStatic, Verdict: VerdictFail,
				Detail: map[string]interface{}{"reason": "failed to build findings document: " + docErr.Error()}}
			res.Stages = append(res.Stages, st)
			blocked = true
		} else {
			st := e.staticStage(ctx, orgID, reviewID, p, doc)
			res.Stages = append(res.Stages, st)
			blocked = st.Verdict == VerdictFail
		}
	} else {
		res.Stages = append(res.Stages, skipStage(StageStatic))
	}

	// risk + llm: both are cheap checks against the diff's already-persisted
	// findings/classification (the risk score's own feature vector already
	// folds in doc.DiffClassification — see riskscore.ExtractFeatures), so
	// neither needs to gate the other the way eligibility/static do. Run both
	// once eligibility+static pass, so a failing risk score never hides what
	// the LLM classification gate would have said, and vice versa.
	gateOK := !blocked && docErr == nil
	riskFailed, llmFailed := false, false

	if gateOK {
		rt := e.riskStage(ctx, orgID, reviewID, p, doc, dryRun)
		res.Stages = append(res.Stages, rt.StageResult)
		res.Score = rt.Score
		res.Percentile = rt.Percentile
		res.ThresholdCutoff = rt.Cutoff
		riskFailed = rt.Verdict == VerdictFail
	} else {
		res.Stages = append(res.Stages, skipStage(StageRisk))
	}

	if gateOK {
		lt := e.llmStage(p, doc)
		res.Stages = append(res.Stages, lt)
		llmFailed = lt.Verdict == VerdictFail
	} else {
		res.Stages = append(res.Stages, skipStage(StageLLM))
	}

	blocked = blocked || riskFailed || llmFailed

	// daily approve cap (only affects approval, recorded on the final stage)
	finalReason := "approved"
	if !blocked {
		if capped, reason := e.dailyCapExceeded(ctx, orgID, p); capped {
			blocked = true
			finalReason = reason
		}
	} else {
		finalReason = e.blockReason(res.Stages)
	}

	res.Approved = !blocked
	verdict := FinalBlocked
	if res.Approved {
		verdict = FinalApproved
	}
	res.Stages = append(res.Stages, StageResult{Stage: StageFinal, Verdict: verdict,
		Detail: map[string]interface{}{"reason": finalReason}})

	e.persist(ctx, orgID, reviewID, res, dryRun)
	return res, nil
}

// blockReason joins every failing stage's reason — risk and llm can now both
// fail independently (see runWithPolicy), so a single-stage summary would
// silently drop whichever one didn't happen to be first.
func (e *Engine) blockReason(stages []StageResult) string {
	var reasons []string
	for _, st := range stages {
		if st.Verdict == VerdictFail {
			reasons = append(reasons, fmt.Sprintf("%s: %s", st.Stage, e.reason(st)))
		}
	}
	if len(reasons) == 0 {
		return "blocked"
	}
	return strings.Join(reasons, "; ")
}

// riskStageResult is the risk stage's outcome plus the score fields surfaced on
// the funnel result.
type riskStageResult struct {
	StageResult
	Score      float64
	Percentile int
	Cutoff     float64
}

// eligibilityStage resolves the author and applies the whitelist + min-level rule.
func (e *Engine) eligibilityStage(ctx context.Context, orgID, reviewID int64, p *Policy) (*AuthorInfo, StageResult) {
	author, err := e.resolveAuthor(ctx, orgID, reviewID)
	if err != nil {
		return nil, StageResult{Stage: StageEligibility, Verdict: VerdictFail,
			Detail: map[string]interface{}{"reason": "failed to resolve author: " + err.Error()}}
	}

	// Whitelist bypasses the level gate.
	if author.Matched && containsInt64(p.EligibilityWhitelistUserIDs, author.UserID) {
		return author, StageResult{Stage: StageEligibility, Verdict: VerdictPass,
			Detail: map[string]interface{}{"reason": "author whitelisted", "level": author.Level, "matched": author.Matched}}
	}

	level := author.Level
	if author.IsBot && !author.Matched {
		level = 0
	}

	if level >= p.MinAuthorLevel {
		return author, StageResult{Stage: StageEligibility, Verdict: VerdictPass,
			Detail: map[string]interface{}{"reason": fmt.Sprintf("author level %d >= required %d", level, p.MinAuthorLevel), "level": level, "matched": author.Matched}}
	}
	return author, StageResult{Stage: StageEligibility, Verdict: VerdictFail,
		Detail: map[string]interface{}{
			"reason":      fmt.Sprintf("author level %d < required %d", level, p.MinAuthorLevel),
			"level":       level,
			"matched":     author.Matched,
			"unmapped":    !author.Matched,
			"author_name": author.Username,
		}}
}

// staticStage runs the configured blocking jq rulesets (reusing the CI/CD gate).
func (e *Engine) staticStage(ctx context.Context, orgID, reviewID int64, p *Policy, doc *canonicaldoc.ReviewDoc) StageResult {
	if len(p.BlockingRulesetIDs) == 0 {
		return StageResult{Stage: StageStatic, Verdict: VerdictPass,
			Detail: map[string]interface{}{"reason": "no blocking rulesets configured"}}
	}
	for _, rsID := range p.BlockingRulesetIDs {
		expr, name, err := e.loadRuleset(ctx, orgID, rsID)
		if err != nil {
			return StageResult{Stage: StageStatic, Verdict: VerdictFail,
				Detail: map[string]interface{}{"reason": fmt.Sprintf("ruleset %d unavailable: %v", rsID, err)}}
		}
		blocked, _, evalErr := canonicaldoc.RunJQBool(expr, doc)
		if evalErr != nil {
			return StageResult{Stage: StageStatic, Verdict: VerdictFail,
				Detail: map[string]interface{}{"reason": fmt.Sprintf("ruleset %q failed to evaluate: %v", name, evalErr)}}
		}
		if blocked {
			return StageResult{Stage: StageStatic, Verdict: VerdictFail,
				Detail: map[string]interface{}{"reason": fmt.Sprintf("blocked by ruleset %q", name), "ruleset_id": rsID, "ruleset_name": name}}
		}
	}
	return StageResult{Stage: StageStatic, Verdict: VerdictPass,
		Detail: map[string]interface{}{"reason": fmt.Sprintf("passed %d blocking ruleset(s)", len(p.BlockingRulesetIDs))}}
}

// loadRuleset returns a ruleset's jq expression + name, org-scoped.
func (e *Engine) loadRuleset(ctx context.Context, orgID, rulesetID int64) (expr, name string, err error) {
	err = e.db.QueryRowContext(ctx,
		`SELECT jq_expr, name FROM ci_rulesets WHERE id = $1 AND org_id = $2`, rulesetID, orgID).Scan(&expr, &name)
	return expr, name, err
}

// riskStage scores the review against the trained model and compares it to the
// percentile threshold.
func (e *Engine) riskStage(ctx context.Context, orgID, reviewID int64, p *Policy, doc *canonicaldoc.ReviewDoc, dryRun bool) riskStageResult {
	br, err := riskscore.LoadBlastStats(ctx, e.db, orgID, reviewID)
	if err != nil {
		br = riskscore.BlastStats{}
	}
	repoID := e.reviewRepositoryID(ctx, orgID, reviewID)
	sentryAgg, err := riskscore.LoadSentrySignals(ctx, e.db, orgID, repoID, br.Files)
	if err != nil {
		sentryAgg = riskscore.SentryAggregate{}
	}
	newrelicAgg, err := riskscore.LoadNewRelicSignals(ctx, e.db, orgID, repoID, br.Files)
	if err != nil {
		newrelicAgg = riskscore.NewRelicAggregate{}
	}
	datadogAgg, err := riskscore.LoadDatadogSignals(ctx, e.db, orgID, repoID, br.Files)
	if err != nil {
		datadogAgg = riskscore.DatadogAggregate{}
	}
	features := riskscore.ExtractFeatures(br, doc, sentryAgg, newrelicAgg, datadogAgg)
	score, err := e.scorer.ScoreFor(ctx, orgID, features)
	if err != nil {
		return riskStageResult{StageResult: StageResult{Stage: StageRisk, Verdict: VerdictFail,
			Detail: map[string]interface{}{"reason": "risk model unavailable: " + err.Error()}}}
	}

	scores, _ := riskscore.LoadRecentScores(ctx, e.db, orgID, 1000)
	cutoff := riskscore.PercentileCutoff(scores, p.RiskThresholdPercentile)
	pct := riskscore.PercentileOf(score, scores)
	cutoffPct := riskscore.PercentileOf(cutoff, scores)

	if !dryRun {
		info, infoErr := e.scorer.Info(ctx, orgID)
		if infoErr == nil {
			_ = e.store.SaveFeatureSnapshot(ctx, reviewID, orgID, info.Version, features, score)
		}
		e.writeSentrySignalsArtifact(ctx, orgID, reviewID, repoID, br.Files)
		e.enrichBlastRadiusWithSentry(ctx, orgID, reviewID, repoID, br.Files)
		e.writeNewRelicSignalsArtifact(ctx, orgID, reviewID, repoID, br.Files)
		e.enrichBlastRadiusWithNewRelic(ctx, orgID, reviewID, repoID, br.Files)
		e.writeDatadogSignalsArtifact(ctx, orgID, reviewID, repoID, br.Files)
		e.enrichBlastRadiusWithDatadog(ctx, orgID, reviewID, repoID, br.Files)
	}

	detail := map[string]interface{}{
		"score":             score,
		"percentile":        pct,
		"cutoff":            cutoff,
		"cutoff_percentile": cutoffPct,
		"threshold":         p.RiskThresholdPercentile,
		"features":          featureTable(features),
	}
	detail["reason"] = riskReason(score, cutoff, pct, cutoffPct, p.RiskThresholdPercentile, riskscore.HasEnoughHistory(scores))
	if score >= cutoff {
		return riskStageResult{StageResult: StageResult{Stage: StageRisk, Verdict: VerdictFail, Detail: detail}, Score: score, Percentile: pct, Cutoff: cutoff}
	}
	return riskStageResult{StageResult: StageResult{Stage: StageRisk, Verdict: VerdictPass, Detail: detail}, Score: score, Percentile: pct, Cutoff: cutoff}
}

// writeSentrySignalsArtifact stores the top touched-file Sentry matches for
// this review as a best-effort diff-review artifact (blobstore.
// ArtifactSentrySignals), for the diff viewer's "production signals" panel.
// Fire-and-forget: it never affects the funnel's verdict, and any failure
// (no blob store configured, no Sentry matches, lookup error) is swallowed
// rather than surfaced - matching PutDiffReviewArtifact's own
// replicateBlastRadiusToPostgres best-effort convention. repositoryID==0 or
// no touched files is the common case (CLI reviews, no blast-radius cache,
// or no Sentry integration) and is a cheap no-op, not an error path.
func (e *Engine) writeSentrySignalsArtifact(ctx context.Context, orgID, reviewID, repositoryID int64, files []string) {
	if repositoryID == 0 || len(files) == 0 {
		return
	}

	rows, err := e.db.QueryContext(ctx, `
		SELECT file_path, function_name, error_count, blast_radius, sentry_issue_url
		FROM sentry_file_signals
		WHERE org_id = $1 AND repository_id = $2 AND file_path = ANY($3)
		ORDER BY error_count DESC
		LIMIT 3`, orgID, repositoryID, files)
	if err != nil {
		return
	}
	defer rows.Close()

	type match struct {
		FilePath       string  `json:"file_path"`
		FunctionName   string  `json:"function_name,omitempty"`
		ErrorCount     int     `json:"error_count"`
		BlastRadius    float64 `json:"blast_radius"`
		SentryIssueURL string  `json:"sentry_issue_url,omitempty"`
	}
	var matches []match
	for rows.Next() {
		var m match
		var functionName, issueURL sql.NullString
		if scanErr := rows.Scan(&m.FilePath, &functionName, &m.ErrorCount, &m.BlastRadius, &issueURL); scanErr != nil {
			continue
		}
		m.FunctionName = functionName.String
		m.SentryIssueURL = issueURL.String
		matches = append(matches, m)
	}
	if len(matches) == 0 {
		return
	}

	payload, err := json.Marshal(map[string]interface{}{"matches": matches})
	if err != nil {
		return
	}

	bucket, err := blobstore.OpenBucketFromDB(ctx, e.db)
	if err != nil {
		return
	}
	defer bucket.Close()

	if err := blobstore.SaveArtifactWithBucket(ctx, bucket, orgID, reviewID, blobstore.ArtifactSentrySignals, payload); err != nil {
		log.Printf("[WARN] policyengine: failed to write sentry-signals artifact for review %d: %v", reviewID, err)
	}
}

// enrichBlastRadiusWithSentry folds each touched file's Sentry
// production-error history into the review's already-uploaded blast-radius
// report as a capped, log-scaled Signal per function (blastradius.
// RecordSentrySignal), then renormalizes the whole report so it's a real
// factor in BlastRadiusRaw/Norm/Combined/Tier - not just a separate,
// cosmetic panel. Fire-and-forget and purely additive, matching
// writeSentrySignalsArtifact's own convention: no blast-radius report yet (a
// CLI diff review, or one git-lrc hasn't uploaded for), no Sentry data for
// these files, or a storage error all leave the existing report untouched
// rather than failing the funnel. One Signal per sentry_file_signals row
// (not aggregated per file): a file with two distinct error-producing
// functions usually AST-maps to two distinct hunks/symbols, so recording
// each row separately attaches the right Detail text to the right hunk
// instead of a same-file "top function" bleeding into a sibling hunk that
// has nothing to do with it.
func (e *Engine) enrichBlastRadiusWithSentry(ctx context.Context, orgID, reviewID, repositoryID int64, files []string) {
	if repositoryID == 0 || len(files) == 0 {
		return
	}

	rows, err := e.db.QueryContext(ctx, `
		SELECT file_path, function_name, error_count, blast_radius, sentry_issue_url
		FROM sentry_file_signals
		WHERE org_id = $1 AND repository_id = $2 AND file_path = ANY($3)`, orgID, repositoryID, files)
	if err != nil {
		return
	}
	defer rows.Close()

	type sentryRow struct {
		FilePath     string
		FunctionName sql.NullString
		ErrorCount   int
		BlastRadius  float64
		IssueURL     sql.NullString
	}
	var sentryRows []sentryRow
	for rows.Next() {
		var r sentryRow
		if scanErr := rows.Scan(&r.FilePath, &r.FunctionName, &r.ErrorCount, &r.BlastRadius, &r.IssueURL); scanErr != nil {
			continue
		}
		sentryRows = append(sentryRows, r)
	}
	if err := rows.Err(); err != nil || len(sentryRows) == 0 {
		return
	}

	payload, err := blobstore.ReadArtifact(ctx, e.db, orgID, reviewID, blobstore.ArtifactBlastRadius)
	if err != nil || len(payload) == 0 {
		return // no blast-radius report uploaded for this review - nothing to enrich
	}
	var report blastradius.Report
	if err := json.Unmarshal(payload, &report); err != nil || report.Project == "" {
		return // not a scored report
	}

	changed := false
	for _, r := range sentryRows {
		if blastradius.RecordSentrySignal(&report, r.FilePath, r.FunctionName.String, r.ErrorCount, r.BlastRadius, r.IssueURL.String) {
			changed = true
		}
	}
	if !changed {
		return
	}
	blastradius.Renormalize(&report)

	enriched, err := json.Marshal(&report)
	if err != nil {
		log.Printf("[WARN] policyengine: encoding sentry-enriched blast-radius report failed for review %d: %v", reviewID, err)
		return
	}
	if err := blobstore.SaveArtifact(ctx, e.db, orgID, reviewID, blobstore.ArtifactBlastRadius, enriched); err != nil {
		log.Printf("[WARN] policyengine: saving sentry-enriched blast-radius report failed for review %d: %v", reviewID, err)
		return
	}
	if err := storageblastradius.NewStore(e.db).ReplaceFromReport(ctx, orgID, reviewID, enriched); err != nil {
		log.Printf("[WARN] policyengine: Postgres replication of sentry-enriched blast-radius report failed for review %d: %v", reviewID, err)
	}
}

// newrelicEntitySummary is the entity-only slice of a review's New Relic
// evidence (no file_path) - the PR-panel sub-panel's content, since
// these have nowhere to go in the per-file Math Mode breakdown (see the
// New Relic integration plan's mapping section).
type newrelicEntitySummary struct {
	EntityGUID string  `json:"entity_guid"`
	EntityType string  `json:"entity_type"`
	SignalType string  `json:"signal_type"`
	Value      float64 `json:"value"`
	EventCount int     `json:"event_count"`
	DetailURL  string  `json:"detail_url,omitempty"`
}

// writeNewRelicSignalsArtifact stores the top touched-file New Relic
// matches plus every entity-only signal for this review's repository as
// a best-effort diff-review artifact (blobstore.ArtifactNewRelicSignals),
// for the diff viewer's "production signals" panel. Mirrors
// writeSentrySignalsArtifact's fire-and-forget convention exactly: never
// affects the funnel's verdict, any failure is swallowed. Unlike Sentry
// (file-only), New Relic also carries entity-only evidence (Apdex,
// infra saturation, synthetic uptime, alert violations) that has no
// per-file home - those are included as a separate "entity_signals"
// block so the PR panel can still show them.
func (e *Engine) writeNewRelicSignalsArtifact(ctx context.Context, orgID, reviewID, repositoryID int64, files []string) {
	if repositoryID == 0 {
		return
	}

	type fileMatch struct {
		FilePath     string  `json:"file_path"`
		FunctionName string  `json:"function_name,omitempty"`
		SignalType   string  `json:"signal_type"`
		Value        float64 `json:"value"`
		EventCount   int     `json:"event_count"`
		DetailURL    string  `json:"detail_url,omitempty"`
	}
	var fileMatches []fileMatch
	if len(files) > 0 {
		// DISTINCT ON (file_path, function_name, signal_type) first collapses repeated pulls'
		// historical windows for the same signal down to its latest value, then the outer
		// ORDER BY/LIMIT picks the top 3 by value - without this, several stale windows of one
		// high-value signal type (e.g. error_group_count) could fill every slot and crowd out
		// every other signal type the review actually has, even though the file genuinely has both.
		rows, err := e.db.QueryContext(ctx, `
			SELECT file_path, function_name, signal_type, value, event_count, detail_url
			FROM (
				SELECT DISTINCT ON (file_path, function_name, signal_type)
					file_path, function_name, signal_type, value, event_count, detail_url
				FROM newrelic_signals
				WHERE org_id = $1 AND repository_id = $2
				  AND signal_type = ANY($3) AND file_path = ANY($4)
				ORDER BY file_path, function_name, signal_type, window_start DESC
			) latest
			ORDER BY value DESC
			LIMIT 3`, orgID, repositoryID, riskscore.FileAttributableSignalTypes, files)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var m fileMatch
				var functionName, detailURL sql.NullString
				if scanErr := rows.Scan(&m.FilePath, &functionName, &m.SignalType, &m.Value, &m.EventCount, &detailURL); scanErr != nil {
					continue
				}
				m.FunctionName = functionName.String
				m.DetailURL = detailURL.String
				fileMatches = append(fileMatches, m)
			}
		}
	}

	entityRows, err := e.db.QueryContext(ctx, `
		SELECT entity_guid, entity_type, signal_type, value, event_count, detail_url
		FROM newrelic_signals
		WHERE org_id = $1 AND repository_id = $2 AND signal_type != ALL($3)
		ORDER BY window_start DESC
		LIMIT 20`, orgID, repositoryID, riskscore.FileAttributableSignalTypes)
	var entitySignals []newrelicEntitySummary
	if err == nil {
		defer entityRows.Close()
		for entityRows.Next() {
			var s newrelicEntitySummary
			var detailURL sql.NullString
			if scanErr := entityRows.Scan(&s.EntityGUID, &s.EntityType, &s.SignalType, &s.Value, &s.EventCount, &detailURL); scanErr != nil {
				continue
			}
			s.DetailURL = detailURL.String
			entitySignals = append(entitySignals, s)
		}
	}

	if len(fileMatches) == 0 && len(entitySignals) == 0 {
		return
	}

	payload, err := json.Marshal(map[string]interface{}{"matches": fileMatches, "entity_signals": entitySignals})
	if err != nil {
		return
	}

	bucket, err := blobstore.OpenBucketFromDB(ctx, e.db)
	if err != nil {
		return
	}
	defer bucket.Close()

	if err := blobstore.SaveArtifactWithBucket(ctx, bucket, orgID, reviewID, blobstore.ArtifactNewRelicSignals, payload); err != nil {
		log.Printf("[WARN] policyengine: failed to write newrelic-signals artifact for review %d: %v", reviewID, err)
	}
}

// enrichBlastRadiusWithNewRelic folds each touched file's file-
// attributable New Relic evidence into the review's already-uploaded
// blast-radius report via blastradius.RecordNewRelicSignal, then
// renormalizes - mirrors enrichBlastRadiusWithSentry's convention
// exactly, including why this is what makes the evidence appear in
// git-lrc's Math Mode output for free (see the plan's Design §4).
// Entity-only signals never reach here by design (no file_path to
// enrich a hunk with); they surface via writeNewRelicSignalsArtifact's
// entity_signals block instead.
func (e *Engine) enrichBlastRadiusWithNewRelic(ctx context.Context, orgID, reviewID, repositoryID int64, files []string) {
	if repositoryID == 0 || len(files) == 0 {
		return
	}

	rows, err := e.db.QueryContext(ctx, `
		SELECT file_path, function_name, signal_type, event_count, value, detail_url
		FROM newrelic_signals
		WHERE org_id = $1 AND repository_id = $2
		  AND signal_type = ANY($3) AND file_path = ANY($4)`,
		orgID, repositoryID, riskscore.FileAttributableSignalTypes, files)
	if err != nil {
		return
	}
	defer rows.Close()

	type nrRow struct {
		FilePath     string
		FunctionName sql.NullString
		SignalType   string
		EventCount   int
		Value        float64
		DetailURL    sql.NullString
	}
	var nrRows []nrRow
	for rows.Next() {
		var r nrRow
		if scanErr := rows.Scan(&r.FilePath, &r.FunctionName, &r.SignalType, &r.EventCount, &r.Value, &r.DetailURL); scanErr != nil {
			continue
		}
		nrRows = append(nrRows, r)
	}
	if err := rows.Err(); err != nil || len(nrRows) == 0 {
		return
	}

	payload, err := blobstore.ReadArtifact(ctx, e.db, orgID, reviewID, blobstore.ArtifactBlastRadius)
	if err != nil || len(payload) == 0 {
		return
	}
	var report blastradius.Report
	if err := json.Unmarshal(payload, &report); err != nil || report.Project == "" {
		return
	}

	changed := false
	for _, r := range nrRows {
		if blastradius.RecordNewRelicSignal(&report, r.FilePath, r.FunctionName.String, r.SignalType, r.EventCount, r.Value, r.DetailURL.String) {
			changed = true
		}
	}
	if !changed {
		return
	}
	blastradius.Renormalize(&report)

	enriched, err := json.Marshal(&report)
	if err != nil {
		log.Printf("[WARN] policyengine: encoding newrelic-enriched blast-radius report failed for review %d: %v", reviewID, err)
		return
	}
	if err := blobstore.SaveArtifact(ctx, e.db, orgID, reviewID, blobstore.ArtifactBlastRadius, enriched); err != nil {
		log.Printf("[WARN] policyengine: saving newrelic-enriched blast-radius report failed for review %d: %v", reviewID, err)
		return
	}
	if err := storageblastradius.NewStore(e.db).ReplaceFromReport(ctx, orgID, reviewID, enriched); err != nil {
		log.Printf("[WARN] policyengine: Postgres replication of newrelic-enriched blast-radius report failed for review %d: %v", reviewID, err)
	}
}

// writeDatadogSignalsArtifact stores touched-file Datadog matches plus
// every service- and dependency-scoped signal for this review's repository
// as a best-effort diff-review artifact (blobstore.ArtifactDatadogSignals),
// for the diff viewer's "production signals" panel. Mirrors
// writeNewRelicSignalsArtifact's fire-and-forget convention: never affects
// the funnel's verdict, any failure is swallowed. The artifact keeps the
// three correlation levels in separate blocks so the UI can present
// service/dependency evidence as context, never as an exact file finding.
func (e *Engine) writeDatadogSignalsArtifact(ctx context.Context, orgID, reviewID, repositoryID int64, files []string) {
	if repositoryID == 0 {
		return
	}

	type fileMatch struct {
		FilePath         string  `json:"file_path"`
		ServiceName      string  `json:"service_name,omitempty"`
		Environment      string  `json:"environment,omitempty"`
		FunctionName     string  `json:"function_name,omitempty"`
		SignalType       string  `json:"signal_type"`
		Value            float64 `json:"value"`
		EventCount       int     `json:"event_count"`
		CorrelationLevel string  `json:"correlation_level"`
		DetailURL        string  `json:"detail_url,omitempty"`
	}
	type serviceSignal struct {
		ServiceName      string  `json:"service_name"`
		PeerService      string  `json:"peer_service,omitempty"`
		Environment      string  `json:"environment,omitempty"`
		SignalType       string  `json:"signal_type"`
		Value            float64 `json:"value"`
		EventCount       int     `json:"event_count"`
		CorrelationLevel string  `json:"correlation_level"`
		DetailURL        string  `json:"detail_url,omitempty"`
		ServiceURL       string  `json:"service_url,omitempty"`
	}

	site := e.datadogSite(ctx, orgID)
	envs := e.datadogServiceEnvironments(ctx, orgID, repositoryID)

	var fileMatches []fileMatch
	if len(files) > 0 {
		rows, err := e.db.QueryContext(ctx, `
			SELECT file_path, service_name, function_name, signal_type, value, event_count, correlation_level, detail_url
			FROM (
				SELECT DISTINCT ON (file_path, function_name, signal_type)
					file_path, service_name, function_name, signal_type, value, event_count, correlation_level, detail_url
				FROM datadog_signals
				WHERE org_id = $1 AND repository_id = $2
				  AND correlation_level = 'file' AND signal_type = ANY($3) AND file_path = ANY($4)
				ORDER BY file_path, function_name, signal_type, window_start DESC
			) latest
			ORDER BY value DESC
			LIMIT 5`, orgID, repositoryID, riskscore.FileAttributableDatadogSignalTypes, files)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var m fileMatch
				var serviceName, functionName, detailURL sql.NullString
				if scanErr := rows.Scan(&m.FilePath, &serviceName, &functionName, &m.SignalType, &m.Value, &m.EventCount, &m.CorrelationLevel, &detailURL); scanErr != nil {
					continue
				}
				m.ServiceName = serviceName.String
				m.FunctionName = functionName.String
				m.Environment = envs[m.ServiceName]
				m.DetailURL = datadogFileSignalURL(site, m.ServiceName, m.Environment, m.SignalType, m.FilePath, m.FunctionName)
				if m.DetailURL == "" {
					m.DetailURL = detailURL.String
				}
				fileMatches = append(fileMatches, m)
			}
		}
	}

	var serviceSignals []serviceSignal
	if rows, err := e.db.QueryContext(ctx, `
		SELECT DISTINCT ON (service_name, signal_type, COALESCE(peer_service, ''))
			service_name, peer_service, signal_type, value, event_count, correlation_level, detail_url
		FROM datadog_signals
		WHERE org_id = $1 AND repository_id = $2 AND correlation_level IN ('service', 'dependency')
		ORDER BY service_name, signal_type, COALESCE(peer_service, ''), window_start DESC
		LIMIT 40`, orgID, repositoryID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var s serviceSignal
			var peer, detailURL sql.NullString
			if scanErr := rows.Scan(&s.ServiceName, &peer, &s.SignalType, &s.Value, &s.EventCount, &s.CorrelationLevel, &detailURL); scanErr != nil {
				continue
			}
			s.PeerService = peer.String
			s.Environment = envs[s.ServiceName]
			s.ServiceURL = datadogclient.ServiceWebURL(site, s.ServiceName, s.Environment)
			s.DetailURL = detailURL.String
			if s.DetailURL == "" {
				s.DetailURL = s.ServiceURL
			}
			serviceSignals = append(serviceSignals, s)
		}
	}

	if len(fileMatches) == 0 && len(serviceSignals) == 0 {
		return
	}

	payload, err := json.Marshal(map[string]interface{}{
		"matches":         fileMatches,
		"service_signals": serviceSignals,
	})
	if err != nil {
		return
	}

	bucket, err := blobstore.OpenBucketFromDB(ctx, e.db)
	if err != nil {
		return
	}
	defer bucket.Close()

	if err := blobstore.SaveArtifactWithBucket(ctx, bucket, orgID, reviewID, blobstore.ArtifactDatadogSignals, payload); err != nil {
		log.Printf("[WARN] policyengine: failed to write datadog-signals artifact for review %d: %v", reviewID, err)
	}
}

// datadogSite returns the org's configured Datadog site, defaulting to US1
// so every link we render is well-formed even before an org has fully saved
// its integration settings.
func (e *Engine) datadogSite(ctx context.Context, orgID int64) string {
	var site string
	err := e.db.QueryRowContext(ctx,
		`SELECT site FROM org_datadog_configs WHERE org_id = $1 AND enabled`, orgID).Scan(&site)
	if err != nil || strings.TrimSpace(site) == "" {
		return string(datadogclient.SiteUS1)
	}
	return site
}

// datadogServiceEnvironments maps each linked service to the environment its
// datadog_service_links row targets, so per-signal links can carry env:<env>
// instead of only the service name.
func (e *Engine) datadogServiceEnvironments(ctx context.Context, orgID, repositoryID int64) map[string]string {
	envs := map[string]string{}
	rows, err := e.db.QueryContext(ctx,
		`SELECT service_name, environment FROM datadog_service_links
		 WHERE org_id = $1 AND repository_id = $2 AND enabled`, orgID, repositoryID)
	if err != nil {
		return envs
	}
	defer rows.Close()
	for rows.Next() {
		var service string
		var env sql.NullString
		if err := rows.Scan(&service, &env); err != nil {
			continue
		}
		if service != "" && env.String != "" {
			envs[service] = env.String
		}
	}
	return envs
}

// datadogFileSignalURL is the most specific Datadog destination available for
// one file-attributable signal: Error Tracking narrowed to the code location
// for error counts, the trace explorer for span latency, and the APM service
// page as the always-valid fallback.
func datadogFileSignalURL(site, service, env, signalType, filePath, functionName string) string {
	if service == "" {
		return ""
	}
	switch signalType {
	case "datadog_error_count":
		return datadogclient.ErrorTrackingWebURL(site, service, env, filePath, functionName)
	case "datadog_p95_latency_ms":
		return datadogclient.TraceWebURL(site, service, env, filePath, functionName)
	default:
		return datadogclient.ServiceWebURL(site, service, env)
	}
}

// enrichBlastRadiusWithDatadog folds each touched file's file-correlation
// Datadog evidence into the review's already-uploaded blast-radius report
// via blastradius.RecordDatadogSignal, then renormalizes. Service- and
// dependency-scoped signals never reach here: they have no file_path to
// enrich a hunk with, and presenting them as file findings would be exactly
// the correlation dishonesty this integration is built to avoid.
func (e *Engine) enrichBlastRadiusWithDatadog(ctx context.Context, orgID, reviewID, repositoryID int64, files []string) {
	if repositoryID == 0 || len(files) == 0 {
		return
	}

	rows, err := e.db.QueryContext(ctx, `
		SELECT file_path, service_name, function_name, signal_type, event_count, value, detail_url
		FROM datadog_signals
		WHERE org_id = $1 AND repository_id = $2
		  AND correlation_level = 'file' AND signal_type = ANY($3) AND file_path = ANY($4)`,
		orgID, repositoryID, riskscore.FileAttributableDatadogSignalTypes, files)
	if err != nil {
		return
	}
	type ddRow struct {
		FilePath     string
		ServiceName  sql.NullString
		FunctionName sql.NullString
		SignalType   string
		EventCount   int
		Value        float64
		DetailURL    sql.NullString
	}
	var ddRows []ddRow
	for rows.Next() {
		var r ddRow
		if scanErr := rows.Scan(&r.FilePath, &r.ServiceName, &r.FunctionName, &r.SignalType, &r.EventCount, &r.Value, &r.DetailURL); scanErr != nil {
			continue
		}
		ddRows = append(ddRows, r)
	}
	rows.Close()
	if len(ddRows) == 0 {
		return
	}

	site := e.datadogSite(ctx, orgID)
	envs := e.datadogServiceEnvironments(ctx, orgID, repositoryID)

	payload, err := blobstore.ReadArtifact(ctx, e.db, orgID, reviewID, blobstore.ArtifactBlastRadius)
	if err != nil || len(payload) == 0 {
		return
	}
	var report blastradius.Report
	if err := json.Unmarshal(payload, &report); err != nil || report.Project == "" {
		return
	}

	changed := false
	for _, r := range ddRows {
		detailURL := datadogFileSignalURL(site, r.ServiceName.String, envs[r.ServiceName.String], r.SignalType, r.FilePath, r.FunctionName.String)
		if detailURL == "" {
			detailURL = r.DetailURL.String
		}
		if blastradius.RecordDatadogSignal(&report, r.FilePath, r.FunctionName.String, r.SignalType, r.EventCount, r.Value, detailURL) {
			changed = true
		}
	}
	if !changed {
		return
	}
	blastradius.Renormalize(&report)

	enriched, err := json.Marshal(&report)
	if err != nil {
		log.Printf("[WARN] policyengine: encoding datadog-enriched blast-radius report failed for review %d: %v", reviewID, err)
		return
	}
	if err := blobstore.SaveArtifact(ctx, e.db, orgID, reviewID, blobstore.ArtifactBlastRadius, enriched); err != nil {
		log.Printf("[WARN] policyengine: saving datadog-enriched blast-radius report failed for review %d: %v", reviewID, err)
		return
	}
	if err := storageblastradius.NewStore(e.db).ReplaceFromReport(ctx, orgID, reviewID, enriched); err != nil {
		log.Printf("[WARN] policyengine: Postgres replication of datadog-enriched blast-radius report failed for review %d: %v", reviewID, err)
	}
}

// riskReason builds the risk stage message. P numbers only mean something
// when there are past scores to rank against, so they're left out otherwise.
// Both P-labels must answer the same question — the value's actual rank in
// the org's historical score distribution, via PercentileOf — rather than
// mixing "actual rank" for the score with "configured policy knob" for the
// cutoff. Those are different numbers, and showing both as "(P__)" falsely
// implied they were comparable (e.g. P100 vs the configured P20, for the
// same raw value). The configured threshold is still surfaced, but only
// called out by name when it diverges from the cutoff's actual rank, which
// happens for a small/skewed historical distribution.
func riskReason(score, cutoff float64, scorePct, cutoffPct, threshold int, hasHistory bool) string {
	scoreLabel, cutoffLabel := fmt.Sprintf("%.2f", score), fmt.Sprintf("%.2f", cutoff)
	if hasHistory {
		scoreLabel += fmt.Sprintf(" (P%d)", scorePct)
		cutoffLabel += fmt.Sprintf(" (P%d)", cutoffPct)
		if cutoffPct != threshold {
			cutoffLabel += fmt.Sprintf(", configured for P%d", threshold)
		}
	}
	switch {
	case score > cutoff:
		return fmt.Sprintf("Risk score %s is above the cutoff of %s", scoreLabel, cutoffLabel)
	case score < cutoff:
		return fmt.Sprintf("Risk score %s is below the cutoff of %s", scoreLabel, cutoffLabel)
	default:
		return fmt.Sprintf("Risk score %s is at the cutoff of %s", scoreLabel, cutoffLabel)
	}
}

// featureTable renders the feature vector as a human-readable list for the UI's
// explainability view.
func featureTable(features []float64) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(features))
	for i, v := range features {
		if i >= len(riskscore.FeatureSpecs) {
			break
		}
		out = append(out, map[string]interface{}{
			"feature": riskscore.FeatureSpecs[i].Name,
			"value":   v,
		})
	}
	return out
}

// llmStage gates on the diff-level semantic classification (confidence +
// disqualifying class).
func (e *Engine) llmStage(p *Policy, doc *canonicaldoc.ReviewDoc) StageResult {
	dc := doc.DiffClassification
	if dc == nil {
		return StageResult{Stage: StageLLM, Verdict: VerdictFail,
			Detail: map[string]interface{}{"reason": "no diff classification available"}}
	}
	if dc.Confidence < p.RequireLLMConfidence {
		return StageResult{Stage: StageLLM, Verdict: VerdictFail,
			Detail: map[string]interface{}{
				"reason":     fmt.Sprintf("classification confidence %d < required %d", dc.Confidence, p.RequireLLMConfidence),
				"class":      dc.Class,
				"confidence": dc.Confidence,
			}}
	}
	if isDisqualifyingClass(dc.Class) {
		return StageResult{Stage: StageLLM, Verdict: VerdictFail,
			Detail: map[string]interface{}{"reason": "disqualifying class: " + dc.Class, "class": dc.Class, "confidence": dc.Confidence}}
	}
	return StageResult{Stage: StageLLM, Verdict: VerdictPass,
		Detail: map[string]interface{}{"reason": fmt.Sprintf("class %q, confidence %d", dc.Class, dc.Confidence), "class": dc.Class, "confidence": dc.Confidence}}
}

// isDisqualifyingClass implements RADAR's "any risk signal disqualifies": a
// security-sensitive diff never auto-approves regardless of score.
func isDisqualifyingClass(class string) bool {
	switch class {
	case "security-sensitive":
		return true
	default:
		return false
	}
}

// dailyCapExceeded reports whether the org's daily auto-approve cap has been
// reached (nil cap = unlimited).
func (e *Engine) dailyCapExceeded(ctx context.Context, orgID int64, p *Policy) (bool, string) {
	if p.DailyApproveCap == nil {
		return false, ""
	}
	var count int
	err := e.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM review_policy_log
		WHERE org_id = $1 AND stage = 'final' AND verdict = 'approved'
		  AND created_at >= date_trunc('day', now())`, orgID).Scan(&count)
	if err != nil {
		return false, ""
	}
	if count >= *p.DailyApproveCap {
		return true, fmt.Sprintf("daily approve cap reached (%d/%d)", count, *p.DailyApproveCap)
	}
	return false, ""
}

// persist writes each stage to review_policy_log (skipped in dryRun). It
// replaces any prior evaluation of this review so a worker retry doesn't leave
// duplicate funnel rows.
func (e *Engine) persist(ctx context.Context, orgID, reviewID int64, res *FunnelResult, dryRun bool) {
	if dryRun {
		return
	}
	_, _ = e.db.ExecContext(ctx, `DELETE FROM review_policy_log WHERE review_id = $1 AND org_id = $2`, reviewID, orgID)
	for _, st := range res.Stages {
		detail, _ := json.Marshal(st.Detail)
		_, _ = e.db.ExecContext(ctx, `
			INSERT INTO review_policy_log (review_id, org_id, stage, verdict, detail)
			VALUES ($1, $2, $3, $4, $5)`, reviewID, orgID, st.Stage, st.Verdict, detail)
	}
}

func containsInt64(slice []int64, v int64) bool {
	for _, x := range slice {
		if x == v {
			return true
		}
	}
	return false
}
