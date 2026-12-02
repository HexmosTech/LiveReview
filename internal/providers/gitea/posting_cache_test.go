package gitea

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/livereview/pkg/models"
)

func TestPullRequestForPostingFetchesOncePerRun(t *testing.T) {
	var fetches int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&fetches, 1)
		fmt.Fprint(w, `{"head":{"sha":"abc"}}`)
	}))
	defer srv.Close()

	p := &Provider{baseURL: srv.URL, token: "t", httpClient: &http.Client{}}
	ctx := context.Background()

	// Outside a PostComments run every call fetches.
	for i := 0; i < 2; i++ {
		if _, err := p.pullRequestForPosting(ctx, "o", "r", "1"); err != nil {
			t.Fatal(err)
		}
	}
	// Inside a run the PR is fetched once.
	p.postingPR = &postingPRCache{}
	for i := 0; i < 5; i++ {
		pr, err := p.pullRequestForPosting(ctx, "o", "r", "1")
		if err != nil || pr.Head.SHA != "abc" {
			t.Fatalf("pr %+v err %v", pr, err)
		}
	}
	if fetches != 3 {
		t.Fatalf("fetches=%d, want 2 outside the run + 1 inside", fetches)
	}
}

func TestInlineCommentUsesReviewAPIThenFallsBackToPRComment(t *testing.T) {
	var reviewPosts, issueComments int32
	var lastIssueBody string
	rejectReviews := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/o/r/pulls/1":
			fmt.Fprint(w, `{"head":{"sha":"abc"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/o/r/pulls/1/reviews":
			atomic.AddInt32(&reviewPosts, 1)
			if rejectReviews {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			fmt.Fprint(w, `{"id":1}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/o/r/issues/1/comments":
			atomic.AddInt32(&issueComments, 1)
			var body struct{ Body string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastIssueBody = body.Body
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// A token-only connector (no username/password) gets inline comments through the API.
	p := &Provider{baseURL: srv.URL, token: "t", httpClient: &http.Client{}}
	c := &models.ReviewComment{FilePath: "a.go", Line: 3, Content: "finding"}
	if err := p.PostComment(context.Background(), "o/r/1", c); err != nil {
		t.Fatal(err)
	}
	if reviewPosts != 1 || issueComments != 0 {
		t.Fatalf("reviewPosts=%d issueComments=%d, want the review API only", reviewPosts, issueComments)
	}

	// If Gitea rejects the inline comment, the finding is posted as a PR comment naming the file and line.
	rejectReviews = true
	if err := p.PostComment(context.Background(), "o/r/1", c); err != nil {
		t.Fatal(err)
	}
	if issueComments != 1 || !strings.Contains(lastIssueBody, "a.go:3") {
		t.Fatalf("issueComments=%d body=%q, want a PR comment naming a.go:3", issueComments, lastIssueBody)
	}
}

func TestForbiddenReviewAPITriesSessionLogin(t *testing.T) {
	var sessionPosts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/repos/o/r/pulls/1":
			fmt.Fprint(w, `{"head":{"sha":"abc"}}`)
		case "POST /api/v1/repos/o/r/pulls/1/reviews":
			w.WriteHeader(http.StatusForbidden) // token may not write reviews
		case "GET /user/login":
			fmt.Fprint(w, `<input name="_csrf" value="csrf123">`)
		case "POST /user/login":
			w.Header().Add("Set-Cookie", "gitea_incredible=abc; Path=/")
			w.WriteHeader(http.StatusFound)
		case "POST /o/r/pulls/1/files/reviews/comments":
			atomic.AddInt32(&sessionPosts, 1)
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p, err := NewProvider(Config{BaseURL: srv.URL, Token: `{"pat":"t","username":"u","password":"pw"}`})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.PostComment(context.Background(), "o/r/1", &models.ReviewComment{FilePath: "a.go", Line: 3, Content: "c"}); err != nil {
		t.Fatal(err)
	}
	if sessionPosts != 1 {
		t.Fatalf("sessionPosts=%d, want the bot account's session to post the inline comment", sessionPosts)
	}
}
