// Package newrelicintegration implements the New Relic production-
// signals integration's storage and sync logic: per-org New Relic
// credentials, per-repo entity links (one-to-many -- a repo can have
// several linked entities of different types), and the sync loop that
// pulls signals from New Relic and turns them into newrelic_signals rows
// plus review_outcomes correlations. See docs/newrelic-signals plan.
package newrelicintegration

import (
	"context"
	"database/sql"
	"time"
)

// Config is a per-org New Relic integration configuration.
type Config struct {
	ID                  int64      `json:"id"`
	OrgID               int64      `json:"org_id"`
	APIKey              string     `json:"api_key,omitempty"`
	AccountID           string     `json:"account_id"`
	Region              string     `json:"region"`
	Enabled             bool       `json:"enabled"`
	SyncIntervalMinutes int        `json:"sync_interval_minutes"`
	LookbackDays        int        `json:"lookback_days"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// EntityLink maps one LiveReview repository to one New Relic entity
// (a repo may have several links, unlike Sentry's one-project-per-repo
// shape), plus the state of its most recent (or in-progress) backfill.
type EntityLink struct {
	ID                 int64      `json:"id"`
	OrgID              int64      `json:"org_id"`
	RepositoryID       int64      `json:"repository_id"`
	EntityGUID         string     `json:"entity_guid"`
	EntityName         string     `json:"entity_name"`
	EntityType         string     `json:"entity_type"`
	MatchMethod        string     `json:"match_method"`
	Enabled            bool       `json:"enabled"`
	BackfillStatus     string     `json:"backfill_status"`
	BackfillError      *string    `json:"backfill_error,omitempty"`
	BackfillStartedAt  *time.Time `json:"backfill_started_at,omitempty"`
	BackfillFinishedAt *time.Time `json:"backfill_finished_at,omitempty"`
	EventsImported     int        `json:"events_imported"`
	PRsMatched         int        `json:"prs_matched"`
	CreatedAt          time.Time  `json:"created_at"`
}

// Storage provides DB access for the New Relic integration's config and
// entity-link tables.
type Storage struct {
	db *sql.DB
}

// NewStorage returns a Storage backed by db.
func NewStorage(db *sql.DB) *Storage {
	return &Storage{db: db}
}

const configColumns = `id, org_id, api_key, account_id, region, enabled, sync_interval_minutes, lookback_days, last_synced_at, created_at, updated_at`

func scanConfig(scan func(dest ...interface{}) error) (*Config, error) {
	cfg := &Config{}
	var lastSyncedAt sql.NullTime
	if err := scan(&cfg.ID, &cfg.OrgID, &cfg.APIKey, &cfg.AccountID, &cfg.Region, &cfg.Enabled,
		&cfg.SyncIntervalMinutes, &cfg.LookbackDays, &lastSyncedAt, &cfg.CreatedAt, &cfg.UpdatedAt); err != nil {
		return nil, err
	}
	if lastSyncedAt.Valid {
		cfg.LastSyncedAt = &lastSyncedAt.Time
	}
	return cfg, nil
}

// GetConfig returns the org's New Relic config, or sql.ErrNoRows if none
// exists.
func (s *Storage) GetConfig(ctx context.Context, orgID int64) (*Config, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+configColumns+` FROM org_newrelic_configs WHERE org_id = $1`, orgID)
	return scanConfig(row.Scan)
}

// UpsertConfig creates or updates the org's New Relic config. Always
// (re)enables the integration, mirroring sentryintegration.UpsertConfig
// -- a PUT to the config endpoint is the "turn it on with these
// credentials" action.
func (s *Storage) UpsertConfig(ctx context.Context, orgID int64, apiKey, accountID, region string, lookbackDays int) (*Config, error) {
	if lookbackDays <= 0 {
		lookbackDays = 30
	}
	if region == "" {
		region = "US"
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO org_newrelic_configs (org_id, api_key, account_id, region, lookback_days, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, true, NOW(), NOW())
		ON CONFLICT (org_id)
		DO UPDATE SET api_key = $2, account_id = $3, region = $4, lookback_days = $5, enabled = true, updated_at = NOW()
		RETURNING `+configColumns, orgID, apiKey, accountID, region, lookbackDays)
	return scanConfig(row.Scan)
}

// DeleteConfig soft-disables the org's New Relic config (enabled =
// false). The caller decides whether to also purge newrelic_signals/
// review_outcomes rows (see the ?purge=true handler path) -- this call
// alone never deletes data, only stops future syncs.
func (s *Storage) DeleteConfig(ctx context.Context, orgID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE org_newrelic_configs SET enabled = false, updated_at = NOW() WHERE org_id = $1`, orgID)
	return err
}

// GetAllEnabled returns every enabled New Relic config, for the dispatch
// worker's sweep.
func (s *Storage) GetAllEnabled(ctx context.Context) ([]Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+configColumns+` FROM org_newrelic_configs WHERE enabled = true ORDER BY org_id`)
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

// UpdateLastSyncedAt stamps the org's config with the time its most
// recent sync completed.
func (s *Storage) UpdateLastSyncedAt(ctx context.Context, orgID int64, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE org_newrelic_configs SET last_synced_at = $2, updated_at = NOW() WHERE org_id = $1`, orgID, t)
	return err
}

const entityLinkColumns = `id, org_id, repository_id, entity_guid, entity_name, entity_type, match_method, enabled, backfill_status, backfill_error, backfill_started_at, backfill_finished_at, events_imported, prs_matched, created_at`

func scanEntityLink(scan func(dest ...interface{}) error) (*EntityLink, error) {
	el := &EntityLink{}
	var backfillError sql.NullString
	var startedAt, finishedAt sql.NullTime
	if err := scan(&el.ID, &el.OrgID, &el.RepositoryID, &el.EntityGUID, &el.EntityName, &el.EntityType, &el.MatchMethod,
		&el.Enabled, &el.BackfillStatus, &backfillError, &startedAt, &finishedAt, &el.EventsImported, &el.PRsMatched, &el.CreatedAt); err != nil {
		return nil, err
	}
	if backfillError.Valid {
		el.BackfillError = &backfillError.String
	}
	if startedAt.Valid {
		el.BackfillStartedAt = &startedAt.Time
	}
	if finishedAt.Valid {
		el.BackfillFinishedAt = &finishedAt.Time
	}
	return el, nil
}

// ListEntityLinks returns every entity link for one repository, newest
// first -- a repo can have several (one-to-many, unlike Sentry's
// one-project-per-repo link).
func (s *Storage) ListEntityLinks(ctx context.Context, repositoryID int64) ([]EntityLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+entityLinkColumns+` FROM newrelic_entity_links WHERE repository_id = $1 ORDER BY created_at DESC`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []EntityLink
	for rows.Next() {
		el, err := scanEntityLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *el)
	}
	return links, rows.Err()
}

// ListEnabledEntityLinksForOrg returns every enabled entity link across
// the whole org, used by the sync loop's per-org fan-out.
func (s *Storage) ListEnabledEntityLinksForOrg(ctx context.Context, orgID int64) ([]EntityLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+entityLinkColumns+` FROM newrelic_entity_links WHERE org_id = $1 AND enabled = true ORDER BY id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []EntityLink
	for rows.Next() {
		el, err := scanEntityLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *el)
	}
	return links, rows.Err()
}

// ListAllEntityLinksForOrg returns every entity link across the whole
// org, enabled or not - unlike ListEnabledEntityLinksForOrg (which the
// sync loop uses), this is for the Settings page's org-wide mapping
// overview, where a paused/errored link still needs to be visible.
func (s *Storage) ListAllEntityLinksForOrg(ctx context.Context, orgID int64) ([]EntityLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+entityLinkColumns+` FROM newrelic_entity_links WHERE org_id = $1 ORDER BY id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var links []EntityLink
	for rows.Next() {
		el, err := scanEntityLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		links = append(links, *el)
	}
	return links, rows.Err()
}

// GetEntityLink returns one entity link by (repositoryID, entityGUID),
// or sql.ErrNoRows if it doesn't exist.
func (s *Storage) GetEntityLink(ctx context.Context, repositoryID int64, entityGUID string) (*EntityLink, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+entityLinkColumns+` FROM newrelic_entity_links WHERE repository_id = $1 AND entity_guid = $2`, repositoryID, entityGUID)
	return scanEntityLink(row.Scan)
}

// UpsertEntityLink creates or updates one entity link, keyed on
// (repositoryID, entityGUID) -- unlike Sentry's UpsertProjectLink
// (keyed on repositoryID alone), since a repo can have several links.
func (s *Storage) UpsertEntityLink(ctx context.Context, orgID, repositoryID int64, entityGUID, entityName, entityType, matchMethod string, enabled bool) (*EntityLink, error) {
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO newrelic_entity_links (org_id, repository_id, entity_guid, entity_name, entity_type, match_method, enabled, backfill_status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending', NOW())
		ON CONFLICT (repository_id, entity_guid)
		DO UPDATE SET entity_name = $4, entity_type = $5, enabled = $7
		RETURNING `+entityLinkColumns, orgID, repositoryID, entityGUID, entityName, entityType, matchMethod, enabled)
	return scanEntityLink(row.Scan)
}

// DeleteEntityLink removes one repository's entity link entirely (the
// "unlink" choice).
func (s *Storage) DeleteEntityLink(ctx context.Context, orgID, repositoryID int64, entityGUID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM newrelic_entity_links WHERE org_id = $1 AND repository_id = $2 AND entity_guid = $3`, orgID, repositoryID, entityGUID)
	return err
}

// UpdateBackfillStatus records the outcome of a (re)backfill run for one
// entity link. errMsg is stored only when status is "error";
// startedAt/finishedAt are each applied only when non-nil.
func (s *Storage) UpdateBackfillStatus(ctx context.Context, repositoryID int64, entityGUID, status, errMsg string, startedAt, finishedAt *time.Time, eventsImported, prsMatched int) error {
	var errArg interface{}
	if status == "error" && errMsg != "" {
		errArg = errMsg
	} else {
		errArg = nil
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE newrelic_entity_links
		SET backfill_status = $3,
		    backfill_error = $4,
		    backfill_started_at = COALESCE($5, backfill_started_at),
		    backfill_finished_at = COALESCE($6, backfill_finished_at),
		    events_imported = $7,
		    prs_matched = $8
		WHERE repository_id = $1 AND entity_guid = $2`,
		repositoryID, entityGUID, status, errArg, startedAt, finishedAt, eventsImported, prsMatched)
	return err
}
