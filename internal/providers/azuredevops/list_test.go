package azuredevops

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/livereview/internal/providers"
)

func TestAzureListRepositories(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hexmos/_apis/git/repositories" || r.URL.Query().Get("api-version") != "7.1" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != "" || pass != "pat1" {
			t.Fatalf("want PAT basic auth")
		}
		fmt.Fprint(w, `{"value":[
			{"id":"guid-1","name":"lrtest","defaultBranch":"refs/heads/main","remoteUrl":"https://hexmos@dev.azure.com/hexmos/Hexers/_git/lrtest",
			 "sshUrl":"git@ssh.dev.azure.com:v3/hexmos/Hexers/lrtest","project":{"name":"Hexers","visibility":"private"}},
			{"id":"guid-2","name":"old","isDisabled":true,"project":{"name":"Hexers"}},
			{"id":"guid-3","name":"pub","project":{"name":"Open","visibility":"public"}}]}`)
	}))
	defer srv.Close()

	page, err := ListRepositories(context.Background(), srv.URL+"/hexmos/", `{"pat":"pat1"}`, "")
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	if page.NextCursor != "" || len(page.Repositories) != 2 {
		t.Fatalf("want 2 enabled repos and no cursor, got %d, %q", len(page.Repositories), page.NextCursor)
	}
	r := page.Repositories[0]
	if r.ProviderRepoID != "guid-1" || r.FullName != "Hexers/lrtest" || r.DefaultBranch != "main" || !r.IsPrivate ||
		r.WebURL != "https://dev.azure.com/hexmos/Hexers/_git/lrtest" {
		t.Fatalf("repo mapped wrong: %+v", r)
	}
	if page.Repositories[1].IsPrivate {
		t.Fatal("a repo in a public project should not be private")
	}
}

func TestAzureListPullRequests_FullListingPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/hexmos/_apis/git/repositories/guid-1/pullrequests" || q.Get("searchCriteria.status") != "all" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		if q.Get("$skip") == "0" {
			items := make([]string, prPageSize)
			for i := range items {
				items[i] = fmt.Sprintf(`{"pullRequestId":%d,"status":"active"}`, 1000-i)
			}
			fmt.Fprintf(w, `{"value":[%s]}`, strings.Join(items, ","))
			return
		}
		if q.Get("$skip") != "100" {
			t.Fatalf("unexpected skip %s", q.Get("$skip"))
		}
		fmt.Fprint(w, `{"value":[
			{"pullRequestId":7,"title":"t","status":"completed","sourceRefName":"refs/heads/feat","targetRefName":"refs/heads/main",
			 "createdBy":{"id":"u1","displayName":"Ann","uniqueName":"ann@x.com","imageUrl":"https://i"},
			 "creationDate":"2026-01-01T00:00:00Z","closedDate":"2026-01-05T10:00:00.1234567Z",
			 "repository":{"id":"guid-1","name":"lr test","url":"https://x","project":{"name":"Hexers"}}},
			{"pullRequestId":6,"status":"abandoned","creationDate":"2026-01-01T00:00:00Z"}]}`)
	}))
	defer srv.Close()

	first, err := ListPullRequests(context.Background(), srv.URL+"/hexmos", "pat", "guid-1", providers.PRListStateAll, time.Time{}, "")
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if first.NextCursor != "s:100" || len(first.PullRequests) != prPageSize {
		t.Fatalf("page 1: cursor %q, %d PRs", first.NextCursor, len(first.PullRequests))
	}
	second, err := ListPullRequests(context.Background(), srv.URL+"/hexmos", "pat", "guid-1", providers.PRListStateAll, time.Time{}, first.NextCursor)
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if second.NextCursor != "" || len(second.PullRequests) != 2 {
		t.Fatalf("page 2: cursor %q, %d PRs", second.NextCursor, len(second.PullRequests))
	}
	pr := second.PullRequests[0]
	if pr.ProviderPRID != "7" || pr.Number != 7 || pr.State != "merged" || pr.AuthorUsername != "ann@x.com" ||
		pr.SourceBranch != "feat" || pr.TargetBranch != "main" ||
		pr.WebURL != srv.URL+"/hexmos/Hexers/_git/lr%20test/pullrequest/7" ||
		pr.ProviderUpdatedAt.Day() != 5 {
		t.Fatalf("PR mapped wrong: %+v", pr)
	}
	if second.PullRequests[1].State != "closed" {
		t.Fatalf("abandoned should be closed, got %s", second.PullRequests[1].State)
	}
}

func TestAzureListPullRequests_ReadsTruncatedDescriptionInFull(t *testing.T) {
	cut, full := strings.Repeat("a", 400), strings.Repeat("a", 900)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hexmos/_apis/git/repositories/guid-1/pullrequests":
			fmt.Fprintf(w, `{"value":[{"pullRequestId":7,"status":"active","description":%q},{"pullRequestId":6,"status":"active","description":"short"}]}`, cut)
		case "/hexmos/_apis/git/repositories/guid-1/pullrequests/7":
			fmt.Fprintf(w, `{"pullRequestId":7,"description":%q}`, full)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	page, err := ListPullRequests(context.Background(), srv.URL+"/hexmos", "pat", "guid-1", providers.PRListStateAll, time.Time{}, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.PullRequests[0].Description != full || page.PullRequests[1].Description != "short" {
		t.Fatalf("descriptions: %d chars, %q", len(page.PullRequests[0].Description), page.PullRequests[1].Description)
	}
}

func TestAzureListPullRequests_IncrementalPhases(t *testing.T) {
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		seen = append(seen, q.Get("searchCriteria.status")+"/"+q.Get("searchCriteria.queryTimeRangeType"))
		switch q.Get("searchCriteria.status") {
		case "active":
			fmt.Fprint(w, `{"value":[{"pullRequestId":2,"status":"active"}]}`)
		case "all":
			if q.Get("searchCriteria.minTime") != "2026-11-01T00:00:00Z" {
				t.Fatalf("want minTime of the last sync, got %q", q.Get("searchCriteria.minTime"))
			}
			fmt.Fprint(w, `{"value":[{"pullRequestId":1,"status":"completed"},{"pullRequestId":3,"status":"active"}]}`)
		}
	}))
	defer srv.Close()

	var ids []string
	cursor := ""
	for i := 0; i < 5; i++ {
		page, err := ListPullRequests(context.Background(), srv.URL+"/org", "pat", "guid-1", providers.PRListStateAll, since, cursor)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		for _, pr := range page.PullRequests {
			ids = append(ids, pr.ProviderPRID)
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	if strings.Join(seen, ",") != "active/,all/closed" || strings.Join(ids, ",") != "2,1" {
		t.Fatalf("calls %v, ids %v", seen, ids)
	}
}

func TestAzureList_BadTokenSignInPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNonAuthoritativeInfo)
		fmt.Fprint(w, `<html>sign in</html>`)
	}))
	defer srv.Close()
	_, err := ListRepositories(context.Background(), srv.URL+"/org", "bad", "")
	if !providers.IsAuthError(err, "azuredevops") {
		t.Fatalf("want auth error for 203, got %v", err)
	}
}
