# Gitea, Bitbucket and Azure DevOps: same Explore experience as GitHub and GitLab

Status: planned, not started (updated 2026-11-30).

Branch `feat/appsumo-licensing`, part of the AppSumo release. (The earlier one-click GitLab plan is saved in `docs/gitlab-app-plan.md` and is not part of this one.)

## Context
After connecting Gitea, Bitbucket or Azure DevOps, Explore → Repositories and Merge Requests stay empty until a PR webhook arrives. Reviews work for all five, but repo import, PR import and re-sync exist only for GitHub and GitLab. An AppSumo buyer on these three would see empty pages.

**No new kind of system is needed.** The tables, sync worker, sweep, webhooks, endpoints and UI already exist. The work is adding three providers to them. No migration, no new route.

I'm reading "Git" in your message as Gitea.

## Gaps found (from reading the code)

| Gap | Gitea | Bitbucket | Azure |
|---|---|---|---|
| Repos not imported on connect | yes | yes | yes |
| PRs not imported or re-synced | yes | yes | yes |
| "Sync All Connectors" returns an error | yes | yes | yes |
| Webhooks not installed on connect | | yes | |
| Merged/declined events not subscribed, so PRs stay "open" | | yes | |
| Force-approve doesn't approve on the provider | yes | yes | yes |

The last two are bugs found while exploring: `installBitbucketWebhook` leaves out `pullrequest:fulfilled` and `pullrequest:rejected`, and `pr_policy_force_approve.go` handles only GitHub and GitLab.

## Provider API facts

| | Gitea (spec 29.0) | Bitbucket Cloud (spec) | Azure DevOps (REST 7.1) |
|---|---|---|---|
| List repos | `/api/v1/user/repos?page&limit` | `/2.0/user/workspaces`, then `/2.0/repositories/{ws}?role=member` | `{org}/_apis/git/repositories` (all projects, one call) |
| List PRs | `/repos/{o}/{r}/pulls?state=all&sort=recentupdate` | `…/pullrequests?state=…` repeated for all 4 states, `sort=-updated_on` | `…/pullrequests?searchCriteria.status=…&$top&$skip` |
| Page size | server may cap it | max 50 (51 is rejected) | `$top`/`$skip` |
| "Updated at" on a PR | yes | yes | **no**, only created and closed dates |
| Repo ID (must match webhooks) | numeric `id` | `uuid` with braces | GUID `id` |
| PR ID (must match webhooks) | `id` (not number) | `id` | `pullRequestId` |
| Rate limit | admin-defined | about 1,000/hour, 429 + Retry-After | throughput units, Retry-After (can come with 200) |

Matching the webhook IDs matters: repos and PRs already created by webhooks are then updated instead of duplicated.

## Changes

### 1. Listing (one provider at a time: Gitea, Bitbucket, Azure)
- New `repo_list.go` and `pr_list.go` in `internal/providers/{gitea,bitbucket,azuredevops}/`, with the same signatures and return types as `internal/providers/gitlab/` (`providers.RepositoryPage`, `providers.PullRequestPage`, `prsync` summaries).
- HTTP calls go in the existing `network/providers/<p>/http_client_ops.go` (repo boundary rule). Reuse Bitbucket's workspace paging, Azure's `ApplyPATAuth` and `NormalizeOrgURL`, and Gitea's `UnpackGiteaPAT` and `NormalizeGiteaBaseURL`.
- Move `normalizeBitbucketState` and `normalizeAzureState` into `internal/prsync/normalize.go` so webhooks and listing share them. Share the author-field mapping the same way.
- Errors: 401/403 → `providers.AuthError`, 429 → `providers.RateLimitedError`. Azure's 203 sign-in page for a bad token → `AuthError`.

Provider details:
- **Gitea:** page until an empty page or no next link (not "fewer than 50"). A repo with pull requests disabled counts as zero PRs, not a sync error.
- **Bitbucket:** the cursor carries workspace and page. Only follow `next` links on `api.bitbucket.org`, so credentials never go elsewhere.
- **Azure:** skip disabled repos. `FullName` is `project/repo` and the web URL matches the webhook form. An incremental sync fetches all active PRs plus those closed since the last sync (`queryTimeRangeType=closed`).

### 2. Wiring
- `internal/api/auto_webhook_installer.go`:
  - Import repos for all five providers, separately from whether webhooks are installed.
  - Add the three cases in `syncRepositoriesAndQueueBackfill`.
  - Add Bitbucket to `shouldAutoInstall`.
  - Extend `BackfillAllConnectors` to the three.
- `internal/jobqueue/repo_sync_worker.go`: add the three `ListPullRequests` cases, passing `info.Email` for Bitbucket. Skip the "stop at last synced" shortcut for Azure.
- **Azure's missing update date** (`storage/providers/pullrequests/upsert.go`): today a write is dropped if it looks older than what's stored. Add an `Authoritative` flag for Azure's listing results, so they always apply while keeping the newer date. Without it, a missed webhook could leave a PR in the wrong state.

### 3. Bugs and parity
- Bitbucket webhook events: add `pullrequest:fulfilled` and `pullrequest:rejected`; sync `pullrequest:updated` too, while still running the reviewer flow.
- Force-approve: add the three cases using the existing `SubmitPullRequestReview` (Gitea), `SetPRVerdict` (Bitbucket) and `SetPRVote` (Azure).

### 4. UI and docs
- Repositories page: add Gitea and Azure help links in `wikiUrlForProvider`.
- Connector forms: correct the token permission text after live testing (Gitea needs write access for webhooks; Azure webhooks need "edit subscriptions" rights). Neither is verified yet.
- AppSumo success screen: "Connect repositories" goes only to the GitHub App. Add a second link, "Using GitLab, Bitbucket, Gitea or Azure DevOps?", to Git Providers.
- Update the Explore route guides, `storage_status.md`, `network_status.md`, then run `make check-status-doc`.

### 5. Cloud, self-hosted and release
- Same code for both. Self-hosted LiveReview with no public URL still fills Explore through polling; only webhooks need a URL.
- Existing connectors are not imported automatically (same as when GitHub/GitLab shipped):
  - Cloud: run `cmd/backfill-existing-connector-repositories` once after deploy.
  - Self-hosted: "Sync All Connectors" does it.
  - Existing Bitbucket connectors also need "enable manual trigger" re-run to get webhooks and the new events.
- Add these steps to the release notes.

## Risks
- **Bitbucket rate limit:** the sweep calls each repo about every 30 minutes, so a few hundred repos can use up the hourly limit. The worker already postpones and retries; I'll log it and not add new throttling.
- **Azure tokens:** Microsoft is retiring "global" personal access tokens. Our setup uses one organization's URL, so the form should ask for an organization-scoped token.

## Verification
- **Unit tests** per provider with fake servers, modelled on `github/repo_list_test.go` and `pr_list_test.go`:
  - pagination, state mapping, auth and rate-limit errors;
  - listing IDs equal webhook converter IDs for the same sample data.
- **DB test:** the Azure authoritative upsert, and no duplicate after a webhook stub followed by backfill.
- Targeted `go test -run … -timeout 60s`, `go build ./...`, `go vet`, `make check-status-doc`, `npx tsc --noEmit`.
- **Live, per provider:** connect → repos and PRs appear → open a test PR → it appears by webhook → merge it → shows merged → start a review from Explore → Sync All succeeds.
- No commit or push unless you ask.

## Live testing setup
- **LiveReview:** local dev, with `manual-talent3.apps.hexmos.com` as the public webhook URL.
- **Gitea:** `https://gitea.hexmos.site` (checked on 2026-11-30: up, version 28.1.0, API matches this plan). Use the two local connectors; you're signed in in Chrome.
- **Bitbucket:** use the local connector. Check its token still works before testing.
- **Azure DevOps:** organization `https://dev.azure.com/hexmos`, project `Hexers`, repo `lrtest`. You're signed in in Chrome. There's no connector yet; testing waits until you say it's added. Gitea and Bitbucket don't wait for it.
- **Who does what:**
  - Claude may create test branches and PRs, merge them and start reviews, in test repos only, naming the repo first.
  - You add any new connector and enter its password or token. Claude doesn't type credentials, including the ones on the test-credentials wiki page, or copy them into the repo or logs.
- **Before connecting an account:** webhooks are installed on every repository the token can reach (now Bitbucket too). Use test accounts only.
- Existing local connectors are imported one at a time with `cmd/backfill-existing-connector-repositories -connector-id=N`, not all at once.

## Decisions
- Gitea, Bitbucket Cloud and Azure DevOps Services are in scope.
- The AppSumo success screen gets a second link for non-GitHub users.
- One-click connect, including one-click GitLab, is for another day.
- **Left out unless you say otherwise:**
  - **Bitbucket Data Center:** the version of Bitbucket a company runs on its own servers. Its API differs from Bitbucket Cloud, and LiveReview doesn't support it today.
  - **Azure DevOps Server:** the version of Azure DevOps a company runs on its own servers (formerly called TFS). It's untested with LiveReview.
  - **Scheduled reviews:** GitHub only today, and not on GitLab either.
