package gitlab

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strconv"

	"github.com/livereview/internal/aisanitize"
	gitlab "gitlab.com/gitlab-org/api/client-go"

	"github.com/livereview/internal/providers"
	"github.com/livereview/pkg/models"
)

// GitLabProvider implements the Provider interface for GitLab
type GitLabProvider struct {
	client      *gitlab.Client
	httpClient  *GitLabHTTPClient
	config      GitLabConfig
	projectID   string // Store the current project ID
	currentMRID int    // Store the current MR IID
}

// GitLabConfig contains configuration for the GitLab provider
type GitLabConfig struct {
	URL   string `koanf:"url"`
	Token string `koanf:"token"`
}

// New creates a new GitLabProvider
func New(config GitLabConfig) (*GitLabProvider, error) {
	// Create a new client with nil HTTP client (defaults to http.DefaultClient)
	// and the provided token
	client := gitlab.NewClient(nil, config.Token)

	// Set the base URL for the GitLab API
	if config.URL != "" {
		err := client.SetBaseURL(fmt.Sprintf("%s/api/v4", config.URL))
		if err != nil {
			return nil, fmt.Errorf("failed to set GitLab API base URL: %w", err)
		}
	}

	// Initialize our custom HTTP client that bypasses the endpoint issues
	httpClient := NewHTTPClient(config.URL, config.Token)

	fmt.Printf("Initialized GitLab client with URL: %s\n", config.URL)

	return &GitLabProvider{
		client:     client,
		httpClient: httpClient,
		config:     config,
	}, nil
}

// GetMergeRequestDetails retrieves the details of a merge request
func (p *GitLabProvider) GetMergeRequestDetails(ctx context.Context, mrURL string) (*providers.MergeRequestDetails, error) {
	defer p.bindContext(ctx)()
	// Extract project ID and MR IID from URL
	projectID, mrIID, err := p.extractMRInfo(mrURL)
	if err != nil {
		return nil, err
	}

	// Store the project ID and MR IID for later use
	p.projectID = projectID
	p.currentMRID = mrIID

	// Make an API call to get the merge request details using our custom HTTP client
	fmt.Printf("Fetching GitLab MR details for project=%s, mrIID=%d using custom HTTP client\n", projectID, mrIID)

	mr, err := p.httpClient.GetMergeRequest(projectID, mrIID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch merge request: %w", err)
	}

	// Convert GitLab MR to our internal model
	details := ConvertToMergeRequestDetails(mr, projectID)

	if commits, commitsErr := p.httpClient.GetMergeRequestCommits(projectID, mrIID); commitsErr != nil {
		fmt.Printf("[WARN] GitLabProvider: failed to fetch MR commits for project=%s mrIID=%d: %v\n", projectID, mrIID, commitsErr)
	} else {
		summaries := make([]providers.CommitSummary, 0, len(commits))
		for _, c := range commits {
			// Title is GitLab's first line of the commit message (Message is the full body).
			summaries = append(summaries, providers.CommitSummary{SHA: c.ID, Message: c.Title})
		}
		details.Commits = summaries
	}

	return details, nil
}

// GetMergeRequestChanges retrieves the code changes in a merge request
func (p *GitLabProvider) GetMergeRequestChanges(ctx context.Context, mrID string) ([]*models.CodeDiff, error) {
	defer p.bindContext(ctx)()
	// Convert mrID to integer
	mrIID, err := strconv.Atoi(mrID)
	if err != nil {
		return nil, fmt.Errorf("invalid MR ID: %w", err)
	}

	// Use the stored project ID if available, otherwise try to extract from URL
	projectID := p.projectID
	if projectID == "" {
		// Fallback to trying to extract from a URL (this might not work)
		var extractErr error
		projectID, _, extractErr = p.extractMRInfo(fmt.Sprintf("%s/-/merge_requests/%d", p.config.URL, mrIID))
		if extractErr != nil {
			return nil, fmt.Errorf("failed to get project ID: %w", extractErr)
		}
	}

	// Get merge request changes using our custom HTTP client
	fmt.Printf("Fetching GitLab MR changes for project=%s, mrIID=%d using custom HTTP client\n", projectID, mrIID)

	changes, err := p.httpClient.GetMergeRequestChanges(projectID, mrIID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch merge request changes: %w", err)
	}

	// Convert the changes to our internal model
	return ConvertToCodeDiffs(changes), nil
}

// GetMergeRequestChangesAsText retrieves the code changes in a merge request as a raw text diff
func (p *GitLabProvider) GetMergeRequestChangesAsText(ctx context.Context, mrID string) (string, error) {
	defer p.bindContext(ctx)()
	// Convert mrID to integer
	mrIID, err := strconv.Atoi(mrID)
	if err != nil {
		return "", fmt.Errorf("invalid MR ID: %w", err)
	}

	// Use the stored project ID if available, otherwise try to extract from URL
	projectID := p.projectID
	if projectID == "" {
		// Fallback to trying to extract from a URL (this might not work)
		var extractErr error
		projectID, _, extractErr = p.extractMRInfo(fmt.Sprintf("%s/-/merge_requests/%d", p.config.URL, mrIID))
		if extractErr != nil {
			return "", fmt.Errorf("failed to get project ID: %w", extractErr)
		}
	}

	// Get merge request changes using our custom HTTP client
	fmt.Printf("Fetching GitLab MR changes for project=%s, mrIID=%d using custom HTTP client\n", projectID, mrIID)

	changes, err := p.httpClient.GetMergeRequestChangesRaw(projectID, mrIID)
	if err != nil {
		return "", fmt.Errorf("failed to fetch merge request changes: %w", err)
	}

	return changes, nil
}

// bindContext points the HTTP client at ctx for the duration of one call and returns the function that restores the
// previous context, so a cancelled posting context never leaks into later calls.
func (p *GitLabProvider) bindContext(ctx context.Context) func() {
	if p.httpClient == nil {
		return func() {}
	}
	prev := p.httpClient.ctx
	p.httpClient.SetContext(ctx)
	return func() { p.httpClient.SetContext(prev) }
}

// PostComment posts a comment on a merge request
func (p *GitLabProvider) PostComment(ctx context.Context, mrID string, comment *models.ReviewComment) error {
	defer p.bindContext(ctx)()
	// Convert mrID to integer
	mrIID, err := strconv.Atoi(mrID)
	if err != nil {
		return fmt.Errorf("invalid MR ID: %w", err)
	}
	// Use the stored project ID if available, otherwise try to extract from URL
	projectID := p.projectID
	if projectID == "" {
		// Fallback to trying to extract from a URL (this might not work)
		var extractErr error
		projectID, _, extractErr = p.extractMRInfo(fmt.Sprintf("%s/-/merge_requests/%d", p.config.URL, mrIID))
		if extractErr != nil {
			return fmt.Errorf("failed to get project ID: %w", extractErr)
		}
	}

	// Format the comment for GitLab, ensuring consistent output with no duplications
	commentText := formatGitLabComment(comment)

	fmt.Printf("Posting comment on MR #%d for project %s\n", mrIID, projectID)

	// If we have file path and line number, post a line-specific comment
	if comment.FilePath != "" && comment.Line > 0 {
		lineType := "new_line"
		if comment.IsDeletedLine {
			lineType = "old_line"
		}
		fmt.Printf("\nGITLAB PROVIDER [%s:%d]: Posting comment as line comment (isDeletedLine=%v, type: %s)\n",
			comment.FilePath, comment.Line, comment.IsDeletedLine, lineType)
		return p.httpClient.CreateMRLineComment(projectID, mrIID, comment.FilePath, comment.Line, commentText, comment.IsDeletedLine)
	} else {
		// Otherwise post a general MR comment
		fmt.Printf("\nGITLAB PROVIDER: Posting general MR comment (no file/line specified)\n")
		return p.httpClient.CreateMRGeneralComment(projectID, mrIID, commentText)
	}
}

// PostComments posts multiple comments on a merge request
// Every comment is posted on its own as soon as it is reached; the MR changes and version they all need are fetched
// once for the whole run (see StartPostingSession). A failed comment doesn't stop the rest.
func (p *GitLabProvider) PostComments(ctx context.Context, mrID string, comments []*models.ReviewComment) error {
	defer p.bindContext(ctx)()
	if mrIID, err := strconv.Atoi(mrID); err == nil && p.projectID != "" {
		p.httpClient.StartPostingSession(p.projectID, mrIID)
		defer p.httpClient.EndPostingSession()
	}
	return providers.PostEach(ctx, comments, func(c *models.ReviewComment) error {
		return p.PostComment(ctx, mrID, c)
	})
}

// Name returns the name of the provider
func (p *GitLabProvider) Name() string {
	return "gitlab"
}

// GetHTTPClient returns the HTTP client for direct access in tests
func (p *GitLabProvider) GetHTTPClient() *GitLabHTTPClient {
	return p.httpClient
}

// Configure configures the provider with the given configuration
func (p *GitLabProvider) Configure(config map[string]interface{}) error {
	// Extract URL
	if url, ok := config["url"].(string); ok && url != "" {
		p.config.URL = url
	} else {
		return fmt.Errorf("GitLab URL is required")
	}

	// Extract token
	if token, ok := config["token"].(string); ok && token != "" {
		p.config.Token = token
	} else {
		return fmt.Errorf("GitLab token is required")
	}

	// Create a new client with the provided token
	client := gitlab.NewClient(nil, p.config.Token)

	// Set the base URL for the GitLab API
	err := client.SetBaseURL(fmt.Sprintf("%s/api/v4", p.config.URL))
	if err != nil {
		return fmt.Errorf("failed to set GitLab API base URL: %w", err)
	}

	// Initialize our custom HTTP client
	httpClient := NewHTTPClient(p.config.URL, p.config.Token)

	// Update the provider
	p.client = client
	p.httpClient = httpClient

	return nil
}

// extractMRInfo extracts project ID and MR IID from a GitLab MR URL
func (p *GitLabProvider) extractMRInfo(mrURL string) (string, int, error) {
	// Parse URL to extract project and MR IID
	// Example URL: https://gitlab.example.com/group/project/-/merge_requests/123
	parsedURL, err := url.Parse(mrURL)
	if err != nil {
		return "", 0, fmt.Errorf("invalid URL: %w", err)
	}

	// Remove the leading slash from the path
	path := parsedURL.Path
	if path[0] == '/' {
		path = path[1:]
	}

	// Look for the merge_requests part
	re := regexp.MustCompile(`(.+)/-/merge_requests/(\d+)$`)
	matches := re.FindStringSubmatch(path)
	if len(matches) != 3 {
		return "", 0, fmt.Errorf("could not extract project and MR ID from URL: %s", mrURL)
	}

	projectPath := matches[1]
	mrIID, err := strconv.Atoi(matches[2])
	if err != nil {
		return "", 0, fmt.Errorf("invalid MR ID: %w", err)
	}

	fmt.Printf("Extracted project=%s, mrIID=%d from URL=%s\n", projectPath, mrIID, mrURL)
	return projectPath, mrIID, nil
}

// formatGitLabComment creates a consistently formatted comment for GitLab
// with severity information and suggestions properly formatted
func formatGitLabComment(comment *models.ReviewComment) string {
	safeContent, contentReport := aisanitize.SanitizationPostflight(context.Background(), comment.Content)
	if contentReport.PIIRedactError {
		log.Printf("[WARN] GitLab comment sanitization reported internal error for content")
	}

	safeSuggestions := make([]string, 0, len(comment.Suggestions))
	for _, suggestion := range comment.Suggestions {
		safeSuggestion, suggestionReport := aisanitize.SanitizationPostflight(context.Background(), suggestion)
		if suggestionReport.PIIRedactError {
			log.Printf("[WARN] GitLab comment sanitization reported internal error for suggestion")
		}
		safeSuggestions = append(safeSuggestions, safeSuggestion)
	}

	// Start with the content
	formattedComment := safeContent

	// Add severity information at the beginning
	if comment.Severity != "" {
		toolHeader := ""
		if comment.ToolName != "" {
			toolHeader = fmt.Sprintf(" **Tool: %s**", comment.ToolName)
		}
		formattedComment = fmt.Sprintf("**Severity: %s**%s\n**Confidence: %s**\n**Type: %s**\n**Category: %s**\n**Subcategory: %s**\n\n%s",
			comment.Severity, toolHeader, comment.Confidence, comment.Type, comment.Category, comment.Subcategory, formattedComment)
	} else if comment.ToolName != "" {
		formattedComment = fmt.Sprintf("**Tool: %s**\n\n%s", comment.ToolName, formattedComment)
	}

	// Add suggestions section if we have any
	if len(safeSuggestions) > 0 {
		formattedComment += "\n\n**Suggestions:**\n"
		for i, suggestion := range safeSuggestions {
			formattedComment += fmt.Sprintf("%d. %s\n", i+1, suggestion)
		}
	}

	return formattedComment
}
