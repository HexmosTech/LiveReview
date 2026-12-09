package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/api/auth"
	"github.com/livereview/internal/auditlog"
	"github.com/livereview/internal/securitystandards"
)

// requireSessionOwner enforces: org owner (or super admin) + JWT session
// (API keys are rejected for compliance-relevant configuration changes).
// ok=false means a response has already been written.
func requireSessionOwner(c echo.Context) (*auth.PermissionContext, bool, error) {
	pc := auth.MustGetPermissionContext(c)
	if method, _ := c.Get(authMethodContextKey).(string); method != authMethodSession {
		return nil, false, requireSession(c)
	}
	if err := pc.RequireOrgOwner(); err != nil {
		return nil, false, JSONErrorWithEnvelope(c, http.StatusForbidden, err.Error())
	}
	return pc, true, nil
}

// GetSecurityStandards returns every active standard with its effective state
// for the caller's org, and for ?repository_id= when given.
// GET /api/v1/security-standards
func (s *Server) GetSecurityStandards(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "org context required")
	}
	ctx := c.Request().Context()

	var repoID int64
	if v := c.QueryParam("repository_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid repository_id")
		}
		if !s.repositoryInOrg(c, orgID, id) {
			return JSONErrorWithEnvelope(c, http.StatusNotFound, "repository not found")
		}
		repoID = id
	}

	orgView, err := securitystandards.ResolveEffective(ctx, s.db, orgID, 0)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to resolve standards")
	}
	resp := map[string]interface{}{"org": orgView}
	if repoID > 0 {
		repoView, err := securitystandards.ResolveEffective(ctx, s.db, orgID, repoID)
		if err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to resolve standards")
		}
		resp["repository"] = repoView
	}
	return JSONWithEnvelope(c, http.StatusOK, resp)
}

func (s *Server) repositoryInOrg(c echo.Context, orgID, repoID int64) bool {
	var one int
	err := s.db.QueryRowContext(c.Request().Context(),
		`SELECT 1 FROM repositories WHERE id = $1 AND org_id = $2`, repoID, orgID).Scan(&one)
	return err == nil
}

type orgStandardToggle struct {
	StandardID int64 `json:"standard_id"`
	Enabled    bool  `json:"enabled"`
}

// PutOrgSecurityStandards sets org-level toggles.
// PUT /api/v1/security-standards/org   body: {"standards":[{"standard_id":1,"enabled":true}]}
func (s *Server) PutOrgSecurityStandards(c echo.Context) error {
	pc, ok, err := requireSessionOwner(c)
	if !ok {
		return err
	}
	orgID := pc.GetOrgID()

	var body struct {
		Standards []orgStandardToggle `json:"standards"`
	}
	if err := c.Bind(&body); err != nil || len(body.Standards) == 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "standards required")
	}

	tx, err := s.db.BeginTx(c.Request().Context(), nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to start transaction")
	}
	defer tx.Rollback()

	for _, t := range body.Standards {
		res, err := tx.ExecContext(c.Request().Context(), `
			INSERT INTO org_security_standards (org_id, standard_id, enabled, updated_by, updated_at)
			SELECT $1, st.id, $3, $4, now() FROM security_standards st WHERE st.id = $2 AND st.is_active
			ON CONFLICT (org_id, standard_id)
			DO UPDATE SET enabled = EXCLUDED.enabled, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			orgID, t.StandardID, t.Enabled, pc.GetUserID())
		if err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to save")
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return JSONErrorWithEnvelope(c, http.StatusBadRequest, "unknown standard_id "+strconv.FormatInt(t.StandardID, 10))
		}
	}

	if s.auditRecorder != nil {
		if err := s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			OrgID:        orgID,
			Action:       auditlog.ActionSettingsSecurityStandards,
			Category:     auditlog.CategorySettings,
			ResourceType: "setting",
			ResourceID:   "security_standards",
			Outcome:      auditlog.OutcomeSuccess,
			Severity:     auditlog.SeverityWarning,
			Details:      auditlog.Details("scope", "org", "changes", len(body.Standards)),
		}); err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to record audit event")
		}
	}
	if err := tx.Commit(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to save")
	}
	return s.GetSecurityStandards(c)
}

type repoStandardOverride struct {
	StandardID int64  `json:"standard_id"`
	Mode       string `json:"mode"`
}

// PutRepoSecurityStandards sets repository overrides (inherit|enabled|disabled).
// PUT /api/v1/security-standards/repositories/:repo_id
func (s *Server) PutRepoSecurityStandards(c echo.Context) error {
	pc, ok, err := requireSessionOwner(c)
	if !ok {
		return err
	}
	orgID := pc.GetOrgID()
	repoID, perr := strconv.ParseInt(c.Param("repo_id"), 10, 64)
	if perr != nil || repoID <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid repository id")
	}
	if !s.repositoryInOrg(c, orgID, repoID) {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "repository not found")
	}

	var body struct {
		Standards []repoStandardOverride `json:"standards"`
	}
	if err := c.Bind(&body); err != nil || len(body.Standards) == 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "standards required")
	}
	for _, o := range body.Standards {
		switch o.Mode {
		case securitystandards.ModeInherit, securitystandards.ModeEnabled, securitystandards.ModeDisabled:
		default:
			return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid mode")
		}
	}

	tx, err := s.db.BeginTx(c.Request().Context(), nil)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to start transaction")
	}
	defer tx.Rollback()

	for _, o := range body.Standards {
		res, err := tx.ExecContext(c.Request().Context(), `
			INSERT INTO repo_security_standards (org_id, repository_id, standard_id, mode, updated_by, updated_at)
			SELECT $1, $2, st.id, $4, $5, now() FROM security_standards st WHERE st.id = $3 AND st.is_active
			ON CONFLICT (repository_id, standard_id)
			DO UPDATE SET mode = EXCLUDED.mode, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			orgID, repoID, o.StandardID, o.Mode, pc.GetUserID())
		if err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to save")
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return JSONErrorWithEnvelope(c, http.StatusBadRequest, "unknown standard_id "+strconv.FormatInt(o.StandardID, 10))
		}
	}

	if s.auditRecorder != nil {
		if err := s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			OrgID:        orgID,
			Action:       auditlog.ActionRepoSecurityStandards,
			Category:     auditlog.CategoryRepository,
			ResourceType: "repository",
			ResourceID:   strconv.FormatInt(repoID, 10),
			Outcome:      auditlog.OutcomeSuccess,
			Severity:     auditlog.SeverityWarning,
			Details:      auditlog.Details("changes", len(body.Standards)),
		}); err != nil {
			return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to record audit event")
		}
	}
	if err := tx.Commit(); err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to save")
	}
	c.QueryParams().Set("repository_id", strconv.FormatInt(repoID, 10))
	return s.GetSecurityStandards(c)
}

// GetInstanceSecurityStandardsDefault returns the instance default.
// GET /api/v1/admin/settings/security-standards
func (s *Server) GetInstanceSecurityStandardsDefault(c echo.Context) error {
	var raw []byte
	err := s.db.QueryRowContext(c.Request().Context(),
		`SELECT data FROM system_settings WHERE name = $1`, securitystandards.DefaultSettingsRowName).Scan(&raw)
	if err == sql.ErrNoRows {
		return c.JSON(http.StatusOK, securitystandards.InstanceDefault{EnabledSlugs: []string{}})
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to load"})
	}
	var def securitystandards.InstanceDefault
	if err := json.Unmarshal(raw, &def); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to parse"})
	}
	return c.JSON(http.StatusOK, def)
}

// PutInstanceSecurityStandardsDefault saves the instance default (the "global"
// layer). Slugs are validated against the catalog.
// PUT /api/v1/admin/settings/security-standards   body: {"enabled_slugs":["owasp-top10-2025"]}
func (s *Server) PutInstanceSecurityStandardsDefault(c echo.Context) error {
	if method, _ := c.Get(authMethodContextKey).(string); method != authMethodSession {
		return requireSession(c)
	}
	var def securitystandards.InstanceDefault
	if err := c.Bind(&def); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if def.EnabledSlugs == nil {
		def.EnabledSlugs = []string{}
	}
	ctx := c.Request().Context()
	for _, slug := range def.EnabledSlugs {
		var one int
		if err := s.db.QueryRowContext(ctx,
			`SELECT 1 FROM security_standards WHERE slug = $1 AND is_active`, slug).Scan(&one); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "unknown standard: " + slug})
		}
	}
	data, _ := json.Marshal(def)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to save"})
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO system_settings (name, data, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (name) DO UPDATE SET data = EXCLUDED.data, updated_at = now()`,
		securitystandards.DefaultSettingsRowName, data); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to save"})
	}
	if s.auditRecorder != nil {
		if err := s.auditRecorder.RecordTxEcho(c, tx, auditlog.Event{
			Action:       auditlog.ActionSettingsSecurityStandards,
			Category:     auditlog.CategorySettings,
			ResourceType: "setting",
			ResourceID:   "security_standards_default",
			Outcome:      auditlog.OutcomeSuccess,
			Severity:     auditlog.SeverityWarning,
			Details:      auditlog.Details("scope", "instance", "enabled", len(def.EnabledSlugs)),
		}); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to record audit event"})
		}
	}
	if err := tx.Commit(); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to save"})
	}
	return c.JSON(http.StatusOK, def)
}

// GetSecurityStandardsStats returns per-standard catalog stats and this org's usage.
func (s *Server) GetSecurityStandardsStats(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "org context required")
	}
	stats, err := securitystandards.LoadStats(c.Request().Context(), s.db, orgID)
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load stats")
	}
	list := make([]securitystandards.StandardStats, 0, len(stats))
	for _, st := range stats {
		list = append(list, st)
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"stats": list})
}

// InspectSecurityStandard returns every control and CWE mapping of one standard.
func (s *Server) InspectSecurityStandard(c echo.Context) error {
	orgID, ok := auth.GetOrgIDFromContext(c)
	if !ok {
		return JSONErrorWithEnvelope(c, http.StatusUnauthorized, "org context required")
	}
	id, err := strconv.ParseInt(c.Param("standard_id"), 10, 64)
	if err != nil || id <= 0 {
		return JSONErrorWithEnvelope(c, http.StatusBadRequest, "invalid standard id")
	}
	insp, err := securitystandards.InspectStandard(c.Request().Context(), s.db, orgID, id)
	if errors.Is(err, securitystandards.ErrStandardNotFound) {
		return JSONErrorWithEnvelope(c, http.StatusNotFound, "standard not found")
	}
	if err != nil {
		return JSONErrorWithEnvelope(c, http.StatusInternalServerError, "failed to load standard")
	}
	return JSONWithEnvelope(c, http.StatusOK, map[string]interface{}{"inspection": insp})
}
