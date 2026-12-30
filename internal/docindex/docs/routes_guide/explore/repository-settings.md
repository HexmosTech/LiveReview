# Explore → Repositories → Repository settings

**Route:** `/explore/repositories/:repoId/settings`
**Component:** `ui/src/pages/Explore/RepositorySettings.tsx`

## Purpose

Settings for one repository, laid out like the main Settings page: sections
on the left, the selected section on the right. Open it from the gear icon in
the Actions column of [Explore → Repositories](repositories.md).

## Who can access it

Any authenticated org member, for repositories in their own organization.
Changing settings (clearing the repo cache, editing Auto Approve policies, or
configuring repository SAST Tools) needs an org owner or super admin.

## Sections

- **Repo cache** (`#repo-cache`) — whether the server has a cached copy of the
  repo (used to score PR risk), its size and when a review last used it. Org
  owners and super admins can **Clear cache**; the repo is cloned again on its
  next PR review. If a review is using it right now, clearing is refused until
  it finishes. When the repo cache is turned off for the server, the section
  says so and admins get a link to Settings → Storage → Repo Cache.
- **Auto Approve** (`#auto-approve`) — override this repository's auto-approve
  policy (inherit the org default, or set a repo-specific mode and risk
  threshold: Conservative, Balanced, Aggressive or Custom). See [Settings → Auto Approve](../settings/auto-approve.md).
- **Security Standards** (`#security-standards`) — choose which security
  standards (OWASP, PCI DSS, ASVS, …) are checked on this repository's reviews.
  Each standard is Inherit (follow the organization setting), Always on or
  Always off. Inherit shows the value it resolves to, e.g. "Inherit (on)" when
  the organization has the standard on, so you can see it without leaving the
  page. Only organization
  owners can change it. The organization defaults live in
  [Settings → Security Standards](../settings/security-standards.md); a review's
  Security standards panel links straight to this section.
- **Related Repos** (`#related-repos`) — link other repositories (from any
  connected provider, in the same organization) whose code should be
  considered together when scoring blast radius - e.g. a frontend repo that
  calls a backend repo's API. LiveReview looks for matching routes/handlers
  across linked repos and folds any cross-repo impact it finds into the PR's
  blast-radius report as an "Impacted related repos" chip list. The heading's
  info button opens a collapsed-by-default panel listing the language tiers
  and cross-repo link types the analysis supports (best/good/basic, plus
  HTTP, gRPC, GraphQL, tRPC and async/channel links). Org owners and super
  admins can add or remove links; any member can view the list.
- **SAST Tools** (`#sast-tools`) — visible on Cloud paid plans
  only. Lets owners configure which static analysis tools run during **pull
  request reviews and connected `lrc` CLI reviews** on this repository
  (persisted under `repositories.settings->'tools'` with an `updated_at`
  timestamp), with two synchronized modes:
  - **Simple** — a sortable, filterable, paginated table (matching Reviews
    column filters for Tool search, Category multi-select, and Status
    multi-select) where each tool can be toggled individually on or off.
  - **Advanced** — a CI/CD-style TOML editor (`Copy tools.toml` exports directly as `.lrc/policy/sast.toml`) supporting `enabled`, `include`, and `exclude` path globs, a `Configure tool` category-search popup (`Ctrl+Space`), `Ask LLM`, `TOML quick help`, quick presets, a live effective table, and interactive path-glob testing.
  Organization defaults stay intact as the base list, and Repository UI
  (`custom`) + `.lrc/policy/sast.toml` merge on top — resolving overlapping
  tools in favor of whichever configuration was modified most recently. See
  [Settings → SAST Tools](../settings/sast-tools.md).

## Related pages

- [Explore → Repositories](repositories.md)
- [Settings → Storage](../settings/storage.md)
- [Settings → SAST Tools](../settings/sast-tools.md)
