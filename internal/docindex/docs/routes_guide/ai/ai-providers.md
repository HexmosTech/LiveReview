# AI Providers

**Route(s):** `/ai`, `/ai/:provider`, `/ai/:provider/:action`,
`/ai/:provider/:action/:connectorId`
**Component:** `ui/src/pages/AIProviders/AIProviders.tsx`

## Purpose

Manage AI connectors — the LLM backends (Gemini, OpenAI, Anthropic,
Ollama, DeepSeek, AWS Bedrock, etc.) LiveReview uses to run code reviews.
Lists supported providers (fetched from a backend catalog,
`getAIProviderCatalog`), lets the user configure connectors for each, and
holds org-wide review AI settings (`getReviewAISettings` /
`updateReviewAISettings`, e.g. which connector is the default).

## Who can access it

Any authenticated org member can view; adding/editing connectors is
typically an owner/admin action (enforced server-side).

## Key actions

- Browse supported providers and their connection requirements.
- On an AppSumo plan, the **LiveReview AI Model** card shows how much of the
  one-time 30K free LOC on our model is left; once it is used up, add your own
  key here (an own key is always used first). The helper model (Adaptive
  Review) always needs your own key on AppSumo plans. See
  [AppSumo Redemption](../licenses/appsumo-redeem.md).
- Add/edit/delete an AI connector, including provider-specific forms (e.g.
  Ollama, Bedrock have dedicated forms for their unique config).
- Set org-wide review AI settings / adaptive review behavior
  (`AdaptiveReviewInfo`).
- **Review Performance** section: optionally set a preferred max concurrent
  batches and/or review timeout (seconds) for this org's reviews. Leave
  blank to use the instance default. Always clamped server-side to the
  instance-wide ceiling set in
  [Settings → Storage → AI Review Performance](../settings/storage.md) - an
  org can turn these down, never above what the instance allows.
- View usage tips (`UsageTips`) for getting good review quality.

## Related pages

- [New Review](../reviews/new-review.md)
- [Settings](../settings/settings-overview.md)

## Learn more (public docs)

- [Integrations — AI connector management (BYOK): Gemini, OpenAI, Claude, DeepSeek, OpenRouter](https://hexmos.com/livereview/docs/git-lrc/configure/integrations)
