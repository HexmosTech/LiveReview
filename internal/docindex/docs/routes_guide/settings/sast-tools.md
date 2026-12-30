# Settings → SAST Tools

**Route:** `/settings#sast-tools`
**Component:** `ui/src/pages/Settings/ThirdPartyToolsTab.tsx`
**Who sees it:** organization owners and super admins on paid plans, LiveReview Cloud only

## Purpose

Chooses the organization's default **Static Application Security Testing (SAST) tools** — static linters and security scanners that run alongside AI reviews on LiveReview Cloud paid plans across these areas:

- **Security Scanning:** `semgrep`, `bandit`
- **Secret Scanning:** `gitleaks`, `trufflehog`, `detect-secrets`
- **Dependency Vulnerabilities:** `osv`, `trivy`
- **Code Quality:** `ruff`, `eslint`, `golangci-lint`
- **Infrastructure & IaC:** `tfsec`, `hadolint`
- **CI/CD Pipeline:** `actionlint`
- **API & Schemas:** `openapi`, `spectral`

The active catalog is shown on this tab alongside each tool's credit multiplier
and status. Enabled tools run automatically alongside AI reviews (filtered by
path only if you configure `include`/`exclude` globs) and deduct credits (the
sum of multipliers for tools that run) from the organization's monthly credit
pool. These settings serve as the organization baseline: owners can override them
per repository in [Repository Settings](../explore/repository-settings.md) or in
git via `.lrc/policy/sast.toml` (when both configure the same tool, whichever
changed more recently wins).

## Key actions

- **Credit Pool & Limits** — see remaining vs. monthly credits, total active
  multiplier, and estimated reviews available under the current selection
  (period-by-period findings and credits are also on the
  [Dashboard](../dashboard.md)).
- **Toggle tools** — enable or disable default SAST tools for the organization,
  then save to apply changes and update Dashboard metrics.

## Related pages

- [Settings overview](settings-overview.md)
- [Repository settings](../explore/repository-settings.md)
- [Plan & Usage](plan-and-usage.md)
- [Review detail](../reviews/review-detail.md)
