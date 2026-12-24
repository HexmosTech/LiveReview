package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	cp "github.com/livereview/internal/commentpolicy"
	"github.com/livereview/pkg/models"
	cpstore "github.com/livereview/storage/commentpolicy"
)

// GetOrgPRCommentsPolicy handles GET /api/v1/orgs/:org_id/pr-comments-policy.
// Restricted to org owners and super admins.
func (s *Server) GetOrgPRCommentsPolicy(c echo.Context) error {
	pc := auth.MustGetPermissionContext(c)
	if err := pc.RequireOrgOwner(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusForbidden, "Only organization owners can view PR comment settings")
	}
	orgID := pc.GetOrgID()

	policy, err := cpstore.GetOrgPolicy(c.Request().Context(), s.db, orgID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to load PR comment policy")
	}
	return c.JSON(http.StatusOK, policy)
}

// UpdateOrgPRCommentsPolicy handles PUT /api/v1/orgs/:org_id/pr-comments-policy.
// Restricted to authenticated org owner / super admin browser sessions (no API keys).
func (s *Server) UpdateOrgPRCommentsPolicy(c echo.Context) error {
	pc, ok, err := requireSessionOwner(c)
	if !ok {
		return err
	}
	orgID := pc.GetOrgID()

	var body cp.Policy
	if err := c.Bind(&body); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "Invalid request body")
	}

	normalized, err := cp.ValidateAndNormalize(body)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, err.Error())
	}

	tx, err := s.db.BeginTx(c.Request().Context(), nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to start transaction")
	}
	defer tx.Rollback()

	saved, err := cpstore.SaveOrgPolicyTx(c.Request().Context(), tx, orgID, normalized)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return JSONErrorWithEnvelope(c, http.StatusNotFound, "Organization not found")
		}
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to save PR comment policy")
	}

	if s.auditRecorder != nil {
		if err := s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			OrgID:        orgID,
			Action:       auditlog.ActionSettingsPRComments,
			Category:     auditlog.CategorySettings,
			ResourceType: "setting",
			ResourceID:   "pr_comments",
			Outcome:      auditlog.OutcomeSuccess,
			Severity:     auditlog.SeverityWarning,
			Details: auditlog.Details(
				"enabled", saved.Enabled,
				"source", string(saved.Source),
				"mode", string(saved.Mode),
				"has_cap", saved.Cap != nil,
				"rules_count", len(saved.Rules),
			),
		}); err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to record audit event")
		}
	}

	if err := tx.Commit(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to save PR comment policy")
	}

	return c.JSON(http.StatusOK, saved)
}

// PostRemainingReviewComments handles POST /api/v1/reviews/:id/comments/post-remaining.
// Strictly org-scoped: validates the review belongs to the caller's active org_id and
// enqueues a background River job to post remaining withheld comments without duplicates.
func (s *Server) PostRemainingReviewComments(c echo.Context) error {
	pc := auth.MustGetPermissionContext(c)
	orgID := pc.GetOrgID()

	reviewID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || reviewID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "Invalid review id")
	}

	var reviewURL sql.NullString
	var connectorID sql.NullInt64
	var rawResult []byte
	var rawMeta []byte
	err = s.db.QueryRowContext(
		c.Request().Context(),
		`SELECT review_url, connector_id, metadata->'review_result', metadata FROM public.reviews WHERE id = $1 AND org_id = $2`,
		reviewID, orgID,
	).Scan(&reviewURL, &connectorID, &rawResult, &rawMeta)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return JSONErrorWithEnvelope(c, http.StatusNotFound, "Review not found")
		}
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to load review")
	}

	targetURL := strings.TrimSpace(reviewURL.String)
	if !reviewURL.Valid || targetURL == "" || strings.HasPrefix(targetURL, "cli-diff:") {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "Remaining comment posting is available only for PR reviews")
	}

	var parsedResult struct {
		Comments []*models.ReviewComment `json:"comments"`
	}
	if len(rawResult) > 0 && string(rawResult) != "null" {
		if uErr := json.Unmarshal(rawResult, &parsedResult); uErr != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to parse stored review comments")
		}
	}

	withheldCount := 0
	for _, cm := range parsedResult.Comments {
		if cm != nil && !cm.IsInternal && strings.EqualFold(cm.DeliveryStatus, "withheld") {
			withheldCount++
		}
	}

	postedCount := 0
	if len(rawMeta) > 0 {
		var meta map[string]interface{}
		if err := json.Unmarshal(rawMeta, &meta); err == nil {
			if rawMarkers, ok := meta["tools_posted_to_provider"].(map[string]interface{}); ok {
				postedCount = len(rawMarkers)
			}
		}
	}

	if withheldCount == 0 {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"status":               "nothing_withheld",
			"review_id":            reviewID,
			"review_url":           targetURL,
			"withheld_count":       0,
			"total_comments":       len(parsedResult.Comments),
			"already_posted_count": postedCount,
		})
	}

	if !connectorID.Valid || connectorID.Int64 <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "No Git connector associated with this review")
	}
	token, tErr := s.loadIntegrationTokenByID(connectorID.Int64)
	if tErr != nil {
		if errors.Is(tErr, sql.ErrNoRows) {
			return JSONErrorWithEnvelope(c, http.StatusBadRequest, "Git connector for this review is unavailable")
		}
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to load Git connector credentials")
	}
	if err := s.resolveGitHubAppToken(c.Request().Context(), token); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to resolve Git connector credentials")
	}
	providerCfg := buildProviderConfig(token, targetURL, token.AccessToken)

	if s.jobQueue == nil {
		return JSONErrorWithEnvelope(c, http.StatusServiceUnavailable, "Background job queue is unavailable")
	}
	if err := s.jobQueue.QueuePostRemainingComments(c.Request().Context(), orgID, reviewID, targetURL, &providerCfg); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "Failed to queue remaining comments")
	}

	return c.JSON(http.StatusAccepted, map[string]interface{}{
		"status":               "queued",
		"review_id":            reviewID,
		"review_url":           targetURL,
		"withheld_count":       withheldCount,
		"total_comments":       len(parsedResult.Comments),
		"already_posted_count": postedCount,
	})
}
