package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/livereview/internal/prsync"
	"github.com/livereview/pkg/models"
)

// Provider represents a code hosting provider (GitLab, GitHub, BitBucket)
type Provider interface {
	GetMergeRequestDetails(ctx context.Context, mrURL string) (*MergeRequestDetails, error)
	GetMergeRequestChanges(ctx context.Context, mrID string) ([]*models.CodeDiff, error)
	PostComment(ctx context.Context, mrID string, comment *models.ReviewComment) error
	PostComments(ctx context.Context, mrID string, comments []*models.ReviewComment) error
	Name() string
	Configure(config map[string]interface{}) error
}

// MergeRequestDetails contains information about a merge request
type MergeRequestDetails struct {
	ID             string
	ProjectID      string
	Title          string
	Description    string
	SourceBranch   string
	TargetBranch   string
	Author         string
	AuthorName     string
	AuthorUsername string
	AuthorEmail    string
	AuthorAvatar   string
	CreatedAt      string
	URL            string
	State          string
	MergeStatus    string
	DiffRefs       DiffRefs
	WebURL         string
	ProviderType   string
	RepositoryURL  string
	// Commits is every individual commit on this PR/MR, oldest first - populated by providers that support fetching it (GitHub, GitLab so far); empty for the rest, who fall back to DiffRefs' head/base pair.
	Commits []CommitSummary
}

// CommitSummary is a single PR/MR commit, as returned by a provider's commits endpoint.
type CommitSummary struct {
	SHA     string
	Message string // best-effort; may be empty if the provider's response omitted it
}

// DiffRefs contains references to the diff endpoints
type DiffRefs struct {
	BaseSHA  string
	HeadSHA  string
	StartSHA string
}

// ResolveMRID converts a fetched MergeRequestDetails into whatever ID format that same provider's GetMergeRequestChanges expects - GitHub/Bitbucket need owner/repo/number parsed from the URL (their changes API is stateless), everything else (GitLab, and so on) just reuses details.ID as-is.
func ResolveMRID(details *MergeRequestDetails) string {
	switch details.ProviderType {
	case "github":
		if u, err := url.Parse(details.URL); err == nil {
			parts := strings.Split(u.Path, "/")
			if len(parts) >= 5 && parts[3] == "pull" {
				return parts[1] + "/" + parts[2] + "/" + parts[4]
			}
		}
	case "bitbucket":
		if u, err := url.Parse(details.URL); err == nil {
			parts := strings.Split(u.Path, "/")
			if len(parts) >= 5 && parts[3] == "pull-requests" {
				return parts[1] + "/" + parts[2] + "/" + parts[4]
			}
		}
	}
	return details.ID
}

// PullRequestListState is the state filter passed to a bulk PR/MR listing call.
type PullRequestListState string

const (
	PRListStateAll    PullRequestListState = "all"
	PRListStateOpen   PullRequestListState = "open"
	PRListStateClosed PullRequestListState = "closed"
)

// RepositoryPage is one page of a bulk repository-listing call, with an opaque
// cursor for the next page (empty string means no more pages).
type RepositoryPage struct {
	Repositories []prsync.RepositorySummary
	NextCursor   string
}

// PullRequestPage is one page of a bulk PR/MR-listing call, with an opaque
// cursor for the next page (empty string means no more pages).
type PullRequestPage struct {
	PullRequests []prsync.PullRequestSummary
	NextCursor   string
}

// RateLimitedError signals that a provider API call was rejected or should be
// deferred due to rate limiting. Callers (e.g. the repo/PR sync worker) can
// check for this via errors.As and reschedule the work instead of failing it.
type RateLimitedError struct {
	Provider   string
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("%s rate limit exceeded, retry after %s", e.Provider, e.RetryAfter)
}

// AuthError signals that a provider API call failed due to authentication
// or authorization issues (e.g. 401 Unauthorized, 403 Forbidden with bad/expired credentials).
// Callers can check this via IsAuthError to immediately cancel jobs and avoid retry loops.
type AuthError struct {
	Provider   string
	StatusCode int
	Message    string
}

func (e *AuthError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s authentication failed (status %d): %s", e.Provider, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("%s authentication failed: %s", e.Provider, e.Message)
}

func isHTTPStatusCode(msg, code, text string) bool {
	return strings.Contains(msg, code+" "+text) ||
		(strings.Contains(msg, text) && strings.Contains(msg, code)) ||
		strings.Contains(msg, "status "+code) ||
		strings.Contains(msg, "status: "+code) ||
		strings.Contains(msg, "status code "+code) ||
		strings.Contains(msg, "http "+code) ||
		strings.Contains(msg, "http: "+code) ||
		strings.Contains(msg, "("+code+")")
}

// IsForbiddenError returns true if err or any error in its chain represents an HTTP 403 Forbidden /
// permission denied error (and not a rate limit). Unlike HTTP 401 Unauthorized, HTTP 403 indicates
// that the token/credentials authenticated but lack permission for that specific repository or resource.
func IsForbiddenError(err error) bool {
	if err == nil {
		return false
	}
	var authErr *AuthError
	if errors.As(err, &authErr) {
		if authErr.StatusCode == 403 {
			return true
		}
		if authErr.StatusCode == 401 {
			return false
		}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "too many requests") {
		return false
	}
	return isHTTPStatusCode(msg, "403", "forbidden")
}

// IsAuthError returns true if err or any error in its chain is an *AuthError,
// or contains authentication error indicators for the specified provider (or across all
// known providers if no provider is passed).
func IsAuthError(err error, providerOpt ...string) bool {
	if err == nil {
		return false
	}
	var authErr *AuthError
	if errors.As(err, &authErr) {
		return true
	}
	msg := strings.ToLower(err.Error())

	// Exclude rate limits first (e.g. GitHub/GitLab 403 secondary rate limits)
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "too many requests") {
		return false
	}

	provider := ""
	if len(providerOpt) > 0 && providerOpt[0] != "" {
		provider = strings.ToLower(providerOpt[0])
	}

	// Standard HTTP 401 Unauthorized across any provider:
	has401 := isHTTPStatusCode(msg, "401", "unauthorized")

	// Standard HTTP 403 Forbidden across any provider (rate limits already excluded):
	has403 := isHTTPStatusCode(msg, "403", "forbidden")

	if has401 || has403 {
		return true
	}

	// Common credential errors across all providers:
	if strings.Contains(msg, "authentication failed") || strings.Contains(msg, "oauth token is invalid") {
		return true
	}

	// Provider-specific checks:
	switch {
	case strings.HasPrefix(provider, "github"):
		return strings.Contains(msg, "bad credentials") ||
			strings.Contains(msg, "failed to resolve github app token") ||
			strings.Contains(msg, "invalid token")
	case strings.HasPrefix(provider, "gitlab"):
		return strings.Contains(msg, "invalid_token") ||
			strings.Contains(msg, "invalid token") ||
			strings.Contains(msg, "token expired")
	case strings.HasPrefix(provider, "azure"):
		return strings.Contains(msg, "invalid personal access token") ||
			strings.Contains(msg, "tf400813") ||
			strings.Contains(msg, "invalid token")
	case strings.HasPrefix(provider, "bitbucket"):
		return strings.Contains(msg, "token is invalid") ||
			strings.Contains(msg, "access token expired") ||
			strings.Contains(msg, "token expired")
	case strings.HasPrefix(provider, "gitea"):
		return strings.Contains(msg, "invalid token") ||
			strings.Contains(msg, "token expired")
	default:
		// When no specific provider is passed, check across all known provider signatures:
		authSignatures := []string{
			"bad credentials",
			"failed to resolve github app token",
			"invalid_token",
			"invalid token",
			"invalid personal access token",
			"token expired",
			"token has expired",
			"access token expired",
			"token is invalid",
			"tf400813",
		}
		for _, sig := range authSignatures {
			if strings.Contains(msg, sig) {
				return true
			}
		}
		return false
	}
}

// IsProviderCompatible checks whether a repository or incoming webhook provider
// is compatible with a connector provider (e.g. "github" matches "github_app" and "github-enterprise",
// "gitlab" matches "gitlab-self-hosted", etc.).
func IsProviderCompatible(repoProvider, connProvider string) bool {
	repoNorm := strings.ToLower(repoProvider)
	connNorm := strings.ToLower(connProvider)
	if strings.HasPrefix(repoNorm, "github") && (strings.HasPrefix(connNorm, "github") || connNorm == "github_app") {
		return true
	}
	if strings.HasPrefix(repoNorm, "gitlab") && strings.HasPrefix(connNorm, "gitlab") {
		return true
	}
	if strings.HasPrefix(repoNorm, "bitbucket") && strings.HasPrefix(connNorm, "bitbucket") {
		return true
	}
	if strings.HasPrefix(repoNorm, "azure") && strings.HasPrefix(connNorm, "azure") {
		return true
	}
	if strings.HasPrefix(repoNorm, "gitea") && strings.HasPrefix(connNorm, "gitea") {
		return true
	}
	return repoNorm == connNorm
}

// FormatAPIResponseBody sanitizes upstream provider response bodies for error messages.
// If the body is an HTML document (e.g. 404/502 error page) or overly long, it summarizes
// it rather than dumping raw HTML into error messages and logs.
func FormatAPIResponseBody(body []byte) string {
	s := strings.TrimSpace(string(body))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	for _, tag := range []string{"<!doctype", "<html", "<head"} {
		if idx := strings.Index(lower, tag); idx != -1 {
			prefix := strings.TrimSpace(s[:idx])
			if prefix != "" {
				return strings.TrimRight(prefix, ": ") + ": [upstream returned HTML error page]"
			}
			return "[upstream returned HTML error page]"
		}
	}
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

// CheckListResponse turns the status of a provider listing response into the errors the repo/PR sync worker acts
// on: 429 → *RateLimitedError (honouring Retry-After, default one minute), 401/403 → *AuthError, any other status
// outside 2xx → a plain error. It returns nil for a 2xx response and leaves the body unread in that case.
func CheckListResponse(provider string, resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return &RateLimitedError{Provider: provider, RetryAfter: RetryAfter(resp, time.Minute)}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &AuthError{Provider: provider, StatusCode: resp.StatusCode, Message: FormatAPIResponseBody(body)}
	}
	return fmt.Errorf("%s API request failed with status %d: %s", provider, resp.StatusCode, FormatAPIResponseBody(body))
}

// RetryAfter reads a Retry-After header given in seconds, or returns def when it is missing or not a number.
func RetryAfter(resp *http.Response, def time.Duration) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return def
}

// CommentPostError reports that some (or all) of a review's comments could not be posted, after the others were.
// PostComments returns it instead of stopping at the first failure, so one bad comment or a rate limit that outlasts
// the retries never throws away the rest of a review.
type CommentPostError struct {
	Posted int
	Failed int
	// First is the first failure's error, kept for the reason shown to the user.
	First error
}

func (e *CommentPostError) Error() string {
	return fmt.Sprintf("%d of %d comments could not be posted: %v", e.Failed, e.Posted+e.Failed, e.First)
}

func (e *CommentPostError) Unwrap() error { return e.First }

// PostEach posts every comment with post, in order, continuing past a failure that is specific to one comment. It
// stops early, counting the rest as failed, when ctx is done or the provider has said to stop: a rate limit that
// outlasted the retries, or a token that may not comment (IsStopPostingError). Sending the rest would only add load
// to a limit the provider asked us to respect. It returns nil when all were posted, a *CommentPostError otherwise.
func PostEach(ctx context.Context, comments []*models.ReviewComment, post func(*models.ReviewComment) error) error {
	var result CommentPostError
	fail := func(err error) {
		if result.First == nil {
			result.First = err
		}
	}
	for i, c := range comments {
		if err := ctx.Err(); err != nil {
			result.Failed += len(comments) - i
			fail(err)
			break
		}
		if c == nil {
			result.Failed++
			fail(errors.New("empty comment"))
			continue
		}
		if err := post(c); err != nil {
			result.Failed++
			fail(err)
			log.Printf("[WARN] comment %d of %d (%s:%d) not posted: %v", i+1, len(comments), c.FilePath, c.Line, err)
			if IsStopPostingError(err) {
				if rest := len(comments) - i - 1; rest > 0 {
					log.Printf("[WARN] stopping after comment %d of %d: %v", i+1, len(comments), err)
					result.Failed += rest
				}
				break
			}
			continue
		}
		result.Posted++
	}
	if result.Failed == 0 {
		return nil
	}
	return &result
}

// IsStopPostingError reports whether a posting error means the remaining comments would fail the same way: the
// provider's rate limit (after the transport's retries) or a token that may not comment on the repository. Errors
// about one comment (a line outside the diff, a bad path) are not.
func IsStopPostingError(err error) bool {
	if err == nil {
		return false
	}
	var rl *RateLimitedError
	var ae *AuthError
	if errors.As(err, &rl) || errors.As(err, &ae) {
		return true
	}
	return IsRateLimitMessage(err.Error()) || IsPermissionMessage(err.Error())
}

// IsRateLimitMessage reports whether an error message describes a provider rate limit, in any of the forms the
// providers produce ("status 429", "(429)", "429 Too Many Requests", "rate limit").
func IsRateLimitMessage(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "rate limit") || strings.Contains(m, "status 429") || strings.Contains(m, "(429)") ||
		strings.Contains(m, "429 too many") || strings.Contains(m, "too many requests")
}

// IsPermissionMessage reports whether an error message says the token may not comment (HTTP 401/403, or GitHub's
// "Resource not accessible by integration"). A rate-limit 403 is not a permission problem.
func IsPermissionMessage(msg string) bool {
	m := strings.ToLower(msg)
	if IsRateLimitMessage(m) {
		return false
	}
	return strings.Contains(m, "403 forbidden") || strings.Contains(m, "status 403") || strings.Contains(m, "(403)") ||
		strings.Contains(m, "401 unauthorized") || strings.Contains(m, "status 401") || strings.Contains(m, "(401)") ||
		strings.Contains(m, "resource not accessible by integration")
}

// FormatCommentWithHeader formats a review comment with a severity line, a separate tool/SAST-category
// line when ToolName is set, optional taxonomy metadata lines (for GitLab), body, and numbered suggestions.
func FormatCommentWithHeader(comment *models.ReviewComment, body string, suggestions []string, includeTaxonomy bool) string {
	var headers []string
	if comment != nil {
		if comment.Severity != "" {
			headers = append(headers, fmt.Sprintf("**Severity: %s**", comment.Severity))
		}
		if toolName := strings.TrimSpace(comment.ToolName); toolName != "" {
			toolLine := fmt.Sprintf("**Tool: %s**", toolName)
			if toolCategory := strings.TrimSpace(comment.ToolCategory); toolCategory != "" {
				toolLine += fmt.Sprintf(" **SAST Category: %s**", toolCategory)
			}
			headers = append(headers, toolLine)
		}
		if includeTaxonomy && comment.Severity != "" {
			headers = append(headers,
				fmt.Sprintf("**Confidence: %s**", comment.Confidence),
				fmt.Sprintf("**Type: %s**", comment.Type),
				fmt.Sprintf("**Category: %s**", comment.Category),
				fmt.Sprintf("**Subcategory: %s**", comment.Subcategory),
			)
		}
	}

	formatted := body
	if comment != nil && comment.Category == "summary" {
		formatted = restoreSummaryDetailsTags(formatted)
	}
	if len(headers) > 0 {
		formatted = strings.Join(headers, "  \n") + "\n\n" + formatted
	}
	if len(suggestions) > 0 {
		formatted += "\n\n**Suggestions:**\n"
		for i, suggestion := range suggestions {
			formatted += fmt.Sprintf("%d. %s\n", i+1, suggestion)
		}
	}
	return formatted
}

// restoreSummaryDetailsTags restores the exact <details> and <summary> tags
// generated by LiveReview's summary formatter after SanitizationPostflight
// neutralizes untrusted HTML. Only called when comment.Category == "summary".
func restoreSummaryDetailsTags(s string) string {
	replacer := strings.NewReplacer(
		"&lt;details&gt;", "<details>",
		"&lt;/details&gt;", "</details>",
		"&lt;summary&gt;", "<summary>",
		"&lt;/summary&gt;", "</summary>",
	)
	return replacer.Replace(s)
}
