# Features Implemented in This PR

Plain-English walkthrough of every feature added or updated from SAST/third-party tools integration through Share Review Link improvements.



## 1. SAST / Third-Party Tools Integration

**Where it is available**
- Cloud mode only, and only for paid plans. Free plans and self-hosted deployments do not see the tools settings tab, tool UI, or tool APIs.
- The catalog of 15 launch tools is managed externally (not editable via the LiveReview API). If no tools are registered, the UI explains that tools are currently unavailable.

**How settings and `.lrc/` configs work together**
- **Org defaults (Settings → Third-Party Tools):** An org owner or super admin enables or disables tools for the organization.
- **Per-repo overrides (Explore → Repository Settings):** For PR reviews (and connected CLI reviews), an owner can leave a repo inheriting org defaults or switch it to custom mode to turn specific tools on/off and customize file/rule globs.
- **Repo lookup reuse:** Extracted `master`'s existing `crossrepolink` repository matcher into `ResolveReviewRepository` so connected CLI reviews can also pick up per-repo SAST overrides from `public.repositories`.
- **Repo config file (`.lrc/policy/sast.toml`):** LiveReview checks the repository for `.lrc/policy/sast.toml` across GitHub, GitLab, Bitbucket, Gitea, and Azure DevOps.
- **Merge and conflict resolution:** Org enabled tools act as the base. Custom repo UI settings and the repo's `.lrc/` policy file merge on top. When both exist and disagree on a tool, whichever was updated more recently (by timestamp) wins, and the winning source is recorded in review metadata.
- **TOML editor with live validation:** Repository Settings includes a TOML editor with quick help and a server-side preview/validation endpoint that reports syntax errors (with line and column) and flags unknown tool names before saving.

**How tools execute during a review**
- Only enabled tools whose file types match the changed files in the diff are selected.
- Changed files are zipped per tool (1 MiB per file cap and 6 MB total archive cap to fit AWS Lambda's synchronous limit). If the diff is too big, truncation is recorded.
- Before running, tool credits are checked and deducted atomically.
- Tools run concurrently alongside the AI review (up to 15 tools at once per review, scaling naturally with how many parallel reviews are running), invoking AWS Lambda with timeouts and retries on transient failures.
- As each tool finishes, its findings stream into the UI immediately. If a tool fails, a failure event is recorded without breaking the AI review.
- While a review is still running, partial results appear live. If AI output is invalid, LiveReview falls back to a raw excerpt instead of failing the whole review.

**How findings are classified and posted**
- Raw tool rule IDs are mapped to LiveReview's standard Category, Subcategory, Severity, Confidence, and Type using a 3-tier pipeline:
  1. Instant in-memory rules for known common checks.
  2. A persistent database cache of previously learned mappings.
  3. The main Leader AI model for brand-new rules (whose result is saved to the DB cache so future runs reuse it at zero LLM cost).
- Once both AI and all tools finish, tool findings are deduplicated against AI comments and posted to the Git provider with structured tool name and tool category attribution. Posting is paced to avoid rate limits and uses per-comment markers so retries never post duplicates.

---

## 2. Tool Credits, Billing, and Free Trials

- **Monthly tool credits:** Paid plans have a monthly tool credit allowance with an atomic usage ledger and non-negative constraints. Usage resets automatically when the billing period rolls over.
- **Tool run estimates:** Replaced vague "unlimited reviews" wording with realistic tool run estimates based on credit usage.
- **Billing & dashboard visibility:** Tool credit usage is returned by the billing API and shown in **Settings → Subscription**. On the Dashboard, SAST tool status and daily accumulated runs, findings, and credits (`Day / Week / Month / All`) are stored in `dashboard_cache` alongside the other dashboard metrics (refreshed every 2 minutes, on manual Refresh, and when org tool settings change).
- **Free trials & upgrades:** Extended the 7-day free trial to all paid plans, added trial upgrade detection and checkout flow, and reset tool credits automatically when an org changes plans.

---

## 3. PR Comment Withholding Policy

**Configuration (Settings → PR Comments)**
- Org owners can turn comment withholding on or off, choose which source it applies to (`sast`, `ai`, or `both`), pick a mode (**Simple**: Category + Severity, or **Advanced**: Category + Severity + Confidence), set a maximum number of inline PR comments (or leave it unlimited), and order priority rules.
- The **Save** button sits in the top-right header, stays disabled when there are no changes, and lights up when edits are pending.

**How withholding decides what gets posted**
- After AI and SAST finish, merge, and deduplicate, issues from sources *not* covered by the policy stay eligible to post.
- Covered issues are looked up against the rule dictionary. Anything not matching a rule is marked `withheld`.
- Matching issues are sorted by:
  1. Rule order (top rule first)
  2. Severity (critical > warning > info)
  3. Confidence (high > medium > low)
  4. Original order on ties
- Items within the max cap are marked `posted`; everything past the cap is marked `withheld`.
- Results are saved in priority order before posting. LiveReview posts **one combined summary comment first** (showing posted vs withheld counts and a link back to view withheld items in LiveReview), followed by the allowed inline comments.
- A background worker can also post remaining withheld comments later without duplicating comments already on the PR.

---

## 4. Unified Filter Tree and Short Shareable Filter URLs

- Every filter dimension — **Source** (AI Review, SAST Tools → category → tool), **Severity**, **Confidence**, **Type**, and **Classification** (Category → Subcategory) — uses one numeric tree with permanent, append-only IDs so saved links never break when new tools are added.
- The review loads findings once and builds the filter index in memory, so toggling any filter is instant with zero extra API calls. Turning a parent on or off updates all children under it automatically.
- Filter state and comment delivery state share a single compact `?hide=<base36-mask>.<delivery>` URL parameter (for example `?hide=0.w` for withheld only, `?hide=0.p` for posted only, `?hide=0.n` when both are deselected). Older `?view=withheld&skip=N` links are still decoded cleanly.

---

## 5. Review Detail Page, Diff Viewer, and Comment Cards

- **Header and analysis panels:** Reorganized Review Detail header with clearer Risk Assessment and Auto-Approve status, a **Share** button beside the status badge, an Accounting panel, and a **Tool Analysis** card with grouped sections, pagination, tool info/docs popovers, tool categories, and a fallback AI badge.
- **Issue Filter Bar:**
  - Shows **Posted** and **Withheld** chips when withheld comments exist (with info tooltip and a direct link to **Settings → PR Comments**).
  - Supports Severity, Confidence, Type, Classification, and Source trees, plus **Reset Filters** (which resets both attribute filters and Posted/Withheld).
  - Deselecting everything keeps the code diffs visible instead of blanking out the file list.
  - **Copy Visible Issues** switches to **No Visible Issues** when nothing is visible.
- **Comment cards:** Content-first layout so the comment text is easiest to read first, with compact metadata on one row below (including Tool and Tool Category in plain sans-serif text and a light yellow Info indicator). Hidden comments are excluded from comment counts, filter counts, and Copy Visible Issues.
- **Summary & scroll:** Summary stays visible unless explicitly hidden. Blast report details and nested scrolling work smoothly inside the diff viewer.

---

## 6. Share Review Dialog and Sharing Settings

- **Stable modal:** Clicking **Share** opens a dialog anchored at a fixed position with a minimum height so nothing jumps vertically when switching between **Anyone with the link** and **Sign-in required**.
- **Anyone with the link:** Keeps the amber public-access warning banner, shows all expiry choices in one keyboard-accessible segmented bar (`Org default (Never)` or `Org default (<N>d)` when set, plus `1d`, `7d`, `30d`, `90d`, and `Never`) with arrow-key navigation, and places a height-matched **Create & copy link** button right beside it. No fake/empty URL box is shown before a link is created. If public sharing is disabled for the org, the message links directly to **Settings → Sharing**.
- **Sign-in required:** Displays the regular org review URL (in sans-serif text instead of monospace) with a **Copy link** button.
- **Sharing settings (Settings → Sharing):** Top-right **Save** button tracks unsaved changes using the same pattern as **Settings → PR Comments**. Default link expiry remains empty (`never`) unless an owner sets a number of days.

