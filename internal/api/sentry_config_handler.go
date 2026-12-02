package api

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/jobqueue"
	"github.com/livereview/internal/riskscore"
	"github.com/livereview/internal/sentryclient"
	"github.com/livereview/internal/sentryintegration"
)

// SentryConfigHandler serves the org's Sentry production-signals
// integration settings: the org-level credentials (org_sentry_configs), the
// per-repository project links (sentry_project_links), and the imported
// signals/outcomes for one linked repo.
type SentryConfigHandler struct {
	storage  *sentryintegration.Storage
	jobQueue *jobqueue.JobQueue
	db       *sql.DB
}

// NewSentryConfigHandler returns a SentryConfigHandler. jobQueue is used only
// by TriggerBackfill, to enqueue the backfill as a background job rather
// than running it inline on the request.
func NewSentryConfigHandler(db *sql.DB, jobQueue *jobqueue.JobQueue) *SentryConfigHandler {
	return &SentryConfigHandler{
		storage:  sentryintegration.NewStorage(db),
		jobQueue: jobQueue,
		db:       db,
	}
}

func (h *SentryConfigHandler) requireOrgMatch(c echo.Context, orgID int64) (*auth.PermissionContext, error) {
	pc := auth.GetPermissionContext(c)
	if pc == nil {
		return nil, echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}
	if pc.OrgID != orgID {
		return nil, echo.NewHTTPError(http.StatusForbidden, "org mismatch")
	}
	return pc, nil
}

func (h *SentryConfigHandler) requireOwnerOrSuperAdmin(c echo.Context, orgID int64) (*auth.PermissionContext, error) {
	pc := auth.GetPermissionContext(c)
	if pc == nil {
		return nil, echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}
	if !pc.IsSuperAdmin && (pc.OrgID != orgID || pc.Role != "owner") {
		return nil, echo.NewHTTPError(http.StatusForbidden, "owner or super admin privileges required")
	}
	return pc, nil
}

// projectLinkJSON is a sentryintegration.ProjectLink without any secret, for
// the GET response.
func projectLinkJSON(pl sentryintegration.ProjectLink) map[string]interface{} {
	return map[string]interface{}{
		"repository_id":        pl.RepositoryID,
		"sentry_project_slug":  pl.SentryProjectSlug,
		"enabled":              pl.Enabled,
		"backfill_status":      pl.BackfillStatus,
		"backfill_error":       pl.BackfillError,
		"backfill_started_at":  pl.BackfillStartedAt,
		"backfill_finished_at": pl.BackfillFinishedAt,
		"events_imported":      pl.EventsImported,
		"prs_matched":          pl.PRsMatched,
		"created_at":           pl.CreatedAt,
	}
}

// GetSentryConfig returns the org's Sentry config (without api_token) plus
// every project link, in one request for the settings page's poll.
func (h *SentryConfigHandler) GetSentryConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOrgMatch(c, orgID); err != nil {
		return err
	}

	ctx := c.Request().Context()
	cfg, err := h.storage.GetConfig(ctx, orgID)
	if err == sql.ErrNoRows {
		return c.JSON(http.StatusOK, map[string]interface{}{"configured": false, "project_links": []interface{}{}})
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read sentry config")
	}

	resp, err := h.buildConfigResponse(ctx, cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read sentry project links")
	}
	return c.JSON(http.StatusOK, resp)
}

// buildConfigResponse is the single source of truth for what the Settings
// page needs to render immediately - config fields, every project link, and
// the live Sentry project list (for the mapping table's dropdown) - all in
// one response. GetSentryConfig and PutSentryConfig both return this same
// shape, so connecting doesn't leave the mapping table/dropdown empty until
// a second round-trip (a click, or a page refresh).
func (h *SentryConfigHandler) buildConfigResponse(ctx context.Context, cfg *sentryintegration.Config) (map[string]interface{}, error) {
	links, err := h.storage.ListProjectLinks(ctx, cfg.OrgID)
	if err != nil {
		return nil, err
	}
	linkJSON := make([]map[string]interface{}, 0, len(links))
	for _, pl := range links {
		linkJSON = append(linkJSON, projectLinkJSON(pl))
	}

	// Best-effort live project list for the repo-mapping dropdown - a slow or
	// failing Sentry API must never break the settings page itself, so
	// errors here are swallowed and the field is simply omitted.
	var projects []sentryclient.Project
	if client := sentryclient.NewClient(cfg.SentryOrgSlug, cfg.APIToken); client != nil {
		if p, err := client.ListProjects(ctx); err == nil {
			projects = p
		}
	}

	return map[string]interface{}{
		// A soft-disconnected config (enabled=false) still has a row, but the
		// Settings UI must show the connect form again, not the connected
		// card - "configured" means "actively connected", not "a row exists".
		"configured":            cfg.Enabled,
		"id":                    cfg.ID,
		"org_id":                cfg.OrgID,
		"sentry_org_slug":       cfg.SentryOrgSlug,
		"enabled":               cfg.Enabled,
		"sync_interval_minutes": cfg.SyncIntervalMinutes,
		"lookback_days":         cfg.LookbackDays,
		"last_synced_at":        cfg.LastSyncedAt,
		"created_at":            cfg.CreatedAt,
		"updated_at":            cfg.UpdatedAt,
		"sentry_project_links":  linkJSON,
		"sentry_projects":       projects,
	}, nil
}

// PutSentryConfig creates or updates the org's Sentry credentials.
func (h *SentryConfigHandler) PutSentryConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	var req struct {
		APIToken      string `json:"api_token"`
		SentryOrgSlug string `json:"sentry_org_slug"`
		LookbackDays  int    `json:"lookback_days"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.APIToken == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "api_token is required")
	}
	if req.SentryOrgSlug == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "sentry_org_slug is required")
	}

	cfg, err := h.storage.UpsertConfig(c.Request().Context(), orgID, req.APIToken, req.SentryOrgSlug, req.LookbackDays)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to save sentry config")
	}

	// Same full shape as GetSentryConfig (project links + live project list),
	// in the save's own response - so the mapping table and its dropdown are
	// populated the instant Save succeeds, no second click or page refresh.
	resp, err := h.buildConfigResponse(c.Request().Context(), cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read sentry project links")
	}
	return c.JSON(http.StatusOK, resp)
}

// TestSentryConnection validates a Sentry token/org slug (either from the
// request body, or the already-stored config when the body omits them)
// without saving anything.
func (h *SentryConfigHandler) TestSentryConnection(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	var req struct {
		APIToken      string `json:"api_token"`
		SentryOrgSlug string `json:"sentry_org_slug"`
	}
	_ = c.Bind(&req)

	ctx := c.Request().Context()
	if req.APIToken == "" || req.SentryOrgSlug == "" {
		cfg, err := h.storage.GetConfig(ctx, orgID)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "no stored sentry config and no credentials supplied")
		}
		if req.APIToken == "" {
			req.APIToken = cfg.APIToken
		}
		if req.SentryOrgSlug == "" {
			req.SentryOrgSlug = cfg.SentryOrgSlug
		}
	}

	client := sentryclient.NewClient(req.SentryOrgSlug, req.APIToken)
	if err := client.TestConnection(ctx); err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{"success": false, "message": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true, "message": "Connected successfully."})
}

// DeleteSentryConfig disables the org's Sentry integration. With
// ?purge=true, it additionally deletes every imported signal/outcome row
// for the org and triggers a risk-model refit so the model forgets them.
func (h *SentryConfigHandler) DeleteSentryConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	ctx := c.Request().Context()
	if err := h.storage.DeleteConfig(ctx, orgID); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to delete sentry config")
	}

	if c.QueryParam("purge") == "true" {
		if _, err := h.db.ExecContext(ctx, `DELETE FROM sentry_file_signals WHERE org_id = $1`, orgID); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to purge sentry file signals")
		}
		if _, err := h.db.ExecContext(ctx, `DELETE FROM review_outcomes WHERE org_id = $1 AND source = 'sentry'`, orgID); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to purge sentry-sourced review outcomes")
		}
		if _, err := riskscore.NewStore(h.db).Refit(ctx, orgID); err != nil {
			// Best-effort: the purge itself succeeded.
			_ = err
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// PutProjectLink creates or updates the Sentry project link for one
// repository, taking effect immediately (no backfill triggered here - see
// TriggerBackfill).
func (h *SentryConfigHandler) PutProjectLink(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}
	repositoryID, err := strconv.ParseInt(c.Param("repository_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid repository_id")
	}

	var req struct {
		SentryProjectSlug string `json:"sentry_project_slug"`
		Enabled           *bool  `json:"enabled"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.SentryProjectSlug == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "sentry_project_slug is required")
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	// Confirm the repository belongs to this org before linking it.
	var exists bool
	if err := h.db.QueryRowContext(c.Request().Context(),
		`SELECT EXISTS(SELECT 1 FROM repositories WHERE id = $1 AND org_id = $2)`, repositoryID, orgID).Scan(&exists); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "lookup failed")
	}
	if !exists {
		return echo.NewHTTPError(http.StatusNotFound, "repository not found in this organization")
	}

	pl, err := h.storage.UpsertProjectLink(c.Request().Context(), orgID, repositoryID, req.SentryProjectSlug, enabled)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to save sentry project link")
	}
	return c.JSON(http.StatusOK, projectLinkJSON(*pl))
}

// DeleteProjectLink un-maps a repository from its Sentry project (the
// "Unmapped" choice in the UI's project Select) by deleting the link row -
// sentry_project_slug is NOT NULL, so this can't be done via PutProjectLink.
func (h *SentryConfigHandler) DeleteProjectLink(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}
	repositoryID, err := strconv.ParseInt(c.Param("repository_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid repository_id")
	}
	if err := h.storage.DeleteProjectLink(c.Request().Context(), orgID, repositoryID); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to remove sentry project link")
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": "ok"})
}

// TriggerBackfill enqueues a one-off historical backfill for one repository's
// linked Sentry project (owner/super-admin only, keeps the HTTP request
// fast - the actual pull runs on the "repo_sync" queue via
// sentryintegration.BackfillRepo, same as cmd/backfill-sentry-history).
func (h *SentryConfigHandler) TriggerBackfill(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}
	repositoryID, err := strconv.ParseInt(c.Param("repository_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid repository_id")
	}

	var req struct {
		Days int `json:"days"`
	}
	_ = c.Bind(&req)
	if req.Days <= 0 {
		req.Days = 90
	}

	if _, err := h.storage.GetProjectLink(c.Request().Context(), repositoryID); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "repository has no sentry project link")
	}

	if h.jobQueue == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "job queue unavailable")
	}
	if err := h.jobQueue.QueueSentryBackfill(c.Request().Context(), jobqueue.SentryBackfillJobArgs{
		OrgID:        orgID,
		RepositoryID: repositoryID,
		Days:         req.Days,
	}); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to enqueue backfill")
	}

	return c.JSON(http.StatusAccepted, map[string]interface{}{"status": "queued", "repository_id": repositoryID, "days": req.Days})
}

// ListSignals returns a paginated read of sentry_file_signals for one
// repository, plus the source='sentry' review_outcomes rows, for the
// "view imported signals" table. Pagination matches
// repositories_pr_routes.go's parsePageParams convention (page/per_page,
// default 20, max 200).
func (h *SentryConfigHandler) ListSignals(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOrgMatch(c, orgID); err != nil {
		return err
	}
	repositoryID, err := strconv.ParseInt(c.Param("repository_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid repository_id")
	}

	page, perPage := parsePageParams(c)
	ctx := c.Request().Context()

	var total int
	if err := h.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sentry_file_signals WHERE org_id = $1 AND repository_id = $2`,
		orgID, repositoryID).Scan(&total); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to count sentry signals")
	}

	rows, err := h.db.QueryContext(ctx, `
		SELECT file_path, function_name, window_start, window_end, error_count, error_rate,
		       blast_radius, p95_latency_ms, avg_breadcrumb_depth, seer_fixability, seer_priority,
		       regression_flag, sentry_issue_url, updated_at
		FROM sentry_file_signals
		WHERE org_id = $1 AND repository_id = $2
		ORDER BY window_start DESC, error_count DESC
		LIMIT $3 OFFSET $4`,
		orgID, repositoryID, perPage, (page-1)*perPage)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list sentry signals")
	}
	defer rows.Close()

	type signalRow struct {
		FilePath           string      `json:"file_path"`
		FunctionName       *string     `json:"function_name,omitempty"`
		WindowStart        interface{} `json:"window_start"`
		WindowEnd          interface{} `json:"window_end"`
		ErrorCount         int         `json:"error_count"`
		ErrorRate          float64     `json:"error_rate"`
		BlastRadius        float64     `json:"blast_radius"`
		P95LatencyMs       *float64    `json:"p95_latency_ms,omitempty"`
		AvgBreadcrumbDepth float64     `json:"avg_breadcrumb_depth"`
		SeerFixability     float64     `json:"seer_fixability"`
		SeerPriority       *string     `json:"seer_priority,omitempty"`
		RegressionFlag     bool        `json:"regression_flag"`
		SentryIssueURL     *string     `json:"sentry_issue_url,omitempty"`
		UpdatedAt          interface{} `json:"updated_at"`
	}

	signals := []signalRow{}
	for rows.Next() {
		var sr signalRow
		var functionName, seerPriority, sentryIssueURL sql.NullString
		var p95 sql.NullFloat64
		if err := rows.Scan(&sr.FilePath, &functionName, &sr.WindowStart, &sr.WindowEnd, &sr.ErrorCount, &sr.ErrorRate,
			&sr.BlastRadius, &p95, &sr.AvgBreadcrumbDepth, &sr.SeerFixability, &seerPriority,
			&sr.RegressionFlag, &sentryIssueURL, &sr.UpdatedAt); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan sentry signal row")
		}
		if functionName.Valid {
			sr.FunctionName = &functionName.String
		}
		if seerPriority.Valid {
			sr.SeerPriority = &seerPriority.String
		}
		if sentryIssueURL.Valid {
			sr.SentryIssueURL = &sentryIssueURL.String
		}
		if p95.Valid {
			sr.P95LatencyMs = &p95.Float64
		}
		signals = append(signals, sr)
	}

	outcomeRows, err := h.db.QueryContext(ctx, `
		SELECT ro.id, ro.review_id, ro.outcome_type, ro.reason, ro.detail->>'sentry_issue_url', ro.created_at
		FROM review_outcomes ro
		JOIN reviews r ON r.id = ro.review_id
		JOIN pull_requests pr ON pr.id = r.pull_request_id
		WHERE ro.org_id = $1 AND ro.source = 'sentry' AND pr.repository_id = $2
		ORDER BY ro.created_at DESC
		LIMIT 50`, orgID, repositoryID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list sentry-sourced outcomes")
	}
	defer outcomeRows.Close()

	type outcomeRow struct {
		ID             int64       `json:"id"`
		ReviewID       int64       `json:"review_id"`
		OutcomeType    string      `json:"outcome_type"`
		Reason         string      `json:"reason"`
		SentryIssueURL *string     `json:"sentry_issue_url,omitempty"`
		CreatedAt      interface{} `json:"created_at"`
	}
	outcomes := []outcomeRow{}
	for outcomeRows.Next() {
		var o outcomeRow
		var issueURL sql.NullString
		if err := outcomeRows.Scan(&o.ID, &o.ReviewID, &o.OutcomeType, &o.Reason, &issueURL, &o.CreatedAt); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan sentry outcome row")
		}
		if issueURL.Valid {
			o.SentryIssueURL = &issueURL.String
		}
		outcomes = append(outcomes, o)
	}

	totalPages := (total + perPage - 1) / perPage
	if totalPages == 0 {
		totalPages = 1
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"rows":        signals,
		"outcomes":    outcomes,
		"page":        page,
		"per_page":    perPage,
		"total":       total,
		"total_pages": totalPages,
	})
}

// GetSentrySignalsReport is the org-level "see it baking into the model"
// transparency view: a 30-day daily count of source='sentry' review_outcomes
// next to every risk_model_versions training event in the same window, so an
// admin can see which model updates were driven by production signals.
func (h *SentryConfigHandler) GetSentrySignalsReport(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOrgMatch(c, orgID); err != nil {
		return err
	}
	ctx := c.Request().Context()

	outcomeRows, err := h.db.QueryContext(ctx, `
		SELECT date_trunc('day', created_at) AS d, COUNT(*)
		FROM review_outcomes
		WHERE org_id = $1 AND source = 'sentry' AND created_at >= now() - interval '30 days'
		GROUP BY d
		ORDER BY d`, orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to load sentry outcome timeline")
	}
	defer outcomeRows.Close()

	type outcomeDay struct {
		Date  string `json:"date"`
		Count int    `json:"count"`
	}
	outcomes := []outcomeDay{}
	for outcomeRows.Next() {
		var d time.Time
		var count int
		if err := outcomeRows.Scan(&d, &count); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan sentry outcome day")
		}
		outcomes = append(outcomes, outcomeDay{Date: d.Format("2006-01-02"), Count: count})
	}

	modelRows, err := h.db.QueryContext(ctx, `
		SELECT trained_at, training_sample_count, COALESCE(holdout_auc, 0), update_kind
		FROM risk_model_versions
		WHERE org_id = $1 AND trained_at >= now() - interval '30 days'
		ORDER BY trained_at`, orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to load risk model version timeline")
	}
	defer modelRows.Close()

	type modelEvent struct {
		Date            string  `json:"date"`
		TrainingSamples int     `json:"training_samples"`
		HoldoutAUC      float64 `json:"holdout_auc"`
		UpdateKind      string  `json:"update_kind"`
	}
	modelEvents := []modelEvent{}
	for modelRows.Next() {
		var trainedAt time.Time
		var me modelEvent
		if err := modelRows.Scan(&trainedAt, &me.TrainingSamples, &me.HoldoutAUC, &me.UpdateKind); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan risk model version row")
		}
		// Day granularity, matching the outcomes timeline's date format so the
		// frontend can align markPoints onto the same x-axis category values.
		me.Date = trainedAt.Format("2006-01-02")
		modelEvents = append(modelEvents, me)
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"outcomes":     outcomes,
		"model_events": modelEvents,
	})
}
