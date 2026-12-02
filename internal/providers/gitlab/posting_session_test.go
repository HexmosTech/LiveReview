package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/livereview/internal/providers"
	"github.com/livereview/pkg/models"
)

// Lince's first review failed because each of its 25 inline comments re-fetched the whole MR diff and the MR versions
// before posting, which ran a GitLab.com Free account into its 100 requests/min limit. These tests pin the fix.

type gitlabFake struct {
	changes, versions, posts int32
	failPostAfter            int32 // answer 429 to discussion posts after this many (0 = never)
}

func (f *gitlabFake) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/changes"):
		atomic.AddInt32(&f.changes, 1)
		fmt.Fprint(w, `{"changes":[{"old_path":"a.go","new_path":"a.go","diff":"@@ -0,0 +1,30 @@\n`+strings.Repeat(`+x\n`, 30)+`"}]}`)
	case strings.HasSuffix(r.URL.Path, "/versions"):
		atomic.AddInt32(&f.versions, 1)
		fmt.Fprint(w, `[{"id":1,"head_commit_sha":"h","base_commit_sha":"b","start_commit_sha":"s"}]`)
	case strings.HasSuffix(r.URL.Path, "/discussions") && r.Method == http.MethodPost:
		n := atomic.AddInt32(&f.posts, 1)
		if f.failPostAfter > 0 && n > f.failPostAfter {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"message":"Retry later"}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"id":"d"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newFakeGitLab(t *testing.T, f *gitlabFake) *GitLabProvider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	p, err := New(GitLabConfig{URL: srv.URL, Token: "glpat-test"})
	if err != nil {
		t.Fatal(err)
	}
	p.projectID = "group/project"
	// No write pacing or retry waits in unit tests: they are the transport's job and tested there.
	p.httpClient.client = &http.Client{}
	return p
}

func comments(n int) []*models.ReviewComment {
	out := make([]*models.ReviewComment, n)
	for i := range out {
		out[i] = &models.ReviewComment{FilePath: "a.go", Line: i + 1, Content: "finding"}
	}
	return out
}

func TestPostCommentsFetchesMRDataOnce(t *testing.T) {
	f := &gitlabFake{}
	p := newFakeGitLab(t, f)
	if err := p.PostComments(context.Background(), "8", comments(25)); err != nil {
		t.Fatal(err)
	}
	if f.changes != 1 || f.versions != 1 || f.posts != 25 {
		t.Fatalf("changes=%d versions=%d posts=%d, want 1, 1, 25", f.changes, f.versions, f.posts)
	}
	// The cache lives only for the run: a later single post fetches fresh data.
	if err := p.PostComment(context.Background(), "8", comments(1)[0]); err != nil {
		t.Fatal(err)
	}
	if f.changes != 2 || f.versions != 2 {
		t.Fatalf("after the run: changes=%d versions=%d, want fresh fetches", f.changes, f.versions)
	}
}

func TestPostCommentsStopsAtRateLimit(t *testing.T) {
	f := &gitlabFake{failPostAfter: 21}
	p := newFakeGitLab(t, f)
	err := p.PostComments(context.Background(), "8", comments(25))
	var perr *providers.CommentPostError
	if !errors.As(err, &perr) || perr.Posted != 21 || perr.Failed != 4 {
		t.Fatalf("err %v, want 21 posted and 4 failed", err)
	}
	// The 429 on comment 22 ends the run: no form/discussion/general-comment fallbacks for it, and comments 23-25
	// aren't sent into the same limit.
	if f.posts != 22 {
		t.Fatalf("posts=%d, want 22 (21 posted + the rate-limited one)", f.posts)
	}
}

func TestPostCommentsHonoursContext(t *testing.T) {
	f := &gitlabFake{}
	p := newFakeGitLab(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := p.PostComments(ctx, "8", comments(3))
	var perr *providers.CommentPostError
	if !errors.As(err, &perr) || perr.Posted != 0 || f.posts != 0 {
		t.Fatalf("err %v posts %d, want nothing sent with a cancelled context", err, f.posts)
	}
	// The cancelled context must not stick to the client afterwards.
	if err := p.PostComment(context.Background(), "8", comments(1)[0]); err != nil {
		t.Fatalf("later call failed: %v", err)
	}
}
