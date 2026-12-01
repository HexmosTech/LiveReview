package azuredevops

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/livereview/network/providers/ratelimit"
)

// NewHTTPClient creates an http.Client with the given timeout.
// NewHTTPClient returns a client that keeps to the provider's rate limits (see
// network/providers/ratelimit). timeout bounds each attempt; zero means none.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return ratelimit.NewClient(clientOptions(timeout))
}

func clientOptions(timeout time.Duration) ratelimit.Options {
	return ratelimit.Options{Provider: "azuredevops", AttemptTimeout: timeout}
}

// NewRequestWithContext builds an *http.Request bound to ctx.
func NewRequestWithContext(ctx context.Context, method, requestURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, requestURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	return req, nil
}

// Do executes req using client.
func Do(client *http.Client, req *http.Request) (*http.Response, error) {
	if client == nil {
		return nil, fmt.Errorf("http client is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("http request is nil")
	}
	return client.Do(req)
}

// BasicAuthHeader builds the Azure DevOps PAT auth header value: Basic base64(":"+pat).
func BasicAuthHeader(pat string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(":" + pat))
	return "Basic " + encoded
}

// ApplyPATAuth sets the Authorization and Accept headers for an Azure DevOps PAT request.
func ApplyPATAuth(req *http.Request, pat string) {
	req.Header.Set("Authorization", BasicAuthHeader(pat))
	req.Header.Set("Accept", "application/json")
}

// FetchAPIPage GETs one page of an Azure DevOps API listing with a personal access token. Callers must close
// resp.Body when err is nil.
func FetchAPIPage(ctx context.Context, client *http.Client, requestURL, pat string) (*http.Response, error) {
	req, err := NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	ApplyPATAuth(req, pat)
	req.Header.Set("User-Agent", "LiveReview/1.0")
	return Do(client, req)
}
