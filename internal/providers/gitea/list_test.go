package gitea

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/livereview/internal/providers"
)

func TestGiteaListRepositories_PagesByLinkHeader(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user/repos" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "token pat123" {
			t.Fatalf("unexpected auth header %q", got)
		}
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", fmt.Sprintf(`<%s/api/v1/user/repos?page=2&limit=50>; rel="next"`, srv.URL))
			fmt.Fprint(w, `[{"id":7,"name":"r1","full_name":"acme/r1","html_url":"https://g/acme/r1","clone_url":"https://g/acme/r1.git",
				"ssh_url":"git@g:acme/r1.git","default_branch":"main","private":true,"description":"d"}]`)
		case "2":
			w.Header().Set("Link", fmt.Sprintf(`<%s/api/v1/user/repos?page=1&limit=50>; rel="first"`, srv.URL))
			fmt.Fprint(w, `[{"id":8,"name":"r2","owner":{"login":"bob"}}]`)
		default:
			t.Fatalf("unexpected page %q", r.URL.Query().Get("page"))
		}
	}))
	defer srv.Close()

	// A packed token (as the connector form stores it) must be unpacked before use.
	token := `{"pat":"pat123","username":"u","password":"p"}`
	first, err := ListRepositories(context.Background(), srv.URL+"/", token, "")
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if first.NextCursor != "2" || len(first.Repositories) != 1 {
		t.Fatalf("page 1: got cursor %q, %d repos", first.NextCursor, len(first.Repositories))
	}
	r := first.Repositories[0]
	if r.ProviderRepoID != "7" || r.FullName != "acme/r1" || !r.IsPrivate || r.DefaultBranch != "main" {
		t.Fatalf("page 1 repo mapped wrong: %+v", r)
	}
	second, err := ListRepositories(context.Background(), srv.URL, token, first.NextCursor)
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if second.NextCursor != "" || second.Repositories[0].FullName != "bob/r2" {
		t.Fatalf("page 2: got cursor %q, repo %+v", second.NextCursor, second.Repositories[0])
	}
}

func TestGiteaListPullRequests_StatesAndIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/acme/r1/pulls" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("state") != "all" || q.Get("sort") != "recentupdate" {
			t.Fatalf("unexpected query %s", r.URL.RawQuery)
		}
		fmt.Fprint(w, `[
			{"id":101,"number":3,"title":"open","state":"open","merged":false,"html_url":"https://g/acme/r1/pulls/3",
			 "user":{"id":5,"login":"alice","full_name":"Alice A","avatar_url":"https://g/a.png"},
			 "head":{"ref":"feat"},"base":{"ref":"main"},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-02T00:00:00Z"},
			{"id":102,"number":2,"title":"merged","state":"closed","merged":true,"updated_at":"2026-01-01T00:00:00Z"},
			{"id":103,"number":1,"title":"closed","state":"closed","merged":false}
		]`)
	}))
	defer srv.Close()

	page, err := ListPullRequests(context.Background(), srv.URL, "pat", "acme/r1", providers.PRListStateAll, "")
	if err != nil {
		t.Fatalf("ListPullRequests: %v", err)
	}
	if page.NextCursor != "" || len(page.PullRequests) != 3 {
		t.Fatalf("got cursor %q, %d PRs", page.NextCursor, len(page.PullRequests))
	}
	want := []string{"open", "merged", "closed"}
	for i, pr := range page.PullRequests {
		if pr.State != want[i] {
			t.Errorf("PR %d: state %q, want %q", i, pr.State, want[i])
		}
	}
	pr := page.PullRequests[0]
	if pr.ProviderPRID != "101" || pr.Number != 3 || pr.AuthorUsername != "alice" || pr.AuthorName != "Alice A" ||
		pr.SourceBranch != "feat" || pr.TargetBranch != "main" || pr.ProviderUpdatedAt.IsZero() {
		t.Fatalf("PR mapped wrong: %+v", pr)
	}
}

func TestGiteaListPullRequests_Errors(t *testing.T) {
	status := http.StatusNotFound
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "7")
		}
		w.WriteHeader(status)
		fmt.Fprint(w, `{"message":"x"}`)
	}))
	defer srv.Close()

	// Pull requests turned off: an empty page, not an error.
	page, err := ListPullRequests(context.Background(), srv.URL, "pat", "acme/r1", providers.PRListStateAll, "")
	if err != nil || len(page.PullRequests) != 0 || page.NextCursor != "" {
		t.Fatalf("404: got %+v, %v", page, err)
	}

	status = http.StatusUnauthorized
	_, err = ListPullRequests(context.Background(), srv.URL, "pat", "acme/r1", providers.PRListStateAll, "")
	var authErr *providers.AuthError
	if !errors.As(err, &authErr) || !providers.IsAuthError(err, "gitea") {
		t.Fatalf("401: want AuthError, got %v", err)
	}

	status = http.StatusTooManyRequests
	_, err = ListRepositories(context.Background(), srv.URL, "pat", "")
	var rl *providers.RateLimitedError
	if !errors.As(err, &rl) || rl.RetryAfter.Seconds() != 7 {
		t.Fatalf("429: want RateLimitedError(7s), got %v", err)
	}

	if _, err := ListPullRequests(context.Background(), srv.URL, "pat", "no-slash", providers.PRListStateAll, ""); err == nil {
		t.Fatal("want an error for a malformed owner/repo")
	}
}
