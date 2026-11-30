package bitbucket

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/prsync"
)

type bitbucketPullRequestListItem struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	State       string `json:"state"`
	Author      struct {
		AccountID   string `json:"account_id"`
		Nickname    string `json:"nickname"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Links       struct {
			Avatar struct {
				Href string `json:"href"`
			} `json:"avatar"`
		} `json:"links"`
	} `json:"author"`
	Source struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
	} `json:"source"`
	Destination struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
	} `json:"destination"`
	Links struct {
		HTML struct {
			Href string `json:"href"`
		} `json:"html"`
	} `json:"links"`
	CreatedOn string `json:"created_on"`
	UpdatedOn string `json:"updated_on"`
}

// bitbucketListStates returns the Bitbucket states to ask for; the API returns only OPEN unless told otherwise.
func bitbucketListStates(state providers.PullRequestListState) []string {
	switch state {
	case providers.PRListStateOpen:
		return []string{"OPEN"}
	case providers.PRListStateClosed:
		return []string{"MERGED", "DECLINED", "SUPERSEDED"}
	default:
		return []string{"OPEN", "MERGED", "DECLINED", "SUPERSEDED"}
	}
}

// ListPullRequests fetches one page of a repository's pull requests, most recently updated first
// (GET /2.0/repositories/{workspace}/{repo}/pullrequests?sort=-updated_on). fullName is "workspace/repo"; cursor is
// the previous page's "next" link. ProviderPRID and Number are both the PR id, as in the pull request webhooks.
func ListPullRequests(ctx context.Context, baseURL, email, apiToken, fullName string, state providers.PullRequestListState, cursor string) (*providers.PullRequestPage, error) {
	if err := requireBitbucketCloud(baseURL); err != nil {
		return nil, err
	}
	workspace, repo, ok := strings.Cut(fullName, "/")
	if !ok || workspace == "" || repo == "" {
		return nil, fmt.Errorf("invalid Bitbucket repository %q (expected workspace/repo)", fullName)
	}
	requestURL := cursor
	if requestURL == "" {
		params := url.Values{}
		for _, s := range bitbucketListStates(state) {
			params.Add("state", s)
		}
		params.Set("sort", "-updated_on")
		params.Set("pagelen", "50") // the most this endpoint accepts
		requestURL = fmt.Sprintf("%s/repositories/%s/%s/pullrequests?%s", bitbucketAPIBase,
			url.PathEscape(workspace), url.PathEscape(repo), params.Encode())
	}

	var out bitbucketListResponse[bitbucketPullRequestListItem]
	if _, err := getJSON(ctx, requestURL, email, apiToken, &out); err != nil {
		return nil, err
	}

	page := &providers.PullRequestPage{NextCursor: out.Next}
	for _, pr := range out.Values {
		page.PullRequests = append(page.PullRequests, prsync.PullRequestSummary{
			ProviderPRID:      strconv.Itoa(pr.ID),
			Number:            pr.ID,
			Title:             pr.Title,
			Description:       pr.Description,
			State:             prsync.NormalizeBitbucketState(pr.State),
			AuthorID:          pr.Author.AccountID,
			AuthorUsername:    prsync.BitbucketUsername(pr.Author.Nickname, pr.Author.Username, pr.Author.DisplayName),
			AuthorName:        pr.Author.DisplayName,
			AuthorAvatarURL:   pr.Author.Links.Avatar.Href,
			SourceBranch:      pr.Source.Branch.Name,
			TargetBranch:      pr.Destination.Branch.Name,
			WebURL:            pr.Links.HTML.Href,
			ProviderCreatedAt: parseBitbucketTime(pr.CreatedOn),
			ProviderUpdatedAt: parseBitbucketTime(pr.UpdatedOn),
			Metadata:          map[string]interface{}{},
		})
	}
	return page, nil
}

func parseBitbucketTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
