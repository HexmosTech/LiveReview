package github

import (
	"context"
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
				// A secondary rate limit that outlasted the retries: reported, and the rest still post.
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
	if !errors.As(err, &perr) || perr.Posted != 2 || perr.Failed != 1 {
		t.Fatalf("err %v, want 2 posted and 1 failed", err)
	}
	if !strings.Contains(err.Error(), "rate limit") || strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("a rate-limit 403 must be reported as a rate limit, got %v", err)
	}
	if prFetches != 1 || posts != 3 {
		t.Fatalf("prFetches=%d posts=%d, want 1 PR fetch and one post per comment", prFetches, posts)
	}
}
