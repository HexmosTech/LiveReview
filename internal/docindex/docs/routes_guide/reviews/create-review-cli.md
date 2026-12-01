# Create Review via CLI

**Route:** `/reviews/create-cli`
**Component:** `ui/src/pages/Reviews/CreateReviewCLI.tsx`

## Purpose

Standalone onboarding page (reachable from the mega menu's "Create via CLI"
entry) that walks a user through installing and using `lrc`, the git-lrc CLI
tool that triggers reviews from `git commit`. Shows the same onboarding
content as the dashboard's floating banner (via the shared
`OnboardingSteps` component) but landed on directly instead of appearing as
an overlay on the dashboard. Reuses the dashboard's cached data query so
visiting right after the dashboard doesn't refetch.

## Who can access it

Any authenticated org member, on every plan including Free. **Configure** in
the setup steps opens AI Providers; a Free org adds its own AI key there.

## Key actions

- Copy the CLI install command (pre-filled with the org's onboarding API key
  when available).
- See live onboarding status: CLI installed?, AI provider connected?, first
  review run yet? Orgs that run on the LiveReview AI Model (AppSumo, and plans that include it) don't see the
  "Configure AI" step at all — there is nothing to set up — so the steps are Install CLI, then
  Preview Review Comments. An AppSumo org whose free LOC on our model is used up (and has no
  AI key of its own) sees an "Add your AI key" step first.

## Prerequisites

- **Production URL must be configured** (Settings → Instance). A warning
  banner is shown if it is missing — the install command includes
  `LRC_API_URL` which depends on the correct production URL being set.

## Related pages

- [Dashboard](../dashboard.md)
- [Create Review via MCP](create-review-mcp.md)
- [New Review](new-review.md)

## Learn more (public docs)

- [Install git-lrc in one minute and activate local hooks](https://hexmos.com/livereview/docs/git-lrc/get-started/install)
- [What git-lrc does and where it fits in your workflow](https://hexmos.com/livereview/docs/git-lrc/get-started/intro)
- [Typical developer workflow with git-lrc enabled](https://hexmos.com/livereview/docs/git-lrc/concepts/workflow)
