# PR Comments Settings

**Route:** `/settings#pr-comments`
**Component:** `ui/src/pages/Settings/PRCommentsTab.tsx`

## Purpose

Choose which comments LiveReview posts on pull request code lines.

Use this when pull requests receive many comments, especially with SAST tools enabled. Turn it on, set a comment limit, and put your most important categories first. Comments left off the code lines still save in LiveReview and link from the PR summary.

## Key actions

- Turn `Withhold extra comments` on or off (off by default).
- Set `Withhold comments only from`: `SAST` (on by default), `AI`, or both. At least one stays selected.
- Set `Post at most` (`10` default, any number `1` or higher), or select `No limit` to post every comment that meets the category rules.
- Manage ordered rules under `Category priority`: start with ten default categories, click `Add rule`, remove rows, click a category name to change it, and drag the grip icon or use arrows to reorder. Higher rows post first. Hover the `i` icon beside a category for its summary and subcategories. Choose `Info`, `Warning`, or `Critical` multi-select chips in the `Severity` column in both `Simple` and `Advanced` modes. Switch to `Advanced` to also show the `Confidence` column (`Low`, `Medium`, `High` multi-select chips per row). Duplicate-row warnings (`Already covered by`) mark rows covered by an earlier rule.

## Current status

Preview mode only: changes save in the browser (`localStorage`) until the backend endpoint is connected.

## Who can access it

Organization owners and super admins (`canManageCurrentOrg`).
