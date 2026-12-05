package api

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/datadogclient"
	"github.com/livereview/internal/datadogintegration"
	"github.com/livereview/internal/jobqueue"
	"github.com/livereview/internal/riskscore"
)

// DatadogConfigHandler serves the org's Datadog production-signals
// integration settings: the org-level credentials (org_datadog_configs),
// the per-repository service links (datadog_service_links, one-to-many),
// and the imported signals/outcomes for one linked service.
type DatadogConfigHandler struct {
	storage  *datadogintegration.Storage
	jobQueue *jobqueue.JobQueue
	db       *sql.DB
}

// NewDatadogConfigHandler returns a DatadogConfigHandler.
func NewDatadogConfigHandler(db *sql.DB, jobQueue *jobqueue.JobQueue) *DatadogConfigHandler {
	return &DatadogConfigHandler{
		storage:  datadogintegration.NewStorage(db),
		jobQueue: jobQueue,
		db:       db,
	}
}

func (h *DatadogConfigHandler) requireOrgMatch(c echo.Context, orgID int64) (*auth.PermissionContext, error) {
	pc := auth.GetPermissionContext(c)
	if pc == nil {
		return nil, echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}
	if pc.OrgID != orgID {
		return nil, echo.NewHTTPError(http.StatusForbidden, "org mismatch")
	}
	return pc, nil
}

func (h *DatadogConfigHandler) requireOwnerOrSuperAdmin(c echo.Context, orgID int64) (*auth.PermissionContext, error) {
	pc := auth.GetPermissionContext(c)
	if pc == nil {
		return nil, echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}
	if !pc.IsSuperAdmin && (pc.OrgID != orgID || pc.Role != "owner") {
		return nil, echo.NewHTTPError(http.StatusForbidden, "owner or super admin privileges required")
	}
	return pc, nil
}

func serviceLinkJSON(el datadogintegration.ServiceLink) map[string]interface{} {
	return map[string]interface{}{
		"repository_id":        el.RepositoryID,
		"service_name":         el.ServiceName,
		"environment":          el.Environment,
		"match_method":         el.MatchMethod,
		"enabled":              el.Enabled,
		"backfill_status":      el.BackfillStatus,
		"backfill_error":       el.BackfillError,
		"backfill_started_at":  el.BackfillStartedAt,
		"backfill_finished_at": el.BackfillFinishedAt,
		"backfill_progress":    el.BackfillProgress,
		"backfill_stage":       el.BackfillStage,
		"events_imported":      el.EventsImported,
		"prs_matched":          el.PRsMatched,
		"created_at":           el.CreatedAt,
	}
}

// GetDatadogConfig returns the org's Datadog config (without keys) plus
// every service link, in one request for the settings page's poll.
func (h *DatadogConfigHandler) GetDatadogConfig(c echo.Context) error {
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
		return c.JSON(http.StatusOK, map[string]interface{}{"configured": false, "service_links": []interface{}{}})
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read datadog config")
	}

	resp, err := h.buildConfigResponse(ctx, cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read datadog service links")
	}
	return c.JSON(http.StatusOK, resp)
}

func (h *DatadogConfigHandler) buildConfigResponse(ctx context.Context, cfg *datadogintegration.Config) (map[string]interface{}, error) {
	var services []string
	client := datadogclient.NewClient(cfg.APIKey, cfg.AppKey, datadogclient.Site(cfg.Site))
	if names, listErr := client.ListServices(ctx, time.Now().AddDate(0, 0, -30), time.Now()); listErr == nil {
		services = names
	}

	linkJSON, err := h.listAllServiceLinksJSON(ctx, cfg.OrgID)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		"configured":            cfg.Enabled,
		"id":                    cfg.ID,
		"org_id":                cfg.OrgID,
		"site":                  cfg.Site,
		"enabled":               cfg.Enabled,
		"sync_interval_minutes": cfg.SyncIntervalMinutes,
		"lookback_days":         cfg.LookbackDays,
		"last_synced_at":        cfg.LastSyncedAt,
		"created_at":            cfg.CreatedAt,
		"updated_at":            cfg.UpdatedAt,
		"datadog_services":      services,
		"service_links":         linkJSON,
	}, nil
}

// PutDatadogConfig creates or updates the org's Datadog credentials.
func (h *DatadogConfigHandler) PutDatadogConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	var req struct {
		APIKey       string `json:"api_key"`
		AppKey       string `json:"app_key"`
		Site         string `json:"site"`
		LookbackDays int    `json:"lookback_days"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.APIKey == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "api_key is required")
	}
	if req.AppKey == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "app_key is required")
	}
	switch req.Site {
	case "", "datadoghq.com", "datadoghq.eu", "us3.datadoghq.com", "us5.datadoghq.com", "ap1.datadoghq.com":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "invalid site")
	}

	cfg, err := h.storage.UpsertConfig(c.Request().Context(), orgID, req.APIKey, req.AppKey, req.Site, req.LookbackDays)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to save datadog config")
	}

	syncResult, syncErr := datadogintegration.SyncOrg(c.Request().Context(), h.db, orgID, 0)

	resp, err := h.buildConfigResponse(c.Request().Context(), cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read datadog service links")
	}
	if syncErr == nil {
		resp["sync_result"] = map[string]interface{}{
			"services_synced": syncResult.ServicesSynced,
			"events_imported": syncResult.EventsImported,
		}
	}
	return c.JSON(http.StatusOK, resp)
}

// SyncNow runs the discovery sweep + signal pull synchronously, on demand.
func (h *DatadogConfigHandler) SyncNow(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	ctx := c.Request().Context()
	result, err := datadogintegration.SyncOrg(ctx, h.db, orgID, 0)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to sync Datadog: "+err.Error())
	}

	cfg, err := h.storage.GetConfig(ctx, orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read datadog config")
	}
	resp, err := h.buildConfigResponse(ctx, cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read datadog service links")
	}
	resp["sync_result"] = map[string]interface{}{
		"services_synced": result.ServicesSynced,
		"events_imported": result.EventsImported,
		"prs_matched":     result.PRsMatched,
		"errors":          result.Errors,
	}
	return c.JSON(http.StatusOK, resp)
}

// TestDatadogConnection validates keys/site without saving anything.
func (h *DatadogConfigHandler) TestDatadogConnection(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	var req struct {
		APIKey string `json:"api_key"`
		AppKey string `json:"app_key"`
		Site   string `json:"site"`
	}
	_ = c.Bind(&req)

	ctx := c.Request().Context()
	if req.APIKey == "" || req.AppKey == "" {
		cfg, err := h.storage.GetConfig(ctx, orgID)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "no stored datadog config and no credentials supplied")
		}
		if req.APIKey == "" {
			req.APIKey = cfg.APIKey
		}
		if req.AppKey == "" {
			req.AppKey = cfg.AppKey
		}
		if req.Site == "" {
			req.Site = cfg.Site
		}
	}

	client := datadogclient.NewClient(req.APIKey, req.AppKey, datadogclient.Site(req.Site))
	if err := client.TestConnection(ctx); err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{"success": false, "message": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true, "message": "Connected successfully."})
}

// DeleteDatadogConfig disables the org's Datadog integration. With
// ?purge=true, it also deletes imported signals/outcomes and refits.
func (h *DatadogConfigHandler) DeleteDatadogConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	ctx := c.Request().Context()
	if err := h.storage.DeleteConfig(ctx, orgID); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to delete datadog config")
	}

	if c.QueryParam("purge") == "true" {
		if _, err := h.db.ExecContext(ctx, `DELETE FROM datadog_signals WHERE org_id = $1`, orgID); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to purge datadog signals")
		}
		if _, err := h.db.ExecContext(ctx, `DELETE FROM review_outcomes WHERE org_id = $1 AND source = 'datadog'`, orgID); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to purge datadog-sourced review outcomes")
		}
		if _, err := riskscore.NewStore(h.db).Refit(ctx, orgID); err != nil {
			_ = err
		}
		if _, err := h.db.ExecContext(ctx, `
			UPDATE datadog_service_links
			SET backfill_status = 'pending', backfill_error = NULL, backfill_started_at = NULL,
			    backfill_finished_at = NULL, events_imported = 0, prs_matched = 0
			WHERE org_id = $1`, orgID); err != nil {
			log.Printf("[WARN] datadog: failed to reset service link status after purge for org %d: %v", orgID, err)
		}
		if _, err := h.db.ExecContext(ctx, `UPDATE org_datadog_configs SET last_synced_at = NULL WHERE org_id = $1`, orgID); err != nil {
			log.Printf("[WARN] datadog: failed to reset last_synced_at after purge for org %d: %v", orgID, err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// ListServiceLinks returns every service link for one repository.
func (h *DatadogConfigHandler) ListServiceLinks(c echo.Context) error {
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

	links, err := h.storage.ListServiceLinks(c.Request().Context(), repositoryID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list datadog service links")
	}
	linkJSON := make([]map[string]interface{}, 0, len(links))
	for _, el := range links {
		linkJSON = append(linkJSON, serviceLinkJSON(el))
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"service_links": linkJSON})
}

// ListAllServiceLinks returns every service link across the org, each with
// its repository's name, for the Settings mapping overview.
func (h *DatadogConfigHandler) ListAllServiceLinks(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOrgMatch(c, orgID); err != nil {
		return err
	}

	linkJSON, err := h.listAllServiceLinksJSON(c.Request().Context(), orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list datadog service links")
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"service_links": linkJSON})
}

func (h *DatadogConfigHandler) listAllServiceLinksJSON(ctx context.Context, orgID int64) ([]map[string]interface{}, error) {
	links, err := h.storage.ListAllServiceLinksForOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}

	repoNames := map[int64]struct{ Name, FullName string }{}
	if len(links) > 0 {
		repoIDs := make([]int64, 0, len(links))
		seen := map[int64]bool{}
		for _, l := range links {
			if !seen[l.RepositoryID] {
				seen[l.RepositoryID] = true
				repoIDs = append(repoIDs, l.RepositoryID)
			}
		}
		rows, repoErr := h.db.QueryContext(ctx,
			`SELECT id, name, full_name FROM repositories WHERE id = ANY($1)`, repoIDs)
		if repoErr == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var name, fullName string
				if scanErr := rows.Scan(&id, &name, &fullName); scanErr == nil {
					repoNames[id] = struct{ Name, FullName string }{name, fullName}
				}
			}
		}
	}

	linkJSON := make([]map[string]interface{}, 0, len(links))
	for _, el := range links {
		j := serviceLinkJSON(el)
		if rn, ok := repoNames[el.RepositoryID]; ok {
			j["repository_name"] = rn.Name
			j["repository_full_name"] = rn.FullName
		}
		linkJSON = append(linkJSON, j)
	}
	return linkJSON, nil
}

// PutServiceLink creates or updates one repository's link to a Datadog
// service.
func (h *DatadogConfigHandler) PutServiceLink(c echo.Context) error {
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
		ServiceName string `json:"service_name"`
		Environment string `json:"environment"`
		Enabled     *bool  `json:"enabled"`
		MatchMethod string `json:"match_method"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.ServiceName == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "service_name is required")
	}
	matchMethod := req.MatchMethod
	if matchMethod == "" {
		matchMethod = "manual"
	}
	switch matchMethod {
	case "tag_match", "deploy_match", "manual", "fuzzy_match":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "invalid match_method")
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	var exists bool
	if err := h.db.QueryRowContext(c.Request().Context(),
		`SELECT EXISTS(SELECT 1 FROM repositories WHERE id = $1 AND org_id = $2)`, repositoryID, orgID).Scan(&exists); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "lookup failed")
	}
	if !exists {
		return echo.NewHTTPError(http.StatusNotFound, "repository not found in this organization")
	}

	el, err := h.storage.UpsertServiceLink(c.Request().Context(), orgID, repositoryID, req.ServiceName, req.Environment, matchMethod, enabled)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to save datadog service link")
	}

	if el.BackfillStatus == "pending" {
		runningAt := time.Now()
		if upErr := h.storage.UpdateBackfillStatus(c.Request().Context(), repositoryID, req.ServiceName, el.Environment, "running", "", &runningAt, nil, el.EventsImported, el.PRsMatched); upErr != nil {
			log.Printf("[WARN] datadog: failed to mark service %s running for repo %d: %v", req.ServiceName, repositoryID, upErr)
		} else {
			el.BackfillStatus = "running"
		}
		svc, env, db := req.ServiceName, el.Environment, h.db
		go func() {
			if _, backfillErr := datadogintegration.BackfillRepo(context.Background(), db, orgID, repositoryID, svc, env, 90); backfillErr != nil {
				log.Printf("[WARN] datadog: auto-backfill failed for repo %d service %s: %v", repositoryID, svc, backfillErr)
			}
		}()
	}
	return c.JSON(http.StatusOK, serviceLinkJSON(*el))
}

// DeleteServiceLink un-maps a repository from one Datadog service.
func (h *DatadogConfigHandler) DeleteServiceLink(c echo.Context) error {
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
	serviceName := c.Param("service_name")
	if serviceName == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "service_name is required")
	}
	environment := c.Param("environment")
	if environment == "" {
		environment = "prod"
	}

	if err := h.storage.DeleteServiceLink(c.Request().Context(), orgID, repositoryID, serviceName, environment); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to remove datadog service link")
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": "ok"})
}

// TriggerBackfill enqueues a one-off historical backfill for one service link.
func (h *DatadogConfigHandler) TriggerBackfill(c echo.Context) error {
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
	serviceName := c.Param("service_name")
	if serviceName == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "service_name is required")
	}
	environment := c.Param("environment")
	if environment == "" {
		environment = "prod"
	}

	var req struct {
		Days int `json:"days"`
	}
	_ = c.Bind(&req)
	if req.Days <= 0 {
		req.Days = 90
	}

	if _, err := h.storage.GetServiceLink(c.Request().Context(), repositoryID, serviceName, environment); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "repository has no such datadog service link")
	}

	if h.jobQueue == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "job queue unavailable")
	}
	if err := h.jobQueue.QueueDatadogBackfill(c.Request().Context(), jobqueue.DatadogBackfillJobArgs{
		OrgID:        orgID,
		RepositoryID: repositoryID,
		ServiceName:  serviceName,
		Environment:  environment,
		Days:         req.Days,
	}); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to enqueue backfill")
	}

	return c.JSON(http.StatusAccepted, map[string]interface{}{
		"status": "queued", "repository_id": repositoryID, "service_name": serviceName, "environment": environment, "days": req.Days,
	})
}

// ListSignals returns a paginated read of datadog_signals for one
// repository, plus source='datadog' review_outcomes, for the imported
// signals table. Each row carries its correlation_level verbatim.
func (h *DatadogConfigHandler) ListSignals(c echo.Context) error {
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
		`SELECT COUNT(*) FROM datadog_signals WHERE org_id = $1 AND repository_id = $2`,
		orgID, repositoryID).Scan(&total); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to count datadog signals")
	}

	rows, err := h.db.QueryContext(ctx, `
		SELECT service_name, signal_type, file_path, function_name, peer_service, correlation_level,
		       window_start, window_end, value, event_count, detail_url, updated_at
		FROM datadog_signals
		WHERE org_id = $1 AND repository_id = $2
		ORDER BY window_start DESC, value DESC
		LIMIT $3 OFFSET $4`,
		orgID, repositoryID, perPage, (page-1)*perPage)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list datadog signals")
	}
	defer rows.Close()

	type signalRow struct {
		ServiceName      string      `json:"service_name"`
		SignalType       string      `json:"signal_type"`
		FilePath         *string     `json:"file_path,omitempty"`
		FunctionName     *string     `json:"function_name,omitempty"`
		PeerService      *string     `json:"peer_service,omitempty"`
		CorrelationLevel string      `json:"correlation_level"`
		WindowStart      interface{} `json:"window_start"`
		WindowEnd        interface{} `json:"window_end"`
		Value            float64     `json:"value"`
		EventCount       int         `json:"event_count"`
		DetailURL        *string     `json:"detail_url,omitempty"`
		UpdatedAt        interface{} `json:"updated_at"`
	}

	signals := []signalRow{}
	for rows.Next() {
		var sr signalRow
		var filePath, functionName, peerService, detailURL sql.NullString
		if err := rows.Scan(&sr.ServiceName, &sr.SignalType, &filePath, &functionName, &peerService, &sr.CorrelationLevel,
			&sr.WindowStart, &sr.WindowEnd, &sr.Value, &sr.EventCount, &detailURL, &sr.UpdatedAt); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan datadog signal row")
		}
		if filePath.Valid {
			sr.FilePath = &filePath.String
		}
		if functionName.Valid {
			sr.FunctionName = &functionName.String
		}
		if peerService.Valid {
			sr.PeerService = &peerService.String
		}
		if detailURL.Valid {
			sr.DetailURL = &detailURL.String
		}
		signals = append(signals, sr)
	}

	outcomeRows, err := h.db.QueryContext(ctx, `
		SELECT ro.id, ro.review_id, ro.outcome_type, ro.reason, ro.detail->>'service', ro.created_at
		FROM review_outcomes ro
		JOIN reviews r ON r.id = ro.review_id
		JOIN pull_requests pr ON pr.id = r.pull_request_id
		WHERE ro.org_id = $1 AND ro.source = 'datadog' AND pr.repository_id = $2
		ORDER BY ro.created_at DESC
		LIMIT 50`, orgID, repositoryID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list datadog-sourced outcomes")
	}
	defer outcomeRows.Close()

	type outcomeRow struct {
		ID          int64       `json:"id"`
		ReviewID    int64       `json:"review_id"`
		OutcomeType string      `json:"outcome_type"`
		Reason      string      `json:"reason"`
		ServiceName *string     `json:"service_name,omitempty"`
		CreatedAt   interface{} `json:"created_at"`
	}
	outcomes := []outcomeRow{}
	for outcomeRows.Next() {
		var o outcomeRow
		var service sql.NullString
		if err := outcomeRows.Scan(&o.ID, &o.ReviewID, &o.OutcomeType, &o.Reason, &service, &o.CreatedAt); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan datadog outcome row")
		}
		if service.Valid {
			o.ServiceName = &service.String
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

// GetDatadogSignalsReport is the org-level "see it baking into the model"
// transparency view: a 30-day daily count of source='datadog'
// review_outcomes next to every risk_model_versions training event in the
// same window.
func (h *DatadogConfigHandler) GetDatadogSignalsReport(c echo.Context) error {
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
		WHERE org_id = $1 AND source = 'datadog' AND created_at >= now() - interval '30 days'
		GROUP BY d
		ORDER BY d`, orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to load datadog outcome timeline")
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
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan datadog outcome day")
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
		me.Date = trainedAt.Format("2006-01-02")
		modelEvents = append(modelEvents, me)
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"outcomes":     outcomes,
		"model_events": modelEvents,
	})
}
