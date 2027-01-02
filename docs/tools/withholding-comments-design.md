# Withholding PR Comments Design

## Problem

LiveReview ranks findings by risk in its user interface, showing blast radius, production signals, security standards, and severity. When posting to Git providers (GitHub, GitLab, Bitbucket, Gitea), LiveReview does not apply that priority order yet.

Adding static analysis (SAST) scanners amplifies the gap. While AI review typically produces a handful of comments per pull request, running 15 scanners on a large diff can produce 100 or more findings. Without a withholding rule, minor lint notes sit inline beside critical secret leaks and real bugs.

Key gaps today:

1. PR comment posting ignores blast radius, production errors, and security standards.
2. Sequential per-comment API calls slow down workers, increase rate-limit risk, and flood chat webhooks.
3. Findings from different SAST tools on the same line post separate comments instead of merging.
4. Repeated matches of the same rule post one inline comment per match.
5. The PR summary comment does not summarize withheld SAST and AI findings or link back to LiveReview.
6. If classification fails for a SAST finding, it falls back to low-priority technical debt instead of an unclassified label.

## Goals

1. Keep high-priority comments visible on pull request code lines first.
2. Save every AI and SAST finding in Postgres before withholding anything, so reports, history, and risk scores never lose data.
3. Keep the existing PR description untouched (`livereview:controls` and `livereview:results`).
4. Show withheld findings cleanly inside the PR summary comment with zero extra AI calls and links to view or post the remaining comments.
5. Reduce API calls and chat floods with batch review posting where providers support it.

## Options Considered

All four options save every AI and SAST finding first, merge same-line duplicates, leave the PR description untouched, and collapse older review summaries across multiple PR iterations.

### Option 1: First recorded comments up to a limit (no risk sorting)

Fastest to build. Posts the first recorded inline comments up to the configured cap without risk or category sorting.

- AI only: posts the first recorded AI comments up to the limit and holds the rest for the summary comment.
- AI and SAST together: splits the cap between AI and SAST (for example, 80 percent AI and 20 percent SAST, filling unused AI slots with SAST).
- Trade-off: stops comment floods quickly, yet critical bugs after the cap can be withheld behind minor notes.

### Option 2: Full risk-feature linking

Long-term target that connects CWE, OWASP, blast radius, and production error signals into four priority tiers:

1. Always inline: secrets, critical issues, CWE Top 25 bugs, dangerous rules, and unclassified findings.
2. Risk-linked warnings: warnings in files with production errors, high blast radius, or enabled security standards.
3. Other warnings up to the cap: remaining AI warnings first, then SAST warnings.
4. Summary comment: minor lint, info notes, and everything past the cap.

- Trade-off: aligns PR comments with every LiveReview risk feature, yet requires the most implementation and real-PR testing.

### Option 3: Organization priority rules (chosen first release)

One organization-level setting in `Settings > Review > PR Comments`, off by default until needed.

1. Master toggle (`Withhold extra comments`): off by default so every comment posts on code lines until an owner turns it on.
2. Source choice (`Withhold comments only from`): independent `SAST` and `AI` toggles (`SAST` on by default, at least one stays selected).
3. Flexible cap (`Post at most`): default `10`, any number `1` or higher, or `No limit` (`null`) to post every comment matching the rules.
4. Ordered rule list (`Category priority`): starts with the ten standard categories (`Security`, `Correctness`, `Reliability`, `Compliance & Governance`, `Performance`, `Scalability`, `Cost`, `Architecture`, `Maintainability`, `Developer Experience`). Higher rows post first.
5. Repeatable categories: each row has its own rule ID, so one category can appear more than once in the list (for example, `Security` with `Critical` higher up and `Security` with `Info` lower down).
6. Simple and Advanced modes: `Simple` shows `Category` and `Severity` (`Info`, `Warning`, `Critical` multi-select chips). `Advanced` also reveals the `Confidence` column (`Low`, `Medium`, `High` multi-select chips) and includes confidence in rule matching and duplicate-row checks. All 10 default rows select the right-side two chips (`Medium` + `High` and `Warning` + `Critical`).
7. Backend storage and API: stored in a single `public.orgs.settings->'pr_comments'` JSONB key via `jsonb_set` (no new tables). Exposed at `GET` and `PUT /api/v1/orgs/:org_id/pr-comments-policy`, restricted to org owners and super admins (`PUT` requires a browser session and writes an audit row in the same transaction).
8. Scope and cross-tool cap: runs only on PR review posting paths (never CLI/local reviews). `alreadyPostedCount` is always subtracted from `Cap` across sequential tool runs, including when `source` is `sast`.
9. Trade-off: quick to ship and easy to understand without tuning numeric weights. Does not yet factor in blast radius or production errors.

### Option 4: Weighted variable score and threshold

Assigns numeric weights to every signal variable and posts inline only when a finding reaches the selected threshold level (`Urgent 120`, `Important 75`, `Most 50`, `Everything 0`).

| Variable | Value |
| :--- | :--- |
| Severity | Critical 100, Warning 50, Info 10 |
| Category | Security 30, Correctness 25, Reliability 20, Compliance & Governance 20, Performance 10, Scalability 10, Cost 5, Architecture 5, Maintainability 5, Developer Experience 5 |
| Org multiplier | Security 1.5x, Correctness 1.25x, Reliability 1.25x, Performance 1.1x, others 1x |
| Type | Bug 15, Risk 10, Optimization 3, Code Smell 0, Best Practice 0, Technical Debt 0 |
| Confidence | High 5, Medium 3, Low -10 |
| Production signal boost | +25 in files with active production errors |
| Blast radius boost | +15 inside high blast-radius hunks |
| Security standard boost | +10 when mapped CWE matches an enabled standard |
| Test path discount | -25 in test, mock, or fixture paths |

- Trade-off: combines every signal into one ranking, yet needs extensive real-PR calibration across all scanners.

## Summary Comment Format

Keep the PR description untouched. Inside the review summary comment posted by LiveReview, append only withheld findings (never repeat already-posted inline comments):

- Keep the existing AI Overview, Technical Highlights, and Impact sections unchanged above.
- Single status line outside the arrow: `Posted X of Y comments inline · Z held back` (no AI/SAST breakdown on the summary line).
- Closed arrow `<details><summary>View withheld comments (Z)</summary>...</details>` containing:
  - Short description explaining why comments were held back and how many top rows are shown (`Showing the top N of Z held back.`).
  - Withheld table (`Source | Line | Category | Severity`, max 3 rows, clickable file/line links) with a final `[+M more withheld comments](/#/reviews/<id>?view=withheld&skip=N)` row when truncated.
  - Two emoji action lines below the table: `🔍 [View all Z withheld comments](/#/reviews/<id>?view=withheld)` and `📤 [Post remaining Z comments](/#/reviews/<id>?action=post-remaining)`, followed by `Review #<id>`.
  - In the LiveReview review UI, show a small banner with a `Clear` link that navigates to `/#/reviews/<id>` (keeping browser Back history to return to the filtered view).
- Multiple iterations: keep the newest review summary open and collapse older review summaries inside `<details><summary>Review #<id> (<date> · <inline> inline · <extra> extra)</summary>...</details>` blocks (`FormatCollapsedReviewSummary`).

## Open Questions

1. Should withheld findings still count toward Auto Approve risk scores? Current view: yes, so hiding comments on code lines never hides risk.
2. When `source` is `both`, should `Post remaining comments` reuse per-comment markers (`tools_posted_to_provider`) so retries never post duplicates?
3. When should Option 2 or Option 4 signals (production errors, blast radius, CWE mapping) layer on top of Option 3 rules?
