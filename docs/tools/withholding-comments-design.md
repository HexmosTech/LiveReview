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
6. Simple and Advanced modes: `Simple` orders categories only. `Advanced` reveals the `Severity` column with independent multi-select chips (`Info`, `Warning`, `Critical`) and flags rows already covered by an earlier row for the same category.
7. Trade-off: quick to ship and easy to understand without tuning numeric weights. Does not yet factor in blast radius or production errors.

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

- Show at most 2 or 3 withheld rows built directly from saved finding fields with zero extra LLM calls.
- Columns: `Source` (`AI` or `SAST (<tool>)`), clickable `Line`, `Category`, and `Severity`.
- Action links: `Post remaining comments` and `View all findings in LiveReview`.
- Multiple iterations: keep the newest review summary open and collapse older review summaries inside `<details>` blocks.

## Open Questions

1. Should withheld findings still count toward Auto Approve risk scores? Current view: yes, so hiding comments on code lines never hides risk.
2. When `source` is `both`, should `Post remaining comments` reuse per-comment markers (`tools_posted_to_provider`) so retries never post duplicates?
3. When should Option 2 or Option 4 signals (production errors, blast radius, CWE mapping) layer on top of Option 3 rules?
