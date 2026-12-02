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
	"github.com/livereview/internal/jobqueue"
	"github.com/livereview/internal/newrelicclient"
	"github.com/livereview/internal/newrelicintegration"
	"github.com/livereview/internal/riskscore"
)

// NewRelicConfigHandler serves the org's New Relic production-signals
// integration settings: the org-level credentials
// (org_newrelic_configs), the per-repository entity links
// (newrelic_entity_links, one-to-many unlike Sentry's one-project-per-
// repo shape), and the imported signals/outcomes for one linked entity.
type NewRelicConfigHandler struct {
	storage  *newrelicintegration.Storage
	jobQueue *jobqueue.JobQueue
	db       *sql.DB
}

// NewNewRelicConfigHandler returns a NewRelicConfigHandler. jobQueue is
// used only by TriggerBackfill, to enqueue the backfill as a background
// job rather than running it inline on the request.
func NewNewRelicConfigHandler(db *sql.DB, jobQueue *jobqueue.JobQueue) *NewRelicConfigHandler {
	return &NewRelicConfigHandler{
		storage:  newrelicintegration.NewStorage(db),
		jobQueue: jobQueue,
		db:       db,
	}
}

func (h *NewRelicConfigHandler) requireOrgMatch(c echo.Context, orgID int64) (*auth.PermissionContext, error) {
	pc := auth.GetPermissionContext(c)
	if pc == nil {
		return nil, echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}
	if pc.OrgID != orgID {
		return nil, echo.NewHTTPError(http.StatusForbidden, "org mismatch")
	}
	return pc, nil
}

func (h *NewRelicConfigHandler) requireOwnerOrSuperAdmin(c echo.Context, orgID int64) (*auth.PermissionContext, error) {
	pc := auth.GetPermissionContext(c)
	if pc == nil {
		return nil, echo.NewHTTPError(http.StatusForbidden, "permission context required")
	}
	if !pc.IsSuperAdmin && (pc.OrgID != orgID || pc.Role != "owner") {
		return nil, echo.NewHTTPError(http.StatusForbidden, "owner or super admin privileges required")
	}
	return pc, nil
}

// entityLinkJSON is a newrelicintegration.EntityLink without any secret,
// for the GET response.
func entityLinkJSON(el newrelicintegration.EntityLink) map[string]interface{} {
	return map[string]interface{}{
		"repository_id":        el.RepositoryID,
		"entity_guid":          el.EntityGUID,
		"entity_name":          el.EntityName,
		"entity_type":          el.EntityType,
		"match_method":         el.MatchMethod,
		"enabled":              el.Enabled,
		"backfill_status":      el.BackfillStatus,
		"backfill_error":       el.BackfillError,
		"backfill_started_at":  el.BackfillStartedAt,
		"backfill_finished_at": el.BackfillFinishedAt,
		"events_imported":      el.EventsImported,
		"prs_matched":          el.PRsMatched,
		"created_at":           el.CreatedAt,
	}
}

// GetNewRelicConfig returns the org's New Relic config (without
// api_key) plus every entity link for the given repository, in one
// request for the settings page's poll.
func (h *NewRelicConfigHandler) GetNewRelicConfig(c echo.Context) error {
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
		return c.JSON(http.StatusOK, map[string]interface{}{"configured": false, "entity_links": []interface{}{}})
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read newrelic config")
	}

	resp, err := h.buildConfigResponse(ctx, cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read newrelic entity links")
	}
	return c.JSON(http.StatusOK, resp)
}

// buildConfigResponse is the single source of truth for what the Settings
// page needs to render immediately - config fields, the live entity list
// (for the "unlinked entities" picker), and every entity link (for the
// mapping table) - all in one response. GetNewRelicConfig, PutNewRelicConfig,
// and SyncNow all return this same shape so the UI never needs a second
// round-trip (an extra click, or a page refresh) to see what just happened.
func (h *NewRelicConfigHandler) buildConfigResponse(ctx context.Context, cfg *newrelicintegration.Config) (map[string]interface{}, error) {
	// Best-effort live entity list for the repo-mapping dropdown - a slow
	// or failing New Relic API must never break the settings page itself,
	// so errors here are swallowed and the field is simply omitted.
	var entities []newrelicclient.Entity
	client := newrelicclient.NewClient(cfg.AccountID, cfg.APIKey, newrelicclient.Region(cfg.Region))
	for _, entityType := range []string{"APM", "BROWSER", "MOBILE", "INFRA_HOST", "KUBERNETES", "SYNTHETIC"} {
		if es, listErr := client.ListEntities(ctx, entityType); listErr == nil {
			entities = append(entities, es...)
		}
	}

	linkJSON, err := h.listAllEntityLinksJSON(ctx, cfg.OrgID)
	if err != nil {
		return nil, err
	}

	return map[string]interface{}{
		// A soft-disconnected config (enabled=false) still has a row, but the
		// Settings UI must show the connect form again, not the connected
		// card - "configured" means "actively connected", not "a row exists".
		"configured":            cfg.Enabled,
		"id":                    cfg.ID,
		"org_id":                cfg.OrgID,
		"account_id":            cfg.AccountID,
		"region":                cfg.Region,
		"enabled":               cfg.Enabled,
		"sync_interval_minutes": cfg.SyncIntervalMinutes,
		"lookback_days":         cfg.LookbackDays,
		"last_synced_at":        cfg.LastSyncedAt,
		"created_at":            cfg.CreatedAt,
		"updated_at":            cfg.UpdatedAt,
		"newrelic_entities":     entities,
		"entity_links":          linkJSON,
	}, nil
}

// PutNewRelicConfig creates or updates the org's New Relic credentials.
// region is a UI-adjustable setting (US/EU), never hardcoded.
func (h *NewRelicConfigHandler) PutNewRelicConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	var req struct {
		APIKey       string `json:"api_key"`
		AccountID    string `json:"account_id"`
		Region       string `json:"region"`
		LookbackDays int    `json:"lookback_days"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.APIKey == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "api_key is required")
	}
	if req.AccountID == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "account_id is required")
	}
	if req.Region != "" && req.Region != "US" && req.Region != "EU" {
		return echo.NewHTTPError(http.StatusBadRequest, "region must be US or EU")
	}

	cfg, err := h.storage.UpsertConfig(c.Request().Context(), orgID, req.APIKey, req.AccountID, req.Region, req.LookbackDays)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to save newrelic config")
	}

	// Run the discovery sweep + first pull synchronously on connect, same
	// immediacy as Sentry's connect flow (which populates its project list
	// inline) - this is what makes entity<->repo links show up right away
	// instead of waiting for the 5-minute periodic dispatch job. Best-effort:
	// a slow/failing New Relic account never fails the save itself.
	syncResult, syncErr := newrelicintegration.SyncOrg(c.Request().Context(), h.db, orgID, 0)

	// buildConfigResponse re-reads the config (now enabled=true from the
	// upsert above) and includes the live entity list + every entity link
	// in the SAME response - so the save, the sync it just ran, and the
	// mapping table/dropdown all land on screen together, with no second
	// click or page refresh needed to see what just happened.
	resp, err := h.buildConfigResponse(c.Request().Context(), cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read newrelic entity links")
	}
	if syncErr == nil {
		resp["sync_result"] = map[string]interface{}{
			"entities_synced": syncResult.EntitiesSynced,
			"events_imported": syncResult.EventsImported,
		}
	}
	return c.JSON(http.StatusOK, resp)
}

// SyncNow runs the discovery sweep + signal pull synchronously, on
// demand - the "Refresh" action in the mapping table, for re-running
// auto-discovery without waiting for the periodic dispatch job.
func (h *NewRelicConfigHandler) SyncNow(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	ctx := c.Request().Context()
	result, err := newrelicintegration.SyncOrg(ctx, h.db, orgID, 0)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to sync New Relic: "+err.Error())
	}

	cfg, err := h.storage.GetConfig(ctx, orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read newrelic config")
	}
	resp, err := h.buildConfigResponse(ctx, cfg)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to read newrelic entity links")
	}
	resp["sync_result"] = map[string]interface{}{
		"entities_synced": result.EntitiesSynced,
		"events_imported": result.EventsImported,
		"prs_matched":     result.PRsMatched,
		"errors":          result.Errors,
	}
	return c.JSON(http.StatusOK, resp)
}

// TestNewRelicConnection validates an API key/account ID/region (either
// from the request body, or the already-stored config when the body
// omits them) without saving anything.
func (h *NewRelicConfigHandler) TestNewRelicConnection(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	var req struct {
		APIKey    string `json:"api_key"`
		AccountID string `json:"account_id"`
		Region    string `json:"region"`
	}
	_ = c.Bind(&req)

	ctx := c.Request().Context()
	if req.APIKey == "" || req.AccountID == "" {
		cfg, err := h.storage.GetConfig(ctx, orgID)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "no stored newrelic config and no credentials supplied")
		}
		if req.APIKey == "" {
			req.APIKey = cfg.APIKey
		}
		if req.AccountID == "" {
			req.AccountID = cfg.AccountID
		}
		if req.Region == "" {
			req.Region = cfg.Region
		}
	}
	if req.Region == "" {
		req.Region = "US"
	}

	client := newrelicclient.NewClient(req.AccountID, req.APIKey, newrelicclient.Region(req.Region))
	if err := client.TestConnection(ctx); err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{"success": false, "message": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true, "message": "Connected successfully."})
}

// DeleteNewRelicConfig disables the org's New Relic integration. With
// ?purge=true, it additionally deletes every imported signal/outcome
// row for the org and triggers a risk-model refit so the model forgets
// them.
func (h *NewRelicConfigHandler) DeleteNewRelicConfig(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOwnerOrSuperAdmin(c, orgID); err != nil {
		return err
	}

	ctx := c.Request().Context()
	if err := h.storage.DeleteConfig(ctx, orgID); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to delete newrelic config")
	}

	if c.QueryParam("purge") == "true" {
		if _, err := h.db.ExecContext(ctx, `DELETE FROM newrelic_signals WHERE org_id = $1`, orgID); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to purge newrelic signals")
		}
		if _, err := h.db.ExecContext(ctx, `DELETE FROM review_outcomes WHERE org_id = $1 AND source = 'newrelic'`, orgID); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to purge newrelic-sourced review outcomes")
		}
		if _, err := riskscore.NewStore(h.db).Refit(ctx, orgID); err != nil {
			// Best-effort: the purge itself succeeded.
			_ = err
		}
		// The links themselves (which repo maps to which entity) are deliberately kept - only the
		// data they produced was just deleted above. Without this, a link would keep showing its
		// pre-purge 'done'/'error' status and event count forever, which is exactly the "says Done
		// but Details shows 0" confusion a purge should never leave behind. Reset every link back to
		// 'pending' so the mapping table accurately reflects "needs a fresh import", and clear
		// last_synced_at so a future sync/reconnect doesn't limit itself to a thin "since last sync"
		// window (which would find nothing new on a purged, static-looking account) - it pulls the
		// full lookback again instead, same as a first connect would. Re-importing itself is
		// deliberately NOT done here: purge means "make the data gone", and happens on disconnect -
		// pulling it back immediately would defeat the purpose. The next connect/sync (SyncOrg's own
		// per-link loop, see sync.go) is what notices these 'pending' links and does a full backfill.
		if _, err := h.db.ExecContext(ctx, `
			UPDATE newrelic_entity_links
			SET backfill_status = 'pending', backfill_error = NULL, backfill_started_at = NULL,
			    backfill_finished_at = NULL, events_imported = 0, prs_matched = 0
			WHERE org_id = $1`, orgID); err != nil {
			log.Printf("[WARN] newrelic: failed to reset entity link status after purge for org %d: %v", orgID, err)
		}
		if _, err := h.db.ExecContext(ctx, `UPDATE org_newrelic_configs SET last_synced_at = NULL WHERE org_id = $1`, orgID); err != nil {
			log.Printf("[WARN] newrelic: failed to reset last_synced_at after purge for org %d: %v", orgID, err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// ListEntityLinks returns every entity link for one repository
// (one-to-many, unlike Sentry's single project link).
func (h *NewRelicConfigHandler) ListEntityLinks(c echo.Context) error {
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

	links, err := h.storage.ListEntityLinks(c.Request().Context(), repositoryID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list newrelic entity links")
	}
	linkJSON := make([]map[string]interface{}, 0, len(links))
	for _, el := range links {
		linkJSON = append(linkJSON, entityLinkJSON(el))
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"entity_links": linkJSON})
}

// ListAllEntityLinks returns every entity link across the whole org,
// each with its repository's name, for the Settings page's org-wide
// mapping overview - this is the piece that actually shows which
// entity is correlated to which repository, since the per-repository
// endpoint above requires already knowing which repo to look at.
func (h *NewRelicConfigHandler) ListAllEntityLinks(c echo.Context) error {
	orgID, err := strconv.ParseInt(c.Param("org_id"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid org_id")
	}
	if _, err := h.requireOrgMatch(c, orgID); err != nil {
		return err
	}

	linkJSON, err := h.listAllEntityLinksJSON(c.Request().Context(), orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list newrelic entity links")
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"entity_links": linkJSON})
}

// listAllEntityLinksJSON is shared by ListAllEntityLinks and
// buildConfigResponse so the connect/sync responses carry the exact same
// mapping-table shape the dedicated listing endpoint does.
func (h *NewRelicConfigHandler) listAllEntityLinksJSON(ctx context.Context, orgID int64) ([]map[string]interface{}, error) {
	links, err := h.storage.ListAllEntityLinksForOrg(ctx, orgID)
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
		j := entityLinkJSON(el)
		if rn, ok := repoNames[el.RepositoryID]; ok {
			j["repository_name"] = rn.Name
			j["repository_full_name"] = rn.FullName
		}
		linkJSON = append(linkJSON, j)
	}
	return linkJSON, nil
}

// PutEntityLink creates or updates one repository's link to a New
// Relic entity (match_method defaults to "manual" here - the
// tag_match/deploy_match methods are only ever set by the discovery
// sweep in newrelicintegration.runDiscoverySweep).
func (h *NewRelicConfigHandler) PutEntityLink(c echo.Context) error {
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
		EntityGUID string `json:"entity_guid"`
		EntityName string `json:"entity_name"`
		EntityType string `json:"entity_type"`
		Enabled    *bool  `json:"enabled"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.EntityGUID == "" || req.EntityType == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "entity_guid and entity_type are required")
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

	el, err := h.storage.UpsertEntityLink(c.Request().Context(), orgID, repositoryID, req.EntityGUID, req.EntityName, req.EntityType, "manual", enabled)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to save newrelic entity link")
	}

	// A link that has never been backfilled (still 'pending') gets its history pulled
	// automatically - same "just works, no extra click" immediacy as the connect/sync flow -
	// but in the background: marking it 'running' here is a single fast local write, so the
	// request returns immediately (bulk-assigning N repos doesn't mean waiting on N New Relic
	// API round-trips), and the mapping table's existing poll-while-running already picks up
	// the transition to 'done'/'error' a few seconds later with no further action needed.
	if el.BackfillStatus == "pending" {
		runningAt := time.Now()
		if upErr := h.storage.UpdateBackfillStatus(c.Request().Context(), repositoryID, req.EntityGUID, "running", "", &runningAt, nil, el.EventsImported, el.PRsMatched); upErr != nil {
			log.Printf("[WARN] newrelic: failed to mark entity %s running for repo %d: %v", req.EntityGUID, repositoryID, upErr)
		} else {
			el.BackfillStatus = "running"
		}
		guid, db := req.EntityGUID, h.db
		go func() {
			if _, backfillErr := newrelicintegration.BackfillRepo(context.Background(), db, orgID, repositoryID, guid, 90); backfillErr != nil {
				log.Printf("[WARN] newrelic: auto-backfill failed for repo %d entity %s: %v", repositoryID, guid, backfillErr)
			}
		}()
	}
	return c.JSON(http.StatusOK, entityLinkJSON(*el))
}

// DeleteEntityLink un-maps a repository from one New Relic entity.
func (h *NewRelicConfigHandler) DeleteEntityLink(c echo.Context) error {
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
	entityGUID := c.Param("entity_guid")
	if entityGUID == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "entity_guid is required")
	}

	if err := h.storage.DeleteEntityLink(c.Request().Context(), orgID, repositoryID, entityGUID); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to remove newrelic entity link")
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": "ok"})
}

// TriggerBackfill enqueues a one-off historical backfill for one
// repository's linked New Relic entity (owner/super-admin only, keeps
// the HTTP request fast - the actual pull runs on the "repo_sync" queue
// via newrelicintegration.BackfillRepo, same as
// cmd/backfill-newrelic-history).
func (h *NewRelicConfigHandler) TriggerBackfill(c echo.Context) error {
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
	entityGUID := c.Param("entity_guid")
	if entityGUID == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "entity_guid is required")
	}

	var req struct {
		Days int `json:"days"`
	}
	_ = c.Bind(&req)
	if req.Days <= 0 {
		req.Days = 90
	}

	if _, err := h.storage.GetEntityLink(c.Request().Context(), repositoryID, entityGUID); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "repository has no such newrelic entity link")
	}

	if h.jobQueue == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "job queue unavailable")
	}
	if err := h.jobQueue.QueueNewRelicBackfill(c.Request().Context(), jobqueue.NewRelicBackfillJobArgs{
		OrgID:        orgID,
		RepositoryID: repositoryID,
		EntityGUID:   entityGUID,
		Days:         req.Days,
	}); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to enqueue backfill")
	}

	return c.JSON(http.StatusAccepted, map[string]interface{}{
		"status": "queued", "repository_id": repositoryID, "entity_guid": entityGUID, "days": req.Days,
	})
}

// ListSignals returns a paginated read of newrelic_signals for one
// repository, plus the source='newrelic' review_outcomes rows, for the
// "view imported signals" table. Pagination matches
// repositories_pr_routes.go's parsePageParams convention (page/per_page,
// default 20, max 200).
func (h *NewRelicConfigHandler) ListSignals(c echo.Context) error {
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
		`SELECT COUNT(*) FROM newrelic_signals WHERE org_id = $1 AND repository_id = $2`,
		orgID, repositoryID).Scan(&total); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to count newrelic signals")
	}

	rows, err := h.db.QueryContext(ctx, `
		SELECT entity_guid, entity_type, signal_type, file_path, function_name,
		       window_start, window_end, value, event_count, detail_url, updated_at
		FROM newrelic_signals
		WHERE org_id = $1 AND repository_id = $2
		ORDER BY window_start DESC, value DESC
		LIMIT $3 OFFSET $4`,
		orgID, repositoryID, perPage, (page-1)*perPage)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list newrelic signals")
	}
	defer rows.Close()

	type signalRow struct {
		EntityGUID   string      `json:"entity_guid"`
		EntityType   string      `json:"entity_type"`
		SignalType   string      `json:"signal_type"`
		FilePath     *string     `json:"file_path,omitempty"`
		FunctionName *string     `json:"function_name,omitempty"`
		WindowStart  interface{} `json:"window_start"`
		WindowEnd    interface{} `json:"window_end"`
		Value        float64     `json:"value"`
		EventCount   int         `json:"event_count"`
		DetailURL    *string     `json:"detail_url,omitempty"`
		UpdatedAt    interface{} `json:"updated_at"`
	}

	signals := []signalRow{}
	for rows.Next() {
		var sr signalRow
		var filePath, functionName, detailURL sql.NullString
		if err := rows.Scan(&sr.EntityGUID, &sr.EntityType, &sr.SignalType, &filePath, &functionName,
			&sr.WindowStart, &sr.WindowEnd, &sr.Value, &sr.EventCount, &detailURL, &sr.UpdatedAt); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan newrelic signal row")
		}
		if filePath.Valid {
			sr.FilePath = &filePath.String
		}
		if functionName.Valid {
			sr.FunctionName = &functionName.String
		}
		if detailURL.Valid {
			sr.DetailURL = &detailURL.String
		}
		signals = append(signals, sr)
	}

	outcomeRows, err := h.db.QueryContext(ctx, `
		SELECT ro.id, ro.review_id, ro.outcome_type, ro.reason, ro.detail->>'entity_guid', ro.created_at
		FROM review_outcomes ro
		JOIN reviews r ON r.id = ro.review_id
		JOIN pull_requests pr ON pr.id = r.pull_request_id
		WHERE ro.org_id = $1 AND ro.source = 'newrelic' AND pr.repository_id = $2
		ORDER BY ro.created_at DESC
		LIMIT 50`, orgID, repositoryID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list newrelic-sourced outcomes")
	}
	defer outcomeRows.Close()

	type outcomeRow struct {
		ID          int64       `json:"id"`
		ReviewID    int64       `json:"review_id"`
		OutcomeType string      `json:"outcome_type"`
		Reason      string      `json:"reason"`
		EntityGUID  *string     `json:"entity_guid,omitempty"`
		CreatedAt   interface{} `json:"created_at"`
	}
	outcomes := []outcomeRow{}
	for outcomeRows.Next() {
		var o outcomeRow
		var entityGUID sql.NullString
		if err := outcomeRows.Scan(&o.ID, &o.ReviewID, &o.OutcomeType, &o.Reason, &entityGUID, &o.CreatedAt); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan newrelic outcome row")
		}
		if entityGUID.Valid {
			o.EntityGUID = &entityGUID.String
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

// GetNewRelicSignalsReport is the org-level "see it baking into the
// model" transparency view: a 30-day daily count of source='newrelic'
// review_outcomes next to every risk_model_versions training event in
// the same window, mirroring GetSentrySignalsReport exactly.
func (h *NewRelicConfigHandler) GetNewRelicSignalsReport(c echo.Context) error {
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
		WHERE org_id = $1 AND source = 'newrelic' AND created_at >= now() - interval '30 days'
		GROUP BY d
		ORDER BY d`, orgID)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to load newrelic outcome timeline")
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
			return echo.NewHTTPError(http.StatusInternalServerError, "failed to scan newrelic outcome day")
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
