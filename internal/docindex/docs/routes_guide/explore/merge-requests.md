# Explore → Merge Requests

**Route:** `/explore/merge-requests`
**Component:** `ui/src/pages/Explore/MergeRequests.tsx`

## Purpose

Table of open pull/merge requests across all connected repositories, with
their review state (PR open/merged/closed and whether it's been reviewed).

Pull requests from all five providers (GitHub, GitLab, Bitbucket, Gitea, Azure
DevOps) are listed. They are imported when a Git provider is connected, kept
current by webhooks, and refreshed by a background sync about every 20 minutes;
see [Repositories](repositories.md) for details.

## Who can access it

Any authenticated org member.

## Key actions

- Search/filter/sort PRs by provider, repo, state, etc. Column widths can be
  resized by dragging the edge of a column header.
- Click a row to see that PR's review history in the [Reviews list](../reviews/reviews-list.md).
  Rows are real links, so right-click gives "Open in new tab" and middle/Ctrl-click
  work anywhere in the row; the PR title still links to the provider, and the
  Actions button works as before.
- Trigger a review directly for a specific pull request
  (`triggerReviewForPullRequest`). It opens the new review's page right away,
  and the review runs the auto-approve policy check when it finishes.

## Related pages

- [Explore → Repositories](repositories.md)
- [Reviews list](../reviews/reviews-list.md)
