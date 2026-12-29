package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/livereview/internal/githubapp"
	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/providers/azuredevops"
	"github.com/livereview/internal/providers/bitbucket"
	"github.com/livereview/internal/providers/gitea"
	"github.com/livereview/internal/providers/github"
	"github.com/livereview/internal/providers/gitlab"
	"github.com/livereview/internal/secretbox"
	storagegithub "github.com/livereview/storage/providers/github"
	"github.com/livereview/storage/providers/pullrequests"
)

// AutoWebhookInstaller handles automatic webhook installation for new connectors
type AutoWebhookInstaller struct {
	db       *sql.DB
	server   *Server
	jobQueue JobQueueInterface

	// preparing holds connector IDs whose setup goroutine has not yet queued its webhook_install jobs (it is still
	// listing repositories). The connector page counts these as "setting up" too. In memory only: it covers the
	// seconds right after a connector is added, on the API process that added it.
	// It is a count per connector: two setups for the same connector may overlap, and the first to finish must
	// not clear the other's flag.
	preparingMu sync.Mutex
	preparing   map[int]int
}

func (awi *AutoWebhookInstaller) startPreparing(connectorID int) {
	awi.preparingMu.Lock()
	defer awi.preparingMu.Unlock()
	if awi.preparing == nil {
		awi.preparing = map[int]int{}
	}
	awi.preparing[connectorID]++
}

func (awi *AutoWebhookInstaller) donePreparing(connectorID int) {
	awi.preparingMu.Lock()
	defer awi.preparingMu.Unlock()
	if awi.preparing[connectorID] <= 1 {
		delete(awi.preparing, connectorID)
		return
	}
	awi.preparing[connectorID]--
}

// IsPreparing reports whether connectorID's background setup is still discovering repositories, before any
// webhook install job exists.
func (awi *AutoWebhookInstaller) IsPreparing(connectorID int) bool {
	if awi == nil {
		return false
	}
	awi.preparingMu.Lock()
	defer awi.preparingMu.Unlock()
	return awi.preparing[connectorID] > 0
}

// JobQueueInterface allows for easier testing and decoupling
type JobQueueInterface interface {
	QueueWebhookInstallJob(ctx context.Context, connectorID int, projectPath, provider, baseURL, pat string) error
	QueueRepoPRSyncJob(ctx context.Context, repositoryID int64, initialBackfill bool) error
}

// NewAutoWebhookInstaller creates a new auto webhook installer
func NewAutoWebhookInstaller(db *sql.DB, server *Server, jobQueue JobQueueInterface) *AutoWebhookInstaller {
	return &AutoWebhookInstaller{
		db:       db,
		server:   server,
		jobQueue: jobQueue,
	}
}

// TriggerAutoInstallation starts the background process for automatic webhook installation
// This should be called immediately after a new connector is successfully created
func (awi *AutoWebhookInstaller) TriggerAutoInstallation(connectorID int) {
	log.Printf("Starting background auto-installation for connector %d", connectorID)

	// Start goroutine for background processing
	awi.startPreparing(connectorID)
	go func() {
		defer awi.donePreparing(connectorID)
		ctx := context.Background()

		// Add a small delay to ensure the connector creation transaction is fully committed
		time.Sleep(1 * time.Second)

		err := awi.processAutoInstallation(ctx, connectorID)
		if err != nil {
			log.Printf("Auto-installation failed for connector %d: %v", connectorID, err)
			// Store error in database for debugging
			awi.recordAutoInstallationError(connectorID, err)
		} else {
			log.Printf("Auto-installation completed successfully for connector %d", connectorID)
		}
	}()
}

// processAutoInstallation handles the complete auto-installation process
func (awi *AutoWebhookInstaller) processAutoInstallation(ctx context.Context, connectorID int) error {
	log.Printf("Processing auto-installation for connector %d", connectorID)

	// Step 1: Get connector details
	connector, err := awi.getConnectorDetails(connectorID)
	if err != nil {
		return fmt.Errorf("failed to get connector details: %w", err)
	}

	// Step 2: Fill Explore (repositories + a PR/MR backfill per repository) for every provider that supports it.
	// This is independent of webhooks: a self-hosted LiveReview with no public URL still gets its repositories
	// and PRs through the periodic sync. Best-effort: a failure here is logged and never fails connector setup.
	// GitHub App connectors are synced by SyncAppConnector instead.
	if connector.TokenType != storagegithub.TokenTypeGitHubApp && connector.PATToken != "" && supportsRepositorySync(connector.Provider) {
		if err := awi.syncRepositoriesAndQueueBackfill(ctx, connectorID, connector); err != nil {
			log.Printf("Warning: repository/PR backfill setup failed for connector %d: %v", connectorID, err)
		}
	}

	// Step 3: Check if this connector should have auto-installation
	if !awi.shouldAutoInstall(connector) {
		log.Printf("Skipping auto-installation for connector %d (provider: %s)", connectorID, connector.Provider)
		return nil
	}

	// Step 3: Discover projects and cache them
	projects, err := awi.discoverAndCacheProjects(connectorID, connector)
	if err != nil {
		return fmt.Errorf("failed to discover projects: %w", err)
	}

	if len(projects) == 0 {
		log.Printf("No projects found for connector %d, skipping webhook installation", connectorID)
		return nil
	}

	log.Printf("Discovered %d projects for connector %d, starting webhook installation", len(projects), connectorID)

	// Step 4: Queue webhook installation jobs for all projects
	return awi.queueWebhookInstallations(ctx, connectorID, projects, connector)
}

// syncRepositoriesAndQueueBackfill discovers repositories with full metadata
// (unlike the name-only discoverAndCacheProjects), upserts them into the
// repositories table, and queues an initial PR/MR backfill sync job for each
// one - so a newly connected org/group is immediately populated instead of
// waiting for the first periodic reconciliation sweep.
func (awi *AutoWebhookInstaller) syncRepositoriesAndQueueBackfill(ctx context.Context, connectorID int, connector *ConnectorDetails) error {
	store := pullrequests.NewStore(awi.db)
	// A user-scoped GitHub App connector only gets the repositories its user can access.
	allowed, scoped, err := userScopedRepoIDs(connector)
	if err != nil {
		return err
	}

	cursor := ""
	total := 0
	for {
		var page *providers.RepositoryPage
		var err error
		switch {
		case connector.TokenType == storagegithub.TokenTypeGitHubApp:
			// App installations list through the installation endpoint, not /user/repos.
			page, err = awi.listAppInstallationRepositories(ctx, connector, cursor)
		case strings.HasPrefix(connector.Provider, "github"):
			page, err = github.ListRepositories(ctx, connector.ProviderURL, connector.PATToken, cursor)
		case strings.HasPrefix(connector.Provider, "gitlab"):
			page, err = gitlab.ListRepositories(ctx, connector.ProviderURL, connector.PATToken, cursor)
		case strings.HasPrefix(connector.Provider, "gitea"):
			page, err = gitea.ListRepositories(ctx, connector.ProviderURL, connector.PATToken, cursor)
		case strings.HasPrefix(connector.Provider, "bitbucket"):
			email, _ := connector.Metadata["email"].(string)
			page, err = bitbucket.ListRepositories(ctx, connector.ProviderURL, email, connector.PATToken, cursor)
		case strings.HasPrefix(connector.Provider, "azuredevops"):
			page, err = azuredevops.ListRepositories(ctx, connector.ProviderURL, connector.PATToken, cursor)
		default:
			return fmt.Errorf("unsupported provider for repository sync: %s", connector.Provider)
		}
		if err != nil {
			return fmt.Errorf("failed to list repositories: %w", err)
		}

		for _, repo := range page.Repositories {
			if scoped && !allowed[repo.ProviderRepoID] {
				continue
			}
			repositoryID, err := store.UpsertRepository(pullrequests.RepositoryUpsert{
				OrgID:          connector.OrgID,
				ConnectorID:    int64(connectorID),
				Provider:       connector.Provider,
				ProviderRepoID: repo.ProviderRepoID,
				FullName:       repo.FullName,
				Name:           repo.Name,
				WebURL:         repo.WebURL,
				CloneURL:       repo.CloneURL,
				SSHURL:         repo.SSHURL,
				DefaultBranch:  repo.DefaultBranch,
				IsPrivate:      repo.IsPrivate,
				Description:    repo.Description,
			})
			if err != nil {
				log.Printf("Warning: failed to upsert repository %s for connector %d: %v", repo.FullName, connectorID, err)
				continue
			}
			if err := awi.jobQueue.QueueRepoPRSyncJob(ctx, repositoryID, true); err != nil {
				log.Printf("Warning: failed to queue initial PR backfill for repository %s (id=%d): %v", repo.FullName, repositoryID, err)
				continue
			}
			total++
		}

		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}

	if scoped {
		keep := make([]string, 0, len(allowed))
		for id := range allowed {
			keep = append(keep, id)
		}
		if err := store.DeleteRepositoriesByConnectorExcept(int64(connectorID), keep); err != nil {
			return fmt.Errorf("failed to drop repositories the user can no longer access: %w", err)
		}
	}

	log.Printf("Queued initial PR/MR backfill for %d repositories (connector %d)", total, connectorID)
	return nil
}

// userScopedRepoIDs returns the provider repository ids a user-scoped GitHub App connector may sync; scoped is
// false for every other connector (installer App connectors and PAT/OAuth ones sync everything they list). An
// unreadable list is an error rather than "no repositories", because the sync drops repositories not on it.
func userScopedRepoIDs(connector *ConnectorDetails) (allowed map[string]bool, scoped bool, err error) {
	if connector.TokenType != storagegithub.TokenTypeGitHubApp || connector.Metadata["repo_scope"] != storagegithub.RepoScopeUser {
		return nil, false, nil
	}
	ids, ok := connector.Metadata["allowed_repo_ids"].([]interface{})
	if !ok {
		return nil, true, fmt.Errorf("connector %d is user-scoped but has no readable allowed_repo_ids", connector.ID)
	}
	allowed = map[string]bool{}
	for _, raw := range ids {
		id, ok := raw.(float64)
		if !ok {
			return nil, true, fmt.Errorf("connector %d has a non-numeric allowed_repo_ids entry %v", connector.ID, raw)
		}
		allowed[strconv.FormatInt(int64(id), 10)] = true
	}
	return allowed, true, nil
}

// listAppInstallationRepositories lists one page of repositories for a GitHub App connector, using a valid
// (possibly just-minted) installation token rather than whatever pat_token held when the connector was loaded.
func (awi *AutoWebhookInstaller) listAppInstallationRepositories(ctx context.Context, connector *ConnectorDetails, cursor string) (*providers.RepositoryPage, error) {
	store := storagegithub.NewTokenStore(awi.db)
	rec, err := store.GetGitHubTokenByConnectorID(int64(connector.ID))
	if err != nil {
		return nil, err
	}
	token, err := githubapp.ConnectorToken(ctx, store, rec)
	if err != nil {
		return nil, err
	}
	return github.ListInstallationRepositoriesPage(ctx, connector.ProviderURL, token, cursor)
}

// SyncAppConnector discovers an App installation's repositories into the repositories table and queues the
// initial PR backfill for each. It is the App counterpart of the sync TriggerAutoInstallation runs for PAT
// connectors (which also installs per-repo webhooks - App connectors never do).
func (awi *AutoWebhookInstaller) SyncAppConnector(ctx context.Context, connectorID int) error {
	connector, err := awi.getConnectorDetails(connectorID)
	if err != nil {
		return fmt.Errorf("failed to load connector %d: %w", connectorID, err)
	}
	if connector.TokenType != storagegithub.TokenTypeGitHubApp {
		return fmt.Errorf("connector %d is not a GitHub App connector", connectorID)
	}
	return awi.syncRepositoriesAndQueueBackfill(ctx, connectorID, connector)
}

// BackfillAllConnectors runs the same repository discovery + PR backfill
// queueing that connector-creation triggers (syncRepositoriesAndQueueBackfill),
// for every existing connector of a provider that supports it.
//
// This exists because TriggerAutoInstallation - the only other caller of
// syncRepositoriesAndQueueBackfill - fires exclusively at connector-creation
// time (see server.go's CreatePATIntegrationToken handler and the OAuth
// callback path). Connectors created before the repositories/pull_requests
// tables existed were never backfilled and have no retroactive path to get
// there: the periodic reconciliation sweep only refreshes PR data for repos
// that already have a repositories row, it never discovers new ones. This
// method is the one-time catch-up for that gap - see
// cmd/backfill-existing-connector-repositories.
//
// Safe to run more than once: UpsertRepository is idempotent, and each
// discovered repo simply gets queued for an InitialBackfill PR sync again.
func (awi *AutoWebhookInstaller) BackfillAllConnectors(ctx context.Context) error {
	rows, err := awi.db.Query(`
		SELECT id FROM integration_tokens
		WHERE provider LIKE 'github%' OR provider LIKE 'gitlab%' OR provider LIKE 'gitea%'
		   OR provider LIKE 'bitbucket%' OR provider LIKE 'azuredevops%'
		ORDER BY id
	`)
	if err != nil {
		return fmt.Errorf("failed to list connectors: %w", err)
	}
	var connectorIDs []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("failed to scan connector id: %w", err)
		}
		connectorIDs = append(connectorIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("error iterating connectors: %w", err)
	}
	rows.Close()

	log.Printf("BackfillAllConnectors: found %d connectors", len(connectorIDs))

	for _, connectorID := range connectorIDs {
		if err := awi.BackfillConnector(ctx, connectorID); err != nil {
			log.Printf("Warning: %v", err)
			continue
		}
	}

	return nil
}

// BackfillConnector runs syncRepositoriesAndQueueBackfill for a single,
// already-existing connector. Exported so both BackfillAllConnectors and a
// narrowly-targeted one-off run (e.g. cmd/backfill-existing-connector-repositories
// -connector-id=N) can share the same logic.
func (awi *AutoWebhookInstaller) BackfillConnector(ctx context.Context, connectorID int) error {
	connector, err := awi.getConnectorDetails(connectorID)
	if err != nil {
		return fmt.Errorf("failed to load connector %d: %w", connectorID, err)
	}
	if connector.PATToken == "" {
		return fmt.Errorf("connector %d (%s): no PAT token configured, skipping", connectorID, connector.Provider)
	}
	log.Printf("Backfilling repositories for connector %d (%s, %s)...", connectorID, connector.Provider, connector.ProviderURL)
	if err := awi.syncRepositoriesAndQueueBackfill(ctx, connectorID, connector); err != nil {
		return fmt.Errorf("repository backfill failed for connector %d: %w", connectorID, err)
	}
	return nil
}

// ConnectorDetails holds the essential connector information
type ConnectorDetails struct {
	ID          int
	OrgID       int64
	Provider    string
	ProviderURL string
	PATToken    string
	TokenType   string
	Metadata    map[string]interface{}
}

// getConnectorDetails retrieves the necessary connector information
func (awi *AutoWebhookInstaller) getConnectorDetails(connectorID int) (*ConnectorDetails, error) {
	var connector ConnectorDetails
	var metadataBytes []byte

	query := `
		SELECT id, org_id, provider, provider_url, pat_token, COALESCE(token_type, ''), COALESCE(metadata, '{}')
		FROM integration_tokens
		WHERE id = $1
	`

	err := awi.db.QueryRow(query, connectorID).Scan(
		&connector.ID,
		&connector.OrgID,
		&connector.Provider,
		&connector.ProviderURL,
		&connector.PATToken,
		&connector.TokenType,
		&metadataBytes,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("connector %d not found", connectorID)
		}
		return nil, fmt.Errorf("database error: %w", err)
	}
	if err := secretbox.DecryptFields(&connector.PATToken); err != nil {
		return nil, fmt.Errorf("decrypt token of connector %d: %w", connectorID, err)
	}

	// Parse metadata JSON
	if len(metadataBytes) > 0 {
		var metadata map[string]interface{}
		if err := json.Unmarshal(metadataBytes, &metadata); err != nil {
			log.Printf("Warning: failed to parse metadata for connector %d: %v", connectorID, err)
			connector.Metadata = make(map[string]interface{})
		} else {
			connector.Metadata = metadata
		}
	} else {
		connector.Metadata = make(map[string]interface{})
	}

	return &connector, nil
}

// shouldAutoInstall determines if a connector should have automatic webhook installation
func (awi *AutoWebhookInstaller) shouldAutoInstall(connector *ConnectorDetails) bool {
	// GitHub App webhooks are delivered app-wide to /github-app/webhook; never create per-repo hooks for them.
	if connector.TokenType == storagegithub.TokenTypeGitHubApp {
		return false
	}
	// Auto-install for GitLab, GitHub, Gitea, Bitbucket and Azure DevOps providers
	isGitLab := connector.Provider == "gitlab" ||
		connector.Provider == "gitlab-com" ||
		connector.Provider == "gitlab-self-hosted"

	isGitHub := connector.Provider == "github" ||
		connector.Provider == "github-com" ||
		connector.Provider == "github-enterprise"

	isGitea := connector.Provider == "gitea"

	isAzureDevOps := strings.HasPrefix(connector.Provider, "azuredevops")

	isBitbucket := strings.HasPrefix(connector.Provider, "bitbucket")

	if !isGitLab && !isGitHub && !isGitea && !isAzureDevOps && !isBitbucket {
		return false
	}

	// Only auto-install if we have a PAT token
	if connector.PATToken == "" {
		log.Printf("Connector %d has no PAT token, skipping auto-installation", connector.ID)
		return false
	}

	return true
}

// discoverAndCacheProjects discovers all projects for the connector and caches them
func (awi *AutoWebhookInstaller) discoverAndCacheProjects(connectorID int, connector *ConnectorDetails) ([]string, error) {
	log.Printf("Starting project discovery for connector %d", connectorID)

	var projects []string
	var err error

	// Use the appropriate project discovery function based on provider
	if strings.HasPrefix(connector.Provider, "gitlab") {
		// Use the existing GitLab project discovery function
		projects, err = gitlab.DiscoverProjectsGitlab(connector.ProviderURL, connector.PATToken)
	} else if strings.HasPrefix(connector.Provider, "github") {
		// Use the GitHub project discovery function
		projects, err = github.DiscoverProjectsGitHub(connector.ProviderURL, connector.PATToken)
	} else if strings.HasPrefix(connector.Provider, "gitea") {
		// Use the Gitea project discovery function
		projects, err = gitea.DiscoverProjectsGitea(connector.ProviderURL, connector.PATToken)
	} else if strings.HasPrefix(connector.Provider, "bitbucket") {
		// Use the Bitbucket project discovery function
		// For Bitbucket, we need email from metadata
		email, ok := connector.Metadata["email"].(string)
		if !ok || email == "" {
			return nil, fmt.Errorf("bitbucket connector missing email in metadata")
		}
		projects, err = bitbucket.DiscoverProjectsBitbucket(connector.ProviderURL, email, connector.PATToken)
	} else if strings.HasPrefix(connector.Provider, "azuredevops") {
		// Use the Azure DevOps project discovery function
		projects, err = azuredevops.DiscoverProjectsAzureDevOps(connector.ProviderURL, connector.PATToken)
	} else {
		return nil, fmt.Errorf("unsupported provider: %s", connector.Provider)
	}

	if err != nil {
		return nil, fmt.Errorf("project discovery failed for %s: %w", connector.Provider, err)
	}

	log.Printf("Discovered %d projects for connector %d", len(projects), connectorID)

	// Cache the projects using the existing server method
	if awi.server != nil {
		response := &RepositoryAccessResponse{
			ConnectorID:  connectorID,
			Provider:     connector.Provider,
			BaseURL:      connector.ProviderURL,
			Projects:     projects,
			ProjectCount: len(projects),
			UpdatedAt:    time.Now(),
		}

		awi.server.updateProjectsCache(connectorID, response)
		log.Printf("Cached %d projects for connector %d", len(projects), connectorID)
	}

	return projects, nil
}

// queueWebhookInstallations queues webhook installation jobs for all projects
func (awi *AutoWebhookInstaller) queueWebhookInstallations(ctx context.Context, connectorID int, projects []string, connector *ConnectorDetails) error {
	log.Printf("Queueing webhook installation jobs for %d projects (connector %d)", len(projects), connectorID)

	successCount := 0
	var lastError error

	for _, projectPath := range projects {
		err := awi.jobQueue.QueueWebhookInstallJob(
			ctx,
			connectorID,
			projectPath,
			connector.Provider,
			connector.ProviderURL,
			connector.PATToken,
		)

		if err != nil {
			log.Printf("Failed to queue webhook job for project %s (connector %d): %v", projectPath, connectorID, err)
			lastError = err
		} else {
			successCount++
		}
	}

	log.Printf("Successfully queued %d/%d webhook installation jobs for connector %d", successCount, len(projects), connectorID)

	// If we couldn't queue any jobs, return the last error
	if successCount == 0 && lastError != nil {
		return fmt.Errorf("failed to queue any webhook installation jobs: %w", lastError)
	}

	// If we queued some but not all, log a warning but don't fail
	if successCount < len(projects) {
		log.Printf("Warning: Only queued %d/%d webhook jobs for connector %d", successCount, len(projects), connectorID)
	}

	return nil
}

// recordAutoInstallationError records auto-installation errors for debugging
func (awi *AutoWebhookInstaller) recordAutoInstallationError(connectorID int, err error) {
	// We could add an auto_installation_log table, but for now just log to application logs
	log.Printf("Auto-installation error for connector %d: %v", connectorID, err)

	// Update metadata if possible (non-critical operation)
	// This would help with debugging and showing status in the UI
	query := `
		UPDATE integration_tokens 
		SET metadata = COALESCE(metadata, '{}') || $1
		WHERE id = $2
	`

	// json.Marshal, not Sprintf: an error message with quotes would otherwise produce invalid JSON and the update
	// would fail.
	errorJSON, _ := json.Marshal(map[string]string{
		"auto_installation_error": err.Error(),
		"auto_installation_time":  time.Now().Format(time.RFC3339),
	})

	_, updateErr := awi.db.Exec(query, string(errorJSON), connectorID)
	if updateErr != nil {
		log.Printf("Failed to record auto-installation error in metadata for connector %d: %v", connectorID, updateErr)
	}
}

// supportsRepositorySync reports whether Explore's repository and PR/MR listing is built for a connector's provider.
func supportsRepositorySync(provider string) bool {
	for _, p := range []string{"github", "gitlab", "gitea", "bitbucket", "azuredevops"} {
		if strings.HasPrefix(provider, p) {
			return true
		}
	}
	return false
}
