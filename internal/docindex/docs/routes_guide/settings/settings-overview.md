# Settings

**Route:** `/settings/*` (tab selected via URL hash, e.g. `/settings#users`)
**Component:** `ui/src/pages/Settings/Settings.tsx`

## Purpose

Central hub for org and instance configuration, organized into permission-gated
tabs. Which tabs are visible depends on the user's role
(`super_admin`/`owner`/`member`) and deployment mode (cloud vs self-hosted).

## Tabs (visibility-gated)

| Tab | id | Who sees it |
|---|---|---|
| Account | `account` | every authenticated user (self-service, no role gate) |
| Instance | `instance` | super_admin, or org owner (self-hosted only) |
| SMTP | `smtp` | super_admin or org owner, self-hosted only |
| Storage | `storage` | super_admin, or org owner (self-hosted only) |
| Managed AI | `managed-ai` | super_admin, cloud only |
| Deployment | `deployment` | super_admin or org owner |
| License | `license` | super_admin or org owner, self-hosted only (tab absent in cloud) |
| SSO | `sso` | super_admin or org owner, self-hosted only (tab absent in cloud) |
| Prompts | `prompts` | super_admin, or org owner/member |
| Auto Approve | `auto-approve` | org owner (or super_admin) |
| Sharing | `sharing` | org owner (or super_admin) |
| Security Standards | `security-standards` | org owner (or super_admin) |
| PR Comments | `pr-comments` | org owner (or super_admin) |
| SAST Tools | `sast-tools` | org owner (or super_admin), paid plan, cloud only |
| Learnings | `learnings` | any org member |
| Review Performance | `review-performance` | any org member |
| API Keys | `api-keys` | any org member |
| MCP Integration | `mcp` | any org member |
| User Management | `users` | any org member (read-only for non-owners) |
| Integrations | `integrations` | any org member (cloud mode shows an "Enterprise only" notice instead of connect options) |
| Plan & Usage | `subscriptions` | any org member, cloud mode only |

The default tab (when no hash is set) is the first visible tab for that
user's role. Subscription sub-routes (`/settings-subscriptions-overview`,
`-breakdown`, `-assign`, `-portfolio`) render the Settings page pinned to
the `subscriptions` tab.

## Related pages

Each tab has its own file in this folder: [Account](account.md), [Notifications](notifications.md), [Instance](instance.md),
[SMTP](smtp.md), [Storage](storage.md), [Deployment](deployment.md),
[License](license.md), [SSO](sso.md), [Managed AI](managed-ai.md), [Prompts](prompts.md), [Auto Approve](auto-approve.md), [Security Standards](security-standards.md), [Sharing](sharing.md), [PR Comments](pr-comments.md), [SAST Tools](third-party-tools.md),
[Learnings](learnings.md), [Review Performance](review-performance.md),
[API Keys](api-keys.md), [MCP Integration](mcp-integration.md),
[User Management](user-management.md), [Integrations](integrations.md),
[Plan & Usage](plan-and-usage.md).
