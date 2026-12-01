package bitbucket

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/livereview/network/providers/ratelimit"
)

// NewHTTPClient returns a client that keeps to the provider's rate limits (see
// network/providers/ratelimit). timeout bounds each attempt; zero means none.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return ratelimit.NewClient(clientOptions(timeout))
}

func clientOptions(timeout time.Duration) ratelimit.Options {
	return ratelimit.Options{Provider: "bitbucket", AttemptTimeout: timeout}
}

func NewRequestWithContext(ctx context.Context, method, requestURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, requestURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	return req, nil
}

// Do executes the request. Callers must close resp.Body when err is nil.
func Do(client *http.Client, req *http.Request) (*http.Response, error) {
	if client == nil {
		return nil, fmt.Errorf("http client is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("http request is nil")
	}
	return client.Do(req)
}

// PostCommentAPI handles the exact HTTP execution and authorization for posting Bitbucket comments.
func PostCommentAPI(ctx context.Context, client *http.Client, apiURL, email, token string, payload []byte) (*http.Response, error) {
	importBytes := bytes.NewReader(payload)
	req, err := NewRequestWithContext(ctx, "POST", apiURL, importBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.SetBasicAuth(email, token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	return Do(client, req)
}

// FetchUserProfile fetches the authenticated user's profile from Bitbucket.
// Callers must close resp.Body when err is nil.
func FetchUserProfile(ctx context.Context, client *http.Client, baseURL, email, token string) (*http.Response, error) {
	if baseURL == "" {
		baseURL = "https://api.bitbucket.org"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	apiURL := fmt.Sprintf("%s/2.0/user", baseURL)

	req, err := NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create user profile request: %w", err)
	}
	req.SetBasicAuth(email, token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LiveReview/1.0")
	return Do(client, req)
}

// FetchUserWorkspacesPage executes the HTTP GET request to fetch a page of accessible workspaces.
// Callers must close resp.Body when err is nil.
func FetchUserWorkspacesPage(ctx context.Context, client *http.Client, nextURL, email, token string) (*http.Response, error) {
	req, err := NewRequestWithContext(ctx, "GET", nextURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create workspaces request: %w", err)
	}

	req.SetBasicAuth(email, token)
	req.Header.Add("Accept", "application/json")
	req.Header.Add("User-Agent", "LiveReview/1.0")

	return Do(client, req)
}

// FetchWorkspaceRepositoriesPage executes the HTTP GET request to fetch a page of repositories for a workspace.
// Callers must close resp.Body when err is nil.
func FetchWorkspaceRepositoriesPage(ctx context.Context, client *http.Client, nextURL, email, token string) (*http.Response, error) {
	req, err := NewRequestWithContext(ctx, "GET", nextURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create repositories request: %w", err)
	}

	req.SetBasicAuth(email, token)
	req.Header.Add("Accept", "application/json")
	req.Header.Add("User-Agent", "LiveReview/1.0")

	return Do(client, req)
}

// FetchAPIPage GETs one page of a Bitbucket Cloud API listing with email + API token basic auth. Callers must
// close resp.Body when err is nil.
func FetchAPIPage(ctx context.Context, client *http.Client, requestURL, email, token string) (*http.Response, error) {
	req, err := NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(email, token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LiveReview/1.0")
	return Do(client, req)
}
