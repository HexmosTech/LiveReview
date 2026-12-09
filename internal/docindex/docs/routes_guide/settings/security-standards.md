# Settings → Security Standards

**Route:** `/settings#security-standards`
**Who sees it:** org **owner** (or super_admin) (`canManageCurrentOrg` in
`ui/src/pages/Settings/Settings.tsx`). Members cannot change it.

## Purpose

Choose which security standards every review is checked against. Supported
standards: OWASP Top 10 (2021 and 2025), CWE Top 25, OWASP ASVS 4.0.3, PCI DSS
4.0.1 (Req 6.2.4), NIST SSDF 1.1 (PW.5), NIST SP 800-53 Rev 5 (SI-10) and ISO/IEC
27001:2022 Annex A 8.28.

When a standard is enabled, the review asks the model to tag each security
finding with a CWE id. LiveReview then maps that CWE to the standard's controls
from a cited catalog (the model never invents control numbers). Violations show
on the review page, as chips on each comment, and as a footnote on the comment
posted to the PR/MR.

## Precedence

A **repository override** beats the **organization** setting, which beats the
**instance default**. A repository set to *Inherit* follows the organization.
Each row shows where its effective state comes from.

## Layout

- **Organization** — one toggle per standard, with a coverage badge
  (*full* or *partial*: partial means only the code-checkable subset of that
  standard's controls can be detected).
- **Instance default** — shown to instance administrators (super_admin, or owner
  on self-hosted). Used by organizations that haven't set their own value.
- **Repository overrides** — search/select a repository, then set each standard
  to *Inherit*, *Always on* or *Always off*.

## Inspecting the stored rules and stats

Each standard row shows a one-line summary: number of controls, distinct CWEs, official vs derived
mappings, and how many findings your organization has had against it (and in how many reviews).
Click **Inspect rules** to open a read-only dialog (any member can open it; Escape closes it) with:

- stat tiles: controls, distinct CWEs, mappings, official/derived split, your org's findings, reviews
  affected, controls hit, and findings dismissed as false positives;
- every control with a link to the official rule; expand a control to see its mapped CWEs, grouped by
  provenance (official or derived, the cited source and version, who vetted it and when, and any
  derivation note). Mappings still marked "human security sign-off pending" say so here;
- a filter by control, title or CWE number, a basis filter (all/official/derived) and an
  "only controls with findings" toggle.

Catalog counts are instance-wide; usage counts cover only your organization.

## Mapping honesty

Only OWASP, MITRE and OWASP ASVS publish CWE mappings (*official*). PCI DSS,
NIST and ISO publish none, so those mappings are LiveReview-authored and marked
*derived* wherever they appear (chips show `*`, certificates say so). Results
are automated and AI-assisted: they flag potential violations; they are not a
compliance certification.

## Changes are audited

Org, repository and instance changes are recorded in the audit log
(`settings.security_standards.update`, `repository.security_standards.update`).
Changes require a signed-in session; API keys are rejected.

In **Repository overrides**, once a repository is selected, an "Open … settings" link goes to that repository's Security Standards section under Explore (which links back here and shows the organization value for each standard).

## Related pages

[Settings overview](settings-overview.md), [Review detail](../reviews/review-detail.md),
[Auto Approve](auto-approve.md)
