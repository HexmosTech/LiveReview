package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/livereview/internal/aiselection"
	"github.com/livereview/internal/commentpolicy"
	"github.com/livereview/internal/config"
	"github.com/livereview/internal/license"
	"github.com/livereview/internal/review"
	"github.com/livereview/internal/secretbox"
	cpstore "github.com/livereview/storage/commentpolicy"
)

// validateAndParseURL validates the input URL string, parses it, and returns the parsed URL and base URL.
func validateAndParseURL(rawURL string) (*url.URL, string, error) {
	log.Printf("[DEBUG] validateAndParseURL: Validating URL: %s", rawURL)
	if rawURL == "" {
		log.Printf("[DEBUG] validateAndParseURL: URL validation failed - URL is empty")
		return nil, "", fmt.Errorf("URL is required")
	}

	log.Printf("[DEBUG] validateAndParseURL: Parsing URL")
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		log.Printf("[DEBUG] validateAndParseURL: URL parsing failed: %v", err)
		return nil, "", fmt.Errorf("invalid URL format: %v", err)
	}
	log.Printf("[DEBUG] validateAndParseURL: URL parsed successfully. Scheme: %s, Host: %s, Path: %s",
		parsedURL.Scheme, parsedURL.Host, parsedURL.Path)

	baseURL := parsedURL.Scheme + "://" + parsedURL.Host
	log.Printf("[DEBUG] validateAndParseURL: Extracted base URL: %s", baseURL)
	return parsedURL, baseURL, nil
}

// TriggerReviewRequest represents the request to trigger a new code review
type TriggerReviewRequest struct {
	URL string `json:"url"`
	// PullRequestID, if the caller already knows the internal pull_requests.id (e.g. createReview),
	// skips setupReviewContext's best-effort web_url lookup and links the review directly.
	PullRequestID *int64 `json:"-"`
}

// TriggerReviewResponse represents the response from triggering a code review
type TriggerReviewResponse struct {
	Message  string `json:"message"`
	URL      string `json:"url"`
	ReviewID string `json:"reviewId"`
}

// IntegrationToken holds the token data retrieved from database
type IntegrationToken struct {
	ID           int64
	Provider     string
	AccessToken  string
	RefreshToken sql.NullString
	ExpiresAt    sql.NullTime
	ClientID     string
	ClientSecret sql.NullString
	ProviderURL  string
	TokenType    string
	PatToken     string
	Metadata     map[string]interface{}
	OrgID        int64
}

// maskToken safely masks a token for logging
func maskToken(token string) string {
	if len(token) <= 12 {
		return "[HIDDEN]"
	}
	return "..." + token[len(token)-4:]
}

// findIntegrationToken queries the database to find an integration token for the given base URL
func (s *Server) findIntegrationToken(baseURL string, orgID int64) (*IntegrationToken, error) {
	sqlQuery := `
		SELECT id, provider, access_token, refresh_token, expires_at, provider_app_id, client_secret, provider_url, token_type, pat_token, COALESCE(metadata, '{}')
		FROM integration_tokens
		WHERE provider_url LIKE '%' || $1 || '%' AND org_id = $2
		  AND COALESCE(metadata->>'removed', 'false') <> 'true'
		ORDER BY created_at DESC
		LIMIT 1
	`
	log.Printf("[DEBUG] findIntegrationToken: Query base URL: %s", baseURL)

	token := &IntegrationToken{}
	var metadataJSON string
	err := s.db.QueryRow(sqlQuery, baseURL, orgID).Scan(
		&token.ID, &token.Provider, &token.AccessToken, &token.RefreshToken,
		&token.ExpiresAt, &token.ClientID, &token.ClientSecret, &token.ProviderURL,
		&token.TokenType, &token.PatToken, &metadataJSON,
	)

	if err == sql.ErrNoRows {
		log.Printf("[DEBUG] findIntegrationToken: No integration token found for URL: %s", baseURL)
		s.logAvailableTokens() // Helper to show what tokens are available
		return nil, fmt.Errorf("URL is not from a connected Git provider. Please connect the provider first")
	} else if err != nil {
		log.Printf("[DEBUG] findIntegrationToken: Database error: %v", err)
		if strings.Contains(err.Error(), "pat_token") || strings.Contains(err.Error(), "converting NULL") {
			return nil, fmt.Errorf("your Git provider connection is outdated. Please delete and reconnect it from Providers → Git Providers")
		}
		return nil, fmt.Errorf("failed to load Git provider configuration. Please try again later")
	}

	if err := secretbox.DecryptFields(&token.AccessToken, &token.RefreshToken.String, &token.ClientSecret.String, &token.PatToken); err != nil {
		log.Printf("[ERROR] findIntegrationToken: cannot decrypt token %d: %v", token.ID, err)
		return nil, fmt.Errorf("failed to load Git provider configuration. Please try again later")
	}

	// Parse metadata JSON
	token.Metadata = make(map[string]interface{})
	if metadataJSON != "" && metadataJSON != "{}" {
		if err := json.Unmarshal([]byte(metadataJSON), &token.Metadata); err != nil {
			log.Printf("[DEBUG] findIntegrationToken: Failed to parse metadata: %v", err)
			// Continue with empty metadata rather than failing
		}
	}

	log.Printf("[DEBUG] findIntegrationToken: Found integration token. ID: %d, Provider: %s, Provider URL: %s",
		token.ID, token.Provider, token.ProviderURL)
	log.Printf("[DEBUG] findIntegrationToken: Token details - Access Token: %s, Has Refresh Token: %v, Expires At: %v",
		maskToken(token.AccessToken), token.RefreshToken.Valid, token.ExpiresAt)

	return token, nil
}

// loadIntegrationTokenByID loads an integration token by its primary key, for callers that already have a connector_id (e.g. reviews.connector_id) rather than a URL to match against.
func (s *Server) loadIntegrationTokenByID(connectorID int64) (*IntegrationToken, error) {
	sqlQuery := `
		SELECT id, provider, access_token, refresh_token, expires_at, provider_app_id, client_secret, provider_url, token_type, pat_token, COALESCE(metadata, '{}'), org_id
		FROM integration_tokens
		WHERE id = $1
	`
	token := &IntegrationToken{}
	var metadataJSON string
	err := s.db.QueryRow(sqlQuery, connectorID).Scan(
		&token.ID, &token.Provider, &token.AccessToken, &token.RefreshToken,
		&token.ExpiresAt, &token.ClientID, &token.ClientSecret, &token.ProviderURL,
		&token.TokenType, &token.PatToken, &metadataJSON, &token.OrgID,
	)
	if err != nil {
		log.Printf("[DEBUG] loadIntegrationTokenByID: Database error: %v", err)
		if strings.Contains(err.Error(), "pat_token") || strings.Contains(err.Error(), "converting NULL") {
			return nil, fmt.Errorf("your Git provider connection is outdated. Please delete and reconnect it from Providers → Git Providers")
		}
		return nil, fmt.Errorf("failed to load Git provider configuration. Please try again later")
	}

	if err := secretbox.DecryptFields(&token.AccessToken, &token.RefreshToken.String, &token.ClientSecret.String, &token.PatToken); err != nil {
		log.Printf("[ERROR] loadIntegrationTokenByID: cannot decrypt token %d: %v", token.ID, err)
		return nil, fmt.Errorf("failed to load Git provider configuration. Please try again later")
	}

	token.Metadata = make(map[string]interface{})
	if metadataJSON != "" && metadataJSON != "{}" {
		if err := json.Unmarshal([]byte(metadataJSON), &token.Metadata); err != nil {
			log.Printf("[DEBUG] loadIntegrationTokenByID: Failed to parse metadata: %v", err)
		}
	}

	return token, nil
}

// logAvailableTokens logs all available tokens in the database for debugging
func (s *Server) logAvailableTokens() {
	var count int
	countErr := s.db.QueryRow("SELECT COUNT(*) FROM integration_tokens").Scan(&count)
	if countErr == nil {
		log.Printf("[DEBUG] logAvailableTokens: Found %d total integration tokens in database", count)

		rows, listErr := s.db.Query("SELECT id, provider, provider_url FROM integration_tokens")
		if listErr == nil {
			defer rows.Close()
			log.Printf("[DEBUG] logAvailableTokens: Available tokens:")
			for rows.Next() {
				var id int64
				var prov, url string
				if scanErr := rows.Scan(&id, &prov, &url); scanErr == nil {
					log.Printf("[DEBUG] logAvailableTokens:   - ID: %d, Provider: %s, URL: %s", id, prov, url)
				}
			}
		}
	}
}

// checkTokenNeedsRefresh determines if a token needs to be refreshed
func checkTokenNeedsRefresh(token *IntegrationToken, forceRefresh bool) bool {
	if token.Provider == "github" {
		log.Printf("[DEBUG] checkTokenNeedsRefresh: Skipping refresh for GitHub PAT tokens")
		return false
	}
	tokenNeedsRefresh := false
	if token.ExpiresAt.Valid {
		log.Printf("[DEBUG] checkTokenNeedsRefresh: Token expires at: %v", token.ExpiresAt.Time)
		timeUntilExpiry := time.Until(token.ExpiresAt.Time)
		log.Printf("[DEBUG] checkTokenNeedsRefresh: Time until expiry: %v", timeUntilExpiry)
		tokenNeedsRefresh = time.Now().Add(5 * time.Minute).After(token.ExpiresAt.Time)
		log.Printf("[DEBUG] checkTokenNeedsRefresh: Token needs refresh based on expiry: %v", tokenNeedsRefresh)
	} else {
		log.Printf("[DEBUG] checkTokenNeedsRefresh: Token has no expiry time")
	}
	if forceRefresh {
		log.Printf("[DEBUG] checkTokenNeedsRefresh: Forcing token refresh for debugging")
		tokenNeedsRefresh = true
	}
	log.Printf("[DEBUG] checkTokenNeedsRefresh: Final decision - needs refresh: %v", tokenNeedsRefresh)
	return tokenNeedsRefresh
}

// refreshTokenIfNeeded refreshes the token if it needs refreshing and updates the token data
func (s *Server) refreshTokenIfNeeded(token *IntegrationToken, forceRefresh bool) error {
	if !checkTokenNeedsRefresh(token, forceRefresh) {
		return nil
	}

	log.Printf("[DEBUG] refreshTokenIfNeeded: Token for integration ID %d needs refreshing...", token.ID)
	log.Printf("[DEBUG] refreshTokenIfNeeded: Refresh parameters - Client ID: %s, Client Secret length: %d, Provider URL: %s",
		token.ClientID, len(token.ClientSecret.String), token.ProviderURL)

	result := s.RefreshGitLabToken(token.ID, token.ClientID, token.ClientSecret.String)

	if result.Error != nil {
		log.Printf("[DEBUG] refreshTokenIfNeeded: Failed to refresh token: %v", result.Error)
		log.Printf("[DEBUG] refreshTokenIfNeeded: Will try to continue with existing token despite refresh failure")
		return fmt.Errorf("failed to refresh token: %v", result.Error)
	}

	// Update token with refreshed values
	log.Printf("[DEBUG] refreshTokenIfNeeded: Token refreshed successfully")
	token.AccessToken = result.TokenData.AccessToken
	token.RefreshToken = sql.NullString{String: result.TokenData.RefreshToken, Valid: result.TokenData.RefreshToken != ""}

	// Safely log part of the new token
	maskedToken := "unknown"
	if len(token.AccessToken) > 10 {
		maskedToken = token.AccessToken[:5] + "..." + token.AccessToken[len(token.AccessToken)-5:]
	}
	log.Printf("[DEBUG] refreshTokenIfNeeded: Updated access token: %s (type: %s, length: %d)",
		maskedToken,
		strings.Split(token.AccessToken, "-")[0],
		len(token.AccessToken))

	return nil
}

// validateProvider checks if the provider is supported
func validateProvider(provider string) error {
	// Support GitLab variants (gitlab, gitlab-self-hosted, etc.), GitHub variants, Bitbucket variants, Gitea, and Azure DevOps
	if !strings.HasPrefix(provider, "gitlab") &&
		!strings.HasPrefix(provider, "github") &&
		!strings.HasPrefix(provider, "bitbucket") &&
		!strings.HasPrefix(provider, "gitea") &&
		!strings.HasPrefix(provider, "azuredevops") {
		log.Printf("[DEBUG] validateProvider: Unsupported provider: %s", provider)
		return fmt.Errorf("unsupported provider type: %s. Currently, GitLab, GitHub, Bitbucket, Gitea, and Azure DevOps variants are supported", provider)
	}
	log.Printf("[DEBUG] validateProvider: Provider is supported: %s", provider)
	return nil
}

// ensureValidToken ensures we have a valid token, falling back to config file if needed
func ensureValidToken(token *IntegrationToken) string {
	// Handle GitHub PAT tokens
	if strings.HasPrefix(token.Provider, "github") && (token.TokenType == "PAT" || token.TokenType == "GITHUB_APP") {
		log.Printf("[DEBUG] ensureValidToken: Using GitHub PAT from database: %s", maskToken(token.PatToken))
		return token.PatToken
	}

	// Handle GitLab variants (gitlab, gitlab-self-hosted, etc.)
	if strings.HasPrefix(token.Provider, "gitlab") {
		// Prefer PAT token if available
		if token.TokenType == "PAT" && token.PatToken != "" {
			log.Printf("[DEBUG] ensureValidToken: Using GitLab PAT from database: %s", maskToken(token.PatToken))
			return token.PatToken
		}

		// Fall back to access token
		accessToken := token.AccessToken
		if len(accessToken) < 20 || !strings.HasPrefix(accessToken, "glpat-") {
			log.Printf("[DEBUG] ensureValidToken: Token from database doesn't look like a valid GitLab PAT, trying config file...")
			cfg, err := config.LoadConfig("")
			if err == nil && cfg != nil {
				if gitlabConfig, ok := cfg.Providers["gitlab"]; ok {
					if configToken, ok := gitlabConfig["token"].(string); ok && configToken != "" {
						log.Printf("[DEBUG] ensureValidToken: Found token in config file: %s", maskToken(configToken))
						log.Printf("[DEBUG] ensureValidToken: Falling back to config file token")
						accessToken = configToken
					}
				}
			}
		}
		return accessToken
	}

	// Handle Bitbucket variants
	if strings.HasPrefix(token.Provider, "bitbucket") {
		// Prefer PAT token if available
		if token.TokenType == "PAT" && token.PatToken != "" {
			log.Printf("[DEBUG] ensureValidToken: Using Bitbucket PAT from database: %s", maskToken(token.PatToken))
			return token.PatToken
		}

		// Fall back to access token
		accessToken := token.AccessToken
		log.Printf("[DEBUG] ensureValidToken: Using Bitbucket access token: %s", maskToken(accessToken))
		return accessToken
	}

	// Handle Gitea variants
	if strings.HasPrefix(token.Provider, "gitea") {
		if token.TokenType == "PAT" && token.PatToken != "" {
			pat, _, _ := decodePATPayload(token.PatToken)
			log.Printf("[DEBUG] ensureValidToken: Using Gitea PAT from database: %s", maskToken(pat))
			return pat
		}
		pat, _, _ := decodePATPayload(token.AccessToken)
		if pat == "" {
			pat = token.AccessToken
		}
		log.Printf("[DEBUG] ensureValidToken: Using Gitea access token: %s", maskToken(pat))
		return pat
	}

	// Handle Azure DevOps variants
	if strings.HasPrefix(token.Provider, "azuredevops") {
		log.Printf("[DEBUG] ensureValidToken: Using Azure DevOps PAT from database: %s", maskToken(token.PatToken))
		return token.PatToken
	}

	// Default fallback
	return token.AccessToken
}

// createReviewService creates a new review service instance per request.
// Concurrency ceiling and review timeout are resolved per-org (soft
// preference) clamped against the instance-wide ceiling (see
// internal/reviewperf and internal/aiselection.Selection) instead of always
// using the hardcoded review.DefaultReviewConfig() defaults.
func (s *Server) createReviewService(token *IntegrationToken, orgID int64, planCode license.PlanType) (*review.Service, error) {
	// Create factories for this specific request
	providerFactory := review.NewStandardProviderFactory()
	aiProviderFactory := review.NewStandardAIProviderFactory()

	reviewConfig := review.DefaultReviewConfig()

	selection, err := s.getReviewAISelectionFromDatabase(context.Background(), orgID, planCode)
	if err != nil {
		// Fall back to the system defaults already in reviewConfig rather
		// than failing review creation over a performance-settings lookup.
		log.Printf("[WARN] createReviewService: failed to resolve review performance settings for org %d, using defaults: %v", orgID, err)
	} else {
		reviewConfig.MaxConcurrentBatches = selection.EffectiveMaxConcurrentBatches
		reviewConfig.ReviewTimeout = time.Duration(selection.EffectiveReviewTimeoutSeconds) * time.Second
	}

	// Create review service for this specific request
	reviewService := review.NewService(providerFactory, aiProviderFactory, reviewConfig)

	return reviewService, nil
}

type reviewAISelection = aiselection.Selection

// getAIConfigFromDatabase retrieves the Leader AI configuration for compatibility with existing call sites.
func (s *Server) getAIConfigFromDatabase(ctx context.Context, orgID int64, planCode license.PlanType) (review.AIConfig, error) {
	selection, err := s.getReviewAISelectionFromDatabase(ctx, orgID, planCode)
	if err != nil {
		return review.AIConfig{}, err
	}
	return selection.Leader, nil
}

// getReviewAISelectionFromDatabase resolves the org's AI connector(s); logic lives in internal/aiselection so workers can reuse it.
func (s *Server) getReviewAISelectionFromDatabase(ctx context.Context, orgID int64, planCode license.PlanType) (*reviewAISelection, error) {
	return aiselection.GetReviewAISelection(ctx, s.db, orgID, planCode)
}

// buildReviewRequest creates a review request for the given parameters
func (s *Server) buildReviewRequest(
	token *IntegrationToken,
	requestURL, reviewID, accessToken string,
	orgID int64,
	planCode license.PlanType,
) (*review.ReviewRequest, error) {
	selection, err := s.getReviewAISelectionFromDatabase(context.Background(), orgID, planCode)
	if err != nil {
		return nil, fmt.Errorf("failed to get AI configuration from database: %w", err)
	}

	providerConfig := buildProviderConfig(token, requestURL, accessToken)

	var commentPolicyPtr *commentpolicy.Policy
	if policy, pErr := cpstore.GetOrgPolicy(context.Background(), s.db, orgID); pErr != nil {
		log.Printf("[WARN] failed to load org pr_comments policy for org=%d: %v", orgID, pErr)
	} else {
		commentPolicyPtr = &policy
	}
	baseURL, _ := s.GetProductionURLDirectly()

	// Create review request directly without config service
	reviewRequest := &review.ReviewRequest{
		URL:               requestURL,
		ReviewID:          reviewID,
		Provider:          providerConfig,
		AI:                selection.Leader,
		HelperAI:          selection.Helper,
		HelperEnabled:     selection.HelperEnabled,
		HelperMode:        selection.HelperMode,
		CommentPolicy:     commentPolicyPtr,
		LiveReviewBaseURL: baseURL,
	}

	return reviewRequest, nil
}

// buildProviderConfig builds the review.ProviderConfig a provider factory needs to instantiate a provider, given the integration token and the target PR/MR URL. accessToken is the fallback token used for non-PAT integrations (e.g. OAuth).
func buildProviderConfig(token *IntegrationToken, requestURL, accessToken string) review.ProviderConfig {
	providerToken := accessToken
	providerConfigMap := map[string]interface{}{}
	if (token.TokenType == "PAT" || token.TokenType == "GITHUB_APP") && token.PatToken != "" {
		if strings.HasPrefix(token.Provider, "github") {
			providerToken = token.PatToken
			providerConfigMap["pat_token"] = token.PatToken
		} else if strings.HasPrefix(token.Provider, "gitlab") {
			providerToken = token.PatToken
			providerConfigMap["pat_token"] = token.PatToken
		} else if strings.HasPrefix(token.Provider, "bitbucket") {
			providerToken = token.PatToken
			providerConfigMap["pat_token"] = token.PatToken
			// For Bitbucket, also need email from metadata if available
			if token.Metadata != nil {
				if email, ok := token.Metadata["email"].(string); ok {
					providerConfigMap["email"] = email
				}
			}
			// Pass the full PR URL so the factory can parse workspace/repo from it
			providerConfigMap["repo_url"] = requestURL
		} else if strings.HasPrefix(token.Provider, "gitea") {
			pat, user, pass := decodePATPayload(token.PatToken)
			if pat == "" {
				pat = token.PatToken
			}
			providerToken = pat
			providerConfigMap["pat_token"] = pat
			if user != "" {
				providerConfigMap["username"] = user
			}
			if pass != "" {
				providerConfigMap["password"] = pass
			}
		} else if strings.HasPrefix(token.Provider, "azuredevops") {
			providerToken = token.PatToken
			providerConfigMap["pat_token"] = token.PatToken
		}
	}

	// Provide base URL to provider configs that need it
	if strings.HasPrefix(token.Provider, "azuredevops") {
		providerConfigMap["base_url"] = token.ProviderURL
	}
	if strings.HasPrefix(token.Provider, "gitea") {
		providerConfigMap["base_url"] = token.ProviderURL
		if _, ok := providerConfigMap["pat_token"]; !ok {
			providerConfigMap["pat_token"] = providerToken
		}
	}

	return review.ProviderConfig{
		Type:   token.Provider,
		URL:    token.ProviderURL,
		Token:  providerToken,
		Config: providerConfigMap,
	}
}

// truncateString truncates a string to the specified length
func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// decodePATPayload attempts to parse a JSON-encoded PAT payload that may include
// additional credentials for providers like Gitea. Expected format:
// {"pat":"...","username":"...","password":"..."}
// If parsing fails, returns empty strings allowing callers to fall back.
func decodePATPayload(raw string) (pat, username, password string) {
	var payload struct {
		Pat      string `json:"pat"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &payload); err != nil {
		return "", "", ""
	}
	return payload.Pat, payload.Username, payload.Password
}

// parseTriggerReviewRequest parses the request body into a TriggerReviewRequest and returns an error if parsing fails.
func parseTriggerReviewRequest(c echo.Context) (*TriggerReviewRequest, error) {
	req := new(TriggerReviewRequest)
	log.Printf("[DEBUG] TriggerReview: Parsing request body")
	if err := c.Bind(req); err != nil {
		log.Printf("[DEBUG] TriggerReview: Failed to parse request body: %v", err)
		return nil, err
	}
	log.Printf("[DEBUG] TriggerReview: Request body parsed successfully")
	return req, nil
}
