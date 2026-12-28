# Review Detail

**Route:** `/reviews/:id`
**Component:** `ui/src/pages/Reviews/ReviewDetail.tsx`

## Purpose

Full detail view of a single code review: status, timeline of review events,
AI-generated findings/summary, diff viewer, commit list, and accounting
(cost/token usage per stage). While a review is in-flight, accounting and the
review status badge refresh every 15s, so the badge flips to Completed without
a page reload, and the Findings tab then loads the comments on its own.

## Who can access it

Any authenticated org member; the review must belong to their org
(org-scoped, enforced server-side).

## Key actions

- View the diff being reviewed (`DiffViewerPanel`) alongside AI findings.
- View the event/log timeline of the review run (`ReviewEventsPage`), with a
  **Tail Log** toggle in the Raw Events view that pins the log to the bottom
  and auto-scrolls as new events arrive (off by default, so normal scrolling
  isn't disrupted until you turn it on). Raw-event resiliency pills (e.g.
  "circuit breaker") group repeated occurrences of the same underlying
  failure into one pill with a count, expandable to see each individual
  occurrence's timestamp.
- View accounting: which stages ran, tokens/cost per stage
  (`getReviewAccounting`).
- View the commits included in this review (up to a preview limit, expandable),
  each with a one-line commit message underneath (truncated with a hover
  tooltip for the full text when available).
- Expand the **Tools** readout on the right side of the header bar (`15 Tools · N findings`)
  to inspect the active SAST configuration sources (**Org Settings**, **Repo UI**,
  and/or **`.lrc/policy/sast.toml`** with `.lrc/policy/tools.toml` fallback, noting which changed most recently on conflicts)
  plus the tools breakdown grouped by status (**Failed**, **In Progress**, **With Findings**,
  and **Clean**) with each tool's credit cost and finding count (paginated at 15 tools per page
  when more than 15 run).
- Navigate back to the reviews list.
- The info bar shows a live-ticking **Elapsed** stat next to Last activity
  while a review is running, and the **Events** tab label carries a live
  count badge so progress is visible without switching tabs. The **Batches**
  count in the expanded "Review details" panel self-corrects within 15s if
  the page was opened before any batch had started.
- Enable browser push notifications from the closeable banner shown above the
  tabs (shown until you enable notifications or close it; it never
  auto-dismisses) — see [Settings → Notifications](../settings/notifications.md).
- Switch between the Findings/Accounting/Events/Auto Approve tabs — the
  page opens directly on **Findings** (even while `in_progress` or `failed`),
  and the current tab is kept in the URL (`?tab=...`), so reloading the page or
  sharing the link lands back on the same tab, and the browser Back/Forward
  buttons step through tab switches.
- Collapse or expand the summary panel (`Slides` / `Text` / `Quiz`) using the
  **Hide Summary** / **Show Summary** button.
- Filter findings in **Issue Filters** by severity, confidence, type,
  classification, source (`AI Review` / `SAST Tools`), and — when withheld
  comments exist on the review — **Comment Status** (**Posted to PR** /
  **Withheld**). Use **Reset Filters** to restore all filters and comment
  status chips, and **Copy Visible Issues** (shows **No Visible Issues** if
  none remain) to copy unhidden visible findings; hiding individual comment
  cards excludes them from all counts and from copying.
- While a review is still running, the Findings tab's "Review in progress"
  banner shows a time-to-first-comment readout — "Elapsed Xs • waiting for
  first result" before anything has streamed in, then "First result in Xs •
  N so far" once the first finding renders — and each individual finding
  shows its own "Appeared in Xs" timing next to its confidence/type tags.
  Findings that stream in live stay visible even if the review later ends in
  "failed" (a single bad batch can empty the final result without discarding
  what already streamed); they're only replaced by the authoritative final
  set once the review completes successfully.

A total comment count is shown just above the summary panel in the Findings
tab, so you can see the overall finding count without opening the filter bar.

## When comments couldn't be posted to the PR

Posting to the PR/MR never fails a review. Once the analysis is done, the review
is **completed** and the Findings tab shows the diff, summary and every finding,
even if some or all of the comments didn't reach the PR. A yellow notice at the
top says what happened:

- **No permission** — the connection can't comment on that repository (for
  example a public GitHub repo reviewed by URL while the LiveReview GitHub App
  is only installed on a different account): "Comments weren't posted to GitHub
  because the LiveReview GitHub App isn't installed on `<owner/repo>`". For
  GitHub the notice has an **Install now** button, which opens GitHub's install
  page already on the repository's owner (no account list), then returns to
  this review.
- **Some comments weren't posted** — for example "21 of 25 comments were posted
  to the pull request; the rest couldn't be (the Git provider's rate limit)".
- **The summary wasn't posted** — every review comment reached the PR but the
  summary comment didn't.
- **Comments weren't posted** — nothing reached the PR for another reason (a
  rate limit, the provider timing out, or a provider error).

LiveReview posts each comment as soon as it reaches it, keeps to each Git
provider's documented rate limits (spacing out comments on GitHub and GitLab,
waiting and retrying when a provider says to slow down), and keeps going when
one comment fails for a reason of its own (a comment on a line outside the diff
is posted as a normal PR comment naming the file and line). It stops early only
when the provider is still rate limiting after those retries, or refuses the
token, since the rest would fail the same way; the notice then says how many
were posted. A review
that fails for another reason (for example the AI step) says "This review
failed" with the reason on its Findings tab, instead of "still in progress".

## When a review fails

A failed review's Findings tab says "This review failed before finishing" with
the reason. **Click here to view detail.** opens the Events tab, scrolls to the
stage that failed and highlights it for 3 seconds before the highlight fades.

**When the AI provider returned an error.** If the AI provider rejected the
review (for example Google's "Error 503: This model is currently experiencing
high demand", a 429 rate limit, or a quota error), the Findings tab says "The
AI provider returned an error for `<model>`, so this review couldn't finish",
and the link highlights the **Review** stage on the Events tab. That card says
"`<model>` has higher traffic than usual. Click here to select a different
model in settings", even while it's collapsed, with a **Configure AI
providers** button that opens AI Settings (`/ai`), where you can choose a
different model or add another provider's key. Such errors are usually
temporary, so re-running the review later also works. Reviews record their
model when they start (`leader_ai_model`); reviews from before that show the
connector or provider name instead.

## Sharing a review

The **Share** button in the page header opens a dialog with two choices under
**Who can view**:

- **Anyone with the link** (selected by default) — public, view-only links (`#/share/<token>`) that
  open this one review without an account.
- **Sign-in required** — copies the ordinary review link. Only members of the
  organization can open it; people in several organizations are switched to the
  right one.

Public links:

- Any org member can create one. It never expires unless you choose an expiry
  (`1d`, `7d`, `30d`, `90d`, or `Never`) or the organization has a default.
- Active links are listed with their URL (**Copy link**, open), creator, expiry
  and view count. Members can **Revoke** their own links; owners can revoke any.
- Choosing "Sign-in required" does not revoke public links; the dialog says how
  many still work.
- A link also stops working when an owner turns public links off, or when the
  person who created it is deactivated or leaves the organization.

A guest sees the full review page view-only: findings and diff, events,
accounting, blast radius, security report and production signals. Guests cannot
vote, triage, issue certificates, force-approve or open anything else. Email
addresses, AI prompt and response previews, and matches in other repositories
are removed. Owners manage sharing in
[Settings → Sharing](../settings/sharing.md).

## Auto Approve tab

Reviews started from a PR/MR "Start a review" link show an **Auto Approve** tab
that renders the risk-policy funnel stage-by-stage (eligibility → static rules
→ risk score → LLM classification → final decision), each with its pass/fail
reason. If the page is open when a review finishes, it switches to Findings and
a pulsing dot (green = approved, red = not approved) appears on this tab until
you open it. The info bar also shows an **Auto-approve** stat next to Risk
assessment: Approved, Not approved, or Pending. For a blocked review, owners/admins (or users at/above the policy's
`force_approve_min_level`) can **force approve** with a reason — recorded in the
audit log and posted to the PR/MR. Any member can **mark a production outcome**
(revert / incident / confirmed-safe) with a reason, which feeds the risk model.
Each stage row shows a pass/fail/skipped icon, its reason, and a **Details**
toggle; clicking anywhere on a stage row also opens or closes its details. At the end of the row, owners/admins get a **Configure** link on every
stage except the final decision; it opens that stage's sub-tab in Settings →
Auto Approve Policies. The eligibility row adds **Your level** before it, which
opens the viewer's own user settings (review level).
See [Settings → Auto Approve](../settings/auto-approve.md).

## Repository block

At the top of the first column in the expanded header details (above Commits)
the **Repository** block shows the repository the review is for and its branch,
with links to the repository's settings (Explore → Repositories → Repository
settings), its Security Standards section, and the organization's standards
settings.

## Security standards

When standards are enabled (Settings → [Security Standards](../settings/security-standards.md)),
the expanded header details show a **Security standards** panel and the header
shows a finding count (red, distinct weaknesses; one weakness can violate several controls) or "No violations" (green):

- **Per-standard counters** — violations found per enabled standard. Standards
  marked *partial* only cover the code-checkable subset of their controls.
- **Violations list** — each links to the control's official page, with the CWE
  and file:line. `(derived)` marks a LiveReview-authored mapping.
- **Security-rules toggle on comments** — each flagged comment in the Findings tab
  has a quiet "N security rules" toggle in its header. Click it to expand the
  matching controls (for example `OWASP Top 10 A03:2021`) and the CWE, each
  linking to its official page; `*` marks a LiveReview-derived mapping.
- **False positives** — the automated review can be wrong. An organization owner
  (signed-in session, not an API key) clicks **False positive** next to a finding
  and must give a reason. The finding moves out of the violations and counters
  into a separate **Marked as false positive** section, showing who marked it
  (name and email), when, and why; **Reopen** counts it as a violation again
  (also needs a reason). The same actions are on each comment: expand its "N security rules" toggle and use **Mark CWE-N as false positive** (or **Reopen**); a dismissed comment's toggle reads "False positive" and shows who, when and why. Non-owners see the decision read-only, plus a note that only owners can change it. Decisions are append-only: nothing is edited or
  deleted, **Show triage history** lists every decision, and each one is a
  `review.security_finding.triage` audit event. Certificates issued afterwards
  carry the same attributed section in the PDF and signed JSON; certificates
  issued earlier are unchanged. A decision is tied to the file, line and CWE, so
  it re-applies if a re-scan reports the same finding at the same place.
- **Scan certificates** — **Issue certificate** snapshots the result (what was
  checked, which standards and versions, every violation) into an Ed25519-signed
  record. Download it as a PDF or as the signed JSON (the JSON is the
  authoritative record). Anyone can verify a certificate id at
  `/api/v1/certificates/<id>/verify`; the public result shows only validity,
  outcome and the signed hash, never code or findings. Issuing needs a
  signed-in session and the review to be completed, and is audited.

A certificate is the result of an automated AI review of the changed code. It is
not an audit or a compliance certification.

## Blast-radius scoring and ordering

Reviews run through the git-lrc CLI upload their own blast-radius report. PR
reviews started from LiveReview (UI, API, MCP, the PR list) get one from a
server-side job that runs alongside the AI review, so the scores can appear a
little after the findings. When either exists, the diff viewer
(`DiffViewerPanel`) orders hunks by a risk score instead of plain diff order.
The score blends three dimensions:

- **Blast Radius** — how far the change can reach (callers, entry points,
  repository hotspots, architectural layers).
- **Review Priority** — how much scrutiny it needs (complexity, duplication,
  missing test coverage).
- **Finding Severity** — the most severe AI finding on the hunk
  (`critical`/`warning`/`info`), blended in at ~10% weight so a critical
  security bug outranks a trivial one.

The "Score: Whole" / "Score: Per file" / "Diff order" control switches between
the whole-diff ranking, per-file ranking, and original diff order. Each hunk's
breakdown panel (Summary and Math Mode tabs) shows the exact math behind its
score, including the finding-severity contribution. Math Mode follows the
report's roll-up formula: older reports show the linear subtotal sum, while
current reports show the saturating `sqrt(sum(symbols))` step and, when a
cross-repo bonus was added after scoring, an explicit adjustment step.

When the repository has **Related Repos** configured, the panel also shows
**Impacted related repos** cards. Each card shows the related repository's
friendly `full_name` as a blue underlined link (with an open-in-app arrow) to
that repository's LiveReview settings page, a `related repo` badge, and the
matched route(s) as visible monospace chips — routes are never hover-only. A
`Routes (N)` / **show all** control expands the full list when a card has more
than two. Matches that crossed a URI version segment carry a `version match`
badge. The **Cross-repo impact** signal sentence that names the repository is
linked to the same settings page, so the line explaining the score is
navigable too.
If the related repo's handlers call further linked repos, a collapsed
**Extended impact chain** control expands to the path (this repo → B → C) with
the route at each hop.

The same cards/routes also appear for CLI-originated reviews (`lrc review`):
the CLI matches its own diff's outbound calls against the related repositories'
indexes and uploads the enriched report, so the hosted page shows identical
data. In the local `lrc` review UI, the repository name links to the provider's
web page (there is no in-app Explore page locally); everything else — visible
routes, `show all`, badges, chains, blue chart branches — matches this page.

The per-symbol **Sunburst** and **Flamegraph** charts draw the call hierarchy
and, when the symbol reaches a linked repository, that repository as an extra
blue branch with its matched route(s) beneath it. Blue means cross-repo reach,
not a caller. Each breakdown opens on the highest-scoring symbol that has
something to draw (a caller graph or a related repo), so a class with only
text references does not hide the chart behind a manual step; step with the
◂/▸ controls to see each symbol.

### Risk assessment

The grey info bar under the title has a **Risk assessment** stat, coloured by
level like the per-change risk badges in Findings: **High risk** / **Moderate
risk** / **Low risk** / **Minimal risk** (from the highest risk score across the
changed code), **Calculating...** while the server is still scoring (it
updates on its own), **Failed** (red), **Skipped** (amber), or **Not
available** (grey).

Click the bar (or rest the pointer on it for 2 seconds) to expand it. The
**Risk assessment** column then shows:

- **When ready** — the highest score, how many changes and files were scored,
  the count of changes per level (High / Moderate / Low / Minimal), and the
  riskiest files (when more than one file was scored).
- **When failed or skipped** — the reason in plain words and how to fix it:
  - Repo too large for the cache, or risk assessment turned off → owners/super
    admins get an "Open Repo Cache settings" link (Settings → Storage → Repo
    Cache).
  - Couldn't access the repository (e.g. expired connector token) → a "Check
    connector" link.
  - Scoring engine not installed, scoring failed, diff failed, or took longer
    than 15 minutes → admins check the worker logs.
  - Low disk space on the server.
  Members are told to ask an admin.
- **When not available** — why: not a PR/MR review, the PR's base is older
  than the 13 months of history kept, the PR has no changes, or no result
  arrived within 15 minutes.

## Related pages

- [Reviews list](reviews-list.md)
- [New Review](new-review.md)

## Learn more (public docs)

- [Turn findings into tickets and follow-up tasks](https://hexmos.com/livereview/docs/livereview/mcp/usecases/turn-findings-into-tickets)
