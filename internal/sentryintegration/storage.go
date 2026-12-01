// Package sentryintegration implements the Sentry production-signals
// integration's storage and sync logic: per-org Sentry credentials,
// per-repo project links with backfill state, and the sync loop that pulls
// issues/releases from Sentry and turns them into sentry_file_signals rows
// plus review_outcomes correlations. See docs/sentry-signals plan.
package sentryintegration

import (
	"context"
	"database/sql"
	"time"
)

// Config is a per-org Sentry integration configuration.
type Config struct {
	ID                  int64      `json:"id"`
	OrgID               int64      `json:"org_id"`
	APIToken            string     `json:"api_token,omitempty"`
	SentryOrgSlug       string     `json:"sentry_org_slug"`
	Enabled             bool       `json:"enabled"`
	SyncIntervalMinutes int        `json:"sync_interval_minutes"`
	LookbackDays        int        `json:"lookback_days"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// ProjectLink maps one LiveReview repository to a Sentry project, plus the
// state of its most recent (or in-progress) history backfill.
type ProjectLink struct {
	ID                 int64      `json:"id"`
	OrgID              int64      `json:"org_id"`
	RepositoryID       int64      `json:"repository_id"`
	SentryProjectSlug  string     `json:"sentry_project_slug"`
	Enabled            bool       `json:"enabled"`
	BackfillStatus     string     `json:"backfill_status"`
	BackfillError      *string    `json:"backfill_error,omitempty"`
	BackfillStartedAt  *time.Time `json:"backfill_started_at,omitempty"`
	BackfillFinishedAt *time.Time `json:"backfill_finished_at,omitempty"`
	EventsImported     int        `json:"events_imported"`
	PRsMatched         int        `json:"prs_matched"`
	CreatedAt          time.Time  `json:"created_at"`
}

// Storage provides DB access for the Sentry integration's config and
// project-link tables.
type Storage struct {
	db *sql.DB
}

// NewStorage returns a Storage backed by db.
func NewStorage(db *sql.DB) *Storage {
	return &Storage{db: db}
}

const configColumns = `id, org_id, api_token, sentry_org_slug, enabled, sync_interval_minutes, lookback_days, last_synced_at, created_at, updated_at`

func scanConfig(scan func(dest ...interface{}) error) (*Config, error) {
	cfg := &Config{}
	var lastSyncedAt sql.NullTime
	if err := scan(&cfg.ID, &cfg.OrgID, &cfg.APIToken, &cfg.SentryOrgSlug, &cfg.Enabled,
		&cfg.SyncIntervalMinutes, &cfg.LookbackDays, &lastSyncedAt, &cfg.CreatedAt, &cfg.UpdatedAt); err != nil {
		return nil, err
	}
	if lastSyncedAt.Valid {
		cfg.LastSyncedAt = &lastSyncedAt.Time
	}
	return cfg, nil
}

// GetConfig returns the org's Sentry config, or sql.ErrNoRows if none exists.
func (s *Storage) GetConfig(ctx context.Context, orgID int64) (*Config, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+configColumns+` FROM org_sentry_configs WHERE org_id = $1`, orgID)
	return scanConfig(row.Scan)
}

// UpsertConfig creates or updates the org's Sentry config. Always
// (re)enables the integration, mirroring slackbot.UpsertSlackConfig - a PUT
// to the config endpoint is the "turn it on with these credentials" action.
func (s *Storage) UpsertConfig(ctx context.Context, orgID int64, apiToken, sentryOrgSlug string, lookbackDays int) (*Config, error) {
	if lookbackDays <= 0 {
		lookbackDays = 30
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO org_sentry_configs (org_id, api_token, sentry_org_slug, lookback_days, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, true, NOW(), NOW())
		ON CONFLICT (org_id)
		DO UPDATE SET api_token = $2, sentry_org_slug = $3, lookback_days = $4, enabled = true, updated_at = NOW()
		RETURNING `+configColumns, orgID, apiToken, sentryOrgSlug, lookbackDays)
	return scanConfig(row.Scan)
}

// DeleteConfig soft-disables the org's Sentry config (enabled = false). The
// caller decides whether to also purge sentry_file_signals/review_outcomes
// rows (see the ?purge=true handler path) - this call alone never deletes
// data, only stops future syncs.
func (s *Storage) DeleteConfig(ctx context.Context, orgID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE org_sentry_configs SET enabled = false, updated_at = NOW() WHERE org_id = $1`, orgID)
	return err
}

// GetAllEnabled returns every enabled Sentry config, for the dispatch
// worker's sweep.
func (s *Storage) GetAllEnabled(ctx context.Context) ([]Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+configColumns+` FROM org_sentry_configs WHERE enabled = true ORDER BY org_id`)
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
	_, err := s.db.ExecContext(ctx, `UPDATE org_sentry_configs SET last_synced_at = $2, updated_at = NOW() WHERE org_id = $1`, orgID, t)
	return err
}

const projectLinkColumns = `id, org_id, repository_id, sentry_project_slug, enabled, backfill_status, backfill_error, backfill_started_at, backfill_finished_at, events_imported, prs_matched, created_at`

func scanProjectLink(scan func(dest ...interface{}) error) (*ProjectLink, error) {
	pl := &ProjectLink{}
	var backfillError sql.NullString
	var startedAt, finishedAt sql.NullTime
	if err := scan(&pl.ID, &pl.OrgID, &pl.RepositoryID, &pl.SentryProjectSlug, &pl.Enabled,
		&pl.BackfillStatus, &backfillError, &startedAt, &finishedAt, &pl.EventsImported, &pl.PRsMatched, &pl.CreatedAt); err != nil {
		return nil, err
	}
	if backfillError.Valid {
		pl.BackfillError = &backfillError.String
	}
	if startedAt.Valid {
		pl.BackfillStartedAt = &startedAt.Time
	}
	if finishedAt.Valid {
		pl.BackfillFinishedAt = &finishedAt.Time
	}
	return pl, nil
}

// GetProjectLink returns the project link for one repository, or
// sql.ErrNoRows if the repo isn't linked to a Sentry project.
func (s *Storage) GetProjectLink(ctx context.Context, repositoryID int64) (*ProjectLink, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+projectLinkColumns+` FROM sentry_project_links WHERE repository_id = $1`, repositoryID)
	return scanProjectLink(row.Scan)
}

// ListProjectLinks returns every project link for an org, newest first.
func (s *Storage) ListProjectLinks(ctx context.Context, orgID int64) ([]ProjectLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectLinkColumns+` FROM sentry_project_links WHERE org_id = $1 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []ProjectLink
	for rows.Next() {
		pl, err := scanProjectLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *pl)
	}
	return links, rows.Err()
}

// ListEnabledProjectLinks returns every enabled project link for an org, used
// by the sync loop (disabled links are skipped without touching their
// backfill/event counters).
func (s *Storage) ListEnabledProjectLinks(ctx context.Context, orgID int64) ([]ProjectLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectLinkColumns+` FROM sentry_project_links WHERE org_id = $1 AND enabled = true ORDER BY id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []ProjectLink
	for rows.Next() {
		pl, err := scanProjectLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *pl)
	}
	return links, rows.Err()
}

// UpsertProjectLink creates or updates the Sentry project link for a
// repository (repository_id is UNIQUE: one Sentry project per repo).
func (s *Storage) UpsertProjectLink(ctx context.Context, orgID, repositoryID int64, sentryProjectSlug string, enabled bool) (*ProjectLink, error) {
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO sentry_project_links (org_id, repository_id, sentry_project_slug, enabled, backfill_status, created_at)
		VALUES ($1, $2, $3, $4, 'pending', NOW())
		ON CONFLICT (repository_id)
		DO UPDATE SET sentry_project_slug = $3, enabled = $4
		RETURNING `+projectLinkColumns, orgID, repositoryID, sentryProjectSlug, enabled)
	return scanProjectLink(row.Scan)
}

// DeleteProjectLink removes a repository's Sentry project mapping entirely
// (the "Unmapped" choice) - sentry_project_slug is NOT NULL, so unmapping is
// row deletion, not an update to an empty value.
func (s *Storage) DeleteProjectLink(ctx context.Context, orgID, repositoryID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sentry_project_links WHERE org_id = $1 AND repository_id = $2`, orgID, repositoryID)
	return err
}

// UpdateBackfillStatus records the outcome of a (re)backfill run for one
// repository's project link. errMsg is stored only when status is "error";
// startedAt/finishedAt are each applied only when non-nil, so a caller can
// update just the one it has (e.g. set "running" + startedAt first, then
// "done"/"error" + finishedAt + counters later).
func (s *Storage) UpdateBackfillStatus(ctx context.Context, repositoryID int64, status, errMsg string, startedAt, finishedAt *time.Time, eventsImported, prsMatched int) error {
	var errArg interface{}
	if status == "error" && errMsg != "" {
		errArg = errMsg
	} else {
		errArg = nil
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE sentry_project_links
		SET backfill_status = $2,
		    backfill_error = $3,
		    backfill_started_at = COALESCE($4, backfill_started_at),
		    backfill_finished_at = COALESCE($5, backfill_finished_at),
		    events_imported = $6,
		    prs_matched = $7
		WHERE repository_id = $1`,
		repositoryID, status, errArg, startedAt, finishedAt, eventsImported, prsMatched)
	return err
}
