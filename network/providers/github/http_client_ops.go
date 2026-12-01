package github

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/livereview/network/providers/ratelimit"
)

// NewHTTPClient returns a client that keeps to the provider's rate limits (see
// network/providers/ratelimit). timeout bounds each attempt; zero means none.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return ratelimit.NewClient(clientOptions(timeout))
}

func clientOptions(timeout time.Duration) ratelimit.Options {
	return ratelimit.Options{Provider: "github", AttemptTimeout: timeout, MinWriteInterval: time.Second, GitHubSemantics: true, DefaultWait: time.Minute}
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
