# Git Providers

**Route(s):** `/git` (list, `GitProvidersList`), `/git/connector/:connectorId`
(details), `/git/github-app` (GitHub App card, `GitHubAppConnector`), `/git/*` fallback (add/edit form, `ConnectorForm`)
**Component:** `ui/src/pages/GitProviders/GitProviders.tsx`,
`ui/src/pages/GitProviders/ConnectorDetails.tsx`

## Purpose

Manage git provider connections ("connectors") — GitHub, GitLab, Bitbucket,
Gitea, Azure DevOps — that LiveReview uses to receive webhooks and post
review comments. The list page shows all configured connectors with
webhook health status; the details page drills into one connector's
repository access and manual-trigger settings; the fallback route renders
the add/edit connector form (provider selection → credentials/OAuth →
save).

## Who can access it

Any authenticated org member can view. On LiveReview Cloud every plan,
including Free, can add, edit and remove connectors (and their webhooks, so
pull requests get reviewed automatically); on self-hosted plans this may be
gated by license (`LicenseUpgradeDialog`).

## Key actions

- Add a new git provider connector (OAuth or token-based, per provider).
- Edit or delete an existing connector.
- View a connector's accessible repositories/projects and per-project
  status. Right after a connector is added, LiveReview installs its webhooks
  in the background: the connector list shows **Setting up webhooks (N/M)** on
  that connector and updates by itself until it finishes, and the details page shows **Setting up webhooks… N of M
  done** (each pending project says "Setting up") and updates by itself every
  few seconds until it finishes, then shows the result (for example "2 manual
  trigger"). The badge next to **Repository Access** reads Setting up webhooks,
  Not Ready (some projects have no webhook) or Ready. If a webhook install
  fails, the error is shown under Webhook Status ("Retrying after an error"
  while LiveReview retries it, then "Last setup error"), for example when the
  token lacks permission to manage webhooks on that repository.
- Enable/disable manual review triggering for all projects under a
  connector (`enableManualTriggerForAllProjects` /
  `disableManualTriggerForAllProjects`).

## GitHub App connections

Organizations that signed in with **Continue with GitHub** have a connector
per GitHub App installation. These are labelled "GitHub App", their
repositories come from the installation, and webhooks are delivered by the
app, so the manual-trigger buttons are replaced by a note. Repositories are
added or removed on GitHub, not here.

Several LiveReview organizations can use the same installation (for example two
people from one GitHub organization who each signed up). Each has its own
connection. When a user signs in with GitHub and the app is already installed on
an account by another LiveReview organization, it isn't connected to theirs
automatically: it's listed as **Available** and any member clicks **Connect** to
opt in. (Installing or configuring the app from LiveReview connects it
straight away.) An organization that joined an installation someone else
installed only gets the repositories its user's GitHub account can access. Each account
on the card shows "Also used by N other LiveReview accounts" when others share
it; clicking that lists them by their owners' masked emails (`at•••@gmail.com`). Pull request
updates reach every organization that has the repository; a reply to a comment
on GitHub comes from the organization that reviewed that pull request most
recently.

### The GitHub App card

On LiveReview Cloud the **Select Git Provider** grid starts with a **GitHub App**
card (marked Recommended). It opens `/git/github-app`, which is titled **GitHub App** and lists every
connected GitHub account or organization as a panel (name, repository count, repositories as chips; a toggle at the top right of the repositories switches to a searchable list that shows five rows and scrolls),
a **Manage on GitHub** button (opens that account's installation settings in a
new tab; GitHub shows it only to owners), and, for organization owners, **Disconnect**
(stops using it in this organization only; the app stays installed on GitHub
for anyone else using it) and **Uninstall** (uninstalls the app from that GitHub
account, which removes it for every LiveReview account using it; the
confirmation says how many other accounts are affected). Below the connected
accounts, each account that isn't connected is one line with no repositories:
**Available** (installed by another LiveReview account; "Already installed by N
other LiveReview accounts" opens the masked list) or **Disconnected**
(disconnected here), plus a **Connect** button (any member of the organization).
Connect needs no trip to GitHub; the repositories sync in the background.
Once an account is connected, a **Next steps** section below the accounts shows
the same two steps as get-started: the AI provider (LiveReview AI already
connected, or **Configure AI**) and **Review a pull request** (**See open
MRs/PRs and trigger a review** or **Trigger a review via URL**).
**Add repositories or organization** opens
GitHub's install page in a new tab. A banner appears first ("Opening GitHub in a new tab…"), and the tab opens a few seconds later, like the install button on New Review: "GitHub opened in a new tab. When
you're done managing repositories, close that tab and click Refresh." The
**Refresh** button refetches the account list without reloading the page. For
already-connected users, the GitHub tab ends on a "Done, you can close this
tab" page instead of opening a second LiveReview tab.
**Find my GitHub accounts** signs in to GitHub (in this tab, then returns here) and adds every
account the app is already installed on that the user's GitHub account can access:
accounts nobody else uses are connected, ones another LiveReview account uses are
listed as **Available** (use **Connect**). It leaves this page for GitHub and comes back here. With nothing
connected or available yet the page shows **Install the GitHub App** and **Find
my GitHub accounts**. Returning GitHub sign-ins land directly on this page.

The GitHub account used on GitHub doesn't have to match the LiveReview login:
someone signed in to LiveReview as `a@company.com` can install or find accounts
with a GitHub account whose email is `a@gmail.com`. They stay signed in as
`a@company.com`, the accounts are connected to the organization they started
from, and no second LiveReview account is created. GitHub only decides which
accounts and repositories that user can access. (Signing in with **Continue with
GitHub** on `/gh-login` is different: it signs in as the GitHub account's email.)

## Related pages

- [Explore → Repositories](../explore/repositories.md)
- [Settings → Integrations](../settings/integrations.md)
