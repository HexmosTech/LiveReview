# Settings → Plan & Usage

**Route(s):** `/settings#subscriptions`, plus the sub-tab deep links
`/settings-subscriptions-overview`, `/settings-subscriptions-breakdown`,
`/settings-subscriptions-assign`, `/settings-subscriptions-portfolio`
(all render `Settings.tsx` pinned to the `subscriptions` tab)
**Component:** `ui/src/pages/Settings/SubscriptionTab.tsx`
**Who sees it:** any org member, **cloud mode only** — the tab is registered
under `isCloudMode()` in `Settings.tsx`, so self-hosted instances never show
it (they use [Settings → License](license.md) instead)

## Purpose

The org's cloud billing home: which plan you're on (e.g., `Free (30k LOC)`, `Team (100k LOC)`, or AppSumo tiers), what you've used against quota (lines of code billed, monthly **SAST tools credits** on paid plans, and 7-day free trial status), and the billing period.

> **Note on seats.** Per-seat licensing is deprecated — this page is not where
> you make room for a new team member. Adding users is unlimited and happens
> in [User Management](user-management.md). The assignment UI described below
> survives for orgs on older seat-based subscriptions.

## Sub-tabs

| Sub-tab | Deep link | Shows |
|---|---|---|
| Overview | `/settings-subscriptions-overview` | Current plan, status, billing period |
| Breakdown | `/settings-subscriptions-breakdown` | Usage against quota, itemized |
| Control | `/settings-subscriptions-assign` | Cancellation, downgrade, payment link, and legacy access assignment |

The Control sub-tab links out to the standalone advanced assignment page at
`/subscribe/subscriptions/:id/assign` — legacy seat-based plans only.

## Key actions

- View current plan, usage breakdown, and billing period.
- Cancel or downgrade the subscription (`CancelSubscriptionModal`).
- Open the payment link.
- Upgrade the plan (links to [Subscribe](../subscribe.md)).

## AppSumo plans

Organizations on an AppSumo lifetime tier (`appsumo_t1`–`appsumo_t4`) see a
different Overview and Control view, with two separate meters. Every review
counts against both:

- **This month**: reviewed LOC against the tier's monthly cap (100K, 200K,
  400K or 800K), with the date it resets (the 1st of each month).
- **Free AI allowance**: how much of the one-time 30K LOC on our model is
  left. It never resets. Once it is used up (marked **Used up**), reviews run
  on the organization's own AI key. A key added earlier is used first.

The page also shows a **Lifetime** and **Unlimited users** badge and a
**Change tier on AppSumo** button that opens the purchase on AppSumo. While
the numbers load the meters show a placeholder, and if loading fails there is
a **Retry** button. There is no cancel, renew, seat, currency, expiry or
Razorpay checkout for these plans: the tier is changed on AppSumo. Breakdown
works the same as for every plan.

The billing chip in the navbar shows the same two numbers. Its popover has a
**Free AI allowance** row, its upgrade buttons read **Change tier on AppSumo**,
and once the allowance is used up the chip adds "own AI key".
See [AppSumo Redemption](../licenses/appsumo-redeem.md).

## Related pages

[Settings overview](settings-overview.md), [Subscribe](../subscribe.md),
[AppSumo Redemption](../licenses/appsumo-redeem.md),
[Settings → License](license.md),
[License Management](../licenses/license-management.md)
