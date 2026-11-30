# Settings → SAST Tools

**Route:** `/settings#sast-tools`
**Component:** `ui/src/pages/Settings/ThirdPartyToolsTab.tsx`
**Who sees it:** Organization **owners** (and super admins) on **paid plans**, **cloud mode only** — gated by `isCloudMode() && Boolean(isPaidPlan) && (isSuperAdmin || currentOrg?.role === 'owner')` in `Settings.tsx`. In self-hosted deployments or on free plans, the tab is hidden and the backend endpoints return `403 Forbidden`.

## Purpose

Enables and configures SAST static analysis tools (linters, security scanners, and formatters) to run concurrently as parallel AWS Lambda worker jobs alongside AI reviews.

Findings produced by enabled tools are normalized through the 3-tier taxonomy classification system, stored as `tool_result` events in `review_events`, and rendered directly within review findings, review summary comments, and the CLI (`lrc`).

## Cloud-Only Architecture

SAST Tools is strictly a **Cloud-only feature** (`isCloudMode()`):

- The Settings tab is visible only in LiveReview Cloud (`isCloudMode()`).
- Backend endpoints (`GET /api/v1/orgs/:org_id/tools` and `PUT /api/v1/orgs/:org_id/tools/:tool_id`) enforce cloud mode via `s.deploymentConfig.IsCloud`. If invoked on self-hosted instances, the server rejects requests with `403 Forbidden` (`{"error": "SAST tools are only available in cloud mode"}`).
- Tool executions are orchestrated as isolated AWS Lambda functions managed by the LiveReview Cloud worker fleet.

## Supported Launch Tools

The platform provides 15 supported launch tools (catalog IDs 1–15):

| ID | Tool Name | Description | Multiplier | Primary Use Case |
|---|---|---|---|---|
| 1 | `ruff` | Fast Python linter and formatter | 1.0× | Python lint/format |
| 2 | `openapi` | OpenAPI and YAML specification validation | 1.0× | OpenAPI/YAML validation |
| 3 | `osv` | Google open-source vulnerability scanner | 1.0× | Dependencies & Supply Chain |
| 4 | `gitleaks` | Git history secret and credential scanner | 12.0× | Secrets & Security |
| 5 | `trivy` | Container and SCA vulnerability scanner | 4.0× | Dependencies & Supply Chain |
| 6 | `trufflehog` | Deep entropy-based secret detection | 12.0× | Secrets & Security |
| 7 | `tfsec` | Terraform security and misconfiguration scanner | 1.0× | Infrastructure & Config |
| 8 | `hadolint` | Dockerfile best practices linter | 1.0× | Containers & Docker |
| 9 | `actionlint` | GitHub Actions workflow linter | 1.0× | CI/CD & Workflow |
| 10 | `golangci-lint` | Go meta-linter suite | 12.0× | Go Code Quality |
| 11 | `spectral` | API style guide enforcement linter | 3.0× | API Schema |
| 12 | `bandit` | Python security scanner (SAST) | 12.0× | Python SAST |
| 13 | `detect-secrets` | Baseline pattern-based secrets detection | 12.0× | Secrets & Security |
| 14 | `semgrep` | Fast multi-language SAST analyzer | 12.0× | Security & Code Quality |
| 15 | `eslint` | JavaScript / TypeScript linter | 12.0× | JS/TS Code Quality |

## Scoping & Configuration Hierarchy

Tool execution follows a layered configuration hierarchy:

- **Organization Default (`orgs.settings->'tools'`)**: Organization Owners (and Super Admins) configure default enabled tools in this tab. The organization list stays intact as the base configuration across reviews.
- **Repository UI Override (`repositories.settings->'tools'`)**: From [Explore → Repository Settings](../explore/repository-settings.md), owners can set a repository to either **Inherit organization default** (`mode: "inherit"`) or **Custom for this repository** (`mode: "custom"`), persisted with an `updated_at` timestamp (managed via `GET/PUT /api/v1/repositories/:repoId/tools`) and applied on PR/MR reviews and connected `lrc` CLI reviews.
- **In-Repo Policy File (`.lrc/policy/tools.toml`) & Timestamp Merge**: Repositories can also include `.lrc/policy/tools.toml` to enable/disable tools or scope them with `include`/`exclude` path globs. Repo UI (`custom`) and `.lrc/policy/tools.toml` both merge over the Organization Default base; when both define the same tool, whichever configuration changed most recently (`repositories.settings->'tools'->'updated_at'` vs `.lrc/policy/tools.toml` commit/file time) wins.

## Credit Pool & Multiplier Model

Tool execution consumes credits from the organization's monthly credit pool (default limit: 50,000 credits/month):

- **Tool Multiplier**: Each tool has an assigned credit multiplier proportional to its container memory allocation and execution timeout:
  $$\text{Multiplier} = \left(\frac{\text{Memory\_MB}}{1024}\right) \times \left(\frac{\text{Timeout\_Seconds}}{2.5}\right)$$
- **Total Review Cost**: When a review runs, the total credit deduction equals the sum of multipliers of all active enabled tools.
- **Budget Tracking**: The tab displays real-time credit consumption, remaining credits, and estimated review capacity (`remainingCredits / totalMultiplier`) before exhausting the monthly pool.

## Key Actions

- **Inspect tool details (`i` button)** — hover over or click the `(i)` button next to any tool name to open a popover showing what the tool does, why it is used, and a link to its official GitHub repository.
- **Toggle tool enablement** — enable or disable any tool using the status toggle switches.
- **Search & filter tools** — filter inline from column headers via the Tool search popover, Category multi-select popover, and Status multi-select popover.
- **Sort tools** — sort the tool catalog by tool name, use case, category, credit multiplier, or enabled status.
- **Paginate catalog** — navigate through tools (`10`, `20`, or `50` items per page).
- **Review credit usage and impact** — inspect current monthly credit usage, progress bar, active total multiplier, and estimated remaining reviews.
- **Save configurations** — commit changed tool statuses in a batch update via `PUT /api/v1/orgs/:org_id/tools/:tool_id`.
- **Discard changes** — reload current settings from the backend by navigating away or refreshing if unsaved changes are pending.

## Related Pages

[Settings Overview](settings-overview.md), [Repository Settings](../explore/repository-settings.md), [Plan & Usage](plan-and-usage.md), [Integrations](integrations.md), [Review Detail](../reviews/review-detail.md)
