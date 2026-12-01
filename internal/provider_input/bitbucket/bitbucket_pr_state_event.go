package bitbucket

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/livereview/internal/prsync"
	"github.com/livereview/internal/webhookutils"
)

// bitbucketStateActions maps the PR lifecycle event keys this handles to the action name the sync worker expects.
// "pullrequest:updated" also drives the reviewer-assignment flow; that still runs, because Bitbucket is in
// prStateEventAlsoUnified (webhook_orchestrator_v2.go), which sends these events on to the normal flow too.
var bitbucketStateActions = map[string]string{
	"pullrequest:created":   "opened",
	"pullrequest:updated":   "updated",
	"pullrequest:fulfilled": "merged",
	"pullrequest:rejected":  "declined",
}

// ConvertPullRequestStateEvent handles Bitbucket PR created/merged/declined events so new PRs get the review links.
func (p *BitbucketV2Provider) ConvertPullRequestStateEvent(headers map[string]string, body []byte) (*prsync.PullRequestStateEvent, bool, error) {
	eventKey, _ := webhookutils.GetHeaderCaseInsensitive(headers, "X-Event-Key")
	action, ok := bitbucketStateActions[eventKey]
	if !ok {
		return nil, false, nil
	}

	var payload BitbucketV2WebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, true, fmt.Errorf("failed to parse Bitbucket %s webhook: %w", eventKey, err)
	}
	pr, repo := payload.PullRequest, payload.Repository

	username := prsync.BitbucketUsername(pr.Author.Nickname, pr.Author.Username, pr.Author.DisplayName)
	return &prsync.PullRequestStateEvent{
		RepositoryProviderID: repo.UUID,
		RepositoryFullName:   repo.FullName,
		RepositoryWebURL:     repo.Links.HTML.Href,

		Number:            pr.ID,
		ProviderPRID:      fmt.Sprintf("%d", pr.ID),
		Title:             pr.Title,
		Description:       pr.Description,
		State:             prsync.NormalizeBitbucketState(pr.State),
		AuthorID:          pr.Author.AccountID,
		AuthorUsername:    username,
		AuthorName:        pr.Author.DisplayName,
		AuthorAvatarURL:   pr.Author.Links.Avatar.Href,
		SourceBranch:      pr.Source.BranchName(),
		TargetBranch:      pr.Destination.BranchName(),
		WebURL:            pr.Links.HTML.Href,
		ProviderCreatedAt: parseBitbucketTime(pr.CreatedOn),
		ProviderUpdatedAt: parseBitbucketTime(pr.UpdatedOn),
		Metadata:          map[string]interface{}{"action": action},
	}, true, nil
}

func parseBitbucketTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
