package bitbucket

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/prsync"
	networkbitbucket "github.com/livereview/network/providers/bitbucket"
	"github.com/livereview/network/providers/ratelimit"
)

// bitbucketAPIHost is the only host the listing sends credentials to (bitbucketAPIBase is in pr_description.go).
const bitbucketAPIHost = "api.bitbucket.org"

type bitbucketRepositoryListItem struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	FullName    string `json:"full_name"`
	IsPrivate   bool   `json:"is_private"`
	Description string `json:"description"`
	Mainbranch  *struct {
		Name string `json:"name"`
	} `json:"mainbranch"`
	Links struct {
		HTML struct {
			Href string `json:"href"`
		} `json:"html"`
		Clone []struct {
			Name string `json:"name"`
			Href string `json:"href"`
		} `json:"clone"`
	} `json:"links"`
}

type bitbucketListResponse[T any] struct {
	Values []T    `json:"values"`
	Next   string `json:"next"`
}

// repoListCursor is where a repository listing is between calls: the workspaces found on the first call, which
// one is being listed, and the "next" link inside it. It is passed around as opaque base64 JSON.
type repoListCursor struct {
	Workspaces []string `json:"w"`
	Index      int      `json:"i"`
	Next       string   `json:"n,omitempty"`
}

// ListRepositories fetches one page of the repositories the account is a member of, across all its workspaces
// (GET /2.0/user/workspaces once, then GET /2.0/repositories/{workspace}?role=member per workspace - the same
// endpoints DiscoverProjectsBitbucket uses for webhooks). Only Bitbucket Cloud is supported.
// ProviderRepoID is the repository uuid (with braces), the same value the pull request webhooks carry.
//
// A workspace that refuses the listing (403/404) is logged and skipped so one workspace can't block the others;
// a bad token (401), rate limiting (429) and other errors stop the listing.
func ListRepositories(ctx context.Context, baseURL, email, apiToken, cursor string) (*providers.RepositoryPage, error) {
	if err := requireBitbucketCloud(baseURL); err != nil {
		return nil, err
	}
	if strings.TrimSpace(email) == "" {
		return nil, fmt.Errorf("bitbucket connector is missing the account email")
	}

	state, err := decodeRepoListCursor(cursor)
	if err != nil {
		return nil, err
	}
	if cursor == "" {
		state.Workspaces, err = listWorkspaceSlugs(ctx, email, apiToken)
		if err != nil {
			return nil, err
		}
	}

	for state.Index < len(state.Workspaces) {
		requestURL := state.Next
		if requestURL == "" {
			params := url.Values{}
			params.Set("role", "member")
			params.Set("pagelen", "100")
			requestURL = fmt.Sprintf("%s/repositories/%s?%s", bitbucketAPIBase, url.PathEscape(state.Workspaces[state.Index]), params.Encode())
		}

		var out bitbucketListResponse[bitbucketRepositoryListItem]
		// nosemgrep: trailofbits.go.invalid-usage-of-modified-variable.invalid-usage-of-modified-variable -- resp is nil-checked below before any field access.
		resp, err := getJSON(ctx, requestURL, email, apiToken, &out)
		if err != nil {
			var authErr *providers.AuthError
			skippable := resp != nil && (resp.StatusCode == http.StatusNotFound ||
				(resp.StatusCode == http.StatusForbidden && errors.As(err, &authErr)))
			if !skippable {
				return nil, err
			}
			log.Printf("[WARN] bitbucket: skipping workspace %s: %v", state.Workspaces[state.Index], err)
			state.Index, state.Next = state.Index+1, ""
			continue
		}

		if out.Next != "" {
			state.Next = out.Next
		} else {
			state.Index, state.Next = state.Index+1, ""
		}
		page := &providers.RepositoryPage{}
		if state.Index < len(state.Workspaces) {
			page.NextCursor = encodeRepoListCursor(state)
		}
		for _, item := range out.Values {
			page.Repositories = append(page.Repositories, item.summary())
		}
		return page, nil
	}
	return &providers.RepositoryPage{}, nil
}

func (item bitbucketRepositoryListItem) summary() prsync.RepositorySummary {
	s := prsync.RepositorySummary{
		ProviderRepoID: item.UUID,
		FullName:       item.FullName,
		Name:           item.Name,
		WebURL:         item.Links.HTML.Href,
		IsPrivate:      item.IsPrivate,
		Description:    item.Description,
	}
	if item.Mainbranch != nil {
		s.DefaultBranch = item.Mainbranch.Name
	}
	for _, c := range item.Links.Clone {
		switch c.Name {
		case "https":
			s.CloneURL = stripUserInfo(c.Href)
		case "ssh":
			s.SSHURL = c.Href
		}
	}
	return s
}

// listWorkspaceSlugs lists every workspace the account can access (GET /2.0/user/workspaces).
func listWorkspaceSlugs(ctx context.Context, email, apiToken string) ([]string, error) {
	var slugs []string
	nextURL := bitbucketAPIBase + "/user/workspaces?pagelen=100"
	for nextURL != "" {
		var out bitbucketListResponse[BitbucketWorkspaceBasic]
		if _, err := getJSON(ctx, nextURL, email, apiToken, &out); err != nil {
			return nil, fmt.Errorf("failed to list workspaces: %w", err)
		}
		for _, ws := range out.Values {
			slug := ws.Slug
			if slug == "" && ws.Workspace != nil {
				slug = ws.Workspace.Slug
			}
			if slug != "" {
				slugs = append(slugs, slug)
			}
		}
		nextURL = out.Next
	}
	return slugs, nil
}

// getJSON GETs requestURL with the account's credentials and decodes a 2xx JSON body into out. It refuses any
// URL that isn't https://api.bitbucket.org, so a "next" link can never send the credentials elsewhere. The
// response is returned for its status; its body is already closed.
func getJSON(ctx context.Context, requestURL, email, apiToken string, out interface{}) (*http.Response, error) {
	u, err := url.Parse(requestURL)
	if err != nil || u.Scheme != "https" || u.Host != bitbucketAPIHost {
		return nil, fmt.Errorf("refusing to call non-Bitbucket API URL %q", redactURL(requestURL))
	}
	client := networkbitbucket.NewHTTPClient(30 * time.Second)
	// Rate limits come back as RateLimitedError so the sync job reschedules instead of waiting here.
	resp, err := networkbitbucket.FetchAPIPage(ratelimit.WithoutRetry(ctx), client, requestURL, email, apiToken)
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()
	if err := providers.CheckListResponse("bitbucket", resp); err != nil {
		return resp, err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return resp, fmt.Errorf("failed to decode Bitbucket response: %w", err)
	}
	return resp, nil
}

func requireBitbucketCloud(baseURL string) error {
	b := strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	if b != "" && b != "https://bitbucket.org" && b != "https://api.bitbucket.org" {
		return fmt.Errorf("only Bitbucket Cloud is supported (not Bitbucket Server/Data Center)")
	}
	return nil
}

func encodeRepoListCursor(c repoListCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeRepoListCursor(cursor string) (repoListCursor, error) {
	var c repoListCursor
	if cursor == "" {
		return c, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		return c, fmt.Errorf("invalid Bitbucket repository cursor: %w", err)
	}
	return c, nil
}

// stripUserInfo drops "user@" from a clone URL so the stored URL doesn't name whoever created the token.
func stripUserInfo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.User = nil
	return u.String()
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparseable)"
	}
	u.User = nil
	u.RawQuery = ""
	return u.String()
}
