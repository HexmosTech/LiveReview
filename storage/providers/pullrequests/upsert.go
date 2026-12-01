// Package pullrequests provides the single, shared upsert path for the
// repositories and pull_requests tables, used identically by the webhook-driven
// sync path and the periodic-reconciliation poll path so the two can never
// disagree on how a repo/PR row gets written.
package pullrequests

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/livereview/internal/providers"
)

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// RepositoryUpsert is the input to UpsertRepository / EnsureRepositoryStub.
type RepositoryUpsert struct {
	OrgID          int64
	ConnectorID    int64
	Provider       string
	ProviderRepoID string
	FullName       string
	Name           string
	WebURL         string
	CloneURL       string
	SSHURL         string
	DefaultBranch  string
	IsPrivate      bool
	Description    string
}

// ProviderMismatchError is returned when a repository's provider is incompatible with its connector.
type ProviderMismatchError struct {
	RepoFullName string
	RepoProvider string
	ConnectorID  int64
	ConnProvider string
}

func (e *ProviderMismatchError) Error() string {
	return fmt.Sprintf("repository provider %q is incompatible with connector %d provider %q (repo: %s)",
		e.RepoProvider, e.ConnectorID, e.ConnProvider, e.RepoFullName)
}

func (s *Store) validateConnectorProvider(r RepositoryUpsert) error {
	if r.ConnectorID <= 0 {
		return nil
	}
	var connProvider string
	err := s.db.QueryRow(`SELECT provider FROM integration_tokens WHERE id = $1`, r.ConnectorID).Scan(&connProvider)
	if err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("connector %d not found: %w", r.ConnectorID, err)
		}
		return fmt.Errorf("failed to query connector %d for provider validation: %w", r.ConnectorID, err)
	}
	if connProvider != "" && !providers.IsProviderCompatible(r.Provider, connProvider) {
		return &ProviderMismatchError{
			RepoFullName: r.FullName,
			RepoProvider: r.Provider,
			ConnectorID:  r.ConnectorID,
			ConnProvider: connProvider,
		}
	}
	return nil
}

// UpsertRepository inserts or updates a repositories row keyed by
// (connector_id, provider_repo_id). Discovery snapshots are always a full,
// self-consistent picture, so no staleness guard is needed here (unlike
// UpsertPullRequest).
func (s *Store) UpsertRepository(r RepositoryUpsert) (int64, error) {
	if err := s.validateConnectorProvider(r); err != nil {
		return 0, err
	}

	const q = `
		INSERT INTO repositories (
			org_id, connector_id, provider, provider_repo_id, full_name, name,
			web_url, clone_url, ssh_url, default_branch, is_private, description,
			last_synced_at, last_sync_status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12, now(), 'ok')
		ON CONFLICT (connector_id, provider_repo_id) DO UPDATE SET
			full_name = EXCLUDED.full_name,
			name = EXCLUDED.name,
			web_url = EXCLUDED.web_url,
			clone_url = EXCLUDED.clone_url,
			ssh_url = EXCLUDED.ssh_url,
			default_branch = EXCLUDED.default_branch,
			is_private = EXCLUDED.is_private,
			description = EXCLUDED.description,
			last_synced_at = now(),
			last_sync_status = 'ok',
			updated_at = now()
		RETURNING id
	`
	var id int64
	err := s.db.QueryRow(q, r.OrgID, r.ConnectorID, r.Provider, r.ProviderRepoID, r.FullName, r.Name,
		r.WebURL, r.CloneURL, r.SSHURL, r.DefaultBranch, r.IsPrivate, r.Description).Scan(&id)
	return id, err
}

// EnsureRepositoryStub inserts a minimal repositories row (last_sync_status =
// 'pending') from webhook payload fields if one doesn't already exist for
// (connector_id, provider_repo_id). Used when a PR/MR webhook arrives before
// the connector's discovery/backfill sync has created the repositories row;
// the later backfill's UpsertRepository call fills in the rest. It never
// overwrites an existing row.
func (s *Store) EnsureRepositoryStub(r RepositoryUpsert) (int64, error) {
	if err := s.validateConnectorProvider(r); err != nil {
		return 0, err
	}

	const q = `
		INSERT INTO repositories (
			org_id, connector_id, provider, provider_repo_id, full_name, name, web_url, last_sync_status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'pending')
		ON CONFLICT (connector_id, provider_repo_id) DO UPDATE SET id = repositories.id
		RETURNING id
	`
	var id int64
	err := s.db.QueryRow(q, r.OrgID, r.ConnectorID, r.Provider, r.ProviderRepoID, r.FullName, r.Name, r.WebURL).Scan(&id)
	return id, err
}

// PullRequestUpsert is the input to UpsertPullRequest.
type PullRequestUpsert struct {
	RepositoryID      int64
	OrgID             int64
	Provider          string
	ProviderPRID      string
	Number            int
	Title             string
	Description       string
	State             string // "open" | "closed" | "merged" - already normalized via internal/prsync
	AuthorID          string
	AuthorUsername    string
	AuthorName        string
	AuthorAvatarURL   string
	SourceBranch      string
	TargetBranch      string
	WebURL            string
	ProviderCreatedAt time.Time
	ProviderUpdatedAt time.Time
	LastSyncedSource  string // "webhook" | "poll" | "backfill"
	Metadata          map[string]interface{}
	// Authoritative applies the write even when ProviderUpdatedAt isn't newer than the stored one. For listings
	// from a provider with no "last updated" date on a PR (Azure DevOps), where ProviderUpdatedAt is only the
	// created/closed date and can't order writes. The stored provider_updated_at never moves backwards.
	Authoritative bool
}

// UpsertPullRequest inserts or updates a pull_requests row keyed by
// (repository_id, provider_pr_id). On conflict, the write is only applied if
// the incoming provider_updated_at is at least as new as what's already
// stored, so a stale/delayed webhook delivery can never clobber newer state
// already recorded by a faster delivery or a poll. Postgres's ON CONFLICT
// takes the necessary row lock atomically, so no explicit locking is needed.
func (s *Store) UpsertPullRequest(pr PullRequestUpsert) (int64, error) {
	metadata := pr.Metadata
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return 0, err
	}

	var providerCreatedAt, providerUpdatedAt interface{}
	if !pr.ProviderCreatedAt.IsZero() {
		providerCreatedAt = pr.ProviderCreatedAt
	}
	if !pr.ProviderUpdatedAt.IsZero() {
		providerUpdatedAt = pr.ProviderUpdatedAt
	}

	lastSyncedSource := pr.LastSyncedSource
	if lastSyncedSource == "" {
		lastSyncedSource = "poll"
	}

	const q = `
		INSERT INTO pull_requests (
			repository_id, org_id, provider, provider_pr_id, number, title, description, state,
			author_id, author_username, author_name, author_avatar_url,
			source_branch, target_branch, web_url,
			provider_created_at, provider_updated_at, last_synced_at, last_synced_source, metadata
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17, now(), $18, $19)
		ON CONFLICT (repository_id, provider_pr_id) DO UPDATE SET
			title = EXCLUDED.title,
			description = EXCLUDED.description,
			state = EXCLUDED.state,
			author_id = EXCLUDED.author_id,
			author_username = EXCLUDED.author_username,
			author_name = EXCLUDED.author_name,
			author_avatar_url = EXCLUDED.author_avatar_url,
			source_branch = EXCLUDED.source_branch,
			target_branch = EXCLUDED.target_branch,
			web_url = EXCLUDED.web_url,
			provider_updated_at = GREATEST(pull_requests.provider_updated_at, EXCLUDED.provider_updated_at),
			last_synced_at = now(),
			last_synced_source = EXCLUDED.last_synced_source,
			metadata = EXCLUDED.metadata,
			updated_at = now()
		WHERE pull_requests.provider_updated_at IS NULL
		   OR EXCLUDED.provider_updated_at >= pull_requests.provider_updated_at
		   OR $20
		RETURNING id
	`
	var id int64
	err = s.db.QueryRow(q,
		pr.RepositoryID, pr.OrgID, pr.Provider, pr.ProviderPRID, pr.Number, pr.Title, pr.Description, pr.State,
		pr.AuthorID, pr.AuthorUsername, pr.AuthorName, pr.AuthorAvatarURL,
		pr.SourceBranch, pr.TargetBranch, pr.WebURL,
		providerCreatedAt, providerUpdatedAt, lastSyncedSource, metadataJSON, pr.Authoritative,
	).Scan(&id)

	if err == sql.ErrNoRows {
		// The WHERE guard rejected this write because the stored row already has
		// a provider_updated_at at least as new as this one - a stale/delayed
		// delivery, not an error. The existing row is authoritative; look up its
		// id so callers (e.g. the webhook handler resolving a repositories stub)
		// can still proceed.
		return s.getExistingPullRequestID(pr.RepositoryID, pr.ProviderPRID)
	}
	return id, err
}

func (s *Store) getExistingPullRequestID(repositoryID int64, providerPRID string) (int64, error) {
	var id int64
	err := s.db.QueryRow(
		`SELECT id FROM pull_requests WHERE repository_id = $1 AND provider_pr_id = $2`,
		repositoryID, providerPRID,
	).Scan(&id)
	return id, err
}

// DeleteRepositoryByProviderID removes a connector's repository row (and, via cascade, its pull requests) when
// the provider reports the repository is no longer accessible - e.g. removed from a GitHub App installation.
func (s *Store) DeleteRepositoryByProviderID(connectorID int64, providerRepoID string) error {
	_, err := s.db.Exec(`DELETE FROM repositories WHERE connector_id = $1 AND provider_repo_id = $2`, connectorID, providerRepoID)
	return err
}

// DeleteRepositoriesByConnectorExcept removes the connector's repositories whose provider id isn't in keep (a
// user-scoped GitHub App connector whose user lost access to some).
func (s *Store) DeleteRepositoriesByConnectorExcept(connectorID int64, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	_, err := s.db.Exec(`DELETE FROM repositories WHERE connector_id = $1 AND NOT (provider_repo_id = ANY($2))`, connectorID, pq.Array(keep))
	return err
}

// SiblingPullRequestForUser finds the same pull request (same provider host and provider PR id) as prID in another
// org the user belongs to, for links that carry one org's pull_requests id while orgs share a GitHub App
// installation. It only finds PRs the user's org already synced, so it grants no new access. sql.ErrNoRows when none.
func (s *Store) SiblingPullRequestForUser(prID, userID int64) (orgID, siblingID int64, err error) {
	err = s.db.QueryRow(`
		SELECT sib.org_id, sib.id
		FROM pull_requests pr
		JOIN repositories r ON r.id = pr.repository_id
		JOIN integration_tokens t ON t.id = r.connector_id
		JOIN pull_requests sib ON sib.provider = pr.provider AND sib.provider_pr_id = pr.provider_pr_id AND sib.id <> pr.id
		JOIN repositories sr ON sr.id = sib.repository_id
		JOIN integration_tokens st ON st.id = sr.connector_id AND st.provider_url = t.provider_url
		WHERE pr.id = $1
		  AND EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = $2 AND ur.org_id = sib.org_id)
		ORDER BY sib.id
		LIMIT 1
	`, prID, userID).Scan(&orgID, &siblingID)
	return orgID, siblingID, err
}

// AvailableConnector is a GitHub App connector an org could connect to reach a pull request (see
// AvailableConnectorForPullRequest).
type AvailableConnector struct {
	OrgID        int64
	ConnectorID  int64
	AccountLogin string
	// CanConnect is true when the user is an owner (or super admin) of that org; only they can connect.
	CanConnect bool
}

// AvailableConnectorForPullRequest finds, in an org the user belongs to, a GitHub App connector that is available
// but not connected (disconnected, or offered because another org uses the installation) for the same installation
// as prID's repository, and that covers that repository (a user-scoped one only covers its allowed list). It's for
// PR links that name another org's copy of the PR while the user's org hasn't connected the installation yet; it
// only points at the user's own org, so it grants no new access. sql.ErrNoRows when none.
func (s *Store) AvailableConnectorForPullRequest(prID, userID int64) (AvailableConnector, error) {
	var a AvailableConnector
	err := s.db.QueryRow(`
		SELECT st.org_id, st.id, COALESCE(st.metadata->>'account_login', ''),
		       EXISTS (
				SELECT 1 FROM user_roles ur JOIN roles ro ON ro.id = ur.role_id
				WHERE ur.user_id = $2 AND ur.org_id = st.org_id AND ro.name IN ('owner', 'super_admin')
		       )
		FROM pull_requests pr
		JOIN repositories r ON r.id = pr.repository_id
		JOIN integration_tokens t ON t.id = r.connector_id AND t.token_type = 'GITHUB_APP'
		JOIN integration_tokens st ON st.token_type = t.token_type AND st.provider_url = t.provider_url
			AND st.provider_app_id = t.provider_app_id AND st.id <> t.id
		WHERE pr.id = $1
		  AND COALESCE(st.metadata->>'removed', 'false') = 'true'
		  AND COALESCE(st.metadata->>'disconnected', 'false') = 'true'
		  AND COALESCE(st.metadata->>'suspended', 'false') <> 'true'
		  AND (COALESCE(st.metadata->>'repo_scope', 'installer') <> 'user'
		       OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(COALESCE(st.metadata->'allowed_repo_ids', '[]'::jsonb)) a
		                  WHERE a = r.provider_repo_id))
		  AND EXISTS (SELECT 1 FROM user_roles ur WHERE ur.user_id = $2 AND ur.org_id = st.org_id)
		ORDER BY st.id
		LIMIT 1
	`, prID, userID).Scan(&a.OrgID, &a.ConnectorID, &a.AccountLogin, &a.CanConnect)
	return a, err
}

// ListRepositoryFullNamesByConnector returns the full names of a connector's repositories, sorted.
func (s *Store) ListRepositoryFullNamesByConnector(connectorID int64) ([]string, error) {
	rows, err := s.db.Query(`SELECT full_name FROM repositories WHERE connector_id = $1 ORDER BY full_name`, connectorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}

// DeleteRepositoriesByConnector removes every repository row of a connector (and, via cascade, their pull
// requests), e.g. when a GitHub App installation is uninstalled.
func (s *Store) DeleteRepositoriesByConnector(connectorID int64) error {
	_, err := s.db.Exec(`DELETE FROM repositories WHERE connector_id = $1`, connectorID)
	return err
}
