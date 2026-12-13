# Settings → Sharing

**Route:** `/settings#sharing`
**Who sees it:** org **owner** (or super_admin) (`canManageCurrentOrg` in
`ui/src/pages/Settings/Settings.tsx`).

## Purpose

Control the read-only review share links that let people without an account look
at a single review.

## Key actions

- **Public links** (toggle) — on by default. Turning it off disables every
  existing public link immediately; turning it back on restores the ones that
  were not revoked or expired. Sign-in links are not affected.
- **New links expire after** — number of days. Empty means they never expire.
  Members can still choose a different expiry per link. Press **Save changes**.
- **Active public links** — every unrevoked link in the organization, with its
  URL (copy or open), review, creator, expiry, view count, and **Revoke**.

Creating, revoking and viewing links, and changing these settings, are recorded
in the audit log. Creating and revoking need a signed-in session; API keys are
rejected.

## Related pages

[Settings overview](settings-overview.md), [Review detail](../reviews/review-detail.md)
