# Livi Chat — SAST Tools, Credits & Comment Withholding Design

## Problem

LiveReview now supports 15 Cloud SAST scanners, per-tool credit pools, per-repository overrides, and organization PR comment withholding rules. The same underlying **MCP layer** powers **Livi Chat** (Web Chat, Slack, Discord, Microsoft Teams) as well as external AI clients (**Claude Desktop, Claude Code, OpenCode, Cursor**).

Today, only Livi's built-in help documentation knows about these features. Neither Livi Chat nor external MCP clients can inspect or update SAST tools and withholding rules, query SAST runs and credit spend cleanly via `dbctx`, or guide users straight from the Livi page to connect Claude/OpenCode in seconds.

Key gaps today:

1. **Livi & external MCP clients cannot view or change SAST tool settings.** The org-level and per-repository SAST tool endpoints are not registered in MCP, so users cannot list enabled scanners or turn tools on or off from Livi, Claude, or OpenCode.
2. **Livi & external MCP clients cannot view or update PR comment withholding.** The `pr-comments-policy` endpoints are not registered in MCP, and `PUT` currently rejects API keys (browser session only), which would block Claude/OpenCode/bots unless intentionally scoped or handled cleanly.
3. **`dbctx` terminology has no SAST, scanner, credit, or withholding vocabulary.** The terminology list only maps LOC, LRC, blast radius, org, repo, and PR/MR — it misses SAST terms (`scanner`, `linter`, `static analysis`, all 15 tool names/categories), `tool_credit_ledger`, monthly tool credits, `tool_result` runs, and withheld comments.
4. **Livi's router (Call #0) has no SAST or withholding examples.** Requests like *"enable semgrep"* or *"which scanner found the most issues?"* need clear examples so Call #0 never misroutes between `action`, `analytics`, and `product_guidance`.
5. **No quick "Connect Claude / OpenCode" flow on the Livi page.** MCP setup instructions currently live in Settings → MCP Integration and require creating an API key separately, instead of offering a visible shortcut on the Livi Chat page with easy copy-paste setup.
6. **UI-only diff viewer features must stay out of Livi actions and SQL.** Diff viewer filter trees, `?hide=` URLs, comment card formatting, and share dialogs belong in help docs only.

---

## How Livi Works (The 3 Parts)

Every message sent to Livi (from Web Chat, Slack, Discord, or Teams) starts with a small **Classifier (Call #0)** that sends the message to one of **three active branches**:

```mermaid
flowchart TD
    U["User message (Web, Slack, Discord, Teams)"] --> C0{"Call #0: Classify Intent"}

    C0 -- "1. action<br/>(Live setup & changes)" --> ACT["Call #1: Action (MCP Tools)<br/>Calls LiveReview MCP APIs<br/>(Shared with Claude / OpenCode)"]
    C0 -- "2. analytics<br/>(Counts, rankings, trends)" --> ANA["Call #2 + #3: Analytics (Read-Only SQL)<br/>Uses dbctx schema + terminology<br/>Outputs Vega-Lite charts or CSV"]
    C0 -- "3. product_guidance<br/>(How-to & UI navigation)" --> GUIDE["Product Guidance (Built-in Docs)<br/>Searches Settings & Review guides<br/>(Already active)"]

    ACT --> RES["Response to user"]
    ANA --> RES
    GUIDE --> RES
```

1. **`action` (Live State & Operations via MCP):** Calls LiveReview's MCP tools for current setup, live balances, or requested changes (with confirmation before writes). Because the same MCP server backs Livi **and** external clients (Claude Desktop, Claude Code, OpenCode, Cursor), adding these endpoints unlocks both at once. Never uses SQL.
2. **`analytics` (Metrics & Trends Over Time via `dbctx` + Read-Only SQL):** Uses `dbctx` + `terminology` to pick relevant `org_id`-scoped Postgres tables, runs read-only aggregation queries, and returns interactive Vega-Lite charts or CSV exports. Never uses raw-row API pagination.
3. **`product_guidance` (How-To & Documentation):** Searches LiveReview's embedded documentation for UI navigation and plain-English explanations (already updated for SAST tools, SAST credits, `.lrc/policy/sast.toml`, PR comment withholding, and Dashboard charts).

---

## Goals

1. **Drive everything from real user questions** across three personas (CTO / Leadership, Engineering Manager, and Individual Developer) before finalizing SQL hints and MCP schemas.
2. Keep Livi focused strictly on **four areas**: **Comment Withholding**, **SAST Tools Configuration**, **Tool Metrics**, and **SAST Credits** (plus clean connector/MCP usability from Claude and OpenCode).
3. **Update `dbctx` terminology** so plain words (`scanner`, `linter`, `SAST`, tool names, `credits`, `withheld`, `held back`) map accurately to the real Postgres tables and JSON fields.
4. **Expose scoped MCP endpoints** once so both **Livi Chat** (Web/Slack/Discord/Teams) and **external MCP clients** (Claude Desktop, Claude Code, OpenCode) can inspect and manage SAST tools and PR comment withholding safely.
5. **Surface easy MCP connection instructions right near Livi Chat** (*"Connect from Claude / OpenCode"* shortcut + smooth copy-paste config) and verify local Claude/OpenCode MCP connectivity end to end.
6. Coordinate with **Lince** and **Athreya** on SAST pipeline/credit/policy details so terminology, edge cases, and permissions match how SAST actually runs.

---

## 25–30 Core Questions Across Personas (Drives Design)

### High Level — CTO / VP Engineering
1. *"How many SAST credits have we used vs. our monthly plan limit?"* (`action` / `analytics`)
2. *"Which repositories or SAST scanners are consuming most of our monthly credits?"* (`analytics`)
3. *"What is the monthly trend of SAST findings vs. AI findings across our org?"* (`analytics`)
4. *"Are SAST secret scanners (`gitleaks`, `trufflehog`, `detect-secrets`) enabled org-wide?"* (`action`)
5. *"What is our current PR comment withholding policy, and is it turned on?"* (`action`)
6. *"How many critical or security findings did our SAST scanners catch this quarter?"* (`analytics`)
7. *"How much credit burn happens per PR on average, and will our current tier cover next month?"* (`analytics`)
8. *"How many comments are being withheld vs. posted inline across the organization?"* (`product_guidance` / `analytics`)

### Mid Level — Engineering Manager / Tech Lead
9. *"Which SAST tools ran most often this week, and how many findings did each report?"* (`analytics`)
10. *"Which SAST scanners are failing, timing out, or returning errors recently?"* (`analytics`)
11. *"Which scanners are returning zero findings (clean runs) vs. real signal across repos?"* (`analytics`)
12. *"Which repositories use custom SAST overrides vs. inheriting org defaults?"* (`action` / `analytics`)
13. *"Turn on `semgrep` and `trivy` for our payments repo."* (`action`, confirm first)
14. *"Change our PR comment withholding cap from 10 to 5 comments."* (`action`, confirm first)
15. *"Set withholding to cover SAST only in advanced mode."* (`action`, confirm first)
16. *"Which categories get withheld most often (Maintainability vs. Security)?"* (`analytics`)
17. *"Compare SAST tool findings across our top 5 active repositories."* (`analytics`)
18. *"What is the credit multiplier of each enabled SAST tool right now?"* (`action`)

### Individual Level — Developer (Livi, Claude Desktop, OpenCode)
19. *"Which SAST tools are currently enabled on repo X?"* (`action`)
20. *"Enable `ruff` and disable `eslint` for repo X."* (`action`, confirm first)
21. *"Did `gitleaks` or `bandit` run on review #15394, and what did they find?"* (`action`)
22. *"How many SAST credits are left this month before reviews stop running scanners?"* (`action`)
23. *"Why were some comments withheld on my PR, and how can I view all of them?"* (`product_guidance` / `action`)
24. *"How do `.lrc/policy/sast.toml` overrides interact with Repository Settings?"* (`product_guidance`)
25. *"Show all critical SAST findings from my reviews in the last 14 days."* (`analytics`)
26. *"How do I connect Claude Code or OpenCode to LiveReview via MCP?"* (`product_guidance` + Livi UI shortcut)
27. *"Connect my local GitHub/GitLab repo or check my active connectors via MCP."* (`action` — verify existing connector tools still work smoothly from Claude/OpenCode)

---

## `dbctx` Terminology Gaps to Add

Following `dbctx`'s `terminology.json` format (`term`, `aliases`, `targets`), add verified mappings for:

- **`sast` / `linter` / `scanner`:** aliases like `SAST`, `SAST tools`, `static analysis`, `scanner`, `scanners`, `linter`, `linters`, `security scan`, plus tool/category words (`semgrep`, `bandit`, `gitleaks`, `trufflehog`, `detect-secrets`, `ruff`, `eslint`, `golangci-lint`, `osv`, `trivy`, `hadolint`, `tfsec`, `actionlint`, `openapi`, `spectral`) → `review_events` (`event_type = 'tool_result'`, `data`) joined to `reviews`.
- **`tool credits`:** aliases like `SAST credits`, `tool credits`, `credit usage`, `credit burn`, `credit balance`, `credit limit`, `multiplier` → `org_billing_state.tool_credits_used_month`, `org_billing_state.tool_credits_limit_month`, `tool_credit_ledger.credits_deducted`, `tool_credit_ledger.breakdown`.
- **`withheld comments`:** aliases like `withheld`, `withheld comments`, `held back`, `posted comments`, `comment withholding`, `pr comments policy` → `orgs.settings` (`pr_comments`) and review comment delivery status (`posted` vs `withheld`).

*(Every target table/column must be validated against live `dbctx` schema rules so none are rejected at startup and all analytics queries remain strictly `org_id`-scoped.)*

---

## MCP Client & Livi Chat UX Notes

- **Verify external MCP clients end to end:** Test LiveReview's `/api/mcp` endpoint directly from local **Claude Code / OpenCode / Antigravity / Cursor / Codex** (using an API key) to verify tool discovery, SAST reads/writes, and connector workflows still work cleanly without dead tools.
- **Livi Chat "Onboard your agent to LiveReview" UI (done on `/chat`):** Added a Cloudflare-style **Onboard your agent to LiveReview** pill button (`ui/src/pages/Chatbot/MCPConnectCard.tsx`, shared by `/chat` and `/chat-debug`) featuring 5 animated harness icons (Claude, OpenCode, Antigravity, Cursor, Codex) and a hover-only dismiss `(×)`. Clicking once reuses or creates one `agent-mcp` standard key (`sessionStorage` + unused stale-key cleanup) and auto-copies a single-sentence self-setup prompt pointing agents to `https://hexmos.com/livereview/agent-setup/prompt.md` (`hexmoshomepage/public/livereview/agent-setup/prompt.md`) with the instance's `/api/mcp` URL and token.

---

## Action Checklist & Open Questions

1. **Sync with Lince & Athreya:** Confirm exact edge cases in SAST `tool_result` payloads, credit ledger rows, and `available_tools` org visibility.
2. **Session vs. API key on `PUT /api/v1/orgs/:org_id/pr-comments-policy`:** Today, updating PR comment withholding rejects API keys (browser session only). Decide whether an owner-scoped API key from Claude/OpenCode/Livi should be permitted to update PR comment policy, or stay read-only (`GET`) outside browser sessions.
3. **Final MCP + `dbctx` implementation:** Once questions, terminology targets, and permission rules are signed off, wire the backend SAST/withholding/credit MCP endpoints, Call #0 classifier examples, and `terminology.json` (and record Claude Code / OpenCode setup walkthrough videos for the `/chat` onboarding pill).
