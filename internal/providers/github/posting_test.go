package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/livereview/internal/providers"
	"github.com/livereview/pkg/models"
)

// toServer sends every request (the provider calls api.github.com directly) to a test server.
type toServer struct{ target *url.URL }

func (t toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = t.target.Scheme, t.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestPostCommentsFetchesHeadOnceAndPostsEachComment(t *testing.T) {
	var prFetches, posts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/7"):
			atomic.AddInt32(&prFetches, 1)
			fmt.Fprint(w, `{"head":{"sha":"abc"}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls/7/comments"):
			n := atomic.AddInt32(&posts, 1)
			if n == 2 {
				// A secondary rate limit that outlasted the retries: reported, and posting stops.
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)

	p := NewGitHubProvider("test-token")
	p.httpClient = &http.Client{Transport: toServer{target}}
	p.clientOnce.Do(func() {})

	comments := []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Content: "one"},
		{FilePath: "a.go", Line: 2, Content: "two"},
		{FilePath: "a.go", Line: 3, Content: "three"},
	}
	err := p.PostComments(context.Background(), "o/r/7", comments)
	var perr *providers.CommentPostError
	// The rate limit on comment 2 stops the run: comment 3 isn't sent into the same limit.
	if !errors.As(err, &perr) || perr.Posted != 1 || perr.Failed != 2 {
		t.Fatalf("err %v, want 1 posted and 2 failed", err)
	}
	if !strings.Contains(err.Error(), "rate limit") || strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("a rate-limit 403 must be reported as a rate limit, got %v", err)
	}
	if prFetches != 1 || posts != 2 {
		t.Fatalf("prFetches=%d posts=%d, want 1 PR fetch and no posts after the rate limit", prFetches, posts)
	}
}

func TestLineOutsideDiffIsPostedAsPRComment(t *testing.T) {
	var issueBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/7"):
			fmt.Fprint(w, `{"head":{"sha":"abc"}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls/7/comments"):
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"Validation Failed"}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues/7/comments"):
			var body struct{ Body string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			issueBody = body.Body
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)

	p := NewGitHubProvider("test-token")
	p.httpClient = &http.Client{Transport: toServer{target}}
	p.clientOnce.Do(func() {})
	if err := p.PostComment(context.Background(), "o/r/7", &models.ReviewComment{FilePath: "a.go", Line: 99, Content: "finding"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(issueBody, "a.go:99") || !strings.Contains(issueBody, "finding") {
		t.Fatalf("PR comment body %q, want the finding with its file and line", issueBody)
	}
}

func TestRateLimitedPRFetchIsNotAPermissionError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)

	p := NewGitHubProvider("test-token")
	p.httpClient = &http.Client{Transport: toServer{target}}
	p.clientOnce.Do(func() {})
	err := p.PostComments(context.Background(), "o/r/7", []*models.ReviewComment{
		{FilePath: "a.go", Line: 1, Content: "one"},
		{FilePath: "a.go", Line: 2, Content: "two"},
	})
	if err == nil || !strings.Contains(err.Error(), "rate limit") || strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("err %v, want a rate-limit error", err)
	}
	var perr *providers.CommentPostError
	if !errors.As(err, &perr) || perr.Posted != 0 || perr.Failed != 2 {
		t.Fatalf("err %v, want posting to stop after the first rate limit with both counted failed", err)
	}
}
