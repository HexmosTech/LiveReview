// Package sentryclient is a minimal client for the subset of the Sentry API
// the production-signals integration needs: organization/project listing,
// issue listing (with cursor pagination), release listing, and per-issue
// event detail (for breadcrumb depth). Deliberately dependency-free (just
// net/http + encoding/json) to avoid pulling in Sentry's own Go SDK, which is
// built for error reporting, not for reading data back out.
package sentryclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// defaultBaseURL is Sentry's public API base. Self-hosted Sentry instances
// aren't supported yet (no base-URL override in org_sentry_configs) - the
// plan scopes this to sentry.io only for v1.
const defaultBaseURL = "https://sentry.io/api/0"

// Client is a thin, synchronous Sentry API client scoped to one org slug.
type Client struct {
	httpClient *http.Client
	baseURL    string
	orgSlug    string
	token      string
}

// NewClient returns a Client authenticated with a Sentry internal integration
// token, scoped to orgSlug.
func NewClient(orgSlug, token string) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		baseURL:    defaultBaseURL,
		orgSlug:    orgSlug,
		token:      token,
	}
}

// Project is a Sentry project, scoped to the client's organization.
type Project struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Issue is one Sentry issue (a grouped set of events). SeerFixability and
// SeerPriority come from Sentry's Seer AI triage fields when present on the
// account's plan; both read as zero/empty when absent, never an error.
type Issue struct {
	ID             string    `json:"id"`
	Culprit        string    `json:"culprit"`
	Platform       string    `json:"platform"`
	Count          int64     `json:"count,string"`
	UserCount      int       `json:"userCount"`
	Permalink      string    `json:"permalink"`
	LastSeen       time.Time `json:"lastSeen"`
	SeerFixability float64   `json:"seerFixabilityScore"`
	SeerPriority   string    `json:"seerPriority"`
}

// Release is a Sentry release, used to correlate a deploy against the PR
// that produced it.
type Release struct {
	Version     string    `json:"version"`
	DateCreated time.Time `json:"dateCreated"`
}

// Breadcrumb is one entry in an event's breadcrumb trail.
type Breadcrumb struct {
	Category string `json:"category"`
	Message  string `json:"message"`
}

// Event is one occurrence of an issue, with enough detail to attribute it to
// a file/function and measure breadcrumb depth.
type Event struct {
	Culprit     string `json:"culprit"`
	Breadcrumbs struct {
		Values []Breadcrumb `json:"values"`
	} `json:"breadcrumbs"`
	Tags []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"tags"`
}

// Tag returns the value of this event's tag named key, or "" when absent.
// Go's Sentry SDK derives "culprit" from the stack frame that raised the
// error, which for Go is a bare package.function (e.g. "main.pushOne") with
// no directory info - it never reflects a real repo-relative file path.
// Instrumented call sites can set a "file" tag with the actual source path;
// this is how callers recover it when present.
func (e Event) Tag(key string) string {
	for _, t := range e.Tags {
		if t.Key == key {
			return t.Value
		}
	}
	return ""
}

// apiError is returned for any non-2xx Sentry response.
type apiError struct {
	Status int
	Body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("sentry API returned %d: %s", e.Status, e.Body)
}

// do issues an authenticated GET against path (relative to c.baseURL, must
// start with "/") with the given query values, and decodes the JSON body
// into out. It returns the response's Link header (Sentry's standard cursor
// pagination mechanism) unparsed, for callers that paginate.
func (c *Client) do(ctx context.Context, path string, query url.Values, out interface{}) (linkHeader string, err error) {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("sentry request failed: %w", err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return "", fmt.Errorf("failed to read sentry response: %w", readErr)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &apiError{Status: resp.StatusCode, Body: string(body)}
	}

	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return "", fmt.Errorf("failed to decode sentry response: %w", err)
		}
	}
	return resp.Header.Get("Link"), nil
}

// TestConnection verifies the token/org slug by fetching the organization.
func (c *Client) TestConnection(ctx context.Context) error {
	var org struct {
		Slug string `json:"slug"`
	}
	_, err := c.do(ctx, "/organizations/"+url.PathEscape(c.orgSlug)+"/", nil, &org)
	return err
}

// ListProjects lists every project in the client's organization.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var projects []Project
	_, err := c.do(ctx, "/organizations/"+url.PathEscape(c.orgSlug)+"/projects/", nil, &projects)
	if err != nil {
		return nil, err
	}
	return projects, nil
}

// ListIssues lists issues for one project updated since `since`, resuming
// from cursor when non-empty. It returns the next page's cursor (empty when
// there is no next page), per Sentry's RFC 5988 Link-header pagination.
func (c *Client) ListIssues(ctx context.Context, projectSlug string, since time.Time, cursor string) ([]Issue, string, error) {
	q := url.Values{}
	// Sentry's search grammar only accepts duration units of h/d/w/m (not
	// seconds) for a relative lastSeen filter - confirmed via direct API
	// testing, where "-7776000s" is rejected but "-2160h" is accepted.
	q.Set("query", fmt.Sprintf("lastSeen:-%dh", int(time.Since(since).Hours())+1))
	q.Set("statsPeriod", "")
	if cursor != "" {
		q.Set("cursor", cursor)
	}

	var issues []Issue
	link, err := c.do(ctx, "/projects/"+url.PathEscape(c.orgSlug)+"/"+url.PathEscape(projectSlug)+"/issues/", q, &issues)
	if err != nil {
		return nil, "", err
	}
	return issues, nextCursor(link), nil
}

// ListReleases lists releases for one project, newest first (Sentry's
// default order), used to correlate a deploy against a merged PR's head SHA.
func (c *Client) ListReleases(ctx context.Context, projectSlug string) ([]Release, error) {
	q := url.Values{}
	q.Set("project", projectSlug)

	var releases []Release
	_, err := c.do(ctx, "/organizations/"+url.PathEscape(c.orgSlug)+"/releases/", q, &releases)
	if err != nil {
		return nil, err
	}
	return releases, nil
}

// GetIssueEvents returns the recent events for one issue (by its Sentry
// issue ID, not project-scoped), used to extract breadcrumb depth and
// culprit file/function.
func (c *Client) GetIssueEvents(ctx context.Context, issueID string) ([]Event, error) {
	var events []Event
	_, err := c.do(ctx, "/issues/"+url.PathEscape(issueID)+"/events/", nil, &events)
	if err != nil {
		return nil, err
	}
	return events, nil
}

// nextCursor parses Sentry's Link response header
// (`<url>; rel="previous"; results="false"; cursor="...", <url>; rel="next"; results="true"; cursor="..."`)
// and returns the "next" cursor when Sentry reports more results, or "" when
// there is no further page.
func nextCursor(linkHeader string) string {
	if linkHeader == "" {
		return ""
	}
	for _, part := range strings.Split(linkHeader, ",") {
		part = strings.TrimSpace(part)
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		if !strings.Contains(part, `results="true"`) {
			return ""
		}
		for _, seg := range strings.Split(part, ";") {
			seg = strings.TrimSpace(seg)
			if strings.HasPrefix(seg, "cursor=") {
				v := strings.Trim(strings.TrimPrefix(seg, "cursor="), `"`)
				if v != "" {
					return v
				}
			}
		}
	}
	return ""
}

// CulpritFileFunction splits a Sentry "culprit" string (typically
// "module.func_name" or "path/to/file.py in func_name") into a best-effort
// file path and function name. Sentry doesn't guarantee a single culprit
// format across SDKs, so this is deliberately lenient: it never errors, it
// just returns what it can parse.
func CulpritFileFunction(culprit string) (file, function string) {
	culprit = strings.TrimSpace(culprit)
	if culprit == "" {
		return "", ""
	}
	if idx := strings.Index(culprit, " in "); idx >= 0 {
		return culprit[:idx], culprit[idx+4:]
	}
	if idx := strings.LastIndex(culprit, "."); idx >= 0 && idx < len(culprit)-1 {
		return culprit[:idx], culprit[idx+1:]
	}
	return culprit, ""
}
