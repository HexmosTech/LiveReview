/*
Package jobqueue provides a River-based job queue system for managing webhook installations.

For configuration options, retry policies, and tuning parameters, see queue_config.go.
All configurable values have been moved there for easier management.

WEBHOOK MIGRATION STRATEGY:
Existing webhooks with old URLs (without connector_id) will NOT be automatically migrated.
New webhook URL format: {baseURL}/api/v1/{provider}-hook/{connector_id}
Old webhook URL format: {baseURL}/api/v1/{provider}-hook (deprecated)

Users must manually re-enable manual trigger from the ConnectorDetails UI page to update
their webhooks to the new connector-scoped URL format. This ensures proper org context
derivation and multi-org isolation. Old webhooks will return 404 after deployment,
prompting users to reconfigure via the "Enable Manual Trigger" button.
*/
package jobqueue

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/livereview/internal/githubapp"
	"github.com/livereview/internal/policyengine"
	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/providers/gitea"
	"github.com/livereview/internal/secretbox"
	"github.com/livereview/internal/seed_demo"
	networkjobqueue "github.com/livereview/network/jobqueue"
	storagejobqueue "github.com/livereview/storage/jobqueue"
	"github.com/livereview/storage/providers/pullrequests"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/robfig/cron/v3"
)

// GitLab API response structures
type GitLabProject struct {
	ID                int    `json:"id"`
	Name              string `json:"name"`
	NameWithNamespace string `json:"name_with_namespace"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
}

type GitLabHook struct {
	ID                    int    `json:"id"`
	URL                   string `json:"url"`
	PushEvents            bool   `json:"push_events"`
	IssuesEvents          bool   `json:"issues_events"`
	MergeRequestsEvents   bool   `json:"merge_requests_events"`
	TagPushEvents         bool   `json:"tag_push_events"`
	NoteEvents            bool   `json:"note_events"`
	JobEvents             bool   `json:"job_events"`
	PipelineEvents        bool   `json:"pipeline_events"`
	EnableSSLVerification bool   `json:"enable_ssl_verification"`
}

type WebhookPayload struct {
	URL                   string `json:"url"`
	Token                 string `json:"token"`
	PushEvents            bool   `json:"push_events"`
	IssuesEvents          bool   `json:"issues_events"`
	MergeRequestsEvents   bool   `json:"merge_requests_events"`
	TagPushEvents         bool   `json:"tag_push_events"`
	NoteEvents            bool   `json:"note_events"`
	JobEvents             bool   `json:"job_events"`
	PipelineEvents        bool   `json:"pipeline_events"`
	EnableSSLVerification bool   `json:"enable_ssl_verification"`
}

// GitHub API response structures
type GitHubRepository struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Private bool `json:"private"`
}

type GitHubHook struct {
	ID     int      `json:"id"`
	Name   string   `json:"name"`
	Active bool     `json:"active"`
	Events []string `json:"events"`
	Config struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
		Secret      string `json:"secret,omitempty"`
		InsecureSSL string `json:"insecure_ssl"`
	} `json:"config"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type GitHubWebhookPayload struct {
	Name   string   `json:"name"`
	Active bool     `json:"active"`
	Events []string `json:"events"`
	Config struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
		Secret      string `json:"secret,omitempty"`
		InsecureSSL string `json:"insecure_ssl"`
	} `json:"config"`
}

// Gitea API response structures
type GiteaHook struct {
	ID     int64    `json:"id"`
	Type   string   `json:"type"`
	Active bool     `json:"active"`
	Events []string `json:"events"`
	Config struct {
		URL         string `json:"url"`
		ContentType string `json:"content_type"`
		Secret      string `json:"secret"`
		InsecureSSL bool   `json:"insecure_ssl"`
	} `json:"config"`
}

// WebhookInstallJobArgs represents the arguments for a webhook installation job
type WebhookInstallJobArgs struct {
	ConnectorID int    `json:"connector_id"`
	ProjectPath string `json:"project_path"`
	Provider    string `json:"provider"`
	BaseURL     string `json:"base_url"`
	PAT         string `json:"pat"`
	Rotate      bool   `json:"rotate,omitempty"` // replace an existing hook's secret; never create one
}

// Kind returns the job kind for River
func (WebhookInstallJobArgs) Kind() string {
	return "webhook_install"
}

// WebhookInstallWorker handles webhook installation jobs
type WebhookInstallWorker struct {
	river.WorkerDefaults[WebhookInstallJobArgs]
	pool       *pgxpool.Pool
	config     *QueueConfig
	store      *storagejobqueue.WebhookStore
	httpClient *networkjobqueue.WebhookHTTPClient
}

// WebhookRemovalJobArgs represents the arguments for a webhook removal job
type WebhookRemovalJobArgs struct {
	ConnectorID        int    `json:"connector_id"`
	ProjectPath        string `json:"project_path"`
	Provider           string `json:"provider"`
	BaseURL            string `json:"base_url"`
	PAT                string `json:"pat"`
	SkipRegistryUpdate bool   `json:"skip_registry_update"`
}

// Kind returns the job kind for River
func (WebhookRemovalJobArgs) Kind() string {
	return "webhook_removal"
}

// WebhookRemovalWorker handles webhook removal jobs
type WebhookRemovalWorker struct {
	river.WorkerDefaults[WebhookRemovalJobArgs]
	pool       *pgxpool.Pool
	config     *QueueConfig
	store      *storagejobqueue.WebhookStore
	httpClient *networkjobqueue.WebhookHTTPClient
}

// maskSensitiveHeaders returns a copy of headers with credential-bearing
// values (PRIVATE-TOKEN, Authorization, etc - this worker sets both a
// GitLab PAT and a GitHub PAT into request headers depending on provider)
// masked, safe to pass to a debug log.
func maskSensitiveHeaders(headers http.Header) http.Header {
	masked := make(http.Header, len(headers))
	for name, values := range headers {
		lower := strings.ToLower(name)
		if lower != "authorization" && lower != "private-token" && !strings.Contains(lower, "token") && !strings.Contains(lower, "secret") {
			masked[name] = values
			continue
		}
		maskedValues := make([]string, len(values))
		for i, v := range values {
			if len(v) <= 12 {
				maskedValues[i] = "[HIDDEN]"
			} else {
				maskedValues[i] = v[:8] + "...[HIDDEN]"
			}
		}
		masked[name] = maskedValues
	}
	return masked
}

// getWebhookEndpointForProvider returns the correct webhook endpoint based on the provider
func (w *WebhookInstallWorker) getWebhookEndpointForProvider(provider string) string {
	baseURL := w.config.WebhookConfig.PublicEndpoint

	// Remove any trailing slash
	baseURL = strings.TrimSuffix(baseURL, "/")

	// Replace provider-specific endpoint
	switch provider {
	case "gitlab", "gitlab-com", "gitlab-enterprise":
		// Replace any existing endpoint with gitlab-hook
		if strings.HasSuffix(baseURL, "/github-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/github-hook")
		} else if strings.HasSuffix(baseURL, "/gitlab-hook") {
			// Already correct
			return baseURL
		}
		return baseURL + "/gitlab-hook"
	case "github", "github-com", "github-enterprise":
		// Replace any existing endpoint with github-hook
		if strings.HasSuffix(baseURL, "/gitlab-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/gitlab-hook")
		} else if strings.HasSuffix(baseURL, "/github-hook") {
			// Already correct
			return baseURL
		}
		return baseURL + "/github-hook"
	case "bitbucket", "bitbucket-cloud":
		// Replace any existing endpoint with bitbucket-hook
		if strings.HasSuffix(baseURL, "/gitlab-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/gitlab-hook")
		} else if strings.HasSuffix(baseURL, "/github-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/github-hook")
		} else if strings.HasSuffix(baseURL, "/bitbucket-hook") {
			// Already correct
			return baseURL
		}
		return baseURL + "/bitbucket-hook"
	case "gitea":
		if strings.HasSuffix(baseURL, "/gitlab-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/gitlab-hook")
		} else if strings.HasSuffix(baseURL, "/github-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/github-hook")
		} else if strings.HasSuffix(baseURL, "/bitbucket-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/bitbucket-hook")
		} else if strings.HasSuffix(baseURL, "/gitea-hook") {
			return baseURL
		}
		return baseURL + "/gitea-hook"
	default:
		// For unknown providers, try to strip known endpoints and return base
		if strings.HasSuffix(baseURL, "/gitlab-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/gitlab-hook")
		} else if strings.HasSuffix(baseURL, "/github-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/github-hook")
		} else if strings.HasSuffix(baseURL, "/bitbucket-hook") {
			baseURL = strings.TrimSuffix(baseURL, "/bitbucket-hook")
		}
		return baseURL
	}
}

// getWebhookEndpointForProviderWithCustomEndpoint builds provider-specific endpoint with custom base URL and connector_id
// New URL format: {baseURL}/api/v1/{provider}-hook/{connector_id}
// This enables org context derivation via middleware that extracts connector_id from URL path
func (w *WebhookInstallWorker) getWebhookEndpointForProviderWithCustomEndpoint(provider, customEndpoint string, connectorID int) string {
	// Remove any trailing slash from base URL
	baseURL := strings.TrimSuffix(customEndpoint, "/")

	// Build connector-scoped webhook URL with provider-specific path
	var providerPath string
	switch provider {
	case "gitlab", "gitlab-com", "gitlab-enterprise":
		providerPath = "/api/v1/gitlab-hook"
	case "github", "github-com", "github-enterprise":
		providerPath = "/api/v1/github-hook"
	case "bitbucket", "bitbucket-cloud":
		providerPath = "/api/v1/bitbucket-hook"
	case "gitea":
		providerPath = "/api/v1/gitea-hook"
	case "azuredevops":
		providerPath = "/api/v1/azuredevops-hook"
	default:
		// Fallback to generic webhook endpoint
		providerPath = "/api/v1/webhook"
	}

	// Append connector_id to URL for org context derivation
	return fmt.Sprintf("%s%s/%d", baseURL, providerPath, connectorID)
}

// GitLab API client methods
func (w *WebhookInstallWorker) makeGitLabRequest(ctx context.Context, method, endpoint string, payload interface{}, baseURL, pat string) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		body = bytes.NewBuffer(jsonData)
	}

	fullURL := baseURL + endpoint
	log.Printf("DEBUG: Making %s request to: %s", method, fullURL)

	req, err := w.httpClient.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("PRIVATE-TOKEN", pat)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	log.Printf("DEBUG: Request headers: %v", maskSensitiveHeaders(req.Header))

	resp, err := w.httpClient.Do(req)
	if err != nil {
		log.Printf("ERROR: HTTP request failed: %v", err)
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}

	log.Printf("DEBUG: HTTP response status: %d", resp.StatusCode)
	return resp, nil
}

func (w *WebhookInstallWorker) getProjectID(ctx context.Context, projectPath, baseURL, pat string) (int, error) {
	log.Printf("DEBUG: Getting project ID for path: %s", projectPath)

	// If it's already a numeric ID, return it
	if id, err := strconv.Atoi(projectPath); err == nil {
		log.Printf("DEBUG: Project path is already numeric ID: %d", id)
		return id, nil
	}

	// Otherwise, resolve the path to a numeric ID
	encodedPath := url.QueryEscape(projectPath)
	endpoint := "/api/v4/projects/" + encodedPath
	log.Printf("DEBUG: Making GitLab API request to: %s%s", baseURL, endpoint)

	resp, err := w.makeGitLabRequest(ctx, "GET", endpoint, nil, baseURL, pat)
	if err != nil {
		log.Printf("ERROR: Failed to make GitLab API request: %v", err)
		return 0, fmt.Errorf("failed to get project: %w", err)
	}
	defer resp.Body.Close()

	// Read the response body for debugging
	body, bodyErr := io.ReadAll(resp.Body)
	if bodyErr != nil {
		log.Printf("ERROR: Failed to read response body: %v", bodyErr)
		return 0, fmt.Errorf("failed to read response body: %w", bodyErr)
	}

	log.Printf("DEBUG: GitLab API response status: %d", resp.StatusCode)
	log.Printf("DEBUG: GitLab API response body: %s", string(body))

	if resp.StatusCode != http.StatusOK {
		log.Printf("ERROR: GitLab API returned status %d: %s", resp.StatusCode, string(body))
		return 0, fmt.Errorf("GitLab API error (status %d): %s", resp.StatusCode, string(body))
	}

	var project GitLabProject
	if err := json.Unmarshal(body, &project); err != nil {
		log.Printf("ERROR: Failed to decode project response: %v", err)
		return 0, fmt.Errorf("failed to decode project response: %w", err)
	}

	log.Printf("DEBUG: Successfully resolved project %s to ID: %d", projectPath, project.ID)
	return project.ID, nil
}

func (w *WebhookInstallWorker) webhookExists(ctx context.Context, projectID int, webhookURL, baseURL, pat string) (*GitLabHook, error) {
	resp, err := w.makeGitLabRequest(ctx, "GET", fmt.Sprintf("/api/v4/projects/%d/hooks", projectID), nil, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to list webhooks: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("GitLab API error (status %d): %s", resp.StatusCode, string(body))
	}

	var hooks []GitLabHook
	if err := json.NewDecoder(resp.Body).Decode(&hooks); err != nil {
		return nil, fmt.Errorf("failed to decode hooks response: %w", err)
	}

	for _, hook := range hooks {
		if hook.URL == webhookURL {
			return &hook, nil
		}
	}

	return nil, nil // Not found
}

func (w *WebhookInstallWorker) installGitLabWebhook(ctx context.Context, projectID int, baseURL, pat string, connectorID int) (*GitLabHook, error) {
	currentEndpoint, err := w.store.GetWebhookPublicEndpoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get current webhook endpoint: %w", err)
	}
	if currentEndpoint == "" {
		return nil, fmt.Errorf("webhook endpoint not configured: please set livereview_prod_url in settings before installing webhooks")
	}

	// Get provider-specific webhook endpoint with connector_id for org scoping
	webhookURL := w.getWebhookEndpointForProviderWithCustomEndpoint("gitlab", currentEndpoint, connectorID)

	// Check if webhook already exists
	existingHook, err := w.webhookExists(ctx, projectID, webhookURL, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing webhooks: %w", err)
	}
	if existingHook == nil && updateOnly(ctx) {
		return nil, errNoHookToRotate
	}

	payload := WebhookPayload{
		URL:                   webhookURL,
		Token:                 webhookSecret(connectorID),
		PushEvents:            w.config.WebhookConfig.Events.PushEvents,
		IssuesEvents:          w.config.WebhookConfig.Events.IssuesEvents,
		MergeRequestsEvents:   w.config.WebhookConfig.Events.MergeRequestsEvents,
		TagPushEvents:         w.config.WebhookConfig.Events.TagPushEvents,
		NoteEvents:            w.config.WebhookConfig.Events.NoteEvents,
		JobEvents:             w.config.WebhookConfig.Events.JobEvents,
		PipelineEvents:        w.config.WebhookConfig.Events.PipelineEvents,
		EnableSSLVerification: w.config.WebhookConfig.EnableSSL,
	}

	if existingHook != nil {
		// Update existing webhook
		resp, err := w.makeGitLabRequest(ctx, "PUT", fmt.Sprintf("/api/v4/projects/%d/hooks/%d", projectID, existingHook.ID), payload, baseURL, pat)
		if err != nil {
			return nil, fmt.Errorf("failed to update webhook: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("GitLab API error updating webhook (status %d): %s", resp.StatusCode, string(body))
		}

		var updatedHook GitLabHook
		if err := json.NewDecoder(resp.Body).Decode(&updatedHook); err != nil {
			return nil, fmt.Errorf("failed to decode updated webhook response: %w", err)
		}

		log.Printf("Updated existing webhook #%d for project %d", updatedHook.ID, projectID)
		return &updatedHook, nil
	} else {
		// Create new webhook
		resp, err := w.makeGitLabRequest(ctx, "POST", fmt.Sprintf("/api/v4/projects/%d/hooks", projectID), payload, baseURL, pat)
		if err != nil {
			return nil, fmt.Errorf("failed to create webhook: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("GitLab API error creating webhook (status %d): %s", resp.StatusCode, string(body))
		}

		var newHook GitLabHook
		if err := json.NewDecoder(resp.Body).Decode(&newHook); err != nil {
			return nil, fmt.Errorf("failed to decode new webhook response: %w", err)
		}

		log.Printf("Created new webhook #%d for project %d", newHook.ID, projectID)
		return &newHook, nil
	}
}

// Work performs the webhook installation
func (w *WebhookInstallWorker) Work(ctx context.Context, job *river.Job[WebhookInstallJobArgs]) error {
	if !job.Args.Rotate {
		return w.install(ctx, job)
	}
	err := w.install(context.WithValue(ctx, updateOnlyKey{}, true), job)
	if errors.Is(err, errNoHookToRotate) {
		log.Printf("No webhook to rotate for project %s (connector %d)", job.Args.ProjectPath, job.Args.ConnectorID)
		return nil
	}
	return err
}

func (w *WebhookInstallWorker) install(ctx context.Context, job *river.Job[WebhookInstallJobArgs]) error {
	if _, err := secretbox.WebhookSecret(int64(job.Args.ConnectorID)); err != nil {
		return err
	}
	// Jobs queued before encryption hold a plaintext PAT, which passes through unchanged.
	if err := secretbox.DecryptFields(&job.Args.PAT); err != nil {
		return fmt.Errorf("decrypt job token: %w", err)
	}
	if w.httpClient == nil {
		return fmt.Errorf("webhook install worker HTTP client is not configured")
	}
	if w.store == nil {
		return fmt.Errorf("webhook install worker store is not configured")
	}

	args := job.Args

	log.Printf("Processing webhook installation for project: %s (connector: %d, provider: %s)",
		args.ProjectPath, args.ConnectorID, args.Provider)

	// Handle different providers
	if strings.HasPrefix(args.Provider, "gitlab") {
		return w.handleGitLabWebhookInstall(ctx, args)
	} else if strings.HasPrefix(args.Provider, "github") {
		err := w.handleGitHubWebhookInstall(ctx, args)
		var rlErr *providers.RateLimitedError
		if errors.As(err, &rlErr) {
			log.Printf("GitHub rate limit hit while installing webhook for %s; snoozing job for %s", args.ProjectPath, rlErr.RetryAfter)
			return river.JobSnooze(rlErr.RetryAfter)
		}
		return err
	} else if strings.HasPrefix(args.Provider, "bitbucket") {
		return w.handleBitbucketWebhookInstall(ctx, args)
	} else if strings.HasPrefix(args.Provider, "gitea") {
		return w.handleGiteaWebhookInstall(ctx, args)
	} else if strings.HasPrefix(args.Provider, "azuredevops") {
		return w.handleAzureDevOpsWebhookInstall(ctx, args)
	} else {
		return fmt.Errorf("unsupported provider: %s", args.Provider)
	}
}

// handleGitLabWebhookInstall handles GitLab webhook installation
func (w *WebhookInstallWorker) handleGitLabWebhookInstall(ctx context.Context, args WebhookInstallJobArgs) error {
	// Get the numeric project ID from GitLab
	projectID, err := w.getProjectID(ctx, args.ProjectPath, args.BaseURL, args.PAT)
	if err != nil {
		log.Printf("Failed to get project ID for %s: %v", args.ProjectPath, err)
		return fmt.Errorf("failed to get project ID: %w", err)
	}

	log.Printf("Resolved project %s to ID: %d", args.ProjectPath, projectID)

	// Install the webhook in GitLab with connector_id for org scoping
	webhook, err := w.installGitLabWebhook(ctx, projectID, args.BaseURL, args.PAT, args.ConnectorID)
	if err != nil {
		log.Printf("Failed to install webhook for project %s (ID: %d): %v", args.ProjectPath, projectID, err)
		return fmt.Errorf("failed to install webhook: %w", err)
	}

	log.Printf("Successfully installed GitLab webhook #%d for project %s", webhook.ID, args.ProjectPath)

	// Update the webhook_registry with the actual webhook details
	err = w.updateWebhookRegistryGitLab(ctx, args, webhook)
	if err != nil {
		log.Printf("Failed to update webhook registry for project %s: %v", args.ProjectPath, err)
		// Don't return error here since webhook was successfully installed
		// Just log the issue
	}

	log.Printf("GitLab webhook installation completed for project: %s", args.ProjectPath)
	return nil
}

// handleGitHubWebhookInstall handles GitHub webhook installation
func (w *WebhookInstallWorker) handleGitHubWebhookInstall(ctx context.Context, args WebhookInstallJobArgs) error {
	// Parse GitHub repository from project path (format: owner/repo)
	parts := strings.SplitN(args.ProjectPath, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid GitHub repository format: %s (expected: owner/repo)", args.ProjectPath)
	}
	owner, repo := parts[0], parts[1]

	log.Printf("Installing GitHub webhook for repository: %s/%s", owner, repo)

	// Install the webhook in GitHub with connector_id for org scoping
	webhook, err := w.installGitHubWebhook(ctx, owner, repo, args.BaseURL, args.PAT, args.ConnectorID)
	if err != nil {
		log.Printf("Failed to install webhook for GitHub repository %s/%s: %v", owner, repo, err)
		return fmt.Errorf("failed to install webhook: %w", err)
	}

	log.Printf("Successfully installed GitHub webhook #%d for repository %s/%s", webhook.ID, owner, repo)

	// Update the webhook_registry with the actual webhook details
	err = w.updateWebhookRegistryGitHub(ctx, args, webhook)
	if err != nil {
		log.Printf("Failed to update webhook registry for GitHub repository %s/%s: %v", owner, repo, err)
		// Don't return error here since webhook was successfully installed
		// Just log the issue
	}

	log.Printf("GitHub webhook installation completed for repository: %s/%s", owner, repo)
	return nil
}

// updateWebhookRegistry creates or updates the webhook registry entry for a project
func (w *WebhookInstallWorker) updateWebhookRegistryGitLab(ctx context.Context, args WebhookInstallJobArgs, webhook *GitLabHook) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)
	now := time.Now()

	// Extract project name from full path (last part after /)
	projectName := args.ProjectPath
	if lastSlash := len(args.ProjectPath) - 1; lastSlash >= 0 {
		for i := lastSlash; i >= 0; i-- {
			if args.ProjectPath[i] == '/' {
				projectName = args.ProjectPath[i+1:]
				break
			}
		}
	}

	// Prepare webhook details
	webhookID := ""
	webhookURL := "" // Will be populated from webhook object if available
	webhookName := "LiveReview Webhook"
	events := "merge_requests,notes"
	status := "automatic" // Changed from "manual" since we actually installed a webhook

	if webhook != nil {
		webhookID = fmt.Sprintf("%d", webhook.ID)
		webhookURL = webhook.URL // Use actual URL from GitLab's response
	}

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert GitLab webhook registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for project %s with status '%s' and webhook ID %s", args.ProjectPath, status, webhookID)
	} else if err != nil {
		// Some other error occurred
		return fmt.Errorf("failed to check existing webhook registry: %w", err)
	} else {
		err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
			WebhookID:      webhookID,
			WebhookURL:     webhookURL,
			WebhookSecret:  webhookSecret(args.ConnectorID),
			WebhookName:    webhookName,
			Events:         events,
			Status:         status,
			LastVerifiedAt: now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("failed to update GitLab webhook registry: %w", err)
		}

		log.Printf("Updated webhook_registry entry for project %s with status '%s' and webhook ID %s", args.ProjectPath, status, webhookID)
	}

	return nil
}

// GitHub webhook installation methods

// classifyGitHubResponse inspects a GitHub API response for conditions that
// should bypass River's default retry/backoff instead of being treated as an
// ordinary error:
//
//   - 401 Bad credentials means the stored token is invalid and will never
//     succeed on retry, so the job is cancelled outright via river.JobCancel
//     rather than burning through attempts.
//   - 403 with a fully depleted rate limit means the token is fine but
//     temporarily exhausted; the job is snoozed (via the returned
//     *providers.RateLimitedError, which callers convert with
//     river.JobSnooze) until GitHub's own reported reset time instead of
//     retrying on River's fixed backoff, which can give up long before the
//     window resets.
//
// Returns nil if neither condition applies, leaving the caller to interpret
// the status code as before. When it returns a non-nil error the response
// body has already been consumed for the 401 case; callers must not read it
// again.
func classifyGitHubResponse(resp *http.Response, action string) error {
	if resp.StatusCode == http.StatusUnauthorized {
		body, _ := io.ReadAll(resp.Body)
		return river.JobCancel(fmt.Errorf("GitHub authentication failed while %s (401 Bad credentials): reconnect this connector's GitHub token: %s", action, string(body)))
	}

	if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		retryAfter := 60 * time.Second
		if resetStr := resp.Header.Get("X-RateLimit-Reset"); resetStr != "" {
			if resetUnix, err := strconv.ParseInt(resetStr, 10, 64); err == nil {
				if d := time.Until(time.Unix(resetUnix, 0)); d > 0 {
					retryAfter = d
				}
			}
		}
		return &providers.RateLimitedError{Provider: "github", RetryAfter: retryAfter}
	}

	return nil
}

// makeGitHubRequest makes a request to the GitHub API
func (w *WebhookInstallWorker) makeGitHubRequest(ctx context.Context, method, endpoint string, payload interface{}, baseURL, pat string) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		body = bytes.NewBuffer(jsonData)
	}

	// Determine API base URL
	apiBaseURL := "https://api.github.com"
	if baseURL != "" && baseURL != "https://github.com" {
		// For GitHub Enterprise, the API is typically at /api/v3
		apiBaseURL = strings.TrimSuffix(baseURL, "/") + "/api/v3"
	}

	fullURL := apiBaseURL + endpoint
	log.Printf("DEBUG: Making %s request to: %s", method, fullURL)

	req, err := w.httpClient.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "token "+pat)
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "LiveReview/1.0")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	log.Printf("DEBUG: Request headers: %v", maskSensitiveHeaders(req.Header))

	resp, err := w.httpClient.Do(req)
	if err != nil {
		log.Printf("ERROR: HTTP request failed: %v", err)
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}

	log.Printf("DEBUG: HTTP response status: %d", resp.StatusCode)
	return resp, nil
}

// gitHubWebhookExists checks if a webhook already exists for the repository
func (w *WebhookInstallWorker) gitHubWebhookExists(ctx context.Context, owner, repo, webhookURL, baseURL, pat string) (*GitHubHook, error) {
	endpoint := fmt.Sprintf("/repos/%s/%s/hooks", owner, repo)
	resp, err := w.makeGitHubRequest(ctx, "GET", endpoint, nil, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to list webhooks: %w", err)
	}
	defer resp.Body.Close()

	if err := classifyGitHubResponse(resp, "listing existing webhooks"); err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("GitHub API error (status %d): %s", resp.StatusCode, string(body))
	}

	var hooks []GitHubHook
	if err := json.NewDecoder(resp.Body).Decode(&hooks); err != nil {
		return nil, fmt.Errorf("failed to decode hooks response: %w", err)
	}

	for _, hook := range hooks {
		if hook.Config.URL == webhookURL {
			return &hook, nil
		}
	}

	return nil, nil // Not found
}

// installGitHubWebhook installs a webhook in GitHub repository
func (w *WebhookInstallWorker) installGitHubWebhook(ctx context.Context, owner, repo, baseURL, pat string, connectorID int) (*GitHubHook, error) {
	currentEndpoint, err := w.store.GetWebhookPublicEndpoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get current webhook endpoint: %w", err)
	}
	if currentEndpoint == "" {
		return nil, fmt.Errorf("webhook endpoint not configured: please set livereview_prod_url in settings before installing webhooks")
	}

	// Get provider-specific webhook endpoint with connector_id for org scoping
	webhookURL := w.getWebhookEndpointForProviderWithCustomEndpoint("github", currentEndpoint, connectorID)

	// Check if webhook already exists
	existingHook, err := w.gitHubWebhookExists(ctx, owner, repo, webhookURL, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing webhooks: %w", err)
	}
	if existingHook == nil && updateOnly(ctx) {
		return nil, errNoHookToRotate
	}

	// Define GitHub events we want to subscribe to
	events := []string{
		"pull_request",
		"pull_request_review",
		"pull_request_review_comment",
		"issue_comment",
	}

	payload := GitHubWebhookPayload{
		Name:   "web",
		Active: true,
		Events: events,
		Config: struct {
			URL         string `json:"url"`
			ContentType string `json:"content_type"`
			Secret      string `json:"secret,omitempty"`
			InsecureSSL string `json:"insecure_ssl"`
		}{
			URL:         webhookURL,
			ContentType: "json",
			Secret:      webhookSecret(connectorID),
			InsecureSSL: func() string {
				if w.config.WebhookConfig.EnableSSL {
					return "0"
				}
				return "1"
			}(),
		},
	}

	endpoint := fmt.Sprintf("/repos/%s/%s/hooks", owner, repo)

	if existingHook != nil {
		// Update existing webhook
		endpoint = fmt.Sprintf("/repos/%s/%s/hooks/%d", owner, repo, existingHook.ID)
		resp, err := w.makeGitHubRequest(ctx, "PATCH", endpoint, payload, baseURL, pat)
		if err != nil {
			return nil, fmt.Errorf("failed to update webhook: %w", err)
		}
		defer resp.Body.Close()

		if err := classifyGitHubResponse(resp, "updating webhook"); err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("GitHub API error updating webhook (status %d): %s", resp.StatusCode, string(body))
		}

		var updatedHook GitHubHook
		if err := json.NewDecoder(resp.Body).Decode(&updatedHook); err != nil {
			return nil, fmt.Errorf("failed to decode updated webhook response: %w", err)
		}

		log.Printf("Updated existing GitHub webhook #%d for repository %s/%s", updatedHook.ID, owner, repo)
		return &updatedHook, nil
	} else {
		// Create new webhook
		resp, err := w.makeGitHubRequest(ctx, "POST", endpoint, payload, baseURL, pat)
		if err != nil {
			return nil, fmt.Errorf("failed to create webhook: %w", err)
		}
		defer resp.Body.Close()

		if err := classifyGitHubResponse(resp, "creating webhook"); err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusCreated {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("GitHub API error creating webhook (status %d): %s", resp.StatusCode, string(body))
		}

		var newHook GitHubHook
		if err := json.NewDecoder(resp.Body).Decode(&newHook); err != nil {
			return nil, fmt.Errorf("failed to decode new webhook response: %w", err)
		}

		log.Printf("Created new GitHub webhook #%d for repository %s/%s", newHook.ID, owner, repo)
		return &newHook, nil
	}
}

// updateWebhookRegistryGitHub creates or updates the webhook registry entry for a GitHub repository
func (w *WebhookInstallWorker) updateWebhookRegistryGitHub(ctx context.Context, args WebhookInstallJobArgs, webhook *GitHubHook) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)

	now := time.Now()

	// Extract project name from full path (last part after /)
	projectName := args.ProjectPath
	if lastSlash := strings.LastIndex(args.ProjectPath, "/"); lastSlash >= 0 {
		projectName = args.ProjectPath[lastSlash+1:]
	}

	// Prepare webhook details
	webhookID := ""
	webhookURL := "" // Will be populated from webhook object if available
	webhookName := "LiveReview Webhook"
	events := "pull_request,issue_comment"
	status := "manual" // GitHub webhooks enable manual trigger

	if webhook != nil {
		webhookID = fmt.Sprintf("%d", webhook.ID)
		webhookURL = webhook.Config.URL // Use actual URL from GitHub's response
	}

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert GitHub webhook registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for GitHub repository %s with status '%s' and webhook ID %s", args.ProjectPath, status, webhookID)
	} else if err != nil {
		// Some other error occurred
		return fmt.Errorf("failed to check existing webhook registry: %w", err)
	} else {
		err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
			WebhookID:      webhookID,
			WebhookURL:     webhookURL,
			WebhookSecret:  webhookSecret(args.ConnectorID),
			WebhookName:    webhookName,
			Events:         events,
			Status:         status,
			LastVerifiedAt: now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("failed to update GitHub webhook registry: %w", err)
		}

		log.Printf("Updated webhook_registry entry for GitHub repository %s with status '%s' and webhook ID %s", args.ProjectPath, status, webhookID)
	}

	return nil
}

// Bitbucket webhook installation methods

// BitbucketHook represents a Bitbucket webhook
type BitbucketHook struct {
	UUID        string   `json:"uuid"`
	URL         string   `json:"url"`
	Description string   `json:"description"`
	Active      bool     `json:"active"`
	Events      []string `json:"events"`
}

// BitbucketWebhookPayload represents the payload for creating/updating Bitbucket webhooks
type BitbucketWebhookPayload struct {
	URL         string   `json:"url"`
	Description string   `json:"description"`
	Active      bool     `json:"active"`
	Events      []string `json:"events"`
	Secret      string   `json:"secret,omitempty"`
}

// handleBitbucketWebhookInstall handles Bitbucket webhook installation
func (w *WebhookInstallWorker) handleBitbucketWebhookInstall(ctx context.Context, args WebhookInstallJobArgs) error {
	// Parse Bitbucket repository from project path (format: workspace/repo)
	parts := strings.SplitN(args.ProjectPath, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid Bitbucket repository format: %s (expected: workspace/repo)", args.ProjectPath)
	}
	workspace, repo := parts[0], parts[1]

	log.Printf("Installing Bitbucket webhook for repository: %s/%s", workspace, repo)

	// Get email from connector metadata (needed for Bitbucket authentication)
	email, err := w.getBitbucketEmailFromConnector(ctx, args.ConnectorID)
	if err != nil {
		return fmt.Errorf("failed to get Bitbucket email for connector %d: %w", args.ConnectorID, err)
	}

	// Install the webhook in Bitbucket with connector_id for org scoping
	webhook, err := w.installBitbucketWebhook(ctx, workspace, repo, email, args.PAT, args.ConnectorID)
	if err != nil {
		log.Printf("Failed to install webhook for Bitbucket repository %s/%s: %v", workspace, repo, err)
		return fmt.Errorf("failed to install webhook: %w", err)
	}

	log.Printf("Successfully installed Bitbucket webhook %s for repository %s/%s", webhook.UUID, workspace, repo)

	// Update the webhook_registry with the actual webhook details
	err = w.updateWebhookRegistryBitbucket(ctx, args, webhook)
	if err != nil {
		log.Printf("Failed to update webhook registry for Bitbucket repository %s/%s: %v", workspace, repo, err)
		// Don't return error here since webhook was successfully installed
		// Just log the issue
	}

	log.Printf("Bitbucket webhook installation completed for repository: %s/%s", workspace, repo)
	return nil
}

// getBitbucketEmailFromConnector retrieves the email from connector metadata
func (w *WebhookInstallWorker) getBitbucketEmailFromConnector(ctx context.Context, connectorID int) (string, error) {
	metadataBytes, err := w.store.GetConnectorMetadata(ctx, connectorID)
	if err != nil {
		return "", fmt.Errorf("failed to load connector metadata: %w", err)
	}

	var metadata map[string]interface{}
	if len(metadataBytes) > 0 {
		if err := json.Unmarshal(metadataBytes, &metadata); err != nil {
			return "", fmt.Errorf("failed to parse metadata: %w", err)
		}
	}

	email, ok := metadata["email"].(string)
	if !ok || email == "" {
		return "", fmt.Errorf("email not found in connector metadata")
	}

	return email, nil
}

// makeBitbucketRequest makes a request to the Bitbucket API
func (w *WebhookInstallWorker) makeBitbucketRequest(ctx context.Context, method, endpoint string, payload interface{}, email, apiToken string) (*http.Response, error) {
	var reqBody io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		reqBody = bytes.NewBuffer(jsonData)
	}

	// Always use Bitbucket Cloud API
	url := "https://api.bitbucket.org/2.0" + endpoint
	req, err := w.httpClient.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Set Basic Auth with email and API token
	req.SetBasicAuth(email, apiToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LiveReview/1.0")

	return w.httpClient.Do(req)
}

// bitbucketWebhookExists checks if a webhook already exists for the repository
func (w *WebhookInstallWorker) bitbucketWebhookExists(ctx context.Context, workspace, repo, webhookURL, email, apiToken string) (*BitbucketHook, error) {
	endpoint := fmt.Sprintf("/repositories/%s/%s/hooks", workspace, repo)
	resp, err := w.makeBitbucketRequest(ctx, "GET", endpoint, nil, email, apiToken)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch webhooks: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("bitbucket API error (status %d): %s", resp.StatusCode, string(body))
	}

	var response struct {
		Values []BitbucketHook `json:"values"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("failed to decode webhook list: %w", err)
	}

	// Look for existing LiveReview webhook
	for _, hook := range response.Values {
		if hook.URL == webhookURL && strings.Contains(hook.Description, "LiveReview") {
			return &hook, nil
		}
	}

	return nil, nil
}

// bitbucketWebhookEvents are the events subscribed on every Bitbucket repository webhook, and recorded in
// webhook_registry. fulfilled (merged) and rejected (declined) keep Explore's PR state current between syncs.
var bitbucketWebhookEvents = []string{
	"pullrequest:created",
	"pullrequest:updated",
	"pullrequest:fulfilled",
	"pullrequest:rejected",
	"pullrequest:approved",
	"pullrequest:unapproved",
	"pullrequest:comment_created",
	"pullrequest:comment_updated",
}

// installBitbucketWebhook installs a webhook in Bitbucket repository
func (w *WebhookInstallWorker) installBitbucketWebhook(ctx context.Context, workspace, repo, email, apiToken string, connectorID int) (*BitbucketHook, error) {
	currentEndpoint, err := w.store.GetWebhookPublicEndpoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get current webhook endpoint: %w", err)
	}
	if currentEndpoint == "" {
		return nil, fmt.Errorf("webhook endpoint not configured: please set livereview_prod_url in settings before installing webhooks")
	}

	// Get provider-specific webhook endpoint with connector_id for org scoping
	webhookURL := w.getWebhookEndpointForProviderWithCustomEndpoint("bitbucket", currentEndpoint, connectorID)

	// Check if webhook already exists
	existingHook, err := w.bitbucketWebhookExists(ctx, workspace, repo, webhookURL, email, apiToken)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing webhooks: %w", err)
	}
	if existingHook == nil && updateOnly(ctx) {
		return nil, errNoHookToRotate
	}

	// Define Bitbucket events we want to subscribe to
	events := bitbucketWebhookEvents

	payload := BitbucketWebhookPayload{
		URL:         webhookURL,
		Description: "LiveReview Webhook - Automated code review",
		Active:      true,
		Events:      events,
		Secret:      webhookSecret(connectorID),
	}

	if existingHook != nil {
		// Update existing webhook
		endpoint := fmt.Sprintf("/repositories/%s/%s/hooks/%s", workspace, repo, existingHook.UUID)
		resp, err := w.makeBitbucketRequest(ctx, "PUT", endpoint, payload, email, apiToken)
		if err != nil {
			return nil, fmt.Errorf("failed to update webhook: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("bitbucket API error updating webhook (status %d): %s", resp.StatusCode, string(body))
		}

		var updatedHook BitbucketHook
		if err := json.NewDecoder(resp.Body).Decode(&updatedHook); err != nil {
			return nil, fmt.Errorf("failed to decode updated webhook response: %w", err)
		}

		log.Printf("Updated existing Bitbucket webhook %s for repository %s/%s", updatedHook.UUID, workspace, repo)
		return &updatedHook, nil
	} else {
		// Create new webhook
		endpoint := fmt.Sprintf("/repositories/%s/%s/hooks", workspace, repo)
		resp, err := w.makeBitbucketRequest(ctx, "POST", endpoint, payload, email, apiToken)
		if err != nil {
			return nil, fmt.Errorf("failed to create webhook: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("bitbucket API error creating webhook (status %d): %s", resp.StatusCode, string(body))
		}

		var newHook BitbucketHook
		if err := json.NewDecoder(resp.Body).Decode(&newHook); err != nil {
			return nil, fmt.Errorf("failed to decode new webhook response: %w", err)
		}

		log.Printf("Created new Bitbucket webhook %s for repository %s/%s", newHook.UUID, workspace, repo)
		return &newHook, nil
	}
}

// updateWebhookRegistryBitbucket creates or updates the webhook registry entry for a Bitbucket repository
func (w *WebhookInstallWorker) updateWebhookRegistryBitbucket(ctx context.Context, args WebhookInstallJobArgs, webhook *BitbucketHook) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)

	now := time.Now()

	// Extract project name from full path (last part after /)
	projectName := args.ProjectPath
	if lastSlash := strings.LastIndex(args.ProjectPath, "/"); lastSlash >= 0 {
		projectName = args.ProjectPath[lastSlash+1:]
	}

	// Prepare webhook details
	webhookID := ""
	webhookURL := "" // Will be populated from webhook object if available
	webhookName := "LiveReview Webhook"
	events := strings.Join(bitbucketWebhookEvents, ",")
	status := "manual" // Bitbucket webhooks enable manual trigger

	if webhook != nil {
		webhookID = webhook.UUID
		webhookURL = webhook.URL // Use actual URL from Bitbucket's response
	}

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert Bitbucket webhook registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for Bitbucket repository %s with status '%s' and webhook ID %s", args.ProjectPath, status, webhookID)
	} else if err != nil {
		// Some other error occurred
		return fmt.Errorf("failed to check existing webhook registry: %w", err)
	} else {
		err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
			WebhookID:      webhookID,
			WebhookURL:     webhookURL,
			WebhookSecret:  webhookSecret(args.ConnectorID),
			WebhookName:    webhookName,
			Events:         events,
			Status:         status,
			LastVerifiedAt: now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("failed to update Bitbucket webhook registry: %w", err)
		}

		log.Printf("Updated webhook_registry entry for Bitbucket repository %s with status '%s' and webhook ID %s", args.ProjectPath, status, webhookID)
	}

	return nil
}

// Gitea webhook installation methods

// handleGiteaWebhookInstall handles Gitea webhook installation
func (w *WebhookInstallWorker) handleGiteaWebhookInstall(ctx context.Context, args WebhookInstallJobArgs) error {
	parts := strings.SplitN(args.ProjectPath, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid Gitea repository format: %s (expected: owner/repo)", args.ProjectPath)
	}
	owner, repo := parts[0], parts[1]

	// Unpack PAT if it's in packed format
	pat := gitea.UnpackGiteaPAT(args.PAT)

	log.Printf("Installing Gitea webhook for repository: %s/%s", owner, repo)

	webhook, err := w.installGiteaWebhook(ctx, owner, repo, args.BaseURL, pat, args.ConnectorID)
	if err != nil {
		log.Printf("Failed to install webhook for Gitea repository %s/%s: %v", owner, repo, err)
		return fmt.Errorf("failed to install webhook: %w", err)
	}

	if webhook != nil {
		log.Printf("Successfully installed Gitea webhook #%d for repository %s/%s", webhook.ID, owner, repo)
	} else {
		log.Printf("Successfully verified existing Gitea webhook for repository %s/%s", owner, repo)
	}

	if err := w.updateWebhookRegistryGitea(ctx, args, webhook); err != nil {
		log.Printf("Failed to update webhook registry for Gitea repository %s/%s: %v", owner, repo, err)
		// Do not fail the job if registry update fails after webhook creation
	}

	log.Printf("Gitea webhook installation completed for repository: %s/%s", owner, repo)
	return nil
}

// makeGiteaRequest makes a request to the Gitea API
func (w *WebhookInstallWorker) makeGiteaRequest(ctx context.Context, method, endpoint string, payload interface{}, baseURL, pat string) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		body = bytes.NewBuffer(jsonData)
	}

	apiBase := gitea.NormalizeGiteaBaseURL(baseURL)
	// Gitea API endpoints always use /api/v1 prefix
	fullURL := fmt.Sprintf("%s/api/v1%s", apiBase, endpoint)

	req, err := w.httpClient.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "token "+pat)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}

	return resp, nil
}

// giteaWebhookExists checks if a webhook already exists for the repository
func (w *WebhookInstallWorker) giteaWebhookExists(ctx context.Context, owner, repo, webhookURL, baseURL, pat string) (*GiteaHook, error) {
	endpoint := fmt.Sprintf("/repos/%s/%s/hooks", owner, repo)
	resp, err := w.makeGiteaRequest(ctx, http.MethodGet, endpoint, nil, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to list webhooks: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("gitea API error (status %d): %s", resp.StatusCode, string(body))
	}

	var hooks []GiteaHook
	if err := json.NewDecoder(resp.Body).Decode(&hooks); err != nil {
		return nil, fmt.Errorf("failed to decode hooks response: %w", err)
	}

	oldWebhookURL := w.getWebhookEndpointForProvider("gitea")
	for _, hook := range hooks {
		if hook.Config.URL == webhookURL || hook.Config.URL == oldWebhookURL {
			return &hook, nil
		}
	}

	return nil, nil
}

// installGiteaWebhook installs or updates a webhook for a Gitea repository
func (w *WebhookInstallWorker) installGiteaWebhook(ctx context.Context, owner, repo, baseURL, pat string, connectorID int) (*GiteaHook, error) {
	currentEndpoint, err := w.store.GetWebhookPublicEndpoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get current webhook endpoint: %w", err)
	}
	if currentEndpoint == "" {
		return nil, fmt.Errorf("webhook endpoint not configured: please set livereview_prod_url in settings before installing webhooks")
	}

	webhookURL := w.getWebhookEndpointForProviderWithCustomEndpoint("gitea", currentEndpoint, connectorID)

	// Check if webhook already exists
	existingHook, err := w.giteaWebhookExists(ctx, owner, repo, webhookURL, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing webhooks: %w", err)
	}
	if existingHook == nil && updateOnly(ctx) {
		return nil, errNoHookToRotate
	}

	events := []string{"pull_request", "issue_comment"}
	payload := map[string]interface{}{
		"type": "gitea",
		"config": map[string]interface{}{
			"url":          webhookURL,
			"content_type": "json",
			"secret":       webhookSecret(connectorID),
		},
		"events": events,
		"active": true,
	}

	// Gitea (seen on 1.22) ignores a new secret when a hook is edited, so an existing
	// hook is replaced. Creating first means no delivery is missed.
	endpoint := fmt.Sprintf("/repos/%s/%s/hooks", owner, repo)
	resp, err := w.makeGiteaRequest(ctx, http.MethodPost, endpoint, payload, baseURL, pat)
	if err != nil {
		return nil, fmt.Errorf("failed to install webhook: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("gitea API error installing webhook (status %d): %s", resp.StatusCode, string(body))
	}

	var hook GiteaHook
	if err := json.NewDecoder(resp.Body).Decode(&hook); err != nil {
		return nil, fmt.Errorf("failed to decode webhook response: %w", err)
	}

	if existingHook != nil {
		if err := w.deleteGiteaHook(ctx, endpoint, existingHook.ID, baseURL, pat); err != nil {
			// Undo, so the repository keeps exactly the hook it had.
			if undoErr := w.deleteGiteaHook(ctx, endpoint, hook.ID, baseURL, pat); undoErr != nil {
				log.Printf("Gitea repository %s/%s now has two LiveReview webhooks: %v", owner, repo, undoErr)
			}
			return nil, fmt.Errorf("failed to replace webhook: %w", err)
		}
	}

	return &hook, nil
}

func (w *WebhookInstallWorker) deleteGiteaHook(ctx context.Context, endpoint string, id int64, baseURL, pat string) error {
	resp, err := w.makeGiteaRequest(ctx, http.MethodDelete, fmt.Sprintf("%s/%d", endpoint, id), nil, baseURL, pat)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("gitea API error deleting webhook %d (status %d)", id, resp.StatusCode)
	}
	return nil
}

// updateWebhookRegistryGitea creates or updates the webhook registry entry for a Gitea repository
func (w *WebhookInstallWorker) updateWebhookRegistryGitea(ctx context.Context, args WebhookInstallJobArgs, webhook *GiteaHook) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)
	now := time.Now()

	projectName := args.ProjectPath
	if slash := strings.LastIndex(args.ProjectPath, "/"); slash != -1 {
		projectName = args.ProjectPath[slash+1:]
	}

	webhookID := ""
	webhookURL := ""
	webhookName := "LiveReview Webhook"
	events := "pull_request,issue_comment"
	status := "automatic"

	if webhook != nil {
		webhookID = fmt.Sprintf("%d", webhook.ID)
		webhookURL = webhook.Config.URL
	}

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert Gitea webhook registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for Gitea project %s with status '%s'", args.ProjectPath, status)
		return nil
	} else if err != nil {
		return fmt.Errorf("failed to check existing webhook registry: %w", err)
	}

	err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
		WebhookID:      webhookID,
		WebhookURL:     webhookURL,
		WebhookSecret:  webhookSecret(args.ConnectorID),
		WebhookName:    webhookName,
		Events:         events,
		Status:         status,
		LastVerifiedAt: now,
		UpdatedAt:      now,
	})
	if err != nil {
		return fmt.Errorf("failed to update Gitea webhook registry: %w", err)
	}

	log.Printf("Updated webhook_registry entry for Gitea project %s with status '%s'", args.ProjectPath, status)
	return nil
}

// WebhookRemovalWorker methods

// Work processes a webhook removal job
func (w *WebhookRemovalWorker) Work(ctx context.Context, job *river.Job[WebhookRemovalJobArgs]) error {
	// Jobs queued before encryption hold a plaintext PAT, which passes through unchanged.
	if err := secretbox.DecryptFields(&job.Args.PAT); err != nil {
		return fmt.Errorf("decrypt job token: %w", err)
	}
	if w.httpClient == nil {
		return fmt.Errorf("webhook removal worker HTTP client is not configured")
	}
	if w.store == nil {
		return fmt.Errorf("webhook removal worker store is not configured")
	}

	args := job.Args

	log.Printf("Processing webhook removal for project: %s (connector: %d, provider: %s)",
		args.ProjectPath, args.ConnectorID, args.Provider)

	// Handle different providers
	if strings.HasPrefix(args.Provider, "gitlab") {
		return w.handleGitLabWebhookRemoval(ctx, args)
	} else if strings.HasPrefix(args.Provider, "github") {
		err := w.handleGitHubWebhookRemoval(ctx, args)
		var rlErr *providers.RateLimitedError
		if errors.As(err, &rlErr) {
			log.Printf("GitHub rate limit hit while removing webhook for %s; snoozing job for %s", args.ProjectPath, rlErr.RetryAfter)
			return river.JobSnooze(rlErr.RetryAfter)
		}
		return err
	} else if strings.HasPrefix(args.Provider, "bitbucket") {
		return w.handleBitbucketWebhookRemoval(ctx, args)
	} else if strings.HasPrefix(args.Provider, "gitea") {
		return w.handleGiteaWebhookRemoval(ctx, args)
	} else if strings.HasPrefix(args.Provider, "azuredevops") {
		return w.handleAzureDevOpsWebhookRemoval(ctx, args)
	} else {
		return fmt.Errorf("unsupported provider: %s", args.Provider)
	}
}

// handleGitLabWebhookRemoval handles GitLab webhook removal
func (w *WebhookRemovalWorker) handleGitLabWebhookRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	// Get the numeric project ID from GitLab
	projectID, err := w.getProjectID(ctx, args.ProjectPath, args.BaseURL, args.PAT)
	if err != nil {
		log.Printf("Failed to get project ID for %s: %v", args.ProjectPath, err)
		return fmt.Errorf("failed to get project ID: %w", err)
	}

	log.Printf("Resolved project %s to ID: %d", args.ProjectPath, projectID)

	// Remove webhooks from GitLab
	err = w.removeWebhooks(ctx, projectID, args.BaseURL, args.PAT, args.ConnectorID, args.ProjectPath)
	if err != nil {
		log.Printf("Failed to remove webhooks for project %s (ID: %d): %v", args.ProjectPath, projectID, err)
		return fmt.Errorf("failed to remove webhooks: %w", err)
	}

	log.Printf("Successfully removed webhooks for project %s", args.ProjectPath)

	// Update the webhook registry to mark as unconnected, unless skipped
	if !args.SkipRegistryUpdate {
		err = w.updateWebhookRegistryForRemoval(ctx, args, projectID)
		if err != nil {
			log.Printf("Failed to update webhook registry for project %s: %v", args.ProjectPath, err)
			return fmt.Errorf("failed to update webhook registry: %w", err)
		}
	}

	return nil
}

// handleGitHubWebhookRemoval handles GitHub webhook removal
func (w *WebhookRemovalWorker) handleGitHubWebhookRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	// Parse GitHub repository from project path (format: owner/repo)
	parts := strings.SplitN(args.ProjectPath, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid GitHub repository format: %s (expected: owner/repo)", args.ProjectPath)
	}
	owner, repo := parts[0], parts[1]

	log.Printf("Removing GitHub webhooks for repository: %s/%s", owner, repo)

	// Remove webhooks from GitHub
	err := w.removeGitHubWebhooks(ctx, owner, repo, args.BaseURL, args.PAT, args.ConnectorID)
	if err != nil {
		log.Printf("Failed to remove webhooks for GitHub repository %s/%s: %v", owner, repo, err)
		return fmt.Errorf("failed to remove webhooks: %w", err)
	}

	log.Printf("Successfully removed webhooks for GitHub repository %s/%s", owner, repo)

	// Update the webhook registry to mark as unconnected, unless skipped
	if !args.SkipRegistryUpdate {
		err = w.updateWebhookRegistryForGitHubRemoval(ctx, args)
		if err != nil {
			log.Printf("Failed to update webhook registry for GitHub repository %s/%s: %v", owner, repo, err)
			return fmt.Errorf("failed to update webhook registry: %w", err)
		}
	}

	return nil
}

// getProjectID gets the numeric project ID from GitLab API using project path
func (w *WebhookRemovalWorker) getProjectID(ctx context.Context, projectPath, baseURL, pat string) (int, error) {
	// URL encode the project path
	encodedPath := url.PathEscape(projectPath)
	endpoint := fmt.Sprintf("/api/v4/projects/%s", encodedPath)

	resp, err := w.makeGitLabRequest(ctx, "GET", endpoint, nil, baseURL, pat)
	if err != nil {
		return 0, fmt.Errorf("failed to fetch project: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("GitLab API error (status %d): %s", resp.StatusCode, string(body))
	}

	var project GitLabProject
	if err := json.NewDecoder(resp.Body).Decode(&project); err != nil {
		return 0, fmt.Errorf("failed to decode project response: %w", err)
	}

	log.Printf("Successfully resolved project path '%s' to ID %d", projectPath, project.ID)
	return project.ID, nil
}

// getWebhookEndpointForProviderWithConnector returns webhook endpoint with connector ID
func (w *WebhookRemovalWorker) getWebhookEndpointForProviderWithConnector(provider string, connectorID int) string {
	baseURL := w.config.WebhookConfig.PublicEndpoint
	baseURL = strings.TrimSuffix(baseURL, "/")

	switch provider {
	case "gitlab", "gitlab-com", "gitlab-enterprise":
		return fmt.Sprintf("%s/api/v1/gitlab-hook/%d", baseURL, connectorID)
	case "github", "github-com", "github-enterprise":
		return fmt.Sprintf("%s/api/v1/github-hook/%d", baseURL, connectorID)
	case "bitbucket", "bitbucket-cloud":
		return fmt.Sprintf("%s/api/v1/bitbucket-hook/%d", baseURL, connectorID)
	case "gitea":
		return fmt.Sprintf("%s/api/v1/gitea-hook/%d", baseURL, connectorID)
	default:
		return fmt.Sprintf("%s/api/v1/%s-hook/%d", baseURL, provider, connectorID)
	}
}

// getWebhookEndpointForProvider returns the correct webhook endpoint based on the provider for removal worker
// DEPRECATED: Use getWebhookEndpointForProviderWithConnector instead
func (w *WebhookRemovalWorker) getWebhookEndpointForProvider(provider string) string {
	baseURL := w.config.WebhookConfig.PublicEndpoint

	// Remove any trailing slash
	baseURL = strings.TrimSuffix(baseURL, "/")

	// Return old-style webhook URLs (without connector_id) with /api/v1 prefix
	switch provider {
	case "gitlab", "gitlab-com", "gitlab-enterprise":
		return baseURL + "/api/v1/gitlab-hook"
	case "github", "github-com", "github-enterprise":
		return baseURL + "/api/v1/github-hook"
	case "bitbucket", "bitbucket-cloud":
		return baseURL + "/api/v1/bitbucket-hook"
	case "gitea":
		return baseURL + "/api/v1/gitea-hook"
	default:
		return baseURL + "/api/v1/" + provider + "-hook"
	}
}

// makeGitLabRequest makes a request to the GitLab API
func (w *WebhookRemovalWorker) makeGitLabRequest(ctx context.Context, method, endpoint string, payload interface{}, baseURL, pat string) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request payload: %w", err)
		}
		body = bytes.NewBuffer(jsonData)
		log.Printf("GitLab API %s %s", method, endpoint)
	} else {
		log.Printf("GitLab API %s %s", method, endpoint)
	}

	req, err := w.httpClient.NewRequestWithContext(ctx, method, baseURL+endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+pat)
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}

	return resp, nil
}

// removeWebhooks removes all LiveReview webhooks from a GitLab project
func (w *WebhookRemovalWorker) removeWebhooks(ctx context.Context, projectID int, baseURL, pat string, connectorID int, projectPath string) error {
	// Get existing hooks
	resp, err := w.makeGitLabRequest(ctx, "GET", fmt.Sprintf("/api/v4/projects/%d/hooks", projectID), nil, baseURL, pat)
	if err != nil {
		return fmt.Errorf("failed to fetch existing hooks: %w", err)
	}
	defer resp.Body.Close()

	// Handle 404 gracefully - project or hooks might already be deleted
	if resp.StatusCode == http.StatusNotFound {
		log.Printf("[INFO] Project %d not found or no access - treating as already removed", projectID)
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitLab API error fetching hooks (status %d): %s", resp.StatusCode, string(body))
	}

	var hooks []GitLabHook
	if err := json.NewDecoder(resp.Body).Decode(&hooks); err != nil {
		return fmt.Errorf("failed to decode hooks response: %w", err)
	}

	// Build both old-style (no connector_id) and new-style (with connector_id) webhook URLs
	webhookURLNew := w.getWebhookEndpointForProviderWithConnector("gitlab", connectorID)
	webhookURLOld := w.getWebhookEndpointForProvider("gitlab")
	removedCount := 0

	// Remove hooks that match either old-style or new-style webhook URLs
	for _, hook := range hooks {
		if hook.URL == webhookURLNew || hook.URL == webhookURLOld {
			log.Printf("Removing webhook #%d with URL: %s", hook.ID, hook.URL)
			resp, err := w.makeGitLabRequest(ctx, "DELETE", fmt.Sprintf("/api/v4/projects/%d/hooks/%d", projectID, hook.ID), nil, baseURL, pat)
			if err != nil {
				log.Printf("Failed to delete webhook #%d: %v", hook.ID, err)
				continue
			}
			resp.Body.Close()

			// Treat 404 as success - webhook already deleted
			if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
				log.Printf("Deleted webhook #%d for project %d (or already deleted)", hook.ID, projectID)
				removedCount++
			} else {
				log.Printf("Failed to delete webhook #%d (status %d)", hook.ID, resp.StatusCode)
			}
		}
	}

	if removedCount == 0 {
		log.Printf("No LiveReview webhooks found for project %d", projectID)
	} else {
		log.Printf("Removed %d webhooks for project %d", removedCount, projectID)
	}

	return nil
}

// updateWebhookRegistryForRemoval updates the webhook registry to mark project as unconnected
func (w *WebhookRemovalWorker) updateWebhookRegistryForRemoval(ctx context.Context, args WebhookRemovalJobArgs, projectID int) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)

	now := time.Now()

	// Extract project name from full path (last part after /)
	projectName := args.ProjectPath
	if lastSlash := len(args.ProjectPath) - 1; lastSlash >= 0 {
		for i := lastSlash; i >= 0; i-- {
			if args.ProjectPath[i] == '/' {
				projectName = args.ProjectPath[i+1:]
				break
			}
		}
	}

	// Prepare webhook details for removal
	webhookID := ""
	webhookURL := w.getWebhookEndpointForProvider("gitlab")
	webhookName := "LiveReview Webhook"
	events := "merge_requests,notes"
	status := "unconnected" // Mark as unconnected

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  fmt.Sprintf("%d", projectID),
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert GitLab removal registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for project %s with status '%s'", args.ProjectPath, status)
	} else if err != nil {
		return fmt.Errorf("failed to check existing webhook registry entry: %w", err)
	} else {
		err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
			WebhookID:      webhookID,
			WebhookURL:     webhookURL,
			WebhookSecret:  webhookSecret(args.ConnectorID),
			WebhookName:    webhookName,
			Events:         events,
			Status:         status,
			LastVerifiedAt: now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("failed to update GitLab removal registry: %w", err)
		}

		log.Printf("Updated webhook_registry entry for project %s with status '%s'", args.ProjectPath, status)
	}

	return nil
}

// GitHub webhook removal methods

// makeGitHubRequestForRemoval makes a request to the GitHub API for webhook removal
func (w *WebhookRemovalWorker) makeGitHubRequestForRemoval(ctx context.Context, method, endpoint string, payload interface{}, baseURL, pat string) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request payload: %w", err)
		}
		body = bytes.NewBuffer(jsonData)
		log.Printf("GitHub API %s %s", method, endpoint)
	} else {
		log.Printf("GitHub API %s %s", method, endpoint)
	}

	// Determine API base URL
	apiBaseURL := "https://api.github.com"
	if baseURL != "" && baseURL != "https://github.com" {
		// For GitHub Enterprise, the API is typically at /api/v3
		apiBaseURL = strings.TrimSuffix(baseURL, "/") + "/api/v3"
	}

	req, err := w.httpClient.NewRequestWithContext(ctx, method, apiBaseURL+endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "token "+pat)
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "LiveReview/1.0")
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}

	return resp, nil
}

// removeGitHubWebhooks removes all LiveReview webhooks from a GitHub repository
func (w *WebhookRemovalWorker) removeGitHubWebhooks(ctx context.Context, owner, repo, baseURL, pat string, connectorID int) error {
	// Get existing hooks
	endpoint := fmt.Sprintf("/repos/%s/%s/hooks", owner, repo)
	resp, err := w.makeGitHubRequestForRemoval(ctx, "GET", endpoint, nil, baseURL, pat)
	if err != nil {
		return fmt.Errorf("failed to fetch existing hooks: %w", err)
	}
	defer resp.Body.Close()

	// Handle 404 gracefully - repository might be deleted or no access
	if resp.StatusCode == http.StatusNotFound {
		log.Printf("[INFO] Repository %s/%s not found or no access - treating as already removed", owner, repo)
		return nil
	}

	if err := classifyGitHubResponse(resp, fmt.Sprintf("fetching hooks for %s/%s", owner, repo)); err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitHub API error fetching hooks (status %d): %s", resp.StatusCode, string(body))
	}

	var hooks []GitHubHook
	if err := json.NewDecoder(resp.Body).Decode(&hooks); err != nil {
		return fmt.Errorf("failed to decode hooks response: %w", err)
	}

	// Build both old-style (no connector_id) and new-style (with connector_id) webhook URLs
	webhookURLNew := w.getWebhookEndpointForProviderWithConnector("github", connectorID)
	webhookURLOld := w.getWebhookEndpointForProvider("github")
	removedCount := 0

	// Remove hooks that match either old-style or new-style webhook URLs
	for _, hook := range hooks {
		if hook.Config.URL == webhookURLNew || hook.Config.URL == webhookURLOld {
			log.Printf("Removing webhook #%d with URL: %s", hook.ID, hook.Config.URL)
			deleteEndpoint := fmt.Sprintf("/repos/%s/%s/hooks/%d", owner, repo, hook.ID)
			resp, err := w.makeGitHubRequestForRemoval(ctx, "DELETE", deleteEndpoint, nil, baseURL, pat)
			if err != nil {
				log.Printf("Failed to delete webhook #%d: %v", hook.ID, err)
				continue
			}

			// A dead token or exhausted rate limit will fail identically for
			// every remaining hook in this repo (and every other repo on the
			// same connector), so stop immediately instead of logging the
			// same failure once per hook.
			if classifyErr := classifyGitHubResponse(resp, fmt.Sprintf("deleting webhook #%d for %s/%s", hook.ID, owner, repo)); classifyErr != nil {
				resp.Body.Close()
				return classifyErr
			}
			resp.Body.Close()

			// Treat 404 as success - webhook already deleted
			if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
				log.Printf("Deleted webhook #%d for repository %s/%s (or already deleted)", hook.ID, owner, repo)
				removedCount++
			} else {
				log.Printf("Failed to delete webhook #%d (status %d)", hook.ID, resp.StatusCode)
			}
		}
	}

	if removedCount == 0 {
		log.Printf("No LiveReview webhooks found for repository %s/%s", owner, repo)
	} else {
		log.Printf("Removed %d webhooks for repository %s/%s", removedCount, owner, repo)
	}

	return nil
}

// updateWebhookRegistryForGitHubRemoval updates the webhook registry to mark GitHub repository as unconnected
func (w *WebhookRemovalWorker) updateWebhookRegistryForGitHubRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)

	now := time.Now()

	// Extract project name from full path (last part after /)
	projectName := args.ProjectPath
	if lastSlash := strings.LastIndex(args.ProjectPath, "/"); lastSlash >= 0 {
		projectName = args.ProjectPath[lastSlash+1:]
	}

	// Prepare webhook details for removal
	webhookID := ""
	webhookURL := w.getWebhookEndpointForProvider("github")
	webhookName := "LiveReview Webhook"
	events := "pull_request,issue_comment"
	status := "unconnected" // Mark as unconnected

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert GitHub removal registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for GitHub repository %s with status '%s'", args.ProjectPath, status)
	} else if err != nil {
		return fmt.Errorf("failed to check existing webhook registry entry: %w", err)
	} else {
		err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
			WebhookID:      webhookID,
			WebhookURL:     webhookURL,
			WebhookSecret:  webhookSecret(args.ConnectorID),
			WebhookName:    webhookName,
			Events:         events,
			Status:         status,
			LastVerifiedAt: now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("failed to update GitHub removal registry: %w", err)
		}

		log.Printf("Updated webhook_registry entry for GitHub repository %s with status '%s'", args.ProjectPath, status)
	}

	return nil
}

// Bitbucket webhook removal methods

// handleBitbucketWebhookRemoval handles Bitbucket webhook removal
func (w *WebhookRemovalWorker) handleBitbucketWebhookRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	// Parse Bitbucket repository from project path (format: workspace/repo)
	parts := strings.SplitN(args.ProjectPath, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid Bitbucket repository format: %s (expected: workspace/repo)", args.ProjectPath)
	}
	workspace, repo := parts[0], parts[1]

	log.Printf("Removing Bitbucket webhooks for repository: %s/%s", workspace, repo)

	// Get email from connector metadata (needed for Bitbucket authentication)
	email, err := w.getBitbucketEmailFromConnectorForRemoval(ctx, args.ConnectorID)
	if err != nil {
		return fmt.Errorf("failed to get Bitbucket email for connector %d: %w", args.ConnectorID, err)
	}

	// Remove webhooks from Bitbucket
	err = w.removeBitbucketWebhooks(ctx, workspace, repo, email, args.PAT, args.ConnectorID)
	if err != nil {
		log.Printf("Failed to remove webhooks from Bitbucket repository %s/%s: %v", workspace, repo, err)
		// Don't return error here - we still want to update the registry
	}

	// Update the webhook_registry to mark as removed, unless skipped
	if !args.SkipRegistryUpdate {
		err = w.updateWebhookRegistryForBitbucketRemoval(ctx, args)
		if err != nil {
			return fmt.Errorf("failed to update webhook registry: %w", err)
		}
	}

	log.Printf("Bitbucket webhook removal completed for repository: %s/%s", workspace, repo)
	return nil
}

// getBitbucketEmailFromConnectorForRemoval retrieves the email from connector metadata for removal operations
func (w *WebhookRemovalWorker) getBitbucketEmailFromConnectorForRemoval(ctx context.Context, connectorID int) (string, error) {
	metadataBytes, err := w.store.GetConnectorMetadata(ctx, connectorID)
	if err != nil {
		return "", fmt.Errorf("failed to load connector metadata for removal: %w", err)
	}

	var metadata map[string]interface{}
	if len(metadataBytes) > 0 {
		if err := json.Unmarshal(metadataBytes, &metadata); err != nil {
			return "", fmt.Errorf("failed to parse metadata: %w", err)
		}
	}

	email, ok := metadata["email"].(string)
	if !ok || email == "" {
		return "", fmt.Errorf("email not found in connector metadata")
	}

	return email, nil
}

// makeBitbucketRequestForRemoval makes a request to the Bitbucket API for removal operations
func (w *WebhookRemovalWorker) makeBitbucketRequestForRemoval(ctx context.Context, method, endpoint string, payload interface{}, email, apiToken string) (*http.Response, error) {
	var reqBody io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		reqBody = bytes.NewBuffer(jsonData)
	}

	// Always use Bitbucket Cloud API
	url := "https://api.bitbucket.org/2.0" + endpoint
	req, err := w.httpClient.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Set Basic Auth with email and API token
	req.SetBasicAuth(email, apiToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LiveReview/1.0")

	return w.httpClient.Do(req)
}

// removeBitbucketWebhooks removes all LiveReview webhooks from a Bitbucket repository
func (w *WebhookRemovalWorker) removeBitbucketWebhooks(ctx context.Context, workspace, repo, email, apiToken string, connectorID int) error {
	// Get list of existing webhooks
	endpoint := fmt.Sprintf("/repositories/%s/%s/hooks", workspace, repo)
	resp, err := w.makeBitbucketRequestForRemoval(ctx, "GET", endpoint, nil, email, apiToken)
	if err != nil {
		return fmt.Errorf("failed to fetch webhooks: %w", err)
	}
	defer resp.Body.Close()

	// Handle 404 gracefully - repository might be deleted or no access
	if resp.StatusCode == http.StatusNotFound {
		log.Printf("[INFO] Repository %s/%s not found or no access - treating as already removed", workspace, repo)
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("bitbucket API error fetching webhooks (status %d): %s", resp.StatusCode, string(body))
	}

	var response struct {
		Values []BitbucketHook `json:"values"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return fmt.Errorf("failed to decode webhook list: %w", err)
	}

	// Build both old-style (no connector_id) and new-style (with connector_id) webhook URLs
	webhookURLNew := w.getWebhookEndpointForProviderWithConnector("bitbucket", connectorID)
	webhookURLOld := w.getWebhookEndpointForProviderRemoval("bitbucket")

	// Remove webhooks that match either old-style or new-style webhook URLs
	removedCount := 0
	for _, hook := range response.Values {
		if hook.URL == webhookURLNew || hook.URL == webhookURLOld {
			log.Printf("Removing webhook %s with URL: %s", hook.UUID, hook.URL)
			deleteEndpoint := fmt.Sprintf("/repositories/%s/%s/hooks/%s", workspace, repo, hook.UUID)
			deleteResp, err := w.makeBitbucketRequestForRemoval(ctx, "DELETE", deleteEndpoint, nil, email, apiToken)
			if err != nil {
				log.Printf("Failed to delete webhook %s: %v", hook.UUID, err)
				continue
			}
			deleteResp.Body.Close()

			// Treat 404 as success - webhook already deleted
			if deleteResp.StatusCode == http.StatusNoContent || deleteResp.StatusCode == http.StatusNotFound {
				log.Printf("Removed Bitbucket webhook %s from repository %s/%s (or already deleted)", hook.UUID, workspace, repo)
				removedCount++
			} else {
				log.Printf("Failed to delete webhook %s (status %d)", hook.UUID, deleteResp.StatusCode)
			}
		}
	}

	if removedCount == 0 {
		log.Printf("No LiveReview webhooks found for repository %s/%s", workspace, repo)
	} else {
		log.Printf("Removed %d webhooks for repository %s/%s", removedCount, workspace, repo)
	}

	return nil
}

// getWebhookEndpointForProviderRemoval gets the webhook endpoint URL for a specific provider (for removal operations)
func (w *WebhookRemovalWorker) getWebhookEndpointForProviderRemoval(provider string) string {
	// Use the same base URL as the install worker
	baseURL := w.config.WebhookConfig.PublicEndpoint
	if baseURL == "" {
		baseURL = "https://your-domain.com" // fallback
	}

	// Remove any trailing slash
	baseURL = strings.TrimSuffix(baseURL, "/")

	// Return old-style webhook URL with /api/v1 prefix (consistent with getWebhookEndpointForProvider)
	return baseURL + "/api/v1/" + provider + "-hook"
}

// updateWebhookRegistryForBitbucketRemoval updates the webhook registry to mark Bitbucket repository as unconnected
func (w *WebhookRemovalWorker) updateWebhookRegistryForBitbucketRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)

	now := time.Now()

	// Extract project name from full path (last part after /)
	projectName := args.ProjectPath
	if lastSlash := strings.LastIndex(args.ProjectPath, "/"); lastSlash >= 0 {
		projectName = args.ProjectPath[lastSlash+1:]
	}

	// Status should be "none" to indicate no webhook is installed
	status := "none"
	webhookID := ""
	webhookURL := w.getWebhookEndpointForProviderRemoval("bitbucket")
	webhookName := ""
	events := ""

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert Bitbucket removal registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for Bitbucket repository %s with status '%s'", args.ProjectPath, status)
	} else if err != nil {
		return fmt.Errorf("failed to check existing webhook registry entry: %w", err)
	} else {
		err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
			WebhookID:      webhookID,
			WebhookURL:     webhookURL,
			WebhookSecret:  webhookSecret(args.ConnectorID),
			WebhookName:    webhookName,
			Events:         events,
			Status:         status,
			LastVerifiedAt: now,
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("failed to update Bitbucket removal registry: %w", err)
		}

		log.Printf("Updated webhook_registry entry for Bitbucket repository %s with status '%s'", args.ProjectPath, status)
	}

	return nil
}

// Gitea webhook removal methods

// handleGiteaWebhookRemoval handles Gitea webhook removal
func (w *WebhookRemovalWorker) handleGiteaWebhookRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	parts := strings.SplitN(args.ProjectPath, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid Gitea repository format: %s (expected: owner/repo)", args.ProjectPath)
	}
	owner, repo := parts[0], parts[1]

	// Unpack PAT if it's in packed format
	pat := gitea.UnpackGiteaPAT(args.PAT)

	log.Printf("Removing Gitea webhooks for repository: %s/%s", owner, repo)

	if err := w.removeGiteaWebhooks(ctx, owner, repo, args.BaseURL, pat, args.ConnectorID); err != nil {
		log.Printf("Failed to remove webhooks from Gitea repository %s/%s: %v", owner, repo, err)
		// continue to registry update even on API failure
	}

	if !args.SkipRegistryUpdate {
		if err := w.updateWebhookRegistryForGiteaRemoval(ctx, args); err != nil {
			return fmt.Errorf("failed to update webhook registry: %w", err)
		}
	}

	log.Printf("Gitea webhook removal completed for repository: %s/%s", owner, repo)
	return nil
}

// makeGiteaRequestForRemoval makes a request to the Gitea API for removal operations
func (w *WebhookRemovalWorker) makeGiteaRequestForRemoval(ctx context.Context, method, endpoint string, payload interface{}, baseURL, pat string) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		body = bytes.NewBuffer(jsonData)
	}

	apiBase := gitea.NormalizeGiteaBaseURL(baseURL)
	// Gitea API endpoints always use /api/v1 prefix
	fullURL := fmt.Sprintf("%s/api/v1%s", apiBase, endpoint)

	req, err := w.httpClient.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "token "+pat)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}

	return resp, nil
}

// removeGiteaWebhooks removes all LiveReview webhooks from a Gitea repository
func (w *WebhookRemovalWorker) removeGiteaWebhooks(ctx context.Context, owner, repo, baseURL, pat string, connectorID int) error {
	endpoint := fmt.Sprintf("/repos/%s/%s/hooks", owner, repo)
	resp, err := w.makeGiteaRequestForRemoval(ctx, http.MethodGet, endpoint, nil, baseURL, pat)
	if err != nil {
		return fmt.Errorf("failed to fetch webhooks: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		log.Printf("[INFO] Gitea repository %s/%s not found or inaccessible - treating as already removed", owner, repo)
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("gitea API error fetching webhooks (status %d): %s", resp.StatusCode, string(body))
	}

	var hooks []GiteaHook
	if err := json.NewDecoder(resp.Body).Decode(&hooks); err != nil {
		return fmt.Errorf("failed to decode webhook list: %w", err)
	}

	webhookURLNew := w.getWebhookEndpointForProviderWithConnector("gitea", connectorID)
	webhookURLOld := w.getWebhookEndpointForProvider("gitea")

	removed := 0
	for _, hook := range hooks {
		if hook.Config.URL == webhookURLNew || hook.Config.URL == webhookURLOld {
			deleteEndpoint := fmt.Sprintf("/api/v1/repos/%s/%s/hooks/%d", owner, repo, hook.ID)
			deleteResp, err := w.makeGiteaRequestForRemoval(ctx, http.MethodDelete, deleteEndpoint, nil, baseURL, pat)
			if err != nil {
				log.Printf("Failed to delete Gitea webhook %d: %v", hook.ID, err)
				continue
			}
			deleteResp.Body.Close()

			if deleteResp.StatusCode == http.StatusNoContent || deleteResp.StatusCode == http.StatusNotFound || deleteResp.StatusCode == http.StatusOK {
				removed++
				log.Printf("Removed Gitea webhook %d for repository %s/%s", hook.ID, owner, repo)
			} else {
				log.Printf("Failed to delete Gitea webhook %d (status %d)", hook.ID, deleteResp.StatusCode)
			}
		}
	}

	if removed == 0 {
		log.Printf("No LiveReview webhooks found for Gitea repository %s/%s", owner, repo)
	}

	return nil
}

// updateWebhookRegistryForGiteaRemoval marks a Gitea repository as unconnected in the webhook registry
func (w *WebhookRemovalWorker) updateWebhookRegistryForGiteaRemoval(ctx context.Context, args WebhookRemovalJobArgs) error {
	existingID, err := w.store.GetWebhookRegistryID(ctx, args.ConnectorID, args.ProjectPath)
	now := time.Now()

	projectName := args.ProjectPath
	if slash := strings.LastIndex(args.ProjectPath, "/"); slash >= 0 {
		projectName = args.ProjectPath[slash+1:]
	}

	status := "unconnected"
	webhookID := ""
	webhookURL := w.getWebhookEndpointForProvider("gitea")
	webhookName := "LiveReview Webhook"
	events := "pull_request,issue_comment"

	if errors.Is(err, storagejobqueue.ErrWebhookRegistryNotFound) {
		err = w.store.InsertWebhookRegistry(ctx, storagejobqueue.WebhookRegistryRecord{
			Provider:           args.Provider,
			ProviderProjectID:  args.ProjectPath,
			ProjectName:        projectName,
			ProjectFullName:    args.ProjectPath,
			WebhookID:          webhookID,
			WebhookURL:         webhookURL,
			WebhookSecret:      webhookSecret(args.ConnectorID),
			WebhookName:        webhookName,
			Events:             events,
			Status:             status,
			LastVerifiedAt:     now,
			CreatedAt:          now,
			UpdatedAt:          now,
			IntegrationTokenID: args.ConnectorID,
		})
		if err != nil {
			return fmt.Errorf("failed to insert Gitea removal registry: %w", err)
		}

		log.Printf("Created webhook_registry entry for Gitea repository %s with status '%s'", args.ProjectPath, status)
		return nil
	} else if err != nil {
		return fmt.Errorf("failed to check existing webhook registry entry: %w", err)
	}

	err = w.store.UpdateWebhookRegistryByID(ctx, existingID, storagejobqueue.WebhookRegistryUpdate{
		WebhookID:      webhookID,
		WebhookURL:     webhookURL,
		WebhookSecret:  webhookSecret(args.ConnectorID),
		WebhookName:    webhookName,
		Events:         events,
		Status:         status,
		LastVerifiedAt: now,
		UpdatedAt:      now,
	})
	if err != nil {
		return fmt.Errorf("failed to update Gitea removal registry: %w", err)
	}

	log.Printf("Updated webhook_registry entry for Gitea repository %s with status '%s'", args.ProjectPath, status)
	return nil
}

// JobQueue manages the River job queue
type JobQueue struct {
	client *river.Client[pgx.Tx]
	pool   *pgxpool.Pool
	db     *sql.DB
	config *QueueConfig

	toolsRuntimeMu       sync.Mutex
	toolsGlobalSem       chan struct{}
	toolInvokeOverride   toolInvokeFunc
	toolClassifyOverride toolClassifyFunc
}

// buildRiverClientConfig builds the River client config with explicit JobTimeout
// and RescueStuckJobsAfter pinned >= 2x ReviewJobTimeout.
func buildRiverClientConfig(config *QueueConfig, workers *river.Workers, periodicJobs []*river.PeriodicJob) *river.Config {
	return &river.Config{
		Queues:                      config.RiverQueueConfig(),
		Workers:                     workers,
		JobTimeout:                  config.EffectiveRiverJobTimeout(),
		RescueStuckJobsAfter:        config.EffectiveRescueStuckJobsAfter(),
		CompletedJobRetentionPeriod: 30 * 24 * time.Hour,
		CancelledJobRetentionPeriod: 7 * 24 * time.Hour,
		DiscardedJobRetentionPeriod: 7 * 24 * time.Hour,
		PeriodicJobs:                periodicJobs,
	}
}

// ensureToolsRuntime returns the normalized inline SAST execution config and
// lazily initializes the process-wide semaphore so both production JobQueue
// instances and minimal test &JobQueue{db: db} values enforce global throttling.
func (jq *JobQueue) ensureToolsRuntime() (ToolsExecutionConfig, chan struct{}) {
	cfg := jq.config.EffectiveToolsExecution()
	jq.toolsRuntimeMu.Lock()
	defer jq.toolsRuntimeMu.Unlock()
	if jq.toolsGlobalSem == nil {
		jq.toolsGlobalSem = make(chan struct{}, max(cfg.MaxConcurrentGlobal, 1))
	}
	return cfg, jq.toolsGlobalSem
}

func (jq *JobQueue) reviewJobTimeout() time.Duration {
	if jq == nil || jq.config == nil {
		return DefaultReviewJobTimeout
	}
	return jq.config.EffectiveReviewJobTimeout()
}

func parseCronOrDefault(expr string) river.PeriodicSchedule {
	s, err := cron.ParseStandard(expr)
	if err != nil {
		log.Printf("[jobqueue] failed to parse cron %q: %v. Falling back to 24h interval", expr, err)
		return river.PeriodicInterval(24 * time.Hour)
	}
	return s
}

// NewJobQueue creates a new job queue instance
func NewJobQueue(databaseURL string, db *sql.DB) (*JobQueue, error) {
	// Get configuration with database-sourced webhook endpoint
	config, err := GetQueueConfigWithDB(db)
	if err != nil {
		return nil, fmt.Errorf("failed to get queue configuration: %w", err)
	}

	// Create a pgx connection pool
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}

	// Create River client
	workers := river.NewWorkers()
	reverseProxy := strings.EqualFold(strings.TrimSpace(os.Getenv("LIVEREVIEW_REVERSE_PROXY")), "true")
	store, err := storagejobqueue.NewWebhookStore(pool, reverseProxy, config.WebhookConfig.PublicEndpoint)
	if err != nil {
		return nil, fmt.Errorf("failed to create webhook store: %w", err)
	}
	httpClient := networkjobqueue.NewWebhookHTTPClient(30 * time.Second)

	webhookWorker := &WebhookReviewWorker{}
	manualWorker := &ManualReviewWorker{}
	diffWorker := &DiffReviewWorker{db: db, pool: pool}
	prStore := pullrequests.NewStore(db)
	repoPRSyncWorker := &RepoPRSyncWorker{db: db, store: prStore}
	prStateSyncWorker := &PRStateSyncWorker{db: db, store: prStore, webhookStore: store}
	prPolicyCheckWorker := &PRPolicyCheckWorker{db: db, webhookStore: store, engine: policyengine.NewEngine(db)}
	prPolicyPublishWorker := &PRPolicyPublishWorker{db: db, webhookStore: store}
	reconciliationWorker := &ReconciliationSweepWorker{db: db, pool: pool, stalenessThreshold: config.RepoSyncConfig.StalenessThreshold}
	scheduledReviewWorker := &ScheduledReviewWorker{db: db}
	preloadedChangesArchivalWorker := &PreloadedChangesArchivalWorker{db: db}
	preloadedChangesArchivalSweepWorker := &PreloadedChangesArchivalSweepWorker{db: db}
	preloadedChangesArchivalPurgeWorker := &PreloadedChangesArchivalPurgeWorker{db: db}
	seedDemoWorker := &seed_demo.Worker{DB: db}
	blastRadiusWorker := &BlastRadiusWorker{db: db}
	river.AddWorker(workers, &GitHubAppTokenRefreshWorker{db: db})
	river.AddWorker(workers, &WebhookInstallWorker{pool: pool, config: config, store: store, httpClient: httpClient})
	river.AddWorker(workers, &WebhookRemovalWorker{pool: pool, config: config, store: store, httpClient: httpClient})
	river.AddWorker(workers, diffWorker)
	river.AddWorker(workers, webhookWorker)
	river.AddWorker(workers, manualWorker)
	river.AddWorker(workers, scheduledReviewWorker)
	river.AddWorker(workers, NewToolReviewWorker(db))
	river.AddWorker(workers, &UpdateOrgUsageWorker{db: db, pool: pool})
	river.AddWorker(workers, repoPRSyncWorker)
	river.AddWorker(workers, prStateSyncWorker)
	river.AddWorker(workers, prPolicyCheckWorker)
	river.AddWorker(workers, prPolicyPublishWorker)
	river.AddWorker(workers, &PRPolicyForceApproveWorker{db: db, webhookStore: store})
	river.AddWorker(workers, reconciliationWorker)
	river.AddWorker(workers, preloadedChangesArchivalWorker)
	river.AddWorker(workers, preloadedChangesArchivalSweepWorker)
	river.AddWorker(workers, preloadedChangesArchivalPurgeWorker)
	river.AddWorker(workers, seedDemoWorker)
	river.AddWorker(workers, blastRadiusWorker)
	river.AddWorker(workers, &CrossRepoLinkWorker{db: db})
	river.AddWorker(workers, &RiskModelRefitWorker{db: db})
	river.AddWorker(workers, &SentrySyncDispatchWorker{db: db})
	river.AddWorker(workers, &SentryBackfillWorker{db: db})
	river.AddWorker(workers, &NewRelicSyncDispatchWorker{db: db})
	river.AddWorker(workers, &NewRelicBackfillWorker{db: db})
	river.AddWorker(workers, &DatadogSyncDispatchWorker{db: db})
	river.AddWorker(workers, &DatadogBackfillWorker{db: db})
	river.AddWorker(workers, &PostRemainingCommentsWorker{db: db})
	ssoJWTSecret := os.Getenv("JWT_SECRET")
	if ssoJWTSecret == "" {
		log.Printf("WARNING: JWT_SECRET not set - SSO reconciliation sweep will be a no-op for every org")
	}
	river.AddWorker(workers, &SSOReconciliationWorker{db: db, jwtSecret: ssoJWTSecret})

	coordinatorInterval := config.RepoSyncConfig.CoordinatorInterval
	if coordinatorInterval <= 0 {
		coordinatorInterval = 15 * time.Minute
	}

	effectiveCronExpr := "30 21 * * *"
	var archivalRetentionDays int = 30

	if db != nil {
		var data []byte
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := db.QueryRowContext(ctx, "SELECT data FROM system_settings WHERE name = 'preloaded_changes_archival_settings'").Scan(&data)
		cancel()
		if err == nil && len(data) > 0 {
			var cfg struct {
				CronExpression string `json:"cron_expression"`
				RetentionDays  int    `json:"retention_days"`
			}
			if unmarshalErr := json.Unmarshal(data, &cfg); unmarshalErr != nil {
				log.Printf("[ERROR] [jobqueue] failed to unmarshal 'preloaded_changes_archival_settings' from DB: %v", unmarshalErr)
			} else {
				if cfg.RetentionDays > 0 {
					archivalRetentionDays = cfg.RetentionDays
				}
				if strings.TrimSpace(cfg.CronExpression) != "" {
					effectiveCronExpr = strings.TrimSpace(cfg.CronExpression)
				}
			}
		} else if err != nil && err != sql.ErrNoRows {
			log.Printf("[ERROR] [jobqueue] database error fetching 'preloaded_changes_archival_settings': %v", err)
		}
	}

	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	archivalSchedule, parseErr := parser.Parse(effectiveCronExpr)
	if parseErr != nil {
		log.Printf("[ERROR] [jobqueue] failed to parse archival cron %q: %v, falling back to default 24h interval", effectiveCronExpr, parseErr)
		archivalSchedule = river.PeriodicInterval(24 * time.Hour)
	} else {
		nextRun := archivalSchedule.Next(time.Now())
		log.Printf("[jobqueue] preloaded_changes archival cron=%q next_run=%s retention_days=%d", effectiveCronExpr, nextRun.Format("2006-01-02 15:04:05 MST"), archivalRetentionDays)
	}

	// Verification 1: Ensure River database schema matches the River Go library version
	// Note to future developers: The River version is locked in `go.mod` and `docker/docker-deps.env`.
	// If you upgrade the River library version in those files, this validation check will intentionally
	// crash the application on startup if the corresponding database migrations haven't been applied.
	// This prevents silent data corruption. Please ensure db/schema.sql is updated alongside any library bumps.
	migrator, mgrErr := rivermigrate.New(riverpgxv5.New(pool), nil)
	if mgrErr != nil {
		return nil, fmt.Errorf("failed to create river migrator for startup validation: %w", mgrErr)
	}
	if validateRes, validateErr := migrator.Validate(context.Background()); validateErr != nil {
		return nil, fmt.Errorf("failed to check River migration schema: %w", validateErr)
	} else if !validateRes.OK {
		// Return an error instead of using log.Fatalf to allow graceful shutdown
		return nil, fmt.Errorf("River database schema does NOT match River Go library version! Errors: %v Please run migrations.", validateRes.Messages)
	}

	periodicJobs := []*river.PeriodicJob{}

	// Only registered on the production cloud deploy - see seed_demo.Enabled for the
	// gating rules. The org is never configurable (seed_demo.DemoOrgID).
	if ok, reason := seed_demo.Enabled(); !ok {
		if strings.TrimSpace(os.Getenv("SEED_DEMO_ENABLED")) != "" {
			log.Printf("[jobqueue] seed_demo_activity not scheduled: %s", reason)
		}
	} else {
		// 13:00 UTC = 18:30 IST daily.
		seedDemoSchedule := parseCronOrDefault("0 13 * * *")
		log.Printf("[jobqueue] seed_demo_activity scheduled for org_id=%d next_run=%s", seed_demo.DemoOrgID, seedDemoSchedule.Next(time.Now()).Format("2006-01-02 15:04:05 MST"))
		periodicJobs = append(periodicJobs, river.NewPeriodicJob(
			seedDemoSchedule,
			func() (river.JobArgs, *river.InsertOpts) {
				return seed_demo.JobArgs{OrgID: seed_demo.DemoOrgID}, nil
			},
			&river.PeriodicJobOpts{ID: "seed_demo_activity", RunOnStart: false},
		))
	}

	// Only when the GitHub App is configured (GITHUB_APP_ID and friends set).
	if githubapp.Load() != nil {
		periodicJobs = append(periodicJobs, river.NewPeriodicJob(
			river.PeriodicInterval(githubAppTokenRefreshInterval),
			func() (river.JobArgs, *river.InsertOpts) {
				return GitHubAppTokenRefreshJobArgs{}, &river.InsertOpts{Queue: "repo_sync", MaxAttempts: 3}
			},
			&river.PeriodicJobOpts{ID: "github_app_token_refresh", RunOnStart: true},
		))
	}

	allPeriodicJobs := append(periodicJobs,
		river.NewPeriodicJob(
			river.PeriodicInterval(coordinatorInterval),
			func() (river.JobArgs, *river.InsertOpts) {
				return ReconciliationSweepJobArgs{}, &river.InsertOpts{
					Queue:       "repo_sync",
					MaxAttempts: 3,
					UniqueOpts: river.UniqueOpts{
						ByPeriod: coordinatorInterval - time.Minute,
					},
				}
			},
			&river.PeriodicJobOpts{RunOnStart: false},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) {
				return RiskModelRefitJobArgs{}, &river.InsertOpts{Queue: "repo_sync", MaxAttempts: 3}
			},
			&river.PeriodicJobOpts{ID: "risk_model_refit", RunOnStart: false},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(5*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) {
				return SentrySyncDispatchJobArgs{}, &river.InsertOpts{
					Queue:       "repo_sync",
					MaxAttempts: 3,
					UniqueOpts: river.UniqueOpts{
						ByPeriod: 4 * time.Minute,
					},
				}
			},
			&river.PeriodicJobOpts{ID: "sentry_sync_dispatch", RunOnStart: false},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(5*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) {
				return NewRelicSyncDispatchJobArgs{}, &river.InsertOpts{
					Queue:       "repo_sync",
					MaxAttempts: 3,
					UniqueOpts: river.UniqueOpts{
						ByPeriod: 4 * time.Minute,
					},
				}
			},
			&river.PeriodicJobOpts{ID: "newrelic_sync_dispatch", RunOnStart: false},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(5*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) {
				return DatadogSyncDispatchJobArgs{}, &river.InsertOpts{
					Queue:       "repo_sync",
					MaxAttempts: 3,
					UniqueOpts: river.UniqueOpts{
						ByPeriod: 4 * time.Minute,
					},
				}
			},
			&river.PeriodicJobOpts{ID: "datadog_sync_dispatch", RunOnStart: false},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(15*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) {
				return SSOReconciliationJobArgs{}, &river.InsertOpts{Queue: "repo_sync", MaxAttempts: 3}
			},
			&river.PeriodicJobOpts{ID: "sso_reconciliation", RunOnStart: false},
		),
		river.NewPeriodicJob(
			archivalSchedule,
			func() (river.JobArgs, *river.InsertOpts) {
				return PreloadedChangesArchivalSweepJobArgs{
						RetentionDays: archivalRetentionDays,
					}, &river.InsertOpts{
						Queue:       "preloaded_changes_archival_sweep",
						MaxAttempts: 3,
					}
			},
			&river.PeriodicJobOpts{
				ID:         "preloaded_changes_archival_sweep",
				RunOnStart: false,
			},
		),
	)

	client, err := river.NewClient(riverpgxv5.New(pool), buildRiverClientConfig(config, workers, allPeriodicJobs))
	if err != nil {
		return nil, fmt.Errorf("failed to create River client: %w", err)
	}

	toolsCfg := config.EffectiveToolsExecution()
	jq := &JobQueue{
		client:         client,
		pool:           pool,
		db:             db,
		config:         config,
		toolsGlobalSem: make(chan struct{}, max(toolsCfg.MaxConcurrentGlobal, 1)),
	}
	webhookWorker.jq = jq
	manualWorker.jq = jq
	preloadedChangesArchivalSweepWorker.jq = jq
	diffWorker.jq = jq
	reconciliationWorker.jq = jq
	scheduledReviewWorker.jq = jq
	prPolicyCheckWorker.jq = jq
	blastRadiusWorker.queue = jq

	return jq, nil
}

// Start starts the job queue workers
func (jq *JobQueue) Start(ctx context.Context) error {
	// Not fatal: hooks keep working with their old secret until this succeeds.
	if err := jq.rotateWebhookSecretsOnce(ctx); err != nil {
		log.Printf("[WARN] Could not queue the one-time webhook secret rotation, will retry at next start: %v", err)
	}
	return jq.client.Start(ctx)
}

// Stop stops the job queue workers
func (jq *JobQueue) Stop(ctx context.Context) error {
	return jq.client.Stop(ctx)
}

// QueueWebhookInstallJob queues a webhook installation job
func (jq *JobQueue) QueueWebhookInstallJob(ctx context.Context, connectorID int, projectPath, provider, baseURL, pat string) error {
	pat, err := secretbox.Encrypt(pat)
	if err != nil {
		return fmt.Errorf("failed to encrypt token for webhook install job: %w", err)
	}

	args := WebhookInstallJobArgs{
		ConnectorID: connectorID,
		ProjectPath: projectPath,
		Provider:    provider,
		BaseURL:     baseURL,
		PAT:         pat,
	}

	_, err = jq.client.Insert(ctx, args, &river.InsertOpts{MaxAttempts: 5})
	if err != nil {
		return fmt.Errorf("failed to queue webhook install job: %w", err)
	}

	return nil
}

// QueueWebhookRemovalJob queues a webhook removal job
func (jq *JobQueue) QueueWebhookRemovalJob(ctx context.Context, connectorID int, projectPath, provider, baseURL, pat string, skipRegistryUpdate bool) error {
	pat, err := secretbox.Encrypt(pat)
	if err != nil {
		return fmt.Errorf("failed to encrypt token for webhook removal job: %w", err)
	}

	args := WebhookRemovalJobArgs{
		ConnectorID:        connectorID,
		ProjectPath:        projectPath,
		Provider:           provider,
		BaseURL:            baseURL,
		PAT:                pat,
		SkipRegistryUpdate: skipRegistryUpdate,
	}

	_, err = jq.client.Insert(ctx, args, &river.InsertOpts{MaxAttempts: 5})
	if err != nil {
		return fmt.Errorf("failed to queue webhook removal job: %w", err)
	}

	return nil
}

// QueueReviewJob enqueues a new diff review job to the "review" queue.
func (jq *JobQueue) QueueReviewJob(ctx context.Context, args DiffReviewJobArgs) error {
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "review", MaxAttempts: 5})
	if err != nil {
		log.Printf("[ERROR] Failed to queue review job: %v", err)
		return fmt.Errorf("failed to queue review job: %w", err)
	}
	return nil
}

// QueueWebhookReviewJob enqueues a new webhook review job to the "review" queue.
func (jq *JobQueue) QueueWebhookReviewJob(ctx context.Context, orgID int64, connectorID int64, eventJSON string, scenarioType string) error {
	args := WebhookReviewJobArgs{
		OrgID:        orgID,
		ConnectorID:  connectorID,
		EventJSON:    eventJSON,
		ScenarioType: scenarioType,
	}
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "review", MaxAttempts: 5})
	if err != nil {
		log.Printf("[ERROR] Failed to queue webhook review job: %v", err)
		return fmt.Errorf("failed to queue webhook review job: %w", err)
	}
	return nil
}

// QueueManualReviewJob enqueues a new manual review job to the "review" queue.
func (jq *JobQueue) QueueManualReviewJob(ctx context.Context, orgID int64, planCode string, actorUserID *int64, actorEmail string, reviewID int64, requestJSON string) error {
	// The request carries the provider token and AI key, and river_job is a database table.
	requestJSON, err := secretbox.Encrypt(requestJSON)
	if err != nil {
		return fmt.Errorf("failed to encrypt manual review job: %w", err)
	}
	args := ManualReviewJobArgs{
		OrgID:       orgID,
		PlanCode:    planCode,
		ActorUserID: actorUserID,
		ActorEmail:  actorEmail,
		ReviewID:    reviewID,
		RequestJSON: requestJSON,
	}
	_, err = jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "review", MaxAttempts: 5})
	if err != nil {
		log.Printf("[ERROR] Failed to queue manual review job: %v", err)
		return fmt.Errorf("failed to queue manual review job: %w", err)
	}
	// Blast radius runs in parallel with the review; it's best-effort, so a queue error never fails the review.
	if _, err := jq.client.Insert(ctx, BlastRadiusJobArgs{OrgID: orgID, ReviewID: reviewID}, &river.InsertOpts{Queue: "blast_radius", MaxAttempts: 1}); err != nil {
		log.Printf("[WARN] Failed to queue blast radius job for review %d: %v", reviewID, err)
	}
	// cross_repo_link is deliberately NOT queued here. It is queued by the
	// blast_radius worker after the report it enriches has been saved. Two
	// jobs inserted together were observed running concurrently in
	// production (different workers / an older queue config), letting the
	// enrichment read a report that did not exist yet and silently no-op.
	return nil
}

// QueueCrossRepoLinkJob enqueues the enrichment pass for a review whose
// blast-radius report has just been saved. Best-effort, like every other
// blast-radius queueing call: a failure never fails the review.
func (jq *JobQueue) QueueCrossRepoLinkJob(ctx context.Context, orgID, reviewID int64) {
	if jq == nil || jq.client == nil {
		return
	}
	if _, err := jq.client.Insert(ctx, CrossRepoLinkJobArgs{OrgID: orgID, ReviewID: reviewID}, &river.InsertOpts{Queue: "blast_radius", MaxAttempts: 1}); err != nil {
		log.Printf("[WARN] Failed to queue cross-repo-link job for review %d: %v", reviewID, err)
	}
}

// QueueScheduledReviewJob enqueues a scheduled-review run for a single config.
func (jq *JobQueue) QueueScheduledReviewJob(ctx context.Context, configID int64) error {
	args := ScheduledReviewJobArgs{ConfigID: configID}
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{
		Queue:       "review",
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs:   true,
			ByPeriod: 10 * time.Minute,
		},
	})
	if err != nil {
		log.Printf("[ERROR] Failed to queue scheduled review job: %v", err)
		return fmt.Errorf("failed to queue scheduled review job: %w", err)
	}
	return nil
}

// QueueUpdateOrgUsageJob enqueues a new organization usage finalization job.
func (jq *JobQueue) QueueUpdateOrgUsageJob(ctx context.Context, args UpdateOrgUsageJobArgs) error {
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{MaxAttempts: 5})
	if err != nil {
		log.Printf("[ERROR] Failed to queue update org usage job: %v", err)
		return fmt.Errorf("failed to queue update org usage job: %w", err)
	}
	return nil
}

// QueueToolReviewJob enqueues a single tool review execution job.
func (jq *JobQueue) QueueToolReviewJob(ctx context.Context, args ToolReviewJobArgs) error {
	if jq == nil || jq.client == nil {
		return fmt.Errorf("job queue client is not initialized")
	}
	_, err := jq.client.Insert(ctx, args, &river.InsertOpts{Queue: "review", MaxAttempts: 3})
	if err != nil {
		log.Printf("[ERROR] Failed to queue tool review job for %s: %v", args.ToolName, err)
		return fmt.Errorf("failed to queue tool review job: %w", err)
	}
	return nil
}

// QueuePreloadedChangesArchivalJobs enqueues preloaded_changes archival jobs with deduplication.
func (jq *JobQueue) QueuePreloadedChangesArchivalJobs(ctx context.Context, jobs []PreloadedChangesArchivalJobArgs) (int, error) {
	if jq == nil || jq.client == nil || len(jobs) == 0 {
		return 0, nil
	}
	params := make([]river.InsertManyParams, len(jobs))
	for i, j := range jobs {
		params[i] = river.InsertManyParams{
			Args: j,
			InsertOpts: &river.InsertOpts{
				Queue: "preloaded_changes_archival",
				UniqueOpts: river.UniqueOpts{
					ByArgs: true,
				},
			},
		}
	}
	res, err := jq.client.InsertMany(ctx, params)
	if err != nil {
		log.Printf("[ERROR] [jobqueue] failed to queue preloaded_changes archival jobs: %v", err)
		return 0, fmt.Errorf("failed to queue preloaded_changes archival jobs: %w", err)
	}
	return len(res), nil
}

// EnqueuePreloadedChangesArchivalSweep enqueues a sweep job into River queue.
func (jq *JobQueue) EnqueuePreloadedChangesArchivalSweep(ctx context.Context, retentionDays int) error {
	if jq == nil || jq.client == nil {
		return fmt.Errorf("job queue client is nil")
	}
	// Pass explicit InsertOpts to override the job struct's default UniqueOpts.
	// Since the periodic scheduler always has a job queued with ByArgs: true,
	// a manual insert with the exact same args would otherwise be silently ignored.
	_, err := jq.client.Insert(ctx, PreloadedChangesArchivalSweepJobArgs{
		RetentionDays: retentionDays,
	}, &river.InsertOpts{
		Queue: "preloaded_changes_archival_sweep",
	})
	return err
}

// IsArchivalCycleActive checks if ANY archival-related job is currently active.
// excludeJobID can be 0 (to check all) or a specific job ID to exclude it from the count.
func (jq *JobQueue) IsArchivalCycleActive(ctx context.Context, excludeJobID int64) (bool, error) {
	var count int
	query := `
		SELECT COUNT(*) 
		FROM river_job 
		WHERE kind IN ('preloaded_changes_archival_sweep', 'preloaded_changes_archival', 'preloaded_changes_archival_purge') 
		  AND state IN ('available', 'running', 'retryable')
		  AND ($1::bigint = 0 OR id != $1::bigint)
	`
	err := jq.pool.QueryRow(ctx, query, excludeJobID).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// UpdateArchivalSchedule dynamically updates the River periodic schedule for preloaded_changes archival.
