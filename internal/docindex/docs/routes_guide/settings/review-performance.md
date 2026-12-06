# Settings → Review Performance

**Route:** `/settings#review-performance`
**Who sees it:** any org member (under **Review & AI** in the Settings sidebar)

## Purpose

Set this organization's own preferred concurrency and timeout for AI
reviews. Both are optional soft preferences: the server always clamps them
to the instance-wide ceiling set by an admin in
[Settings → Storage → AI Review Performance](storage.md), so an org can turn
them down, never above what the instance allows.

## Key actions

- **Preferred concurrent batches**: how many review batches run against the
  AI provider at once. Lower it if your provider rate-limits you. The badge
  shows the value in effect right now.
- **Preferred review timeout (seconds)**: how long a review may run before it
  is stopped.
- Leave a field blank to use the instance default (shown as the
  placeholder), then click **Save Performance Settings**.

These were previously on the [AI Providers](../ai/ai-providers.md) page.

## Related pages

[Settings overview](settings-overview.md), [Storage](storage.md),
[AI Providers](../ai/ai-providers.md)
