// Package datadogintegration implements the Datadog production-signals
// integration's storage and sync logic: per-org Datadog credentials,
// per-repo service links (one repository usually owns several Datadog
// services), and the sync loop that pulls signals and turns them into
// datadog_signals rows (each carrying an explicit correlation_level) plus
// review_outcomes correlations. Mirrors internal/newrelicintegration's
// architecture, but models Datadog's service-first shape rather than New
// Relic's entity GUIDs.
package datadogintegration

import (
	"context"
	"database/sql"
	"time"
)

// Config is a per-org Datadog integration configuration.
type Config struct {
	ID                  int64      `json:"id"`
	OrgID               int64      `json:"org_id"`
	APIKey              string     `json:"api_key,omitempty"`
	AppKey              string     `json:"app_key,omitempty"`
	Site                string     `json:"site"`
	Enabled             bool       `json:"enabled"`
	SyncIntervalMinutes int        `json:"sync_interval_minutes"`
	LookbackDays        int        `json:"lookback_days"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// ServiceLink maps one LiveReview repository to one Datadog service
// (a repo may have several links), plus the state of its most recent (or
// in-progress) backfill.
type ServiceLink struct {
	ID                 int64      `json:"id"`
	OrgID              int64      `json:"org_id"`
	RepositoryID       int64      `json:"repository_id"`
	ServiceName        string     `json:"service_name"`
	Environment        string     `json:"environment"`
	MatchMethod        string     `json:"match_method"`
	Enabled            bool       `json:"enabled"`
	BackfillStatus     string     `json:"backfill_status"`
	BackfillError      *string    `json:"backfill_error,omitempty"`
	BackfillStartedAt  *time.Time `json:"backfill_started_at,omitempty"`
	BackfillFinishedAt *time.Time `json:"backfill_finished_at,omitempty"`
	EventsImported     int        `json:"events_imported"`
	PRsMatched         int        `json:"prs_matched"`
	BackfillProgress   int        `json:"backfill_progress"`
	BackfillStage      string     `json:"backfill_stage,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

// Storage provides DB access for the Datadog integration's config and
// service-link tables.
type Storage struct {
	db *sql.DB
}

// NewStorage returns a Storage backed by db.
func NewStorage(db *sql.DB) *Storage {
	return &Storage{db: db}
}

const configColumns = `id, org_id, api_key, app_key, site, enabled, sync_interval_minutes, lookback_days, last_synced_at, created_at, updated_at`

func scanConfig(scan func(dest ...interface{}) error) (*Config, error) {
	cfg := &Config{}
	var lastSyncedAt sql.NullTime
	if err := scan(&cfg.ID, &cfg.OrgID, &cfg.APIKey, &cfg.AppKey, &cfg.Site, &cfg.Enabled,
		&cfg.SyncIntervalMinutes, &cfg.LookbackDays, &lastSyncedAt, &cfg.CreatedAt, &cfg.UpdatedAt); err != nil {
		return nil, err
	}
	if lastSyncedAt.Valid {
		cfg.LastSyncedAt = &lastSyncedAt.Time
	}
	return cfg, nil
}

// GetConfig returns the org's Datadog config, or sql.ErrNoRows.
func (s *Storage) GetConfig(ctx context.Context, orgID int64) (*Config, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+configColumns+` FROM org_datadog_configs WHERE org_id = $1`, orgID)
	return scanConfig(row.Scan)
}

// UpsertConfig creates or updates the org's Datadog config. Always
// (re)enables the integration, matching the New Relic/Sentry convention
// that a PUT is the "turn it on with these credentials" action.
func (s *Storage) UpsertConfig(ctx context.Context, orgID int64, apiKey, appKey, site string, lookbackDays int) (*Config, error) {
	if lookbackDays <= 0 {
		lookbackDays = 30
	}
	if site == "" {
		site = "datadoghq.com"
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO org_datadog_configs (org_id, api_key, app_key, site, lookback_days, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, true, NOW(), NOW())
		ON CONFLICT (org_id)
		DO UPDATE SET api_key = $2, app_key = $3, site = $4, lookback_days = $5, enabled = true, updated_at = NOW()
		RETURNING `+configColumns, orgID, apiKey, appKey, site, lookbackDays)
	return scanConfig(row.Scan)
}

// DeleteConfig soft-disables the org's Datadog config (enabled = false).
// The caller decides whether to purge rows (see the ?purge=true handler
// path).
func (s *Storage) DeleteConfig(ctx context.Context, orgID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE org_datadog_configs SET enabled = false, updated_at = NOW() WHERE org_id = $1`, orgID)
	return err
}

// GetAllEnabled returns every enabled Datadog config, for the dispatch
// worker's sweep.
func (s *Storage) GetAllEnabled(ctx context.Context) ([]Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+configColumns+` FROM org_datadog_configs WHERE enabled = true ORDER BY org_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var configs []Config
	for rows.Next() {
		cfg, err := scanConfig(rows.Scan)
		if err != nil {
			return nil, err
		}
		configs = append(configs, *cfg)
	}
	return configs, rows.Err()
}

// UpdateLastSyncedAt stamps the org's config with the time its most recent
// sync completed.
func (s *Storage) UpdateLastSyncedAt(ctx context.Context, orgID int64, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE org_datadog_configs SET last_synced_at = $2, updated_at = NOW() WHERE org_id = $1`, orgID, t)
	return err
}

const serviceLinkColumns = `id, org_id, repository_id, service_name, environment, match_method, enabled, backfill_status, backfill_error, backfill_started_at, backfill_finished_at, events_imported, prs_matched, backfill_progress, backfill_stage, created_at`

func scanServiceLink(scan func(dest ...interface{}) error) (*ServiceLink, error) {
	el := &ServiceLink{}
	var backfillError sql.NullString
	var backfillStage sql.NullString
	var startedAt, finishedAt sql.NullTime
	if err := scan(&el.ID, &el.OrgID, &el.RepositoryID, &el.ServiceName, &el.Environment, &el.MatchMethod,
		&el.Enabled, &el.BackfillStatus, &backfillError, &startedAt, &finishedAt, &el.EventsImported, &el.PRsMatched,
		&el.BackfillProgress, &backfillStage, &el.CreatedAt); err != nil {
		return nil, err
	}
	if backfillError.Valid {
		el.BackfillError = &backfillError.String
	}
	if backfillStage.Valid {
		el.BackfillStage = backfillStage.String
	}
	if startedAt.Valid {
		el.BackfillStartedAt = &startedAt.Time
	}
	if finishedAt.Valid {
		el.BackfillFinishedAt = &finishedAt.Time
	}
	return el, nil
}

// ListServiceLinks returns every service link for one repository.
func (s *Storage) ListServiceLinks(ctx context.Context, repositoryID int64) ([]ServiceLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+serviceLinkColumns+` FROM datadog_service_links WHERE repository_id = $1 ORDER BY created_at DESC`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []ServiceLink
	for rows.Next() {
		el, err := scanServiceLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *el)
	}
	return links, rows.Err()
}

// ListEnabledServiceLinksForOrg returns every enabled service link across
// the org, used by the sync loop's fan-out.
func (s *Storage) ListEnabledServiceLinksForOrg(ctx context.Context, orgID int64) ([]ServiceLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+serviceLinkColumns+` FROM datadog_service_links WHERE org_id = $1 AND enabled = true ORDER BY id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []ServiceLink
	for rows.Next() {
		el, err := scanServiceLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *el)
	}
	return links, rows.Err()
}

// ListAllServiceLinksForOrg returns every service link across the org,
// enabled or not, for the Settings page's org-wide mapping overview.
func (s *Storage) ListAllServiceLinksForOrg(ctx context.Context, orgID int64) ([]ServiceLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+serviceLinkColumns+` FROM datadog_service_links WHERE org_id = $1 ORDER BY id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []ServiceLink
	for rows.Next() {
		el, err := scanServiceLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *el)
	}
	return links, rows.Err()
}

// GetServiceLink returns one link by (repositoryID, serviceName,
// environment), or sql.ErrNoRows.
func (s *Storage) GetServiceLink(ctx context.Context, repositoryID int64, serviceName, environment string) (*ServiceLink, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+serviceLinkColumns+` FROM datadog_service_links WHERE repository_id = $1 AND service_name = $2 AND environment = $3`, repositoryID, serviceName, environment)
	return scanServiceLink(row.Scan)
}

// UpsertServiceLink creates or updates one service link, keyed on
// (repositoryID, serviceName, environment).
func (s *Storage) UpsertServiceLink(ctx context.Context, orgID, repositoryID int64, serviceName, environment, matchMethod string, enabled bool) (*ServiceLink, error) {
	if environment == "" {
		environment = "prod"
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO datadog_service_links (org_id, repository_id, service_name, environment, match_method, enabled, backfill_status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', NOW())
		ON CONFLICT (repository_id, service_name, environment)
		DO UPDATE SET enabled = $6
		RETURNING `+serviceLinkColumns, orgID, repositoryID, serviceName, environment, matchMethod, enabled)
	return scanServiceLink(row.Scan)
}

// DeleteServiceLink removes one repository's service link entirely.
func (s *Storage) DeleteServiceLink(ctx context.Context, orgID, repositoryID int64, serviceName, environment string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM datadog_service_links WHERE org_id = $1 AND repository_id = $2 AND service_name = $3 AND environment = $4`, orgID, repositoryID, serviceName, environment)
	return err
}

// UpdateBackfillStatus records the lifecycle state of a (re)backfill run for
// one service link. Progress/stage are derived from the status for the
// terminal states; running progress is written separately by
// UpdateBackfillProgress as the pull walks its categories.
func (s *Storage) UpdateBackfillStatus(ctx context.Context, repositoryID int64, serviceName, environment, status, errMsg string, startedAt, finishedAt *time.Time, eventsImported, prsMatched int) error {
	var errArg interface{}
	if status == "error" && errMsg != "" {
		errArg = errMsg
	} else {
		errArg = nil
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE datadog_service_links
		SET backfill_status = $4,
		    backfill_error = $5,
		    backfill_started_at = COALESCE($6, backfill_started_at),
		    backfill_finished_at = COALESCE($7, backfill_finished_at),
		    events_imported = $8,
		    prs_matched = $9,
		    backfill_progress = CASE
		        WHEN $4 = 'done' THEN 100
		        WHEN $4 = 'pending' THEN 0
		        ELSE backfill_progress
		    END,
		    backfill_stage = CASE
		        WHEN $4 = 'done' THEN 'done'
		        WHEN $4 = 'error' THEN 'failed'
		        WHEN $4 = 'pending' THEN NULL
		        ELSE backfill_stage
		    END
		WHERE repository_id = $1 AND service_name = $2 AND environment = $3`,
		repositoryID, serviceName, environment, status, errArg, startedAt, finishedAt, eventsImported, prsMatched)
	return err
}

// UpdateBackfillCounters updates only the imported-signal/PR counters. SyncOrg
// used to call UpdateBackfillStatus with the link's cached status; when a
// concurrent sync held a stale "running" snapshot it wrote that back after the
// backfill had already finished, leaving rows stuck on "Importing..." forever.
// Counters and lifecycle are intentionally separate writes now.
func (s *Storage) UpdateBackfillCounters(ctx context.Context, repositoryID int64, serviceName, environment string, eventsImported, prsMatched int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE datadog_service_links
		SET events_imported = $4,
		    prs_matched = $5
		WHERE repository_id = $1 AND service_name = $2 AND environment = $3`,
		repositoryID, serviceName, environment, eventsImported, prsMatched)
	return err
}

// UpdateBackfillProgress records coarse progress (0..100) and the current
// stage while a backfill is running, so the UI can show a bar/ETF instead of
// an indefinite spinner.
func (s *Storage) UpdateBackfillProgress(ctx context.Context, repositoryID int64, serviceName, environment string, progress int, stage string) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE datadog_service_links
		SET backfill_progress = $4,
		    backfill_stage = NULLIF($5, '')
		WHERE repository_id = $1 AND service_name = $2 AND environment = $3`,
		repositoryID, serviceName, environment, progress, stage)
	return err
}
