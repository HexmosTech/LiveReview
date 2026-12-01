package gitea

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/prsync"
)

// giteaPullRequestListItem mirrors the fields of GET /repos/{owner}/{repo}/pulls needed for a pull_requests row.
type giteaPullRequestListItem struct {
	ID     int64  `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	User   *struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		FullName  string `json:"full_name"`
		AvatarURL string `json:"avatar_url"`
	} `json:"user"`
	Head *struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base *struct {
		Ref string `json:"ref"`
	} `json:"base"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func giteaListStateParam(state providers.PullRequestListState) string {
	switch state {
	case providers.PRListStateOpen:
		return "open"
	case providers.PRListStateClosed:
		return "closed"
	default:
		return "all"
	}
}

// ListPullRequests fetches one page of a repository's pull requests, most recently updated first
// (GET /api/v1/repos/{owner}/{repo}/pulls?sort=recentupdate). ownerRepo is "owner/repo"; cursor is a page number.
// IDs match the pull_request webhook: ProviderPRID is Gitea's PR id, Number its index.
//
// A repository with pull requests turned off answers 404; that is returned as an empty page, not an error, so
// the repository shows as synced with no PRs.
func ListPullRequests(ctx context.Context, baseURL, rawToken, ownerRepo string, state providers.PullRequestListState, cursor string) (*providers.PullRequestPage, error) {
	apiBase := NormalizeGiteaBaseURL(baseURL)
	if apiBase == "" {
		return nil, fmt.Errorf("base_url is required for Gitea")
	}
	owner, repo, ok := strings.Cut(ownerRepo, "/")
	if !ok || owner == "" || repo == "" {
		return nil, fmt.Errorf("invalid Gitea repository %q (expected owner/repo)", ownerRepo)
	}
	page := pageFromCursor(cursor)
	params := url.Values{}
	params.Set("state", giteaListStateParam(state))
	params.Set("sort", "recentupdate")
	params.Set("page", strconv.Itoa(page))
	params.Set("limit", strconv.Itoa(listPageLimit))
	requestURL := fmt.Sprintf("%s/api/v1/repos/%s/%s/pulls?%s", apiBase, url.PathEscape(owner), url.PathEscape(repo), params.Encode())

	var items []giteaPullRequestListItem
	// nosemgrep: trailofbits.go.invalid-usage-of-modified-variable.invalid-usage-of-modified-variable -- resp is nil-checked below before any field access.
	resp, err := getJSON(ctx, requestURL, rawToken, &items)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound && !errors.As(err, new(*providers.AuthError)) {
			log.Printf("[INFO] gitea: %s has no pull requests endpoint (pull requests turned off?), treating as none", ownerRepo)
			return &providers.PullRequestPage{}, nil
		}
		return nil, err
	}

	result := &providers.PullRequestPage{NextCursor: nextPageCursor(resp, page, len(items))}
	for _, item := range items {
		summary := prsync.PullRequestSummary{
			ProviderPRID:      strconv.FormatInt(item.ID, 10),
			Number:            item.Number,
			Title:             item.Title,
			Description:       item.Body,
			State:             prsync.NormalizeGitHubState(item.State, item.Merged),
			WebURL:            item.HTMLURL,
			ProviderCreatedAt: item.CreatedAt,
			ProviderUpdatedAt: item.UpdatedAt,
			Metadata:          map[string]interface{}{"merged": item.Merged},
		}
		if item.User != nil {
			summary.AuthorID = strconv.FormatInt(item.User.ID, 10)
			summary.AuthorUsername = item.User.Login
			summary.AuthorName = item.User.FullName
			summary.AuthorAvatarURL = item.User.AvatarURL
		}
		if item.Head != nil {
			summary.SourceBranch = item.Head.Ref
		}
		if item.Base != nil {
			summary.TargetBranch = item.Base.Ref
		}
		result.PullRequests = append(result.PullRequests, summary)
	}
	return result, nil
}
