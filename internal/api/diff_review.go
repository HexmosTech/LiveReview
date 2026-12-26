package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	apimiddleware "github.com/livereview/internal/api/middleware"
	"github.com/livereview/internal/blobstore"
	"github.com/livereview/internal/diffutil"
	"github.com/livereview/internal/githubapp"
	"github.com/livereview/internal/jobqueue"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/naming"
	"github.com/livereview/internal/providers"
	githubprovider "github.com/livereview/internal/providers/github"
	reviewpkg "github.com/livereview/internal/review"
	"github.com/livereview/internal/secretbox"
	"github.com/livereview/pkg/models"
	"github.com/livereview/storage/archive"
	storageblastradius "github.com/livereview/storage/blastradius"
	zlog "github.com/rs/zerolog/log"
	"gocloud.dev/blob"
)

// DiffReviewRequest models the incoming POST payload for diff reviews.
type DiffReviewRequest struct {
	DiffZipBase64 string      `json:"diff_zip_base64"`
	RepoName      string      `json:"repo_name"`
	BranchName    string      `json:"branch_name"`
	CommitRefs    []CommitRef `json:"commit_refs,omitempty"`
	// RepoRemoteURL is the local git remote URL (origin) the CLI reviewed.
	// It lets cross-repo matching resolve a CLI review (whose repository
	// column is just the checkout directory's basename) to a connected
	// repositories row, without trusting a client-supplied id.
	RepoRemoteURL string `json:"repo_remote_url,omitempty"`
}

// CommitRef identifies a commit or commit range that a review's diff
// corresponds to. Only sent by callers that already know the concrete
// ref(s) at request time (git-lrc's --commit/--range post-commit reviews) —
// plain staged/working diffs have no commit yet, so they send none.
type CommitRef struct {
	Ref     string `json:"ref"`
	Type    string `json:"type"`              // "commit" | "range"
	Message string `json:"message,omitempty"` // best-effort; empty when the source never provided one
}

// DiffReviewResult holds persisted review output that is safe to marshal.
type DiffReviewResult struct {
	Summary  string                  `json:"summary"`
	Comments []*models.ReviewComment `json:"comments"`
	Quiz     []models.QuizQuestion   `json:"quiz,omitempty"`
}

// DiffReview accepts a base64-encoded ZIP containing a unified diff and triggers a review.
// Authentication is handled by middleware. This handler creates the review record,
// marks it as processing, and enqueues the job for async execution by the worker.
func (s *Server) DiffReview(c echo.Context) error {
	orgID, ok := c.Get("org_id").(int64)
	if !ok || orgID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "missing org context")
	}
	// API keys set user_id; a session (JWT) only sets the authenticated user. Accept both.
	userID, _ := c.Get("user_id").(int64)
	if userID <= 0 {
		if u := auth.GetUser(c); u != nil {
			userID = u.ID
		}
	}
	if userID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "missing user context")
	}
	actorUserID := userID
	log.Printf("[DiffReview] Extracted from context: userID=%d, orgID=%d", userID, orgID)

	var userEmail, authorName, authorUsername string
	user, err := archive.DiffReviewLoadUser(s.db, userID)
	if err == nil {
		userEmail = user.Email
		log.Printf("[DiffReview] User fetched: id=%d, email=%s, firstName=%v, lastName=%v",
			user.ID, user.Email, user.FirstName, user.LastName)

		if user.FirstName != nil && user.LastName != nil {
			authorName = strings.TrimSpace(*user.FirstName + " " + *user.LastName)
		} else if user.FirstName != nil {
			authorName = *user.FirstName
		} else if user.LastName != nil {
			authorName = *user.LastName
		}
		if emailParts := strings.Split(user.Email, "@"); len(emailParts) > 0 {
			authorUsername = emailParts[0]
		}
		log.Printf("[DiffReview] Built author info: authorName='%s', authorUsername='%s'", authorName, authorUsername)
	} else {
		log.Printf("[DiffReview] ERROR fetching user: %v", err)
	}

	var req DiffReviewRequest
	if err := c.Bind(&req); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid request body")
	}
	if strings.TrimSpace(req.DiffZipBase64) == "" {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "diff_zip_base64 is required")
	}

	planCode := license.PlanFree30K
	if planCtx, ok := c.Get(apimiddleware.PlanContextKey).(apimiddleware.PlanContext); ok && planCtx.PlanType != "" {
		planCode = planCtx.PlanType
	}

	repoName := strings.TrimSpace(req.RepoName)
	if repoName == "" {
		repoName = "cli-diff"
	}
	branchName := strings.TrimSpace(req.BranchName)

	friendlyName := naming.GenerateFriendlyName()
	log.Printf("[DiffReview] Generated friendlyName='%s'", friendlyName)

	rm := NewReviewManager(s.db)
	log.Printf("[DiffReview] Creating review with: repoName=%s, branchName=%s, userEmail=%s, orgID=%d, friendlyName=%s, authorName=%s, authorUsername=%s",
		repoName, branchName, userEmail, orgID, friendlyName, authorName, authorUsername)
	initialMeta := map[string]interface{}{"source": "diff-review"}
	if remote := strings.TrimSpace(req.RepoRemoteURL); remote != "" {
		initialMeta["repo_remote_url"] = remote
	}
	reviewRecord, err := rm.CreateReviewWithOrg(repoName, branchName, "", "", "cli_diff", userEmail, "cli", nil, initialMeta, orgID, friendlyName, authorName, authorUsername, nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to create review record")
	}

	if err := s.insertReviewCommits(c.Request().Context(), reviewRecord.ID, orgID, req.CommitRefs); err != nil {
		log.Printf("[WARN] DiffReview: failed to persist commit_refs for review %d: %v", reviewRecord.ID, err)
	}

	_ = rm.UpdateReviewStatus(reviewRecord.ID, "processing")

	err = s.jobQueue.QueueReviewJob(c.Request().Context(), jobqueue.DiffReviewJobArgs{
		ReviewID:      reviewRecord.ID,
		OrgID:         orgID,
		PlanCode:      string(planCode),
		ActorUserID:   actorUserID,
		ActorEmail:    userEmail,
		RepoName:      repoName,
		DiffZipBase64: req.DiffZipBase64,
		TriggerSource: "api",
	})
	if err != nil {
		log.Printf("[ERROR] Failed to queue diff review job: %v", err)
		_ = rm.UpdateReviewStatus(reviewRecord.ID, "failed")
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to queue review job")
	}

	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{
		"review_id":             fmt.Sprintf("%d", reviewRecord.ID),
		"status":                "processing",
		"friendly_name":         friendlyName,
		"user_email":            userEmail,
		"mcp_agent_instruction": "The review has started processing. You MUST call the GET /api/v1/diff-review/:review_id tool every few seconds using this review_id until the status returns 'completed'. Do not ask the user to wait, just poll the status tool yourself.",
	})
}

// GetDiffReviewStatus returns processing status or completed results for a diff review.
func (s *Server) GetDiffReviewStatus(c echo.Context) error {
	orgID, ok := c.Get("org_id").(int64)
	if !ok || orgID == 0 {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "missing org context")
	}

	reviewIDStr := c.Param("review_id")
	reviewID, err := strconv.ParseInt(reviewIDStr, 10, 64)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review_id")
	}

	rm := NewReviewManager(s.db)
	reviewRecord, err := rm.GetReviewForOrg(reviewID, orgID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}

	meta := map[string]interface{}{}
	if len(reviewRecord.Metadata) > 0 {
		_ = json.Unmarshal(reviewRecord.Metadata, &meta)
	}
	applyEnvelopeUsageFromMetadata(c, meta)
	if v, ok := readOperationBillableLOC(meta); ok {
		c.Set(EnvelopeOperationTypeContextKey, "diff_review")
		c.Set(EnvelopeTriggerSourceContextKey, "api")
		c.Set(EnvelopeOperationBillableLOCContextKey, v)
	}
	if v, ok := readStringMeta(meta, "accounted_at"); ok {
		c.Set(EnvelopeAccountedAtContextKey, v)
	}
	if v, ok := readStringMeta(meta, "operation_id"); ok {
		c.Set(EnvelopeOperationIDContextKey, v)
	}
	if v, ok := readStringMeta(meta, "idempotency_key"); ok {
		c.Set(EnvelopeIdempotencyKeyContextKey, v)
	}

	// Resolve the diff/hunk structure regardless of completion status, so the
	// webui's Findings tab can render real files+hunks (with no comments yet)
	// while the review is still in_progress, and merge in streamed per-batch
	// comments from GetReviewEvents on top of them. Before this, a
	// non-completed review returned no "files" at all, so there was nothing
	// to merge incremental findings into (see the incremental-findings plan).
	// Share-link guests only get what is already stored: a live fetch would use
	// the org's git credentials (see snapshotSharedDiff).
	var preloaded []models.CodeDiff
	var liveFetch bool
	if isShareGuest(c) {
		preloaded, _ = s.fetchPreloadedChanges(c.Request().Context(), orgID, reviewID, meta)
	} else {
		preloaded, liveFetch = s.resolvePreloadedChanges(c.Request().Context(), orgID, reviewID, reviewRecord, rm, meta)
	}

	if reviewRecord.Status != "completed" {
		failureReason, _ := meta["failure_reason"].(string)
		var comments []*models.ReviewComment

		var summaryText string
		var quiz []models.QuizQuestion

		// Retain any tool or partial findings present in metadata (for in_progress or failed)
		if res, err := decodeReviewResult(meta); err == nil {
			if len(res.Comments) > 0 {
				comments = res.Comments
			}
			summaryText = res.Summary
			quiz = res.Quiz
		} else if reviewRecord.Status == "failed" {
			if _, ok := meta["review_result"]; ok {
				log.Printf("[WARN] DiffReview: failed to decode review_result for failed review %d: %v", reviewRecord.ID, err)
			}

			if len(comments) == 0 {
				dbComments, dbErr := rm.GetReviewComments(reviewRecord.ID)
				if dbErr != nil {
					log.Printf("[WARN] DiffReview: failed to fetch comments from db for failed review %d: %v", reviewRecord.ID, dbErr)
				} else if len(dbComments) > 0 {
					for _, dbC := range dbComments {
						comments = append(comments, decodeAICommentToReviewComment(dbC))
					}
				}
			}
		}

		response := map[string]interface{}{
			"status":       reviewRecord.Status,
			"review_id":    fmt.Sprintf("%d", reviewRecord.ID),
			"files":        buildDiffFiles(preloaded, comments),
			"filter_index": buildFilterIndex(comments),
		}
		if summaryText != "" {
			response["summary"] = summaryText
		}
		if len(quiz) > 0 {
			response["quiz"] = quiz
		}

		if reviewRecord.FriendlyName != nil {
			response["friendly_name"] = *reviewRecord.FriendlyName
		}
		if failureReason != "" {
			response["message"] = failureReason
		}
		if liveFetch {
			response["live_fetch"] = true
		}

		return JSONWithEnvelope(c, http.StatusOK, response)
	}

	result, err := decodeReviewResult(meta)
	if err != nil {
		// For tools-only reviews or reviews without AI comments, return an empty result gracefully instead of failing
		log.Printf("[INFO] DiffReview: review %d has no AI review_result in metadata (err: %v), using fallback result", reviewRecord.ID, err)
		result = DiffReviewResult{
			Summary:  "Static analysis tools review completed.",
			Comments: []*models.ReviewComment{},
		}
	}

	if len(result.Comments) == 0 {
		dbComments, dbErr := rm.GetReviewComments(reviewRecord.ID)
		if dbErr != nil {
			log.Printf("[WARN] DiffReview: failed to fetch comments from db for review %d: %v", reviewRecord.ID, dbErr)
		} else if len(dbComments) > 0 {
			for _, dbC := range dbComments {
				result.Comments = append(result.Comments, decodeAICommentToReviewComment(dbC))
			}
		}
	}

	files := buildDiffFiles(preloaded, result.Comments)

	response := map[string]interface{}{
		"status":       "completed",
		"review_id":    fmt.Sprintf("%d", reviewRecord.ID),
		"summary":      result.Summary,
		"files":        files,
		"filter_index": buildFilterIndex(result.Comments),
	}
	if liveFetch {
		response["live_fetch"] = true
	}
	if info, ok := meta["comments_not_posted"]; ok {
		infoMap, _ := info.(map[string]interface{})
		response["comments_not_posted"] = s.commentsNotPostedNotice(reviewRecord.PrMrURL, infoMap)
	}

	if excluded, ok := meta["excluded_files"].([]interface{}); ok && len(excluded) > 0 {
		response["excluded_files"] = excluded
	}
	if reviewRecord.FriendlyName != nil {
		response["friendly_name"] = *reviewRecord.FriendlyName
	}
	if aiSummaryTitle, ok := meta["ai_summary_title"].(string); ok && aiSummaryTitle != "" {
		response["ai_summary_title"] = aiSummaryTitle
	}
	if len(result.Quiz) > 0 {
		response["quiz"] = result.Quiz
	}

	return JSONWithEnvelope(c, http.StatusOK, response)
}

// resolvePreloadedChanges fetches the diff/hunk structure for a review,
// independent of whether the review has finished analyzing it yet.
// fetchPreloadedChanges reads from blob storage (or legacy metadata
// fallback) - only cli_diff persists the diff; every other trigger type
// dispatches to its own live-fetch strategy by trigger_type. Returns
// (nil, false) if nothing is available yet (e.g. a brand-new review whose
// diff hasn't been persisted/fetched yet) - callers treat that as "no files
// to show yet", not an error.
func (s *Server) resolvePreloadedChanges(ctx context.Context, orgID, reviewID int64, reviewRecord *Review, rm *ReviewManager, meta map[string]interface{}) ([]models.CodeDiff, bool) {
	preloaded, err := s.fetchPreloadedChanges(ctx, orgID, reviewID, meta)
	if err == nil {
		return preloaded, false
	}

	switch reviewRecord.TriggerType {
	case "scheduled":
		live, ok, liveErr := s.fetchLiveDiffFromMetadata(ctx, meta)
		if liveErr != nil {
			log.Printf("[WARN] live diff fetch failed for scheduled review %d: %v", reviewID, liveErr)
		} else if ok {
			return live, true
		}
	case "cli_diff":
		log.Printf("[WARN] preloaded_changes unavailable for CLI review %d: %v", reviewID, err)
	default:
		// manual, webhook, api, mcp, or any other trigger reviewing a real PR/MR.
		connectorID := reviewRecord.ConnectorID
		if connectorID == nil && reviewRecord.PrMrURL != "" {
			// Pre-backfill reviews have connector_id unset - resolve it the same way prepareAuthentication does, and persist it so this only runs once per review.
			if _, baseURL, parseErr := validateAndParseURL(reviewRecord.PrMrURL); parseErr == nil {
				if token, tokenErr := s.findIntegrationToken(baseURL, orgID); tokenErr == nil {
					connectorID = &token.ID
					if updErr := rm.UpdateReviewConnector(reviewRecord.ID, token.ID); updErr != nil {
						log.Printf("[WARN] Failed to backfill connector_id for review %d: %v", reviewID, updErr)
					}
				}
			}
		}
		if connectorID != nil && reviewRecord.PrMrURL != "" {
			prLive, prErr := s.fetchLiveDiffFromPR(ctx, *connectorID, reviewRecord.PrMrURL)
			if prErr != nil {
				log.Printf("[WARN] live PR diff fetch failed for review %d", reviewID)
			} else {
				return prLive, true
			}
		} else {
			log.Printf("[WARN] preloaded_changes unavailable for review %d (trigger_type=%s): %v", reviewID, reviewRecord.TriggerType, err)
		}
	}

	return nil, false
}

// AttachDiffReviewCommitRequest is the payload for POST /api/v1/diff-review/:review_id/commit.
type AttachDiffReviewCommitRequest struct {
	CommitSHA string `json:"commit_sha"`
}

// AttachDiffReviewCommit records the commit SHA a previously-submitted CLI
// diff review ended up in, once the caller (git-lrc's offline sync queue —
// see AGENTS.md "Porting from git-lrc") has actually committed the staged
// changes that review covered. Org scoping and existence are enforced by
// GetReviewForOrg (the same check every other /diff-review/:review_id/...
// route already relies on); trigger_type is further restricted to cli_diff
// so this can't be used to attach commits to PR/MR/API/MCP-triggered
// reviews, which get their commit linkage through enrichMetadata instead.
// Idempotent: review_commits' UNIQUE(review_id, ref) + ON CONFLICT DO
// NOTHING means retrying (or racing) the same attach is a harmless no-op.
func (s *Server) AttachDiffReviewCommit(c echo.Context) error {
	orgID, ok := c.Get("org_id").(int64)
	if !ok || orgID == 0 {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "missing org context")
	}

	reviewID, err := strconv.ParseInt(c.Param("review_id"), 10, 64)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review_id")
	}

	var req AttachDiffReviewCommitRequest
	if err := c.Bind(&req); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid request body")
	}
	commitSHA := strings.TrimSpace(req.CommitSHA)
	if commitSHA == "" {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "commit_sha is required")
	}

	rm := NewReviewManager(s.db)
	review, err := rm.GetReviewForOrg(reviewID, orgID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}
	if review.TriggerType != "cli_diff" {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "commit attachment is only supported for cli_diff reviews")
	}

	if err := s.insertReviewCommits(c.Request().Context(), reviewID, orgID, []CommitRef{{Ref: commitSHA, Type: "commit"}}); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to record commit")
	}

	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{
		"status":    "recorded",
		"review_id": fmt.Sprintf("%d", reviewID),
	})
}

// diffReviewArtifactTypes is the allowlist of public artifact_type path
// segments for the generic artifact sync channel described in AGENTS.md's
// "Porting from git-lrc" section — adding a future git-lrc-computed
// artifact is just a new entry here, no schema change. Artifacts themselves
// live in the configured blob store (internal/blobstore), not in Postgres.
var diffReviewArtifactTypes = map[string]bool{
	blobstore.ArtifactBlastRadius:      true,
	blobstore.ArtifactPreloadedChanges: true,
	blobstore.ArtifactSentrySignals:    true,
	blobstore.ArtifactNewRelicSignals:  true,
	blobstore.ArtifactDatadogSignals:   true,
}

// getBlobBucket opens the currently-configured blob store, reading
// system_settings fresh on every call (no caching) so an admin change from
// the storage settings UI takes effect on the very next artifact request —
// matching how internal/api/system_settings.go's SMTP config is read.
// Absent config (no row yet) falls back to blobstore's filesystem default.
func (s *Server) getBlobBucket(ctx context.Context) (*blob.Bucket, error) {
	return blobstore.OpenBucketFromDB(ctx, s.db)
}

// diffReviewArtifactBlobKey scopes each artifact by org and review so
// per-org export/deletion stays straightforward even though ownership is
// already enforced by GetReviewForOrg before this key is ever touched.
func diffReviewArtifactBlobKey(orgID, reviewID int64, artifactType string) string {
	return blobstore.DiffReviewArtifactBlobKey(orgID, reviewID, artifactType)
}

// PutDiffReviewArtifact stores a locally-computed artifact (e.g. a git-lrc
// blast-radius report) against a review, keyed by artifact_type. Callers are
// expected to treat this as fire-and-forget: it exists for opportunistic,
// best-effort data that only some review flows produce.
func (s *Server) PutDiffReviewArtifact(c echo.Context) error {
	orgID, ok := c.Get("org_id").(int64)
	if !ok || orgID == 0 {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "missing org context")
	}

	reviewID, err := strconv.ParseInt(c.Param("review_id"), 10, 64)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review_id")
	}

	artifactType := c.Param("artifact_type")
	if !diffReviewArtifactTypes[artifactType] {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, fmt.Sprintf("unknown artifact_type %q", artifactType))
	}

	rm := NewReviewManager(s.db)
	if _, err := rm.GetReviewForOrg(reviewID, orgID); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}

	var payload json.RawMessage
	if err := c.Bind(&payload); err != nil || len(payload) == 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid or empty JSON body")
	}

	ctx := c.Request().Context()
	bucket, err := s.getBlobBucket(ctx)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, fmt.Sprintf("failed to open storage backend: %v", err))
	}
	defer bucket.Close()

	if err := blobstore.SaveArtifactWithBucket(ctx, bucket, orgID, reviewID, artifactType, payload); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, fmt.Sprintf("failed to store artifact: %v", err))
	}

	if artifactType == blobstore.ArtifactBlastRadius {
		// Best-effort and fire-and-forget: the raw artifact in S3 above is
		// already the source of truth (and still what the diff viewer's
		// Sunburst/Flamegraph read for Callers/Path data - see
		// docs/blast-radius-backend-port-plan.md). This derived-data write
		// must never fail the upload, or make the caller (git-lrc) wait on
		// it. Deliberately uses context.Background(), not ctx: this
		// handler's request context is canceled the moment the HTTP
		// response below is written, which would abort an in-flight
		// goroutine still holding c.Request().Context().
		go s.replicateBlastRadiusToPostgres(context.Background(), orgID, reviewID, payload)
	}

	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{
		"status":        "stored",
		"review_id":     fmt.Sprintf("%d", reviewID),
		"artifact_type": artifactType,
	})
}

// replicateBlastRadiusToPostgres parses a just-uploaded blast-radius
// artifact and replaces reviewID's rows in blast_radius_hunks, so the score
// git-lrc computed becomes queryable via plain SQL (Livi chat included)
// instead of living only in an opaque S3 blob. See
// storage/blastradius.Store.ReplaceHunksForReview for why this is a
// delete-then-insert, not an upsert.
func (s *Server) replicateBlastRadiusToPostgres(ctx context.Context, orgID, reviewID int64, payload json.RawMessage) {
	if err := storageblastradius.NewStore(s.db).ReplaceFromReport(ctx, orgID, reviewID, payload); err != nil {
		log.Printf("blast radius: failed to replicate artifact to Postgres for review %d: %v", reviewID, err)
	}
}

// GetDiffReviewArtifact returns a previously-stored artifact for a review, or
// 404 when none was ever uploaded — the common case for reviews not run
// through the git-lrc CLI.
func (s *Server) GetDiffReviewArtifact(c echo.Context) error {
	orgID, ok := c.Get("org_id").(int64)
	if !ok || orgID == 0 {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "missing org context")
	}

	reviewID, err := strconv.ParseInt(c.Param("review_id"), 10, 64)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid review_id")
	}

	artifactType := c.Param("artifact_type")
	if !diffReviewArtifactTypes[artifactType] {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, fmt.Sprintf("unknown artifact_type %q", artifactType))
	}

	rm := NewReviewManager(s.db)
	if _, err := rm.GetReviewForOrg(reviewID, orgID); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "review not found")
	}

	ctx := c.Request().Context()
	bucket, err := s.getBlobBucket(ctx)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, fmt.Sprintf("failed to open storage backend: %v", err))
	}
	defer bucket.Close()

	raw, err := blobstore.ReadArtifactWithBucket(ctx, bucket, orgID, reviewID, artifactType)
	if err != nil {
		if blobstore.IsNotExist(err) {
			return JSONErrorWithEnvelope(c, http.StatusNotFound, fmt.Sprintf("no %q artifact stored for this review", artifactType))
		}
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, fmt.Sprintf("failed to read artifact: %v", err))
	}

	return c.JSONBlob(http.StatusOK, raw)
}

// fetchLiveDiffFromMetadata re-fetches a diff from the provider using stored base/head SHAs; ok=false if metadata is insufficient.
func (s *Server) fetchLiveDiffFromMetadata(ctx context.Context, meta map[string]interface{}) ([]models.CodeDiff, bool, error) {
	connectorID, ok := readInt64Meta(meta, "connector_id")
	if !ok {
		return nil, false, nil
	}
	repoFullName, ok := readStringMeta(meta, "repo_full_name")
	if !ok {
		return nil, false, nil
	}
	baseSHA, ok := readStringMeta(meta, "base_sha")
	if !ok {
		return nil, false, nil
	}
	headSHA, ok := readStringMeta(meta, "head_sha")
	if !ok {
		return nil, false, nil
	}

	parts := strings.SplitN(repoFullName, "/", 2)
	if len(parts) != 2 {
		return nil, false, fmt.Errorf("invalid repo_full_name %q", repoFullName)
	}
	owner, repo := parts[0], parts[1]

	var provider, patToken, tokenType string
	err := s.db.QueryRowContext(ctx, `SELECT provider, pat_token, COALESCE(token_type, '') FROM integration_tokens WHERE id = $1`, connectorID).Scan(&provider, &patToken, &tokenType)
	if err == nil {
		err = secretbox.DecryptFields(&patToken)
	}
	if err != nil {
		return nil, true, fmt.Errorf("failed to load integration token %d: %w", connectorID, err)
	}
	if !strings.HasPrefix(provider, "github") {
		return nil, true, fmt.Errorf("live diff fetch not supported for provider %q", provider)
	}

	if patToken, err = githubapp.ResolveIfApp(ctx, s.db, connectorID, tokenType, patToken); err != nil {
		return nil, true, fmt.Errorf("failed to resolve GitHub token for connector %d: %w", connectorID, err)
	}
	ghProvider := githubprovider.NewGitHubProvider(patToken)
	diffs, _, err := ghProvider.GetCompareChanges(ctx, owner, repo, baseSHA, headSHA)
	if err != nil {
		return nil, true, fmt.Errorf("failed to fetch compare diff: %w", err)
	}

	out := make([]models.CodeDiff, 0, len(diffs))
	for _, d := range diffs {
		if d != nil {
			out = append(out, *d)
		}
	}
	return out, true, nil
}

// fetchLiveDiffFromPR re-fetches a diff for a manual/webhook PR/MR review using the review's own connector_id/pr_mr_url columns (these reviews never persist the diff, see internal/review_processor/manual.go), going through the same provider factory the original review used so any provider (GitHub, GitLab, Bitbucket, ...) works, not just GitHub.
func (s *Server) fetchLiveDiffFromPR(ctx context.Context, connectorID int64, prMrURL string) ([]models.CodeDiff, error) {
	token, err := s.loadIntegrationTokenByID(connectorID)
	if err != nil {
		return nil, err
	}
	if err := s.resolveGitHubAppToken(ctx, token); err != nil {
		return nil, fmt.Errorf("failed to resolve GitHub App token: %w", err)
	}

	providerConfig := buildProviderConfig(token, prMrURL, token.AccessToken)
	providerInstance, err := reviewpkg.NewStandardProviderFactory().CreateProvider(ctx, providerConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create provider (type=%s): %w", token.Provider, err)
	}

	details, err := providerInstance.GetMergeRequestDetails(ctx, prMrURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch MR details: %w", err)
	}

	prID := providers.ResolveMRID(details)
	diffs, err := providerInstance.GetMergeRequestChanges(ctx, prID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch PR diff: %w", err)
	}

	out := make([]models.CodeDiff, 0, len(diffs))
	for _, d := range diffs {
		if d != nil {
			out = append(out, splitUnnumberedHunks(*d))
		}
	}
	return out, nil
}

// splitUnnumberedHunks re-splits a file whose provider returned its whole diff as one hunk
// without line numbers (GitLab), so the page can place comments and blast-radius scores.
func splitUnnumberedHunks(d models.CodeDiff) models.CodeDiff {
	if len(d.Hunks) != 1 || d.Hunks[0].NewStartLine != 0 || !strings.Contains(d.Hunks[0].Content, "@@") {
		return d
	}
	if hunks := diffutil.ParseUnifiedHunks(d.Hunks[0].Content); len(hunks) > 0 {
		d.Hunks = hunks
	}
	return d
}

func (s *Server) fetchPreloadedChanges(ctx context.Context, orgID, reviewID int64, meta map[string]interface{}) ([]models.CodeDiff, error) {
	// 1. Try reading from Postgres metadata first (for active reviews <= 30 days old)
	if meta != nil {
		diffs, err := decodePreloadedChanges(meta)
		if err == nil && len(diffs) > 0 {
			return diffs, nil
		} else if err != nil && err.Error() != fmt.Sprintf("%s missing", blobstore.ArtifactPreloadedChanges) {
			zlog.Warn().Err(err).Int64("review_id", reviewID).Int64("org_id", orgID).Msg("[diff_review] Failed to decode preloaded_changes from PostgreSQL metadata")
		}
	}

	// 2. Read from Blob Storage second (for offloaded reviews > 30 days old)
	rawBlob, err := blobstore.ReadArtifact(ctx, s.db, orgID, reviewID, blobstore.ArtifactPreloadedChanges)
	if err == nil && len(rawBlob) > 0 {
		var diffs []models.CodeDiff
		if err := json.Unmarshal(rawBlob, &diffs); err == nil {
			return diffs, nil
		} else {
			zlog.Warn().Err(err).Int64("review_id", reviewID).Int64("org_id", orgID).Msg("[diff_review] Failed to unmarshal preloaded_changes blob")
		}
	}

	return nil, fmt.Errorf("preloaded_changes unavailable for review %d", reviewID)
}

func decodePreloadedChanges(meta map[string]interface{}) ([]models.CodeDiff, error) {
	raw, ok := meta[blobstore.ArtifactPreloadedChanges]
	if !ok {
		return nil, fmt.Errorf("%s missing", blobstore.ArtifactPreloadedChanges)
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var diffs []models.CodeDiff
	if err := json.Unmarshal(data, &diffs); err != nil {
		return nil, err
	}
	return diffs, nil
}

func decodeAICommentToReviewComment(dbC AIComment) *models.ReviewComment {
	var contentMap map[string]interface{}
	if err := json.Unmarshal(dbC.Content, &contentMap); err != nil {
		var rawStr string
		if strErr := json.Unmarshal(dbC.Content, &rawStr); strErr == nil {
			contentMap = map[string]interface{}{"content": rawStr}
		} else {
			contentMap = map[string]interface{}{"content": string(dbC.Content)}
		}
	}
	if contentMap == nil {
		contentMap = make(map[string]interface{})
	}

	var cStr, sevStr, catStr, subCatStr, confStr, typeStr, srcStr, toolNameStr string
	if v, ok := contentMap["content"].(string); ok {
		cStr = v
	}
	if v, ok := contentMap["severity"].(string); ok {
		sevStr = v
	}
	if v, ok := contentMap["category"].(string); ok {
		catStr = v
	}
	if v, ok := contentMap["subcategory"].(string); ok {
		subCatStr = v
	}
	if v, ok := contentMap["confidence"].(string); ok {
		confStr = v
	}
	if v, ok := contentMap["type"].(string); ok {
		typeStr = v
	}
	if v, ok := contentMap["source"].(string); ok {
		srcStr = v
	}
	if v, ok := contentMap["tool_name"].(string); ok {
		toolNameStr = v
	}
	toolCategoryStr := ""
	if v, ok := contentMap["tool_category"].(string); ok {
		toolCategoryStr = v
	}

	severity := models.CommentSeverity(strings.ToLower(strings.TrimSpace(sevStr)))
	switch severity {
	case models.SeverityCritical, models.SeverityWarning, models.SeverityInfo:
	default:
		severity = models.SeverityWarning
	}

	filePath := ""
	if dbC.FilePath != nil {
		filePath = *dbC.FilePath
	}
	lineNum := 0
	if dbC.LineNumber != nil {
		lineNum = *dbC.LineNumber
	}

	return &models.ReviewComment{
		FilePath:     filePath,
		Line:         lineNum,
		Content:      cStr,
		Severity:     severity,
		Category:     catStr,
		Subcategory:  subCatStr,
		Confidence:   confStr,
		Type:         typeStr,
		Source:       srcStr,
		ToolName:     toolNameStr,
		ToolCategory: toolCategoryStr,
	}
}

func decodeReviewResult(meta map[string]interface{}) (DiffReviewResult, error) {
	raw, ok := meta["review_result"]
	if !ok {
		return DiffReviewResult{}, fmt.Errorf("review_result missing")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return DiffReviewResult{}, err
	}

	var res DiffReviewResult
	err = json.Unmarshal(data, &res)
	if err == nil {
		return res, nil
	}

	// Strictly trigger fallback ONLY if error is unmarshaling a number into a string field
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Value == "number" && typeErr.Type.Kind() == reflect.String {
		fallbackRes, fallbackErr := normalizeAndDecodeReviewResult(data)
		if fallbackErr == nil {
			return fallbackRes, nil
		}
	}

	return DiffReviewResult{}, err
}

func normalizeAndDecodeReviewResult(data []byte) (DiffReviewResult, error) {
	var rawMap map[string]interface{}
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return DiffReviewResult{}, err
	}

	if comments, ok := rawMap["comments"].([]interface{}); ok {
		for _, item := range comments {
			if commentMap, ok := item.(map[string]interface{}); ok {
				// ReviewComment struct doesn't have json tags, so it exports as "Confidence" (capital C)
				// We check both lowercase and uppercase to satisfy linters and accommodate both shapes
				conf, exists := commentMap["confidence"]
				if !exists {
					conf, exists = commentMap["Confidence"]
				}
				if exists && conf != nil {
					var strConf string
					switch v := conf.(type) {
					case float64:
						strConf = fmt.Sprintf("%g", v)
					case int:
						strConf = fmt.Sprintf("%d", v)
					case int64:
						strConf = fmt.Sprintf("%d", v)
					case string:
						strConf = v
					}
					if strConf != "" {
						commentMap["confidence"] = strConf
						if _, hasUpper := commentMap["Confidence"]; hasUpper {
							delete(commentMap, "Confidence")
						}
					}
				}
			}
		}
	}

	normalizedData, err := json.Marshal(rawMap)
	if err != nil {
		return DiffReviewResult{}, err
	}

	var res DiffReviewResult
	if err := json.Unmarshal(normalizedData, &res); err != nil {
		return DiffReviewResult{}, err
	}
	return res, nil
}

func buildFilterIndex(comments []*models.ReviewComment) map[string]map[string][]int {
	idx := map[string]map[string][]int{
		"severity":   {},
		"confidence": {},
		"type":       {},
		"category":   {},
		"tool":       {},
		"delivery":   {},
	}
	for i, c := range comments {
		if c == nil || c.IsInternal {
			continue
		}
		if sev := strings.ToLower(strings.TrimSpace(string(c.Severity))); sev != "" {
			idx["severity"][sev] = append(idx["severity"][sev], i)
		}
		if conf := strings.ToLower(strings.TrimSpace(c.Confidence)); conf != "" {
			idx["confidence"][conf] = append(idx["confidence"][conf], i)
		}
		if tp := strings.ToLower(strings.TrimSpace(c.Type)); tp != "" {
			idx["type"][tp] = append(idx["type"][tp], i)
		}
		if cat := strings.ToLower(strings.TrimSpace(c.Category)); cat != "" {
			idx["category"][cat] = append(idx["category"][cat], i)
		}
		tool := "ai"
		if tn := strings.ToLower(strings.TrimSpace(c.ToolName)); tn != "" {
			tool = tn
		} else if strings.EqualFold(strings.TrimSpace(c.Source), "tool") {
			tool = "tool"
		}
		idx["tool"][tool] = append(idx["tool"][tool], i)
		if ds := strings.ToLower(strings.TrimSpace(c.DeliveryStatus)); ds != "" {
			idx["delivery"][ds] = append(idx["delivery"][ds], i)
		}
	}
	return idx
}

func buildDiffFiles(diffs []models.CodeDiff, comments []*models.ReviewComment) []map[string]interface{} {
	files := make([]map[string]interface{}, 0, len(diffs))
	for _, diff := range diffs {
		matched := filterCommentsForFile(diff.FilePath, diff.Hunks, comments)
		files = append(files, map[string]interface{}{
			"file_path": diff.FilePath,
			"hunks":     marshalHunks(diff.Hunks),
			"comments":  matched,
		})
	}
	return files
}

func marshalHunks(hunks []models.DiffHunk) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(hunks))
	for _, h := range hunks {
		out = append(out, map[string]interface{}{
			"old_start_line": h.OldStartLine,
			"old_line_count": h.OldLineCount,
			"new_start_line": h.NewStartLine,
			"new_line_count": h.NewLineCount,
			"content":        h.Content,
		})
	}
	return out
}

func filterCommentsForFile(filePath string, hunks []models.DiffHunk, comments []*models.ReviewComment) []map[string]interface{} {
	matched := []map[string]interface{}{}
	for _, comment := range comments {
		if comment == nil || strings.TrimSpace(comment.FilePath) != strings.TrimSpace(filePath) {
			continue
		}
		if !lineWithinHunks(comment.Line, hunks) {
			log.Printf("[WARN] comment line %d is out of range for file %s", comment.Line, filePath)
		}
		entry := map[string]interface{}{
			"line":        comment.Line,
			"content":     comment.Content,
			"severity":    string(comment.Severity),
			"confidence":  comment.Confidence,
			"type":        comment.Type,
			"category":    comment.Category,
			"subcategory": comment.Subcategory,
		}
		if comment.Source != "" {
			entry["source"] = comment.Source
		}
		if comment.ToolName != "" {
			entry["tool_name"] = comment.ToolName
		}
		if comment.ToolCategory != "" {
			entry["tool_category"] = comment.ToolCategory
		}
		if comment.DeliveryStatus != "" {
			entry["delivery_status"] = comment.DeliveryStatus
		}
		if len(comment.CWE) > 0 {
			entry["cwe"] = comment.CWE
		}
		if len(comment.SecurityRefs) > 0 {
			entry["security_refs"] = comment.SecurityRefs
		}
		matched = append(matched, entry)
	}
	return matched
}

func lineWithinHunks(line int, hunks []models.DiffHunk) bool {
	for _, h := range hunks {
		start := h.NewStartLine
		end := h.NewStartLine + h.NewLineCount
		if line >= start && line <= end {
			return true
		}
	}
	return false
}

func readOperationBillableLOC(meta map[string]interface{}) (int64, bool) {
	if meta == nil {
		return 0, false
	}
	v, ok := meta["operation_billable_loc"]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func readStringMeta(meta map[string]interface{}, key string) (string, bool) {
	if meta == nil {
		return "", false
	}
	v, ok := meta[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", false
	}
	return s, true
}

func applyPreflightToEnvelopeContext(c echo.Context, result license.LOCPreflightResult) {
	c.Set(EnvelopeLOCUsedMonthContextKey, result.LOCUsedMonth)
	c.Set(EnvelopeLOCRemainMonthContextKey, result.LOCRemainingMonth)
	c.Set(EnvelopeUsagePercentContextKey, result.UsagePercent)
	c.Set(EnvelopeThresholdStateContextKey, result.ThresholdState)
	c.Set(EnvelopeBlockedContextKey, result.Blocked)
	c.Set(EnvelopeTrialReadOnlyContextKey, result.TrialReadOnly)
	if result.TrialEndsAt != nil {
		c.Set(EnvelopeTrialEndsAtContextKey, result.TrialEndsAt.UTC().Format(time.RFC3339))
	}
	c.Set(EnvelopeBillingPeriodStartContextKey, result.BillingPeriodStart.Format(time.RFC3339))
	c.Set(EnvelopeBillingPeriodEndContextKey, result.BillingPeriodEnd.Format(time.RFC3339))
	c.Set(EnvelopeResetAtContextKey, result.BillingPeriodEnd.Format(time.RFC3339))
}

func applyEnvelopeUsageFromMetadata(c echo.Context, meta map[string]interface{}) {
	if v, ok := readInt64Meta(meta, "loc_used_month"); ok {
		c.Set(EnvelopeLOCUsedMonthContextKey, v)
	}
	if v, ok := readInt64Meta(meta, "loc_remaining_month"); ok {
		c.Set(EnvelopeLOCRemainMonthContextKey, v)
	}
	if v, ok := readIntMeta(meta, "usage_percent"); ok {
		c.Set(EnvelopeUsagePercentContextKey, v)
	}
	if v, ok := readStringMeta(meta, "threshold_state"); ok {
		c.Set(EnvelopeThresholdStateContextKey, v)
	}
	if v, ok := readBoolMeta(meta, "blocked"); ok {
		c.Set(EnvelopeBlockedContextKey, v)
	}
	if v, ok := readBoolMeta(meta, "trial_readonly"); ok {
		c.Set(EnvelopeTrialReadOnlyContextKey, v)
	}
	if v, ok := readStringMeta(meta, "trial_ends_at"); ok {
		c.Set(EnvelopeTrialEndsAtContextKey, v)
	}
	if v, ok := readStringMeta(meta, "billing_period_start"); ok {
		c.Set(EnvelopeBillingPeriodStartContextKey, v)
	}
	if v, ok := readStringMeta(meta, "billing_period_end"); ok {
		c.Set(EnvelopeBillingPeriodEndContextKey, v)
	}
	if v, ok := readStringMeta(meta, "reset_at"); ok {
		c.Set(EnvelopeResetAtContextKey, v)
	}
}

func readInt64Meta(meta map[string]interface{}, key string) (int64, bool) {
	if meta == nil {
		return 0, false
	}
	v, ok := meta[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func readIntMeta(meta map[string]interface{}, key string) (int, bool) {
	v, ok := readInt64Meta(meta, key)
	if !ok {
		return 0, false
	}
	return int(v), true
}

func readBoolMeta(meta map[string]interface{}, key string) (bool, bool) {
	if meta == nil {
		return false, false
	}
	v, ok := meta[key]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

// commentsNotPostedNotice explains, for the Findings tab, why a finished review didn't put everything on the PR/MR.
// info is the review's saved comments_not_posted metadata: kind "partial" (some of it was posted), "failed" (nothing
// was, e.g. a rate limit) or "permission" (the provider refused the comments; reviews saved before kinds existed are
// all this kind). For a GitHub permission problem it also says whether the user can fix it by installing the
// LiveReview GitHub App (shown as an "Install now" button).
func (s *Server) commentsNotPostedNotice(prMrURL string, info map[string]interface{}) map[string]interface{} {
	kind, _ := info["kind"].(string)
	reason, _ := info["short_reason"].(string)
	if reason == "" {
		reason = "the Git provider returned an error"
	}
	switch kind {
	case "partial":
		posted, _ := info["posted"].(float64)
		total, _ := info["total"].(float64)
		if total > 0 && posted < total {
			return map[string]interface{}{
				"title":       "Some comments weren't posted to the pull request",
				"message":     fmt.Sprintf("%d of %d comments were posted to the pull request; the rest couldn't be (%s). All findings are shown here.", int(posted), int(total), reason),
				"can_install": false,
			}
		}
		return map[string]interface{}{
			"title":       "The summary wasn't posted to the pull request",
			"message":     fmt.Sprintf("The review comments were posted, but the summary comment couldn't be (%s). The summary is shown here.", reason),
			"can_install": false,
		}
	case "failed":
		return map[string]interface{}{
			"title":       "Comments weren't posted to the pull request",
			"message":     fmt.Sprintf("Comments couldn't be posted to the pull request (%s). The findings are shown here.", reason),
			"can_install": false,
		}
	}
	repo := githubPullRepo(prMrURL)
	if repo == "" {
		return map[string]interface{}{
			"message":     "Comments weren't posted to the pull request because the connection has no permission to comment on this repository. The findings are shown here.",
			"can_install": false,
		}
	}
	return map[string]interface{}{
		"message":     fmt.Sprintf("Comments weren't posted to GitHub because the LiveReview GitHub App isn't installed on %s. The findings are shown here.", repo),
		"repository":  repo,
		"can_install": s.githubApp != nil,
	}
}
