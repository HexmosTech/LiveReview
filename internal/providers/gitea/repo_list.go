package gitea

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/prsync"
	networkgitea "github.com/livereview/network/providers/gitea"
	"github.com/livereview/network/providers/ratelimit"
)

// listPageLimit is the page size asked for. Gitea caps it at the server's MAX_RESPONSE_ITEMS (50 by default), so
// paging never relies on getting exactly this many back.
const listPageLimit = 50

// giteaRepositoryListItem mirrors the fields of GET /api/v1/user/repos needed for a repositories row.
type giteaRepositoryListItem struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	CloneURL      string `json:"clone_url"`
	SSHURL        string `json:"ssh_url"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Description   string `json:"description"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// ListRepositories fetches one page of the repositories the token can access (GET /api/v1/user/repos, the same
// endpoint DiscoverProjectsGitea uses for webhooks). cursor is a page number; empty means the first page.
// ProviderRepoID is Gitea's numeric repository id, the same value the pull_request webhook carries.
func ListRepositories(ctx context.Context, baseURL, rawToken, cursor string) (*providers.RepositoryPage, error) {
	apiBase := NormalizeGiteaBaseURL(baseURL)
	if apiBase == "" {
		return nil, fmt.Errorf("base_url is required for Gitea")
	}
	page := pageFromCursor(cursor)
	params := url.Values{}
	params.Set("page", strconv.Itoa(page))
	params.Set("limit", strconv.Itoa(listPageLimit))
	requestURL := fmt.Sprintf("%s/api/v1/user/repos?%s", apiBase, params.Encode())

	var items []giteaRepositoryListItem
	resp, err := getJSON(ctx, requestURL, rawToken, &items)
	if err != nil {
		return nil, err
	}

	result := &providers.RepositoryPage{NextCursor: nextPageCursor(resp, page, len(items))}
	for _, item := range items {
		fullName := item.FullName
		if fullName == "" && item.Owner.Login != "" {
			fullName = item.Owner.Login + "/" + item.Name
		}
		result.Repositories = append(result.Repositories, prsync.RepositorySummary{
			ProviderRepoID: strconv.FormatInt(item.ID, 10),
			FullName:       fullName,
			Name:           item.Name,
			WebURL:         item.HTMLURL,
			CloneURL:       item.CloneURL,
			SSHURL:         item.SSHURL,
			DefaultBranch:  item.DefaultBranch,
			IsPrivate:      item.Private,
			Description:    item.Description,
		})
	}
	return result, nil
}

// getJSON GETs requestURL with the token and decodes a 2xx JSON body into out. Error statuses come back as the
// errors the sync worker acts on (see providers.CheckListResponse). The response is returned for its headers;
// its body is already closed.
func getJSON(ctx context.Context, requestURL, rawToken string, out interface{}) (*http.Response, error) {
	client := networkgitea.NewHTTPClient(30 * time.Second)
	// Rate limits come back as RateLimitedError so the sync job reschedules instead of waiting here.
	resp, err := networkgitea.FetchAPIPage(ratelimit.WithoutRetry(ctx), client, requestURL, UnpackGiteaPAT(rawToken))
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()
	if err := providers.CheckListResponse("gitea", resp); err != nil {
		return resp, err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return resp, fmt.Errorf("failed to decode Gitea response: %w", err)
	}
	return resp, nil
}

func pageFromCursor(cursor string) int {
	if p, err := strconv.Atoi(strings.TrimSpace(cursor)); err == nil && p > 0 {
		return p
	}
	return 1
}

// nextPageCursor returns the next page number, or "" on the last page. Gitea sends a Link header with rel="next"
// while more pages exist; without a Link header a full page means there may be more.
func nextPageCursor(resp *http.Response, page, count int) string {
	if count == 0 {
		return ""
	}
	if link := resp.Header.Get("Link"); link != "" {
		if !strings.Contains(link, `rel="next"`) {
			return ""
		}
	} else if count < listPageLimit {
		return ""
	}
	return strconv.Itoa(page + 1)
}
