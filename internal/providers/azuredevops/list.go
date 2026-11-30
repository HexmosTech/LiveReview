package azuredevops

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"

	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/prsync"
	networkazuredevops "github.com/livereview/network/providers/azuredevops"
)

// prPageSize is the $top used when paging pull requests.
const prPageSize = 100

type azureRepositoryListItem struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	DefaultBranch string `json:"defaultBranch"`
	IsDisabled    bool   `json:"isDisabled"`
	RemoteURL     string `json:"remoteUrl"`
	SSHURL        string `json:"sshUrl"`
	Project       struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
	} `json:"project"`
}

type azurePullRequestListItem struct {
	PullRequestID int    `json:"pullRequestId"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	CreatedBy     struct {
		ID          string `json:"id"`
		DisplayName string `json:"displayName"`
		UniqueName  string `json:"uniqueName"`
		ImageURL    string `json:"imageUrl"`
	} `json:"createdBy"`
	SourceRefName string `json:"sourceRefName"`
	TargetRefName string `json:"targetRefName"`
	CreationDate  string `json:"creationDate"`
	ClosedDate    string `json:"closedDate"`
	Repository    struct {
		RemoteURL string `json:"remoteUrl"`
	} `json:"repository"`
}

type azureValueList[T any] struct {
	Value []T `json:"value"`
}

// ListRepositories lists every enabled Git repository in the organization, across all its projects, in one call
// (GET {org}/_apis/git/repositories). cursor is ignored and NextCursor is always empty: this endpoint isn't paged.
// ProviderRepoID is the repository GUID and FullName is "project/repo", as in the pull request service hooks.
func ListRepositories(ctx context.Context, orgURL, rawToken, cursor string) (*providers.RepositoryPage, error) {
	apiBase := NormalizeOrgURL(orgURL)
	if apiBase == "" {
		return nil, fmt.Errorf("organization URL is required for Azure DevOps")
	}
	var out azureValueList[azureRepositoryListItem]
	if err := getJSON(ctx, fmt.Sprintf("%s/_apis/git/repositories?api-version=%s", apiBase, apiVersion), rawToken, &out); err != nil {
		return nil, err
	}

	page := &providers.RepositoryPage{}
	for _, r := range out.Value {
		if r.IsDisabled {
			continue
		}
		page.Repositories = append(page.Repositories, prsync.RepositorySummary{
			ProviderRepoID: r.ID,
			FullName:       r.Project.Name + "/" + r.Name,
			Name:           r.Name,
			WebURL:         RepoWebURL(r.RemoteURL),
			CloneURL:       RepoWebURL(r.RemoteURL),
			SSHURL:         r.SSHURL,
			DefaultBranch:  strings.TrimPrefix(r.DefaultBranch, "refs/heads/"),
			IsPrivate:      !strings.EqualFold(r.Project.Visibility, "public"),
			Description:    r.Project.Description,
		})
	}
	return page, nil
}

// ListPullRequests fetches one page of a repository's pull requests
// (GET {org}/_apis/git/repositories/{id}/pullrequests, paged with $top/$skip). repositoryID is the repository GUID.
//
// Azure DevOps has no "last updated" date on a pull request, so an incremental sync can't stop at the first
// unchanged PR the way GitHub and GitLab do. With closedSince set, it instead lists every active PR and then
// every PR closed since that time; with closedSince zero, it lists every PR in the given state. Callers must
// write the results with pullrequests.PullRequestUpsert.Authoritative set (see that field).
func ListPullRequests(ctx context.Context, orgURL, rawToken, repositoryID string, state providers.PullRequestListState, closedSince time.Time, cursor string) (*providers.PullRequestPage, error) {
	apiBase := NormalizeOrgURL(orgURL)
	if apiBase == "" {
		return nil, fmt.Errorf("organization URL is required for Azure DevOps")
	}
	if strings.TrimSpace(repositoryID) == "" {
		return nil, fmt.Errorf("azure devops repository id is required")
	}

	phase, skip := parsePRCursor(cursor, closedSince)
	params := neturl.Values{}
	params.Set("api-version", apiVersion)
	params.Set("$top", strconv.Itoa(prPageSize))
	params.Set("$skip", strconv.Itoa(skip))
	switch phase {
	case "a": // incremental: every active PR
		params.Set("searchCriteria.status", "active")
	case "c": // incremental: PRs closed since the last sync
		params.Set("searchCriteria.status", "all")
		params.Set("searchCriteria.queryTimeRangeType", "closed")
		params.Set("searchCriteria.minTime", closedSince.UTC().Format(time.RFC3339))
	default: // full listing
		params.Set("searchCriteria.status", azureListStatus(state))
	}
	requestURL := fmt.Sprintf("%s/_apis/git/repositories/%s/pullrequests?%s", apiBase, neturl.PathEscape(repositoryID), params.Encode())

	var out azureValueList[azurePullRequestListItem]
	if err := getJSON(ctx, requestURL, rawToken, &out); err != nil {
		return nil, err
	}

	page := &providers.PullRequestPage{}
	switch {
	case len(out.Value) >= prPageSize:
		page.NextCursor = fmt.Sprintf("%s:%d", phase, skip+len(out.Value))
	case phase == "a":
		page.NextCursor = "c:0"
	}
	for _, pr := range out.Value {
		if phase == "c" && strings.EqualFold(pr.Status, "active") {
			continue // reopened since; the active phase already has it
		}
		if state == providers.PRListStateClosed && phase == "s" && strings.EqualFold(pr.Status, "active") {
			continue
		}
		page.PullRequests = append(page.PullRequests, pr.summary())
	}
	return page, nil
}

func (pr azurePullRequestListItem) summary() prsync.PullRequestSummary {
	created := parseAzureListTime(pr.CreationDate)
	updated := created
	if closed := parseAzureListTime(pr.ClosedDate); closed.After(updated) {
		updated = closed
	}
	repoWebURL := RepoWebURL(pr.Repository.RemoteURL)
	return prsync.PullRequestSummary{
		ProviderPRID:      strconv.Itoa(pr.PullRequestID),
		Number:            pr.PullRequestID,
		Title:             pr.Title,
		Description:       pr.Description,
		State:             prsync.NormalizeAzureDevOpsState(pr.Status),
		AuthorID:          pr.CreatedBy.ID,
		AuthorUsername:    pr.CreatedBy.UniqueName,
		AuthorName:        pr.CreatedBy.DisplayName,
		AuthorAvatarURL:   pr.CreatedBy.ImageURL,
		SourceBranch:      strings.TrimPrefix(pr.SourceRefName, "refs/heads/"),
		TargetBranch:      strings.TrimPrefix(pr.TargetRefName, "refs/heads/"),
		WebURL:            fmt.Sprintf("%s/pullrequest/%d", repoWebURL, pr.PullRequestID),
		ProviderCreatedAt: created,
		ProviderUpdatedAt: updated,
		Metadata:          map[string]interface{}{},
	}
}

// azureListStatus maps a list state to searchCriteria.status. "closed" asks for all and drops active PRs,
// because Azure has two closed statuses (completed and abandoned) and the filter takes one value.
func azureListStatus(state providers.PullRequestListState) string {
	if state == providers.PRListStateOpen {
		return "active"
	}
	return "all"
}

// parsePRCursor reads "<phase>:<skip>". Phases: "s" a full listing, "a" then "c" an incremental one.
func parsePRCursor(cursor string, closedSince time.Time) (string, int) {
	phase, rest, ok := strings.Cut(cursor, ":")
	if ok {
		if skip, err := strconv.Atoi(rest); err == nil && skip >= 0 && (phase == "s" || phase == "a" || phase == "c") {
			return phase, skip
		}
	}
	if closedSince.IsZero() {
		return "s", 0
	}
	return "a", 0
}

func parseAzureListTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// getJSON GETs requestURL with the PAT and decodes a 2xx JSON body into out. A bad or expired PAT makes Azure
// DevOps answer 203 with a sign-in page instead of 401, so 203 is reported as an auth error.
func getJSON(ctx context.Context, requestURL, rawToken string, out interface{}) error {
	pat := rawToken
	if pt := decodePackedToken(rawToken); pt.pat != "" {
		pat = pt.pat
	}
	client := networkazuredevops.NewHTTPClient(30 * time.Second)
	resp, err := networkazuredevops.FetchAPIPage(ctx, client, requestURL, pat)
	if err != nil {
		return fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNonAuthoritativeInfo {
		return &providers.AuthError{Provider: "azuredevops", StatusCode: http.StatusUnauthorized,
			Message: "Azure DevOps returned a sign-in page (203): the personal access token is invalid or expired"}
	}
	if err := providers.CheckListResponse("azuredevops", resp); err != nil {
		return err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode Azure DevOps response: %w", err)
	}
	return nil
}
