# AppSumo Redemption

**Route:** `/appsumo/redeem` (reached only from AppSumo, through
`/api/v1/appsumo/oauth/callback`, which redirects here with `?token=…`,
`?error=…` or `?status=already_linked`)
**Component:** `ui/src/pages/AppSumo/AppSumoRedeem.tsx`
(`AppSumoWelcome` for signed-out visitors, `AppSumoRedeem` once signed in)
**Who sees it:** anyone arriving from AppSumo, **cloud mode only**. There is
no menu entry: buyers get here by clicking **Redeem** on their AppSumo purchase.

## Purpose

Attach a lifetime AppSumo license to a LiveReview organization. The
organization moves to its AppSumo tier for life, with unlimited users:

| AppSumo tier | Reviewed LOC per month |
|---|---|
| 1 | 100K |
| 2 | 200K |
| 3 | 400K |
| 4 | 800K |

The monthly LOC limit resets at the start of each calendar month. AppSumo
plans are **bring your own AI key**: the first 30K LOC of reviews (one time,
per organization) run on the LiveReview AI Model for free; after that,
reviews, Livi chat and the helper model use the organization's own key
(OpenAI, Gemini, Anthropic, DeepSeek, OpenRouter or Ollama). An own key, once
added in [AI Providers](../ai/ai-providers.md), is always used first.
Until then, Livi also answers on the LiveReview AI Model (Livi chats don't count toward the 30K; only
reviews do). The Slack, Discord and Teams bots follow the same rule on every message, and ask for your own key
once the free LOC are used up and none is set. Livi's chat page then says "Your free LOC on our model is used
up" with an **Add an AI provider** button that opens AI Providers.

## Who can claim

A signed-in user who is an **owner** of the organization (a member with the
owner or super_admin role in that organization; a super admin's global access
to other organizations does not count). Organizations that already have an
AppSumo license, or have an active, pending or scheduled Razorpay
subscription, can't take one. An unpaid Razorpay checkout that was opened but
never paid is cancelled automatically during the claim.

## Key actions

- Signed out: **Continue with GitHub** (returns here after sign-in), or the
  Google, LinkedIn and email buttons under "Or sign in with". The page has the
  same layout and text as the GitHub sign-in page (/gh-login), plus "Lifetime
  deal powered by AppSumo" and the AppSumo logo in small grey text under the card.
- Signed in, owning exactly one organization that can take the license (every new buyer), in the same
  browser that clicked **Redeem** on AppSumo: the license is activated automatically, with no click, and
  the success screen shows the tier, the free LOC and the next steps. Owning several, or opening the redeem
  link in another browser (for example one copied or sent to you): choose the organization and
  **Activate license**. If automatic activation fails (for example a Razorpay subscription), the picker is
  shown with the reason.
- After activating: **Connect repositories** (the GitHub App), or add your own AI key. Users on
  GitLab, Bitbucket, Gitea or Azure DevOps use the "Connect it here" link under the buttons, which
  opens Git Providers.
- If the license is already linked: members are taken straight into that
  organization; non-members are told to ask its owner or support.
- Signed in with nothing to redeem (for example signing in again later): you
  go straight to the dashboard.

## Common problems

- *"This redemption link has expired or was already used"*: links last 30
  minutes and work once. Click **Redeem** on AppSumo again.
- *"AppSumo has not finished activating this license yet"*: wait a minute and
  redeem again.
- *Razorpay subscription conflict*: cancel the Razorpay plan and wait for the
  period to end, or choose another organization.
- To change tier, upgrade on AppSumo (Settings → Plan & Usage has the link).
  Refunded licenses move the organization back to the Free plan.

## Related pages

[Settings → Plan & Usage](../settings/plan-and-usage.md),
[AI Providers](../ai/ai-providers.md),
[Get started with GitHub](../get-started-github.md)
