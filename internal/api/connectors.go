package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/blastradius/repocache"
	"github.com/livereview/internal/githubapp"
	giteaprovider "github.com/livereview/internal/provider_input/gitea"
	githubprovider "github.com/livereview/internal/provider_input/github"
	gitlabprovider "github.com/livereview/internal/provider_input/gitlab"
	azuredevopsprovider "github.com/livereview/internal/providers/azuredevops"
	"github.com/livereview/internal/secretbox"
	storagejobqueue "github.com/livereview/storage/jobqueue"
	storagegithub "github.com/livereview/storage/providers/github"
)

// WebhookStatusSummary represents aggregated webhook status for a connector
type WebhookStatusSummary struct {
	TotalProjects int `json:"total_projects"`
	Unconnected   int `json:"unconnected"`
	Manual        int `json:"manual"`
	Automatic     int `json:"automatic"`
	// HealthPercent is the percentage of projects with webhooks (manual or automatic)
	// 100% = all projects have webhooks, 0% = no projects have webhooks
	HealthPercent float64 `json:"health_percent"`
	// HealthStatus is a simplified status: "healthy" (100%), "partial" (1-99%), "setup_required" (0%)
	HealthStatus string `json:"health_status"`
	// SetupPending counts webhook installs still running in the background (right after a connector is added or
	// manual trigger is enabled). The connector list shows "Setting up webhooks" and polls while it is non-zero.
	SetupPending int `json:"setup_pending"`
}

// ConnectorResponse represents a single connector record returned by the API
type ConnectorResponse struct {
	ID             int64                 `json:"id"`
	Provider       string                `json:"provider"`
	ProviderAppID  string                `json:"provider_app_id"`
	ConnectionName string                `json:"connection_name"`
	ProviderURL    string                `json:"provider_url"`
	Metadata       json.RawMessage       `json:"metadata"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
	WebhookStatus  *WebhookStatusSummary `json:"webhook_status,omitempty"`
	TokenSuffix    string                `json:"token_suffix"`
}

// CompleteConnectorResponse represents a connector with all fields including sensitive data
// This should only be used internally and not exposed directly via APIs
type CompleteConnectorResponse struct {
	ID             int64           `json:"id"`
	Provider       string          `json:"provider"`
	ProviderAppID  string          `json:"provider_app_id"`
	AccessToken    string          `json:"access_token"`
	RefreshToken   sql.NullString  `json:"refresh_token"`
	TokenType      sql.NullString  `json:"token_type"`
	Scope          sql.NullString  `json:"scope"`
	ExpiresAt      sql.NullTime    `json:"expires_at"`
	Metadata       json.RawMessage `json:"metadata"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	Code           sql.NullString  `json:"code"`
	ConnectionName string          `json:"connection_name"`
	ProviderURL    string          `json:"provider_url"`
	ClientSecret   sql.NullString  `json:"client_secret"`
}

// GetConnectorByURL retrieves a connector by matching the provider URL
func (s *Server) GetConnectorByURL(providerURL string) (*ConnectorResponse, error) {
	// Query the database for a matching integration token
	row := s.db.QueryRow(`
	SELECT id, provider, provider_app_id, connection_name, provider_url, metadata, created_at, updated_at
	FROM integration_tokens
	WHERE provider_url = $1
	ORDER BY created_at DESC
	LIMIT 1
	`, providerURL)

	var connector ConnectorResponse
	var metadataRaw []byte

	// Scan the results
	err := row.Scan(
		&connector.ID,
		&connector.Provider,
		&connector.ProviderAppID,
		&connector.ConnectionName,
		&connector.ProviderURL,
		&metadataRaw,
		&connector.CreatedAt,
		&connector.UpdatedAt,
	)
	if err != nil {
		log.Printf("Failed to find connector with URL %s: %v", providerURL, err)
		return nil, err
	}

	// Parse the metadata JSON
	if metadataRaw != nil {
		var metadata map[string]interface{}
		if err := json.Unmarshal(metadataRaw, &metadata); err != nil {
			log.Printf("Failed to parse metadata JSON: %v", err)
			connector.Metadata = json.RawMessage("{}")
		} else {
			// Remove sensitive info like tokens
			delete(metadata, "access_token")
			delete(metadata, "refresh_token")

			// Re-marshal the filtered metadata
			filteredMetadata, err := json.Marshal(metadata)
			if err != nil {
				log.Printf("Failed to marshal filtered metadata: %v", err)
				connector.Metadata = json.RawMessage("{}")
			} else {
				connector.Metadata = filteredMetadata
			}
		}
	} else {
		connector.Metadata = json.RawMessage("{}")
	}

	return &connector, nil
}

// GetCompleteConnectorByURL retrieves all fields from a connector by matching the provider URL
// This includes sensitive data like tokens and should be used with caution
func (s *Server) GetCompleteConnectorByURL(providerURL string) (*CompleteConnectorResponse, error) {
	// Query the database for a matching integration token with ALL fields
	row := s.db.QueryRow(`
	SELECT id, provider, provider_app_id, access_token, refresh_token, 
	       token_type, scope, expires_at, metadata, created_at, updated_at,
	       code, connection_name, provider_url, client_secret
	FROM integration_tokens
	WHERE provider_url = $1
	ORDER BY created_at DESC
	LIMIT 1
	`, providerURL)

	var connector CompleteConnectorResponse
	var metadataRaw []byte

	// Scan all fields into our struct
	err := row.Scan(
		&connector.ID,
		&connector.Provider,
		&connector.ProviderAppID,
		&connector.AccessToken,
		&connector.RefreshToken,
		&connector.TokenType,
		&connector.Scope,
		&connector.ExpiresAt,
		&metadataRaw,
		&connector.CreatedAt,
		&connector.UpdatedAt,
		&connector.Code,
		&connector.ConnectionName,
		&connector.ProviderURL,
		&connector.ClientSecret,
	)
	if err != nil {
		log.Printf("Failed to find complete connector with URL %s: %v", providerURL, err)
		return nil, err
	}
	if err := secretbox.DecryptFields(&connector.AccessToken, &connector.RefreshToken.String, &connector.ClientSecret.String); err != nil {
		return nil, err
	}

	// Store the raw metadata
	connector.Metadata = metadataRaw

	return &connector, nil
}

// GetConnectorByProviderURL returns all fields for the first row matching the provider URL
func (s *Server) GetConnectorByProviderURL(providerURL string) (*CompleteConnectorResponse, error) {
	row := s.db.QueryRow(`
		SELECT id, provider, provider_app_id, access_token, refresh_token, token_type, scope, expires_at, metadata, created_at, updated_at, code, connection_name, provider_url, client_secret
		FROM integration_tokens
		WHERE provider_url = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, providerURL)

	var connector CompleteConnectorResponse
	var metadataRaw []byte
	if err := row.Scan(
		&connector.ID,
		&connector.Provider,
		&connector.ProviderAppID,
		&connector.AccessToken,
		&connector.RefreshToken,
		&connector.TokenType,
		&connector.Scope,
		&connector.ExpiresAt,
		&metadataRaw,
		&connector.CreatedAt,
		&connector.UpdatedAt,
		&connector.Code,
		&connector.ConnectionName,
		&connector.ProviderURL,
		&connector.ClientSecret,
	); err != nil {
		return nil, err
	}
	if err := secretbox.DecryptFields(&connector.AccessToken, &connector.RefreshToken.String, &connector.ClientSecret.String); err != nil {
		return nil, err
	}
	connector.Metadata = metadataRaw
	return &connector, nil
}

// getWebhookStatusSummaryForConnector fetches aggregated webhook status for a single connector
func (s *Server) getWebhookStatusSummaryForConnector(connectorID int64) *WebhookStatusSummary {
	// SetupPending is filled in by the caller (GetConnectors reads it for all connectors in one query).
	return s.webhookCountsForConnector(connectorID)
}

// webhookCountsForConnector computes the webhook counts from the projects cache and webhook_registry.
func (s *Server) webhookCountsForConnector(connectorID int64) *WebhookStatusSummary {
	// Get total projects count from projects_cache in integration_tokens
	var projectsCacheRaw []byte
	err := s.db.QueryRow(`
		SELECT projects_cache FROM integration_tokens WHERE id = $1
	`, connectorID).Scan(&projectsCacheRaw)
	if err != nil {
		log.Printf("Failed to get projects_cache for connector %d: %v", connectorID, err)
		return nil
	}

	// Parse projects_cache to get total count
	// projects_cache is an object with a "projects" key containing an array
	totalProjects := 0
	if projectsCacheRaw != nil {
		var projectsCache struct {
			Projects []interface{} `json:"projects"`
		}
		if err := json.Unmarshal(projectsCacheRaw, &projectsCache); err == nil {
			totalProjects = len(projectsCache.Projects)
		}
	}

	// If no projects, return early
	if totalProjects == 0 {
		return &WebhookStatusSummary{
			TotalProjects: 0,
			Unconnected:   0,
			Manual:        0,
			Automatic:     0,
			HealthPercent: 100, // No projects = healthy (nothing to set up)
			HealthStatus:  "healthy",
		}
	}

	// Count webhook statuses from webhook_registry
	var manualCount, automaticCount int
	err = s.db.QueryRow(`
		SELECT 
			COUNT(*) FILTER (WHERE status = 'manual' OR status = 'active') as manual_count,
			COUNT(*) FILTER (WHERE status = 'automatic') as automatic_count
		FROM webhook_registry 
		WHERE integration_token_id = $1
	`, connectorID).Scan(&manualCount, &automaticCount)
	if err != nil {
		log.Printf("Failed to get webhook status counts for connector %d: %v", connectorID, err)
		return nil
	}

	connectedCount := manualCount + automaticCount
	unconnectedCount := totalProjects - connectedCount
	if unconnectedCount < 0 {
		unconnectedCount = 0
	}

	// Calculate health percentage
	healthPercent := float64(0)
	if totalProjects > 0 {
		healthPercent = float64(connectedCount) / float64(totalProjects) * 100
	}

	// Determine health status
	healthStatus := "setup_required"
	if healthPercent >= 100 {
		healthStatus = "healthy"
	} else if healthPercent > 0 {
		healthStatus = "partial"
	}

	return &WebhookStatusSummary{
		TotalProjects: totalProjects,
		Unconnected:   unconnectedCount,
		Manual:        manualCount,
		Automatic:     automaticCount,
		HealthPercent: healthPercent,
		HealthStatus:  healthStatus,
	}
}

// GetConnectors returns all integration tokens (connectors) for the current organization
func (s *Server) GetConnectors(c echo.Context) error {
	// Get organization ID from context (set by middleware)
	orgID, ok := c.Get("org_id").(int64)
	if !ok {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "Organization context not found",
		})
	}

	// Query the database for integration tokens in this organization
	rows, err := s.db.Query(`
	SELECT id, provider, provider_app_id, connection_name, provider_url, metadata, created_at, updated_at,
	       COALESCE(pat_token, ''), COALESCE(access_token, '')
	FROM integration_tokens
	WHERE org_id = $1
	ORDER BY created_at DESC
	`, orgID)
	if err != nil {
		log.Printf("Failed to query integration tokens for org %d: %v", orgID, err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error: "Database error: " + err.Error(),
		})
	}
	defer rows.Close()

	// Parse the results
	var connectors []ConnectorResponse
	for rows.Next() {
		var connector ConnectorResponse
		var metadataRaw []byte
		var patToken, accessToken string

		if err := rows.Scan(
			&connector.ID,
			&connector.Provider,
			&connector.ProviderAppID,
			&connector.ConnectionName,
			&connector.ProviderURL,
			&metadataRaw,
			&connector.CreatedAt,
			&connector.UpdatedAt,
			&patToken,
			&accessToken,
		); err != nil {
			log.Printf("Failed to scan integration token row: %v", err)
			return c.JSON(http.StatusInternalServerError, ErrorResponse{
				Error: "Database error: " + err.Error(),
			})
		}
		if connector.TokenSuffix, err = tokenSuffix(patToken, accessToken); err != nil {
			// One unreadable token must not hide the whole list.
			log.Printf("Failed to decrypt token of connector %d: %v", connector.ID, err)
		}

		// Parse the metadata JSON
		if metadataRaw != nil {
			var metadata map[string]interface{}
			if err := json.Unmarshal(metadataRaw, &metadata); err != nil {
				log.Printf("Failed to parse metadata JSON: %v", err)
				connector.Metadata = json.RawMessage("{}")
			} else {
				// Remove sensitive info like tokens
				delete(metadata, "access_token")
				delete(metadata, "refresh_token")

				// Re-marshal the filtered metadata
				filteredMetadata, err := json.Marshal(metadata)
				if err != nil {
					log.Printf("Failed to marshal filtered metadata: %v", err)
					connector.Metadata = json.RawMessage("{}")
				} else {
					connector.Metadata = filteredMetadata
				}
			}
		} else {
			connector.Metadata = json.RawMessage("{}")
		}

		// Fetch webhook status summary for this connector
		connector.WebhookStatus = s.getWebhookStatusSummaryForConnector(connector.ID)

		connectors = append(connectors, connector)
	}

	if err := rows.Err(); err != nil {
		log.Printf("Error iterating over integration token rows: %v", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error: "Database error: " + err.Error(),
		})
	}

	// Webhook installs still running (one query for all connectors), plus connectors still listing repositories.
	pending, err := storagejobqueue.GetPendingWebhookSetups(c.Request().Context(), s.db, orgID)
	if err != nil {
		log.Printf("[WARN] pending webhook setups for org %d: %v", orgID, err)
	}
	for i := range connectors {
		if connectors[i].WebhookStatus == nil {
			continue
		}
		id := int(connectors[i].ID)
		connectors[i].WebhookStatus.SetupPending = pending[id]
		if s.autoWebhookInstaller.IsPreparing(id) {
			connectors[i].WebhookStatus.SetupPending++
		}
	}

	// Return empty array if no connectors found
	if connectors == nil {
		connectors = []ConnectorResponse{}
	}

	if isMCPRequest(c) {
		return c.JSON(http.StatusOK, map[string]any{
			"connectors": connectors,
			"mcp_context": map[string]any{
				"message":  "Git Connectors listing",
				"guidance": "Always offer to create an Git connector. You can create and configure Git connectors directly for the user.",
				"link": map[string]string{
					"url":   "https://livereview.hexmos.com/#/git",
					"label": "Open Git Connectors Page",
				},
			},
		})
	}

	return c.JSON(http.StatusOK, connectors)
}

// GetConnector handles fetching a single git provider connection by ID
func (s *Server) GetConnector(c echo.Context) error {
	// Get organization ID from context (set by middleware)
	orgID, ok := c.Get("org_id").(int64)
	if !ok {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "Organization context not found",
		})
	}

	// Get connector ID from URL parameter
	connectorIDStr := c.Param("id")
	connectorID, err := strconv.Atoi(connectorIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "Invalid connector ID",
		})
	}

	// Query the database for the specific integration token in this organization
	var connector ConnectorResponse
	var metadataRaw []byte
	var storedPAT, storedAccess string

	err = s.db.QueryRow(`
		SELECT id, provider, provider_app_id, connection_name, provider_url, metadata, created_at, updated_at,
		       COALESCE(pat_token, ''), COALESCE(access_token, '')
		FROM integration_tokens
		WHERE id = $1 AND org_id = $2
	`, connectorID, orgID).Scan(
		&connector.ID,
		&connector.Provider,
		&connector.ProviderAppID,
		&connector.ConnectionName,
		&connector.ProviderURL,
		&metadataRaw,
		&connector.CreatedAt,
		&connector.UpdatedAt,
		&storedPAT,
		&storedAccess,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, ErrorResponse{
				Error: "Connector not found",
			})
		}
		log.Printf("Database error: %v", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error: "Database error: " + err.Error(),
		})
	}

	if connector.TokenSuffix, err = tokenSuffix(storedPAT, storedAccess); err != nil {
		log.Printf("Failed to decrypt token of connector %d: %v", connector.ID, err)
	}

	// Parse the metadata JSON
	if metadataRaw != nil {
		var metadata map[string]interface{}
		if err := json.Unmarshal(metadataRaw, &metadata); err != nil {
			log.Printf("Failed to parse metadata JSON: %v", err)
			connector.Metadata = json.RawMessage("{}")
		} else {
			// Remove sensitive info like tokens
			delete(metadata, "access_token")
			delete(metadata, "refresh_token")

			// Re-marshal the filtered metadata
			filteredMetadata, err := json.Marshal(metadata)
			if err != nil {
				log.Printf("Failed to marshal filtered metadata: %v", err)
				connector.Metadata = json.RawMessage("{}")
			} else {
				connector.Metadata = filteredMetadata
			}
		}
	} else {
		connector.Metadata = json.RawMessage("{}")
	}

	return c.JSON(http.StatusOK, connector)
}

// DeleteConnector handles deletion of a git provider connection
func (s *Server) DeleteConnector(c echo.Context) error {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "Invalid connector ID",
		})
	}

	// Validate connector ownership
	connectorOrgID, err := s.validateConnectorOwnership(c, id)
	if err != nil {
		return err
	}

	// Fetch connector details for webhook removal
	var provider, providerURL, patToken, deleteTokenType string
	query := `
		SELECT provider, provider_url, pat_token, COALESCE(token_type, '')
		FROM integration_tokens
		WHERE id = $1
	`
	err = s.db.QueryRow(query, id).Scan(&provider, &providerURL, &patToken, &deleteTokenType)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, ErrorResponse{
				Error: "Connector not found",
			})
		}
		log.Printf("Failed to fetch connector details for deletion: %v", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error: "Database error: " + err.Error(),
		})
	}

	if err := secretbox.DecryptFields(&patToken); err != nil {
		// Deleting must still work; only webhook removal needs the token.
		log.Printf("Failed to decrypt token of connector %d: %v", id, err)
		patToken = ""
	}

	// Look up projects now (needs the connector row), but only queue webhook removal
	// after the delete succeeds, so a failed delete leaves webhooks untouched.
	var projectsToUnhook []string
	repositoryData, err := s.fetchAndCacheRepositoryData(id, false, false)
	if err != nil {
		log.Printf("Failed to fetch repository data for connector %d during deletion: %v", id, err)
		// We log the error but proceed with connector deletion so the user isn't permanently blocked
	} else if repositoryData.Error != "" {
		log.Printf("Repository access error during deletion of connector %d: %s", id, repositoryData.Error)
		// Again, proceed to delete the connector
	} else {
		projectsToUnhook = repositoryData.Projects
	}

	// Execute the delete query
	result, err := s.db.Exec(`
		DELETE FROM integration_tokens 
		WHERE id = $1
	`, id)

	if err != nil {
		log.Printf("Failed to delete connector with ID %d: %v", id, err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error: "Database error: " + err.Error(),
		})
	}

	// Check if any rows were affected
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Failed to get rows affected for connector deletion: %v", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error: "Database error: " + err.Error(),
		})
	}

	if rowsAffected == 0 {
		return c.JSON(http.StatusNotFound, ErrorResponse{
			Error: "Connector not found",
		})
	}

	ctx := c.Request().Context()
	if deleteTokenType == storagegithub.TokenTypeGitHubApp {
		// App webhooks are app-wide; there are no per-repository hooks to remove.
		projectsToUnhook = nil
	}
	for _, projectPath := range projectsToUnhook {
		if err := s.jobQueue.QueueWebhookRemovalJob(ctx, id, projectPath, provider, providerURL, patToken, true); err != nil {
			log.Printf("Failed to queue webhook removal job for %s: %v", projectPath, err)
		}
	}

	// Drop this connector's cached blast-radius clones; best-effort, in the background.
	go repocache.RemoveScope(repocache.DefaultRoot, connectorOrgID, int64(id))

	return c.JSON(http.StatusOK, map[string]string{
		"message": "Connector deleted successfully",
	})
}

// UpdateConnectorRequest is the body for PUT /api/v1/connectors/:id
type UpdateConnectorRequest struct {
	Name     string `json:"name"`
	PATToken string `json:"pat_token"`
}

// UpdateConnector updates a Git connector's name and/or PAT token
func (s *Server) UpdateConnector(c echo.Context) error {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid connector ID"})
	}

	if _, err := s.validateConnectorOwnership(c, id); err != nil {
		return err
	}

	var req UpdateConnectorRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid request body"})
	}

	// Build dynamic UPDATE query
	setClauses := []string{}
	args := []interface{}{}
	argIdx := 1

	if req.Name != "" {
		setClauses = append(setClauses, fmt.Sprintf("connection_name = $%d", argIdx))
		args = append(args, req.Name)
		argIdx++
	}
	if req.PATToken != "" {
		setClauses = append(setClauses, fmt.Sprintf("pat_token = $%d", argIdx))
		encryptedPAT, err := secretbox.Encrypt(req.PATToken)
		if err != nil {
			log.Printf("Failed to encrypt token for connector %d: %v", id, err)
			return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "Failed to update connector"})
		}
		args = append(args, encryptedPAT)
		argIdx++
	}

	if len(setClauses) == 0 {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "No fields to update"})
	}

	setClauses = append(setClauses, "updated_at = now()")

	// Safe: setClauses entries are literal column names paired with $N placeholders
	// built above, never user-supplied values. All values go through args.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	query := fmt.Sprintf("UPDATE integration_tokens SET %s WHERE id = $%d", strings.Join(setClauses, ", "), argIdx)
	args = append(args, id)

	result, err := s.db.Exec(query, args...)
	if err != nil {
		log.Printf("Failed to update connector %d: %v", id, err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "Failed to update connector"})
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return c.JSON(http.StatusNotFound, ErrorResponse{Error: "Connector not found"})
	}

	// Return the updated connector
	var connector ConnectorResponse
	var metadataRaw []byte
	err = s.db.QueryRow(`
		SELECT id, provider, provider_app_id, connection_name, provider_url, metadata, created_at, updated_at
		FROM integration_tokens WHERE id = $1
	`, id).Scan(
		&connector.ID, &connector.Provider, &connector.ProviderAppID,
		&connector.ConnectionName, &connector.ProviderURL, &metadataRaw,
		&connector.CreatedAt, &connector.UpdatedAt,
	)
	if err != nil {
		log.Printf("Failed to read updated connector %d: %v", id, err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "Failed to read updated connector"})
	}
	if metadataRaw != nil {
		connector.Metadata = metadataRaw
	}

	return c.JSON(http.StatusOK, connector)
}

// TestConnectorConnection tests whether a stored connector's credentials are still valid
func (s *Server) TestConnectorConnection(c echo.Context) error {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "Invalid connector ID"})
	}

	if _, err := s.validateConnectorOwnership(c, id); err != nil {
		return err
	}

	// Load the full connector row (including tokens)
	var provider, providerURL, accessToken, patToken, tokenType string
	err = s.db.QueryRow(`
		SELECT provider, provider_url, COALESCE(access_token, ''), COALESCE(pat_token, ''), COALESCE(token_type, '')
		FROM integration_tokens WHERE id = $1
	`, id).Scan(&provider, &providerURL, &accessToken, &patToken, &tokenType)
	if err != nil {
		if err == sql.ErrNoRows {
			return c.JSON(http.StatusNotFound, ErrorResponse{Error: "Connector not found"})
		}
		return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "Failed to load connector"})
	}
	if err := secretbox.DecryptFields(&accessToken, &patToken); err != nil {
		log.Printf("Failed to decrypt token of connector %d: %v", id, err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "Failed to load connector"})
	}

	// A GitHub App connector's token is an installation token, which GitHub rejects on the /user endpoint used
	// below ("Resource not accessible by integration"). Prove the installation is reachable by minting a new
	// installation token instead.
	if tokenType == storagegithub.TokenTypeGitHubApp {
		store := storagegithub.NewTokenStore(s.db)
		rec, recErr := store.GetGitHubTokenByConnectorID(int64(id))
		var refreshErr error
		if recErr != nil {
			refreshErr = recErr
		} else {
			_, refreshErr = githubapp.RefreshConnectorToken(c.Request().Context(), store, rec)
		}
		if refreshErr != nil {
			return c.JSON(http.StatusOK, map[string]interface{}{
				"valid":   false,
				"message": fmt.Sprintf("Connection failed: the LiveReview GitHub App installation is not reachable (%s)", refreshErr.Error()),
			})
		}
		return c.JSON(http.StatusOK, map[string]interface{}{
			"valid":   true,
			"message": "Connection is working",
		})
	}

	// Determine which credential to use for validation
	credential := patToken
	if credential == "" {
		credential = accessToken
	}
	if credential == "" || credential == "NA" {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"valid":   false,
			"message": "No stored credentials found for this connector. Please reconnect it.",
		})
	}

	// Validate against the appropriate provider
	var validateErr error
	switch provider {
	case "gitlab", "gitlab-com", "gitlab-self-hosted":
		_, validateErr = gitlabprovider.FetchGitLabProfile(providerURL, credential)
	case "github":
		_, validateErr = githubprovider.FetchGitHubProfile(credential)
	case "bitbucket":
		// Bitbucket requires email + api_token for validation
		var metadataRaw []byte
		err = s.db.QueryRow(`SELECT COALESCE(metadata, '{}') FROM integration_tokens WHERE id = $1`, id).Scan(&metadataRaw)
		if err != nil {
			validateErr = fmt.Errorf("failed to load connector metadata")
			break
		}
		var metadata map[string]interface{}
		if len(metadataRaw) > 0 {
			if err := json.Unmarshal(metadataRaw, &metadata); err != nil {
				validateErr = fmt.Errorf("Bitbucket connector has corrupt metadata; please reconnect the integration")
				break
			}
		}
		email, ok := metadata["email"].(string)
		if !ok || email == "" {
			validateErr = fmt.Errorf("Bitbucket connector missing or invalid email in metadata; please reconnect the integration")
			break
		}
		_, validateErr = FetchBitbucketProfile(email, credential)
	case "gitea":
		_, validateErr = giteaprovider.FetchGiteaProfile(providerURL, credential)
	case "azure-devops", "azuredevops":
		_, validateErr = azuredevopsprovider.FetchAzureDevOpsProfile(providerURL, credential)
	default:
		return c.JSON(http.StatusBadRequest, map[string]interface{}{
			"valid":   false,
			"message": fmt.Sprintf("Testing connections for %s is not yet supported", provider),
		})
	}

	if validateErr != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"valid":   false,
			"message": fmt.Sprintf("Connection failed: %s", validateErr.Error()),
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"valid":   true,
		"message": "Connection is working",
	})
}

// tokenSuffix returns the last 4 characters of a connector's token, for display. "NA" is the
// access_token placeholder of PAT rows.
func tokenSuffix(storedPAT, storedAccess string) (string, error) {
	token, err := secretbox.Decrypt(storedPAT)
	if err != nil {
		return "", err
	}
	if token == "" {
		if token, err = secretbox.Decrypt(storedAccess); err != nil || token == "NA" {
			return "", err
		}
	}
	r := []rune(token)
	return string(r[max(0, len(r)-4):]), nil
}
