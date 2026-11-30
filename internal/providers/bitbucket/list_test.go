package bitbucket

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/livereview/internal/providers"
)

type listRoundTrip func(*http.Request) (*http.Response, error)

func (f listRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubBitbucket answers requests to api.bitbucket.org from responder (the code under test only calls that host).
func stubBitbucket(t *testing.T, responder func(*http.Request) (int, string, map[string]string)) {
	t.Helper()
	original := http.DefaultTransport
	http.DefaultTransport = listRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != bitbucketAPIHost {
			t.Fatalf("request to unexpected host %s", r.URL.Host)
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != "me@x.com" || pass != "tok" {
			t.Fatalf("missing or wrong basic auth")
		}
		status, body, headers := responder(r)
		resp := &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewBufferString(body)), Header: make(http.Header), Request: r}
		for k, v := range headers {
			resp.Header.Set(k, v)
		}
		return resp, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })
}

func TestBitbucketListRepositories_AcrossWorkspaces(t *testing.T) {
	stubBitbucket(t, func(r *http.Request) (int, string, map[string]string) {
		switch {
		case r.URL.Path == "/2.0/user/workspaces":
			return 200, `{"values":[{"workspace":{"slug":"ws1"}},{"slug":"ws2"},{"slug":"locked"}]}`, nil
		case r.URL.Path == "/2.0/repositories/ws1" && r.URL.Query().Get("page") == "":
			if r.URL.Query().Get("role") != "member" {
				t.Fatalf("want role=member, got %s", r.URL.RawQuery)
			}
			return 200, `{"values":[{"uuid":"{aaa}","name":"Repo A","full_name":"ws1/repo-a","is_private":true,
				"mainbranch":{"name":"main"},"links":{"html":{"href":"https://bitbucket.org/ws1/repo-a"},
				"clone":[{"name":"https","href":"https://me@bitbucket.org/ws1/repo-a.git"},{"name":"ssh","href":"git@bitbucket.org:ws1/repo-a.git"}]}}],
				"next":"https://api.bitbucket.org/2.0/repositories/ws1?page=2"}`, nil
		case r.URL.Path == "/2.0/repositories/ws1":
			return 200, `{"values":[{"uuid":"{bbb}","full_name":"ws1/repo-b"}]}`, nil
		case r.URL.Path == "/2.0/repositories/ws2":
			return 200, `{"values":[{"uuid":"{ccc}","full_name":"ws2/repo-c"}]}`, nil
		case r.URL.Path == "/2.0/repositories/locked":
			return 403, `{"error":{"message":"no access"}}`, nil
		}
		t.Fatalf("unexpected request %s", r.URL)
		return 0, "", nil
	})

	var got []string
	cursor := ""
	for i := 0; i < 10; i++ {
		page, err := ListRepositories(context.Background(), "https://bitbucket.org", "me@x.com", "tok", cursor)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		for _, r := range page.Repositories {
			got = append(got, r.ProviderRepoID+"="+r.FullName)
			if r.ProviderRepoID == "{aaa}" && (r.CloneURL != "https://bitbucket.org/ws1/repo-a.git" || r.DefaultBranch != "main" || !r.IsPrivate) {
				t.Fatalf("repo A mapped wrong: %+v", r)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	want := "{aaa}=ws1/repo-a,{bbb}=ws1/repo-b,{ccc}=ws2/repo-c"
	if strings.Join(got, ",") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}

func TestBitbucketListRepositories_RefusesForeignNextLink(t *testing.T) {
	stubBitbucket(t, func(r *http.Request) (int, string, map[string]string) {
		if r.URL.Path == "/2.0/user/workspaces" {
			return 200, `{"values":[{"slug":"ws1"}]}`, nil
		}
		return 200, `{"values":[],"next":"https://evil.example.com/steal"}`, nil
	})
	page, err := ListRepositories(context.Background(), "", "me@x.com", "tok", "")
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if _, err := ListRepositories(context.Background(), "", "me@x.com", "tok", page.NextCursor); err == nil ||
		!strings.Contains(err.Error(), "refusing") {
		t.Fatalf("want a refusal for a non-Bitbucket next link, got %v", err)
	}
}

func TestBitbucketListRepositories_RejectsDataCenter(t *testing.T) {
	if _, err := ListRepositories(context.Background(), "https://bitbucket.corp.example.com", "me@x.com", "tok", ""); err == nil {
		t.Fatal("want an error for a non-Cloud Bitbucket URL")
	}
}

func TestBitbucketListPullRequests_AllStates(t *testing.T) {
	stubBitbucket(t, func(r *http.Request) (int, string, map[string]string) {
		if r.URL.Path != "/2.0/repositories/ws1/repo-a/pullrequests" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if strings.Join(q["state"], ",") != "OPEN,MERGED,DECLINED,SUPERSEDED" || q.Get("sort") != "-updated_on" || q.Get("pagelen") != "50" {
			t.Fatalf("unexpected query %s", r.URL.RawQuery)
		}
		return 200, `{"values":[
			{"id":4,"title":"open","state":"OPEN","author":{"account_id":"acc1","nickname":"ali","display_name":"Ali K",
			 "links":{"avatar":{"href":"https://a/png"}}},"source":{"branch":{"name":"feat"}},"destination":{"branch":{"name":"main"}},
			 "links":{"html":{"href":"https://bitbucket.org/ws1/repo-a/pull-requests/4"}},
			 "created_on":"2026-01-01T00:00:00.123456+00:00","updated_on":"2026-01-02T00:00:00.5+00:00"},
			{"id":3,"state":"MERGED"},{"id":2,"state":"DECLINED"},{"id":1,"state":"SUPERSEDED"}],
			"next":"https://api.bitbucket.org/2.0/repositories/ws1/repo-a/pullrequests?page=2"}`, nil
	})

	page, err := ListPullRequests(context.Background(), "https://bitbucket.org/", "me@x.com", "tok", "ws1/repo-a", providers.PRListStateAll, "")
	if err != nil {
		t.Fatalf("ListPullRequests: %v", err)
	}
	if !strings.Contains(page.NextCursor, "page=2") {
		t.Fatalf("want next link as cursor, got %q", page.NextCursor)
	}
	states := []string{}
	for _, pr := range page.PullRequests {
		states = append(states, pr.State)
	}
	if strings.Join(states, ",") != "open,merged,closed,closed" {
		t.Fatalf("states %v", states)
	}
	pr := page.PullRequests[0]
	if pr.ProviderPRID != "4" || pr.Number != 4 || pr.AuthorUsername != "ali" || pr.AuthorID != "acc1" ||
		pr.SourceBranch != "feat" || pr.TargetBranch != "main" || pr.ProviderUpdatedAt.IsZero() || pr.ProviderCreatedAt.IsZero() {
		t.Fatalf("PR mapped wrong: %+v", pr)
	}
}

func TestBitbucketListPullRequests_RateLimitAndAuth(t *testing.T) {
	status := http.StatusTooManyRequests
	stubBitbucket(t, func(r *http.Request) (int, string, map[string]string) {
		return status, `{"error":{"message":"x"}}`, map[string]string{"Retry-After": "30"}
	})
	_, err := ListPullRequests(context.Background(), "", "me@x.com", "tok", "ws1/repo-a", providers.PRListStateAll, "")
	var rl *providers.RateLimitedError
	if !errors.As(err, &rl) || rl.RetryAfter.Seconds() != 30 {
		t.Fatalf("429: want RateLimitedError(30s), got %v", err)
	}
	status = http.StatusUnauthorized
	_, err = ListPullRequests(context.Background(), "", "me@x.com", "tok", "ws1/repo-a", providers.PRListStateAll, "")
	if !providers.IsAuthError(err, "bitbucket") {
		t.Fatalf("401: want auth error, got %v", err)
	}
}
