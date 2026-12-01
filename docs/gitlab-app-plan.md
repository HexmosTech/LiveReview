> **Status: planned, not started (2026-11-29).** Picked up later; nothing below is implemented yet.

# AppSumo: "Continue with GitHub" or "Continue with GitLab"

## Context
Right now AppSumo buyers get only one path, the GitHub App: one screen signs them in to LiveReview Cloud and connects their repos. You want the same one-click flow for GitLab, with both buttons shown so the buyer picks. The GitHub flow stays as it is.

What exists today:
- **GitHub App flow** (`internal/api/github_app_auth.go`):
  - LiveReview owns the app (the `GITHUB_APP_*` env vars).
  - The callback reads the verified email and calls `hexmos.ExternalProviderSignup(ctx, "github_app", userToken, "livereview")` (line 554), then `EnsureCloudUserCore`.
  - It connects installations, sets the org cookie and the `ghNextAppSumo` cookie, and redirects to `/?data=`.
- **GitLab today** is "bring your own OAuth app":
  - `GitLabConnector.tsx` asks the user for the GitLab URL plus an Application ID and Secret that they created themselves.
  - `gitlab_auth.go: ExchangeCode` exchanges the code using those values.
  - `UpsertGitLabIntegrationToken` stores `provider_app_id` and `client_secret` on the connector row.
  - `triggerInstallation` installs the project webhooks.
  - `reviews_api.go:221` refreshes expired tokens using the stored client id and secret.
  - There's no LiveReview-owned GitLab app and no GitLab sign-in.
- **fw-parse** (`cloud/oneLogin/providerMethods.js`, `externalProviderSignin.js`) accepts google, github, github_app, linkedin and authentik, but not GitLab.

**Does GitLab have an "App" like GitHub?** No, not as such. GitLab has no app marketplace or installations. The equivalent is an **OAuth application owned by LiveReview on gitlab.com** with the `api` and `read_user` scopes: the user approves once, and LiveReview then has a token to list projects, add webhooks and post comments. That's what this plan builds.

**Self-hosted GitLab** can't share that app, because each instance is a separate server and an app registered on gitlab.com doesn't exist there. The closest equivalent is what we already have: the instance admin creates an OAuth app on their server and enters its ID and secret once (the existing self-hosted form). Hexmos also can't trust sign-ins from arbitrary self-hosted servers. So:
- "Continue with GitLab" = gitlab.com.
- Self-hosted GitLab is a "Self-hosted GitLab?" link next to it, which opens the existing form after sign-in.

## Changes

### 0. One-time setup (you do this; I'll give the exact values)
- Create a GitLab OAuth application on gitlab.com under the Hexmos group.
  - Name: LiveReview.
  - Scopes: `api` and `read_user`.
  - Confidential: yes.
  - Redirect URI: `https://<host>/api/v1/gitlab-app/callback`. Add the manual-talent3 test host too.
- Add the new env vars `GITLAB_APP_CLIENT_ID` and `GITLAB_APP_CLIENT_SECRET` to `.env` and `.env.example`, kept out of logs.

### 1. fw-parse: a `gitlab_app` provider
Files: `/home/lovestaco/hex/fw-parse`, in `cloud/oneLogin/`.
- Add a `getGitlabAppUserData(token)` that calls `GET https://gitlab.com/api/v4/user`. It requires a confirmed `email` and returns the same shape as `getGithubAppUserData`.
- Add `gitlab_app` to `externalMethods` and to the `EXTERNAL_PROVIDER_SIGNUP` allowlist. The token arrives already exchanged, like github_app, so the middleware needs no change.
- This has to be deployed before change 2 works in the cloud. Tell me who deploys fw-parse.

### 2. LiveReview backend: `internal/api/gitlab_app_auth.go` (new, modelled on github_app_auth.go)
New routes, registered with `s.audited(...)` where they change state:
- `GET /api/v1/gitlab-app/start?src=&mode=signin|connect`
  - Signs a state value, reusing the `ghState` signer from `github_app_state.go`, with a `provider` field added or a sibling type.
  - Redirects to `https://gitlab.com/oauth/authorize`.
- `GET /api/v1/gitlab-app/callback`
  1. Verifies the state, then exchanges the code through the existing `gitlab_auth.go: ExchangeCode` with the env client id and secret.
  2. **Sign-in mode:** reads the GitLab user and their confirmed email, calls `hexmos.ExternalProviderSignup(ctx, "gitlab_app", token, "livereview")`, then `EnsureCloudUserCore` with source `gl-login:<src>`.
  3. **Connect mode (signed in, bound to an org):** checks org access again, the same way `finishBoundGitHubAppCallback` does.
  4. Creates or updates the org's gitlab.com connector:
     - Calls `UpsertGitLabIntegrationToken` with `ProviderURL=https://gitlab.com`, `ProviderAppID=<env client id>` and an empty `ClientSecret` (the secret is never written to the database).
     - Then calls `triggerInstallation` (existing webhook install and repo sync).
  5. Sets the org cookie and the `next` cookie (`ghNextAppSumo` for `src=appsumo`) and redirects to `/?data=`, exactly as the GitHub callback does. I'll move the shared tail into a helper used by both callbacks.
- **Token refresh:** in `reviews_api.go:221` (and the `RefreshGitLabToken` path), when the row's `provider_app_id` equals `GITLAB_APP_CLIENT_ID`, use the env secret. Other rows keep using their stored secret.
- **Launch-trial and AppSumo rules stay the same:**
  - The claim still happens on the redeem page.
  - The 30K allowance is already provider-agnostic.
- Update `storage/storage_status.md` and `network/network_status.md` for any new storage or network function, and run `make check-status-doc`.
- Add any new audit actions to `internal/auditlog/catalog.go` and `docs/audit-events.md`.

### 3. UI
- `ui/src/components/Auth/SignInCard.tsx`: add a `ContinueWithGitLabButton` next to `ContinueWithGitHubButton`, same size, GitLab orange.
- `ui/src/pages/AppSumo/AppSumoRedeem.tsx`:
  - **Welcome page:** show both buttons stacked. GitLab goes to `/api/v1/gitlab-app/start?src=appsumo&mode=signin`. Below them, a small "Self-hosted GitLab? Sign in, then connect it" note.
  - **Success screen:** replace the single "Connect repositories" with two buttons and a link:
    - "Connect GitHub" (`/git/github-app`, as today).
    - "Connect GitLab" (`/api/v1/gitlab-app/start?mode=connect`).
    - "Self-hosted GitLab" link to `/git/gitlab-self-hosted`.
- Git Providers page: add a "Connect GitLab" one-click card next to the GitHub App card, so it can be reached outside AppSumo too. Add a mega-menu entry if it's a new route.
- `/gh-login` stays GitHub-only unless you want GitLab there too.

### 4. Docs and listing
- Route guides: `appsumo-redeem.md` and the git providers page guide.
- AppSumo draft listing, redemption steps 3 and 5: "Continue with GitHub or GitLab" and "Connect your repositories". Apply with `update_submission`, then re-read with `get_submission`. Don't submit.

## Verification
- **Go:** callback tests modelled on `github_app_auth_test.go`, with a fake GitLab token and user server and a fake Hexmos signup:
  - Sign-in creates the user, org and connector, and sets the next cookie for appsumo.
  - Connect mode rejects a user who lost org access.
  - An unconfirmed email is rejected.
  - Refresh picks the env secret for app-owned rows.
  - Run them with `-run 'TestGitLabApp'` and `-timeout 60s`.
- `go build ./...`, `go vet ./internal/api/`, `make check-status-doc` and `go test ./internal/auditlog/...`.
- **UI:** `npx tsc --noEmit` (no full build).
- **End to end (after the GitLab app exists and fw-parse is deployed):** in Chrome on manual-talent3:
  1. Redeem with a test AppSumo token, click Continue with GitLab, and claim.
  2. Connect a gitlab.com test project and confirm the webhook is created.
  3. Open an MR and confirm a review is posted.
- No commit unless you ask.
