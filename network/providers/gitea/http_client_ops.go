package gitea

import (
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
	return ratelimit.Options{Provider: "gitea", AttemptTimeout: timeout}
}

// NewHTTPClientWithJar is NewHTTPClient with a cookie jar (web-session posting).
func NewHTTPClientWithJar(timeout time.Duration, jar http.CookieJar) *http.Client {
	client := ratelimit.NewClient(clientOptions(timeout))
	client.Jar = jar
	return client
}

func NewRequest(method, requestURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, requestURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	return req, nil
}

func NewRequestWithContext(ctx context.Context, method, requestURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, requestURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	return req, nil
}

func Do(client *http.Client, req *http.Request) (*http.Response, error) {
	if client == nil {
		return nil, fmt.Errorf("http client is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("http request is nil")
	}
	return client.Do(req)
}

func FetchPatchContent(ctx context.Context, client *http.Client, patchURL string, token string) (string, error) {
	patchURL = strings.TrimSpace(patchURL)
	if patchURL == "" {
		return "", fmt.Errorf("patch URL is empty")
	}

	req, err := NewRequestWithContext(ctx, http.MethodGet, patchURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/plain")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", fmt.Sprintf("token %s", strings.TrimSpace(token)))
	}

	resp, err := Do(client, req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read patch response: %w", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("patch request failed with status %d: %s", resp.StatusCode, string(body))
	}

	return string(body), nil
}

// FetchAPIPage GETs one page of a Gitea API listing with a personal access token. Callers must close resp.Body
// when err is nil.
func FetchAPIPage(ctx context.Context, client *http.Client, requestURL, token string) (*http.Response, error) {
	req, err := NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+strings.TrimSpace(token))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LiveReview/1.0")
	return Do(client, req)
}
