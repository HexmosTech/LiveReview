# PR Comment Withholding Logic (Settings & Pre-Post Filtering)

This document explains in plain English how the **PR Comments** withholding setting is saved and how LiveReview decides which issues to post or withhold **before** sending inline comments to GitHub/GitLab.

## Flow

```mermaid
flowchart TD
    S["1. Settings UI: Owner sets enabled, source, mode, cap, and priority rules"] --> A["2. API validates and saves policy to Postgres"]
    A --> R["3. Review runs: AI + SAST tools run in parallel and merge"]
    R --> D1{"Policy enabled?"}
    D1 -- "No (else)" --> P_ALL["Keep order, tag all posted, send inline to PR"]
    D1 -- "Yes (if)" --> D2{"Issue source covered by policy?"}
    D2 -- "No (else)" --> UNGOV["Keep eligible to post (never withheld)"]
    D2 -- "Yes (if)" --> D3{"Found in rule dictionary?"}
    D3 -- "No (else)" --> W1["Tag delivery_status = withheld"]
    D3 -- "Yes (if)" --> SORT["Sort by rule order, severity, then confidence"]
    SORT --> D4{"Within cap limit?"}
    D4 -- "Yes (if)" --> P_CAP["Tag delivery_status = posted"]
    D4 -- "No (else)" --> W2["Tag delivery_status = withheld"]
    UNGOV --> SAVE["Save priority-ordered comments to Postgres"]
    P_CAP --> SAVE
    W1 --> SAVE
    W2 --> SAVE
    SAVE --> POST["Post 1 combined summary first, then posted inline comments"]
```

---

## 1. Saving the Withholding Setting

An organization owner opens **Settings → PR Comments** and configures:
- **Enabled (`enabled`)**: turns withholding on or off.
- **Source (`source`)**: which issues are covered (`"sast"`, `"ai"`, or `"both"`).
- **Mode (`mode`)**:
  - `"simple"`: checks **Category** + **Severity**.
  - `"advanced"`: checks **Category** + **Severity** + **Confidence**.
- **Max inline cap (`cap`)**: maximum inline comments allowed per PR across governed issues (for example, `3`, or `null` for no limit).
- **Priority Rules (`rules`)**: ordered list of categories (array position `0` posts first) with allowed severities and confidences.

### Saved Policy Shape in Postgres

Stored per organization in `public.orgs.settings` under the `pr_comments` key:

```json
{
  "enabled": true,
  "source": "sast",
  "cap": 3,
  "mode": "advanced",
  "rules": [
    {
      "category": "Security",
      "severities": ["warning", "critical"],
      "confidences": ["medium", "high"]
    },
    {
      "category": "Maintainability",
      "severities": ["warning", "critical"],
      "confidences": ["medium", "high"]
    }
  ]
}
```

- **Save**: `PUT /api/v1/orgs/:org_id/pr-comments-policy` validates the rules, normalizes values, saves to Postgres, and logs an audit event (`settings.pr_comments.update`).
- **Load**: `GET /api/v1/orgs/:org_id/pr-comments-policy` returns the saved policy (or defaults if none is saved yet).

---

## 2. Withholding Logic Before Sending Comments

In a review, AI and SAST tools run in parallel (streaming live updates to `public.review_events`). Once both finish and duplicates are removed, LiveReview loads the organization's `pr_comments` policy and runs it **once** across the merged list:

1. **Check 1 — Policy Enabled & Source**
   - `if` `enabled` is `false` → keep original order, tag all `"posted"`, and post normally.
   - `else`:
     - Any issue whose source (`"ai"` or `"sast"`) is **not** covered by `source` stays `"posted"` (never withheld).
     - Covered issues go through dictionary lookup and `cap`.

2. **Check 2 — Dictionary Lookup (`simple` vs `advanced`)**
   - Build a lookup dictionary from `rules` once (keeping the earliest rule index if a category appears twice):
     - `"simple"` mode key: `category|severity`
     - `"advanced"` mode key: `category|severity|confidence`
   - `if` the issue is not found in the dictionary → tag `delivery_status = "withheld"`.
   - `else` → keep it as a candidate with `(ruleIndex, severityRank, confidenceRank)`.

3. **Check 3 — Priority Sort & Single Cap**
   - Sort matched candidates using dictionary ranks:
     1. `ruleIndex` (top rule in `rules` first)
     2. `severityRank` (`critical` > `warning` > `info`)
     3. `confidenceRank` (`high` > `medium` > `low`)
     4. Original order on ties
   - `if` `cap` is `null` or the candidate fits within `cap` → tag `delivery_status = "posted"`.
   - `else` (over `cap`) → tag `delivery_status = "withheld"`.

4. **Save in Priority Order, Then Post (Summary First)**
   - The sorted list (with `delivery_status` on each item) is saved to Postgres (`public.reviews.metadata->'review_result'->'comments'`) **before** posting.
   - **1 combined PR summary comment** is posted **first** (with a withheld table and `?hide=0.w` / `?hide=0.w.<base36(skip)>` links when anything is withheld), followed by the `"posted"` inline comments sent to GitHub/GitLab.

---

## 3. Viewing & Filtering Withheld Comments in the Review UI

- **Comments Row in Issue Filters**: When withheld comments exist on a review, **Posted** and **Withheld** chips appear inside **Issue Filters** (both active by default, with an info tooltip and **Settings** link).
  - Toggling either chip filters between posted and withheld findings; deselecting both still keeps the diff files visible.
  - **Reset Filters** resets both attribute filters and the **Posted** / **Withheld** chips back to all findings.
- **Unified `?hide=` URL Format**:
  - Delivery state and skip count share the same `?hide=` query parameter as attribute filters: `<base36-mask>.<delivery>.<base36-skip>`:
    - `?hide=0.w` — Withheld comments only
    - `?hide=0.w.3` — Withheld comments, skipping the top `3` already shown in the PR summary table
    - `?hide=0.p` — Posted comments only
    - `?hide=0.n` — Both Posted and Withheld deselected
  - Legacy `?view=withheld&skip=N` links remain supported on decode for older PR comments.

### Example Saved Comment

```json
{
  "id": "c-104",
  "source": "SAST Tools",
  "tool": "eslint",
  "category": "Maintainability",
  "severity": "warning",
  "confidence": "medium",
  "delivery_status": "withheld"
}
```
