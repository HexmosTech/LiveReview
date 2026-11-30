# AppSumo Licensing for LiveReview Cloud

## Context
AppSumo (Jarrett, 2026-11-28) wants LiveReview listed on AppSumo Radar with 4 lifetime tiers
(unlimited users). The submission is due by end of next week.

| AppSumo tier | Price | Reviewed LOC / month | Plan code | Matching self-serve slab |
|---|---|---|---|---|
| 1 | $59  | 100K | `appsumo_t1` | `team_32usd` ($32/mo) |
| 2 | $119 | 200K | `appsumo_t2` | `loc_200k` ($64/mo) |
| 3 | $239 | 400K | `appsumo_t3` | `loc_400k` ($128/mo) |
| 4 | $479 | 800K | `appsumo_t4` | `loc_800k` ($256/mo) |

AppSumo charges buyers and pays Hexmos out through the partner portal, keeping 25–40% per transaction.
**No PayPal and no Razorpay integration changes are needed.** Tier prices are set on the listing, not
in code. Confirm in the portal that AppSumo `tier` 1..4 maps to the rows above.

We build **AppSumo Licensing**: a signed webhook receiver plus an OAuth redirect. Together they tie a
purchased `license_key` to a LiveReview org and give that org the tier's monthly LOC limit for life.
**Cloud mode only** (`LIVEREVIEW_IS_CLOUD=true`).

**Decisions already made:**
- Buyers attach the license through the **existing cloud login**. No new password system.
- AppSumo orgs that outgrow their tier **upgrade on AppSumo only** at launch. Razorpay is blocked for
  them. LOC credit packs come in a later phase (see "Later phase").
- An AppSumo license and a Razorpay subscription are **mutually exclusive** per org, enforced
  server-side in both directions: at the HTTP endpoints **and** inside every Razorpay writer of
  `org_billing_state`.

**AI model decision (made 2026-11-28): BYOK, plus a one-time free allowance on our model.**
- AppSumo orgs bring their own LLM key (BYOK).
- Each org gets **30K reviewed LOC once, for life, on "our model"**: the same managed connector the
  Product Hunt launch-trial flow provisions (`EnsureManagedConnector(…, "leader")`, connector
  "LiveReview AI Model", tier `default`). Users see it as "our model".
- **One-time per org.** Claiming again after a refund, or upgrading on AppSumo, never resets it.
- **Only reviews count** toward the 30K: PR reviews, `lrc` CLI reviews and scheduled reviews. Once the
  allowance is used up, reviews and Livi chat need the org's own key. The helper model (Adaptive
  Review) always needs the org's own key, because only the leader's LOC count toward the 30K.
- **Overshoot is accepted.** The allowance is checked before each review with no reservation, so
  reviews already running when it runs out may finish over it.
- The org's own key always wins once it's added, even while allowance remains.
- When the allowance is used up and there is no own key, reviews fail with "Add your AI key to keep
  reviewing", linking to the AI providers page.
- **The monthly tier LOC cap still applies** with BYOK. It's the upgrade hook.
- AppSumo plans **ignore** the launch-trial grant (`free_managed_ai_granted_at`) and use only this
  allowance. After a refund the org is on Free and normal Free rules apply, grant included.
- The AppSumo listing does **not** mention BYOK. The post-sign-in AppSumo page explains it (step 8).
  - *Risk to accept knowingly:* buyers who expected unlimited hosted AI may ask for refunds or leave
    reviews saying so. The redeem page copy has to make it clear before they claim.

Why this needs code and not just flags: AI selection is chosen by plan code.
- `internal/aiselection/aiselection.go:91` checks `planCode == PlanFree30K`.
- Every other plan gets the hosted model through `paidLeaderChoice` (`:156`), including
  `leaderManagedDefaultTier`, which gives a paid org with no connector the managed model.
- Livi chat (`webchat_handler.go:748`, `resolveOrgConnector`) uses the org's first working connector,
  managed or not, and isn't gated by plan at all.

See step 1, "AI selection", and step 6, "Managed allowance".

**Hard rule: no regression to existing Razorpay, free, trial or self-hosted flows.** Every guard
below exists for a specific failure found in review. The "Why" notes say which one.

---

## Facts from the codebase this plan relies on (verified)
- **Plan definitions.**
  - At startup, `SyncPlanDefinitionsFromCatalog` (`internal/license/plan_catalog.go:237`) **replaces**
    `PlanDefinitions` with `config/plan_catalog.json`.
  - It loads every plan whatever its `active` value, and resets `MaxUsers` to -1. The Free member cap
    is the constant `FreePlanMaxMembers`, checked against the plan code `free_30k`, so AppSumo plans
    are unlimited-users automatically.
  - A code that isn't in the JSON normalizes to `free_30k` (`internal/api/plancode/normalize.go:28`).
- **Startup DB preflight.** `server.go:1156` requires `plan_catalog` rows only for `free_30k` and
  `team_32usd`.
- **Quota policy.**
  - Usage settlement resolves a per-plan, per-provider row in `quota_policy_catalog`
    (`storage/license/quota_store.go:110`, called from `internal/license/quota_module.go:422`). With
    no row, it fails with "no active quota policy found".
  - The enterprise plan hit this once already (`20260622180000_seed_enterprise_quota_policy.sql`).
  - Rates were later changed by `20260702130000_*` and `20260905010000/30000_*`.
- **Context metering depends on price.** `quota_module.go:156` computes
  `contextBudgetUSD = MonthlyPriceUSD * ContextBudgetRatio`. When the price is 0, the allowance is 0,
  so `extraEffectiveLOC` is never charged (the guard requires an allowance > 0).
- **Org plan.**
  - The org's plan is `org_billing_state.current_plan_code`.
  - The auth middleware (`internal/api/auth/middleware.go:248`) and `BuildOrgBillingPlanContext`
    load it into `plan_type`.
  - The monthly LOC rollover is lazy (calendar month) and happens in the quota preflight
    (`storage/license/loc_accounting_store.go:252`), so no reset job is needed.
  - `billing_period_end` is shown to clients as `license_expires_at` (`org_service.go:156`,
    `auth/handlers.go:242`).
- **Plan switching.** `PlanChangeStore.ApplyImmediatePlanUpgrade` (`storage/license/plan_change_store.go:95`)
  is a bare UPDATE:
  - no RowsAffected check
  - clears `trial_readonly` but **not** `trial_ends_at`, so the next preflight sets readonly again
  - **has no tests anywhere**
- **Every writer of `org_billing_state.current_plan_code` outside AppSumo:**
  - `internal/license/payment/webhook_handler.go:203`: activation/trial upsert
  - `internal/license/payment/webhook_handler.go:625`: captured-charge upsert
  - `internal/license/payment/subscription_service.go:1568`: confirm-purchase upsert
  - `storage/payment/subscription_store.go:179`: `SyncOrgBillingStateToFreeTx` (terminal cancel,
    `webhook_handler.go:820`)
  - `storage/payment/subscription_store.go:454`: `ReconcileExpiredPendingCancellations`
  - `storage/license/plan_change_store.go`: `ApplyImmediatePlanUpgrade` (`:103`) and
    `ApplyScheduledPlanChange` (`:266`, called by the scheduler at `billing_actions_handler.go:1730+`)
  - `storage/license/loc_accounting_store.go:301`: preflight. It writes back the value it read under
    `FOR UPDATE`, so it is safe.
- **Billing endpoints only check `IsValid()`:**
  - `PreviewUpgrade` `:476`
  - `PrepareUpgradePayment` `:625`
  - `ExecuteUpgrade` `:827`
  - upgrade-request reconcile `:1230`
  - `ScheduleDowngrade` `:1597`
  - `applyDueScheduledPlanChangeWithRazorpay` `:1797`

  `CreateSubscription` already rejects $0 plans (`subscriptions_handler.go:103`), and so does
  `CreateTeamSubscription` (`subscription_service.go:506`).
- **Plan lists.**
  - `getSortedLOCPlansWithResolvedPricing` (`:255`, served as `available_plans`) and
    `getSortedLOCPlans` (`:1691`, used by tests) both loop over the `PlanDefinitions` **map** and sort
    **only by `monthly_loc_limit`**, ignoring `rank`.
  - Equal LOC values therefore come out in random order.
- **UI code that depends on plan codes or the plan list:**
  - `SubscriptionTab.tsx`:
    - `isTeamPlan = !isFree` (`:582-583`)
    - the default upgrade and downgrade choices (`:744-759`)
    - `sortedPlansByLoc`, `currentPlanIndex`, `upgradeHierarchyPlans` and `downgradeOptions`
      (`:1404-1431`)
    - the plan card grid (`:2137`)
    - the expiry display (`:1800`)
  - `Navbar.tsx:242-291` and `Dashboard.tsx:149-160` look up the current plan in `available_plans`.
  - `TeamCheckout.tsx` (`:102-132`, `:257`).
  - `useOrgContext.tsx:138`: `isFreePlan = plan_type === 'free_30k'`. Correct for AppSumo.
  - `PlanBadge.tsx` is **not rendered anywhere**. `LicenseAssignment.tsx` is for Razorpay seats only.
    Leave both unchanged.
- **Cloud login redirect already works for hash routes.**
  - `App.tsx:131-146` saves an unauthenticated user's `#/...` hash (with its query string) in
    `sessionStorage.redirectAfterLogin`.
  - `Cloud.tsx:164-186` navigates there after `ensure-cloud-user`.
  - Hexmos sign-in happens in the same tab (`window.location.href`).
- **Orgs are soft-deleted** (`org_service.go:440`, `is_active = false`). `ON DELETE` clauses never
  fire for them.
- **Audit.**
  - New mutating routes must use `s.audited(...)`. `internal/api/audit_allowlist.go` is closed.
  - The audit middleware does not read request bodies, so raw-body HMAC works.
- **Deploy env.**
  - `scripts/deployment_checks/verify_deploy.py` reads `deploy_env_keys.json`.
  - It rejects keys that are not registered, and rejects registered keys that are empty.
  - `make check-env-*` downloads secrets, so run `make upload-secrets` after editing env files.

---

## Plan of work

### 1. Plan catalog (JSON, DB and Go, kept in sync)

**`config/plan_catalog.json`** (the runtime source of truth) gets `appsumo_t1`..`t4`:
- `monthly_price_usd: 0`
- LOC `100000`/`200000`/`400000`/`800000`
- trial disabled
- `envelope_visibility.show_price: false`
- `feature_flags`: `["appsumo_ltd", "usage_envelope_v1", "byok_required"]`
- `rank`: 11/21/31/41, just above the matching slab
- **new field `metering_price_usd`**: 32/64/128/256. Used only by quota math (see below). Omitted for
  existing plans, where it defaults to `monthly_price_usd`, so they don't change.
- **new field `listed: false`**: excluded from `purchasable`. See step 2.

**Loader** (`internal/license/plan_catalog.go`):
- Add `MeteringPriceUSD` and `Listed` (default `true`) to `PlanCatalogEntry` and `PlanLimits`.
- `SyncPlanDefinitionsFromCatalog` copies them.
- Validation: `metering_price_usd >= 0`. Codes starting `appsumo_` must have `listed:false` and the
  `appsumo_ltd` flag.

**DB migrations.** All four are idempotent `ON CONFLICT` upserts, and each has a `migrate:down`.
1. Upsert the four rows into `plan_catalog` (the FKs from `org_billing_state`, `loc_lifecycle_log`
   and `quota_*` need them).
2. Add `plan_catalog.metering_price_usd INT NULL`. NULL means use `monthly_price_usd`. Set 32/64/128/256
   for the AppSumo rows.
3. **Seed `quota_policy_catalog`** for each `appsumo_tN` and all 11 provider keys. Do it by
   **copying the current rows of the matching slab**:
   `INSERT … SELECT 'appsumo_t1', provider_key, … FROM quota_policy_catalog WHERE plan_code='team_32usd'`.
   That copies today's rates, including the later Gemini changes. Don't copy the original seed values.
   *Why: without these rows, every usage settlement for an AppSumo org fails ("no active quota policy
   found").*

**Quota math** (`storage/license/quota_store.go:110` and `quota_module.go:156`):
- Select `COALESCE(pc.metering_price_usd, pc.monthly_price_usd)` into the policy's `MonthlyPriceUSD`.
- *Why: at a price of 0, context tokens are never metered, so hosted AI cost has no ceiling.*
- Existing plans have NULL, so their behaviour is unchanged. Add a test asserting that `team_32usd`
  settlement output is identical before and after.

**`internal/license/plans.go`:**
- Add the constants and default entries, with the same values as the JSON.
- Add `func (p PlanType) IsAppSumo() bool` (checks the `appsumo_ltd` flag).
- Add `func (p PlanType) IsRazorpayTarget() bool`: valid, not unlisted, not AppSumo. Used by the
  target-plan guards. It deliberately does **not** require a price, because `ScheduleDowngrade` to
  `free_30k` is a valid flow today. Every target accepted before (`IsValid()`) is still accepted.
- Add `func (p PlanType) IsPurchasable() bool`: `IsRazorpayTarget()` and `MonthlyPriceUSD > 0`. Used
  only for the `purchasable` field.
- `PlanLimits` gets `Unlisted bool` (zero value = listed, so no existing plan changes) and
  `MeteringPriceUSD int` (0 = use `MonthlyPriceUSD`), plus `EffectiveMeteringPriceUSD()`.
- The validator enforces that the `appsumo_` code prefix appears **if and only if** the `appsumo_ltd`
  flag does. Storage-level SQL guards rely on the prefix.
- Add `func TierPlan(tier int) (PlanType, error)`.

**AI selection** (`internal/aiselection/aiselection.go`):
- New branch in `selectLeaderAIConfig`, **before** the Free check and `paidLeaderChoice`, taken only
  when `planCode.IsAppSumo()`:
  1. If there is an own-key connector (provider ≠ `aidefault.ProviderName`), use
     `buildBYOKAIConfig(…, "byok_required")`.
  2. Else, if there is a managed connector and `AppSumoManagedAllowanceRemaining(org) > 0`, use
     `buildDefaultAIConfig`, with `ai_execution_source = "appsumo_trial"` set on the config map.
  3. Else, return the error `"Your free 30K LOC on our model is used up. Add your own AI key in AI
     Settings to keep reviewing."`. It must never fall through to `leaderManagedDefaultTier` or
     `hosted_auto`.
- `free_managed_ai_granted_at` is **not** consulted for AppSumo plans.
- Helper (`selectHelperAIConfig`): for AppSumo plans, always skip managed helper connectors. If no own-key helper remains, degrade to leader-only, the same path as the existing "no
  helper connector" case (`aiselection.go:73-76`).
- Every existing plan code takes exactly the paths it takes today. A table test asserts this for
  `free_30k` (with and without the launch-trial grant), `team_32usd`, `loc_*` and
  `enterprise-selfhosted`.

**Livi chat** (`internal/api/webchat_handler.go:748`, `resolveOrgConnector`):
- Only for AppSumo plans with no allowance left, skip managed connectors.
- If none remain, return the existing "No active AI Connector…" error, with the copy changed to
  mention adding a key.
- While allowance remains, chat may use our model, but chat usage does **not** count toward the 30K
  (reviews only).
- Other plans: unchanged.

**Startup checks** (cloud mode only), after `SyncPlanDefinitionsFromCatalog` (`internal/api/server.go:276`):
- Fail fast if any `appsumo_t*` is not `IsValid()` or not `IsAppSumo()`.
- Extend the DB preflight (`server.go:1156`): every `appsumo_t*` must exist in `plan_catalog` and have
  an active `quota_policy_catalog` row for `default`.
- *Why: a code missing from the JSON silently becomes Free (30K LOC, 3-member cap). A missing policy
  row silently breaks billing.*

**Deploy.** `make raw-deploy` copies `DEPLOY_PLAN_CATALOG_FILE` separately. Confirm that the deployed
file contains the new codes.

### 2. Guard existing billing against AppSumo plans

**Deterministic plan order.**
- Both `getSortedLOCPlansWithResolvedPricing` and `getSortedLOCPlans` sort by
  `(monthly_loc_limit, listed before unlisted, plan_code)` (`sortPlanItems`). `PlanLimits` has no
  rank, and this is enough to be deterministic.
- *Why: AppSumo tiers tie on LOC with `team_32usd`/`loc_*`. Map iteration then makes the order, and
  the UI's default choice, random.*

**Plan list fields.**
- Each item gets `purchasable: IsPurchasable()` and `source: "appsumo"|"razorpay"|"free"|"enterprise"`.
- **The UI filters on `source !== 'appsumo'`, not on `purchasable`.** Today's derived lists include
  `free_30k`, which is a downgrade option, and `enterprise-selfhosted`. Filtering on `purchasable`
  would drop them, which would be a regression.
- AppSumo plans **stay in the list**, because Navbar, Dashboard and SubscriptionTab look up the current
  plan from it.
- AppSumo items get no `prices` (price is 0, so that branch is already skipped).

**Target plan check.** `IsValid()` is replaced with `IsRazorpayTarget()` (400) in:
- `PreviewUpgrade`
- `ExecuteUpgrade` (the preview-token target)
- `ScheduleDowngrade`
- `applyDueScheduledPlanChangeWithRazorpay`
- `resolvePlanCodeFromRequest`, which is `CreateSubscription`

Two endpoints are deliberately left without it:
- `PrepareUpgradePayment` uses a signed preview token that `PreviewUpgrade` already checked.
- The upgrade-request reconcile can't see an AppSumo target, because creating one is already
  blocked. Adding a check there would change reconcile behaviour for nothing.

*Why: otherwise a paying user can switch to a $0 lifetime plan.*

**Current plan check (endpoints).**
- If the org's **current** plan `IsAppSumo()`, the endpoint returns 409 with `ErrMsgAppSumoPlan`
  ("This organization's plan is managed by AppSumo. Upgrade your tier on AppSumo.").
  - The check lives in `requirePlanManager`, so it covers `PreviewUpgrade`, `PrepareUpgradePayment`,
    `ExecuteUpgrade`, `UpgradePlan`, `ScheduleDowngrade` and `CancelScheduledDowngrade`.
  - `CreateSubscription` has the same check.
- **`ConfirmPurchase` is not blocked.** It runs after the customer has paid, so a 409 would strand the
  payment. That case is handled by the writer guard below, which skips the billing write and flags it.
- Race safety: the endpoint checks are a first gate. The authoritative check is the writer guard
  below, which runs under the upsert's row lock. Claim locks the same row.

**Current plan check (inside every Razorpay writer).** This is defence in depth, because Razorpay
retries webhooks for about 24h and abandoned `created` subscriptions can be paid later.
- **Implemented as a SQL condition**, `storage/payment.OrgBillingStateNotAppSumoSQL`
  (`current_plan_code NOT LIKE 'appsumo\_%'`), rather than a separate lock helper:
  - upserts get it as `ON CONFLICT … DO UPDATE … WHERE`
  - UPDATEs get it in their `WHERE`

  For non-AppSumo orgs the condition is always true, so the write is byte-for-byte the same. For an
  AppSumo org the write affects 0 rows, under the same row lock, and the writer calls
  `RecordRazorpayWriteSkippedAppSumoTx`.
- Applied to:
  - `webhook_handler.go` trial-window upsert and captured-charge upsert
  - `subscription_service.go` confirm-purchase upsert. When skipped, it also skips provisioning
    managed connectors.
  - `SyncOrgBillingStateToFreeTx`. When skipped, it also keeps the org's managed AI connector, which
    this function otherwise **deletes**.
  - `ReconcileExpiredPendingCancellations`: the UPDATE condition, and the connector DELETE skips AppSumo
    orgs.
- `ApplyScheduledPlanChange` gets no SQL guard. AppSumo orgs can't create schedules (409), the applier
  rejects AppSumo targets, and claim clears any schedule.
- When the org is AppSumo:
  - do **not** write `org_billing_state`
  - still update the `subscriptions` / `user_roles` rows the writer owns
  - write a `license_log` row `razorpay_write_skipped_appsumo`
  - log at ERROR so it gets alerted on

  The Razorpay webhook still returns 200, so Razorpay doesn't keep retrying.
- If money was captured in this case (a `created` subscription paid after the claim), the payment is
  flagged by the ERROR log and the `license_log` row for manual cancel and refund. Automatic
  cancellation is **not** built: claim already cancels `created` subscriptions (step 6), so this case
  should not happen.
- *Why: a late `subscription.cancelled` for an org's old subscription, or a stale checkout link that
  gets paid, would otherwise overwrite the AppSumo plan.*

**Tests.**
- Snapshot the current `available_plans` response with a fixed catalog that has no AppSumo codes.
  Assert that items, prices and order are unchanged apart from the two new fields.
- Run it 50 times to prove the order is deterministic.

### 3. DB migrations for AppSumo state (`db/migrations/`)

**`appsumo_licenses`:**
- `license_key UUID PRIMARY KEY`
- `tier INT NULL` (NULL until known)
- `status TEXT NOT NULL CHECK (status IN ('inactive','active','deactivated'))`
- `org_id BIGINT NULL REFERENCES orgs(id)`. No `ON DELETE` action, since orgs are soft-deleted. See
  step 4, "Admin".
- `superseded_by UUID NULL`
- `prev_license_key UUID NULL`
- `change_plan_url TEXT NULL`
- `last_event_created_at BIGINT NOT NULL DEFAULT 0`
- `last_event_rank SMALLINT NOT NULL DEFAULT -1`
- `claimed_by_user_id BIGINT NULL`, `claimed_at TIMESTAMPTZ NULL`
- `source TEXT NOT NULL CHECK (source IN ('webhook','oauth'))`
- `test BOOL NOT NULL DEFAULT FALSE`
- `created_at`, `updated_at`

Index: `UNIQUE (org_id) WHERE org_id IS NOT NULL AND status <> 'deactivated' AND superseded_by IS NULL`.
- This uses `<> 'deactivated'`, not `= 'active'`, so that a claimed key which is temporarily
  `inactive` still holds the org's slot.
- *Why: during an upgrade the old key stays bound until its `deactivate` arrives. The old row's
  `org_id` is cleared and `superseded_by` is set in the same transaction, so the index never collides.*

**`appsumo_webhook_events`:**
- `id`, `license_key`, `event`, `created_at_ms BIGINT`, `tier`, `test`
- `parent_license_key UUID NULL`
- `applied BOOL`, `outcome TEXT` (`applied|duplicate|stale|test|addon_ignored|error`)
- `payload JSONB` (parsed fields only; never headers or the signature)
- `received_at`
- `UNIQUE (license_key, event, created_at_ms)`

**`appsumo_deliveries`** (debug log, not the ledger):
- One row per request that reached us: every webhook delivery, including ones rejected (bad signature,
  bad payload, too large) and ones whose processing failed and rolled back, plus every OAuth redirect.
- `kind` (`webhook|oauth`), `received_at`, `http_status`, `result` (outcome or error code),
  `error_message`, `license_key`/`event`/`test` (webhooks: only once the signature checks out),
  `raw_body` (webhook body exactly as received once the signature checks out; for a bad signature or a
  too-large body, which anyone can send, only its first 2 KB), `details JSONB` (the timestamp header, cut
  to 64 characters, and `body_bytes`, the bytes read; the org for `already_linked`).
- Never the signature header, the OAuth code or the redemption token.
- Written outside the processing transaction, and a failed write never fails the request.
- Rows older than 90 days are removed by the service (at most once an hour).
- Kept separate from `appsumo_webhook_events` because that table's uniqueness is what turns a retry into a
  duplicate; logging failed attempts there would make AppSumo's retry after an error get skipped.
- To debug: `SELECT received_at, kind, http_status, result, error_message, raw_body FROM appsumo_deliveries
  ORDER BY id DESC LIMIT 20;`

**`appsumo_redemptions`:**
- `token_hash TEXT PRIMARY KEY` (sha256 of 32 random bytes)
- `license_key`, `expires_at` (now + 30 min)
- `consumed_at NULL`, `consumed_by_user_id NULL`

**`org_billing_state` columns for the managed allowance:**
- `appsumo_managed_loc_allowance BIGINT NULL`
- `appsumo_managed_started_at TIMESTAMPTZ NULL`

Rules:
- Both are set **once**, at the org's first successful AppSumo claim, with
  `COALESCE(existing, 30000)` and `COALESCE(existing, NOW())`.
- Nothing ever clears them, so re-claims and tier changes never reset the allowance.
- Existing orgs have NULL and are unaffected. No Razorpay path touches these columns.

**`loc_lifecycle_log` event types** used by AppSumo: `appsumo_claimed`, `appsumo_tier_changed` and
`appsumo_deactivated`. Event keys include the license key and the AppSumo `created_at`, so they are
unique per event and replays are no-ops.

### 4. `storage/appsumo/` (DB only)

**`ApplyEventTx(tx, ev) (outcome, error)`:**
1. Insert the ledger row with `ON CONFLICT DO NOTHING`. **If 0 rows were affected, return `duplicate`
   at once.** No license or plan writes happen.
   - *Why: re-applying a duplicate would run the plan change again and add lifecycle and audit rows.*
2. Make a single conditional UPSERT of the license, applied only when
   `(created_at, rank) >= (last_event_created_at, last_event_rank)`. Otherwise return `stale`.
   - Ranks follow the docs: purchase=0; activate, upgrade, downgrade, migrate=1; deactivate=2.
   - **Status rule:** a `purchase` never lowers `active` to `inactive`. It only sets `tier` and creates
     the row. The SQL is
     `status = CASE WHEN old.status='active' AND ev='purchase' THEN 'active' ELSE new END`.
   - *Why: if the buyer redeems before a retried `purchase` arrives, the claimed key would otherwise
     go `inactive`, and the org could then claim a second license.*

**`SupersedeTx(tx, oldKey, newKey)`:**
- Moves `org_id` to the new key, sets the old key's `org_id = NULL` and `superseded_by = newKey`.
- Precondition: the new key's `org_id IS NULL`. Callers check this first (see step 6).

**Redemptions:**
- `CreateRedemption`.
- `ConsumeRedemptionTx`: `SELECT … FOR UPDATE`, unexpired and unconsumed. It returns distinct errors
  for "consumed" and "expired" (both become 410).

**Lookups:**
- `GetByKey`, `LockByKeyTx` (`FOR UPDATE`), `GetBoundByOrg` (`status <> 'deactivated' AND
  superseded_by IS NULL`).
- `UpsertFromOAuthTx(tx, key, status, tier, changePlanURL, updatedAtMs)`:
  - Inserts the row if no webhook has arrived yet, with `source='oauth'`.
  - Sets `last_event_created_at = updatedAtMs` from `GetLicense.updated_at`, and
    `last_event_rank = 1` when the status is `active`.
  - It never overwrites a row whose cursor is newer.

**Org eligibility: `OrgRazorpayStateTx(tx, orgID) (blocking []string, cancellableCreated []SubRef)`:**
- Blocking:
  - any subscription in `authenticated`, `active`, `pending`, `halted` or `paused`
  - any subscription cancelled-at-period-end that hasn't expired
  - any non-terminal upgrade request or `upgrade_payment_attempts` row
  - a `scheduled_plan_code`
- `created` subscriptions (checkout opened, never paid) are **returned separately as cancellable**,
  not blocking.
- *Why: abandoned checkouts stay `created` forever, and blocking on them would leave the user stuck
  for good.*

**Managed allowance: `AppSumoManagedAllowanceRemaining(ctx, orgID) (int64, error)`.**
- Returns `allowance − used`, floored at 0. Returns 0 when the allowance is NULL.
- `used` is computed from the ledger; nothing on the accounting path changes:
  ```sql
  SELECT COALESCE(SUM(l.billable_loc),0)
  FROM loc_usage_ledger l JOIN reviews r ON r.id = l.review_id
  WHERE l.org_id = $1 AND l.status = 'accounted'
    AND r.metadata->>'ai_execution_source' = 'appsumo_trial'
  ```
  This uses `idx_loc_usage_ledger_org_review`.
- *Why compute it instead of keeping a counter:* the LOC accounting path
  (`loc_accounting_store.go:194`) stays untouched. Chat never has a `review_id`, so it is excluded
  automatically. Only reviews served by the allowance carry the `appsumo_trial` source.
- **Soft cap.** The check runs when a review is selected. A review that starts with allowance
  remaining finishes even if it goes past 30K, so in-flight reviews can overshoot by at most one
  review each. Accepted.
- **Verify before relying on it:** `ai_execution_source` reaches `reviews.metadata` for PR reviews
  (`review_worker.go:529-552`), `lrc` CLI diff reviews (`diff_review.go`) and scheduled reviews
  (`scheduled_review_worker.go`). Add it wherever it is missing.

**Admin (super admin only):**
- `ListLicenses(filter)`.
- `UnbindTx(key)`: sets the org to `free_30k` using the same transaction as deactivate.
- `RebindTx(key, newOrgID)`: same checks as Claim.
- `SetTierTx(key, tier)`: for support, logged.
- *Why: orgs are soft-deleted, so a license bound to a deactivated org would otherwise stay stuck there.*

Update `storage/storage_status.md`.

**Plan store** (`storage/license/plan_change_store.go`):
- **First, write characterization tests for the current `ApplyImmediatePlanUpgrade`.** It has none.
  Cover: the columns updated, the lifecycle row, and the no-billing-row behaviour.
- New `ApplyImmediatePlanChangeTx(ctx, tx, orgID, planCode, lifecycleEventType, eventKey, actorUserID, payload, clearTrial bool) error`:
  - Inserts the billing row with the same transaction (`INSERT … ON CONFLICT DO NOTHING`, using the
    `EnsureOrgBillingState` SQL) and locks it `FOR UPDATE`.
  - Then UPDATEs and **requires RowsAffected == 1**.
  - When `clearTrial` is true, sets `trial_started_at`, `trial_ends_at` and `trial_readonly` to
    NULL/NULL/FALSE.
  - Always clears the schedule and upgrade-grant fields. Recomputes `loc_blocked` against the new
    limit.
- `ApplyImmediatePlanUpgrade` becomes a wrapper around it with `clearTrial=false` and its existing
  event key format. The characterization tests must pass unchanged.
- *Why: the claim silently did nothing when the org had no billing row, and an expired trial
  re-locked the org on the next preflight.*

### 5. `network/appsumo/` (HTTP only)
- **`ExchangeCode`:** `POST https://appsumo.com/openid/token/`, form-encoded, with `client_id`,
  `client_secret`, `code`, `grant_type=authorization_code` and an exact `redirect_uri`.
- **`FetchOAuthLicense`:** `GET https://appsumo.com/openid/license_key/?access_token=…`. Returns
  `license_key` and `status`. **Never log the URL or the token.**
- **`GetLicense(key)`:** `GET https://api.licensing.appsumo.com/v2/licenses/:key` with
  `X-AppSumo-Licensing-Key`. Returns `tier`, `status`, `license_change_plan_url` and `updated_at`.
  - The docs are inconsistent about `/v2`. Verify the path against the API getting-started page and
    with one real call before release.
  - The rate limit is not documented on the pages read, so assume it is low. Call it only from the
    callback and admin tools, never on page loads.
- **`CancelRazorpaySubscription`:** reuse the existing Razorpay network client (no new code here).
  Claim uses it for `created` subscriptions.
- 10s timeouts.
- Update `network/network_status.md` and run `make check-status-doc`.

### 6. `internal/license/appsumo/` (business logic)

**`VerifySignature(keys []string, tsHeader, rawBody, sigHeader)`:**
- Reject when no key is configured, the timestamp is not numeric, or `|now−ts| > 300000 ms`.
- Compute `lowercase_hex(HMAC_SHA256(key, ts+rawBody))` for each configured key and compare with
  `hmac.Equal`.
- Keys are `APPSUMO_PRIVATE_KEY` and, optionally, `APPSUMO_PRIVATE_KEY_PREVIOUS`, so that key rotation
  works (AppSumo re-sends with the previous key after a 401).
- Unit test: the docs' known-answer vector (key `c73455d8-…`, ts `1625165884119`, expected sig
  `461692df…`) with the clock injected.

**`HandleEvent(ctx, ev)`.**
- One transaction for the ledger, the license and any plan change.
- Map the tier with `TierPlan(tier)`.
- An unknown tier on a live event is recorded as outcome `error`, returns 5xx (AppSumo retries about
  every 5 min, 5 times), and logs at ERROR so it gets alerted on.

| Event | Action |
|---|---|
| `test:true` | Signature already verified. Ledger outcome `test`, nothing else. **Change nothing.** |
| any event with `parent_license_key` | Add-on. Ledger outcome `addon_ignored`; no license or org change (no add-ons are configured). |
| `purchase` | Upsert the license with its tier; status `inactive` unless it is already `active`. |
| `activate` | Upsert as `active` with the tier. Creates the row if no `purchase` arrived. The org stays NULL until the buyer claims. |
| `upgrade` / `downgrade` | Upsert the new key as `active` with its tier and `prev_license_key`. Then: **(a)** if the new key is already claimed (the buyer redeemed it first), do nothing more; the old key's `deactivate` frees its org. **(b)** Else, if `prev_license_key` is bound to org X (`org_id` set, `superseded_by IS NULL`): run `SupersedeTx`, then `ApplyImmediatePlanChangeTx(X, newPlan, "appsumo_tier_changed", clearTrial=true)`. **(c)** Else (prev unknown or unclaimed): no org change. |
| `deactivate` | Set `deactivated`. **Only** if the row has `org_id` set and `superseded_by IS NULL`: plan change to `free_30k` (`"appsumo_deactivated"`, `clearTrial=true`) and set `org_id` NULL. A superseded or unclaimed key never touches any org. |
| `migrate` | Ledger only (add-on event; AppSumo doesn't retry it). |

- Act on `event`, never on `license_status` (test payloads differ from live ones), and never on
  `extra.reason`.
- The QA conformance run sends real-looking events for `00000000-aaaa-1111-bbbb-abcdef012345`,
  including `upgrade` with an unknown prev key. Case (c) above returns 200 for it.
- Every applied event records an audit row with `auditRecorder.System(...)`. The recorder is passed
  into the service, not reached through `s`.

**`StartRedemption(code)`** (used by the callback):
1. Exchange the code and fetch the OAuth license.
2. `deactivated` → error `license_deactivated`. `active` and `inactive` are both accepted.
3. If there is no license row, or it has no tier, call `GetLicense` and `UpsertFromOAuthTx`.
4. Cache `change_plan_url`.
5. If the license is **already bound** to an active org, return `already_linked` with that org's id.
   The UI sends members to it, and tells non-members that it's linked to another org and to contact
   that org's owner or support. *Why: the docs say an `active`, linked key should just grant access.*
6. Otherwise create the redemption and return the token.

*Why: the `activate` webhook may still be retrying (about 25 min), and the buyer must not get stuck.*

**`Claim(ctx, c, userID, orgID, token)`.** One transaction:
1. Consume the redemption and bind it to the user (410 if consumed or expired).
2. Lock the license row (`LockByKeyTx`). It must not be `deactivated`, not superseded, and have
   `org_id IS NULL`. Otherwise 409 `already_linked` / `deactivated`.
3. Lock the org's billing row (`FOR UPDATE`, inserting it first if needed). The org must have no bound
   AppSumo license (`GetBoundByOrg`).
4. Run `OrgRazorpayStateTx`.
   - If anything is blocking, return 409 with the specific reason, for example "This org has an active
     Razorpay subscription. Cancel it and wait for the period to end, or claim into another org."
   - If it returns cancellable `created` subscriptions:
     - cancel each through Razorpay **before** the commit (a network call; failure aborts the claim
       with 502 and a retry message)
     - mark each `cancelled` in the same transaction
5. Set `org_id`, `claimed_by_user_id` and `claimed_at`.
6. `ApplyImmediatePlanChangeTx(…, "appsumo_claimed", clearTrial=true)`.
7. **Managed allowance:**
   - set `appsumo_managed_loc_allowance = COALESCE(…, 30000)` and
     `appsumo_managed_started_at = COALESCE(…, NOW())`
   - call `EnsureManagedConnector(tx, orgID, aidefault.ProviderName, "leader")`, the same helper the
     launch-trial flow uses. It is a no-op if the connector exists, and it puts our model at
     `display_order = 1`.
   - *If the org already has an own-key connector, it still wins in aiselection*, because the
     AppSumo branch checks own keys first, whatever the display order.
8. `auditRecorder.RecordTxEcho(c, tx, …)` (fail-closed).
9. Commit.

### 7. API routes (`internal/api/server.go`)

**Cloud-only registration.** Register these routes only when `s.deploymentConfig.IsCloud`. In
self-hosted they don't exist, so they return 404.

**Webhook:** `POST /api/v1/webhooks/appsumo`. Public, registered with `s.audited(...)` (system actor,
no allowlist entry).
- Order of checks:
  1. a key is set, else **503 `not_configured`**
  2. timestamp
  3. read the raw body through `io.LimitReader(64KB)` before any parsing
  4. signature (401 on failure)
  5. parse
  6. `HandleEvent`
- After commit, return 200 `{"success":true,"event":ev}`. That includes the `duplicate`, `stale`,
  `test` and `addon_ignored` outcomes. Our own errors return 5xx. Aim to answer within 10s.
- Never log the body or the signature.

**Callback:** `GET /api/v1/appsumo/oauth/callback`. Public, with a per-IP rate limit (e.g. 10/min).
- No `code` → 200 (this is AppSumo's URL validation).
- Client credentials missing → 302 to `/#/appsumo/redeem?error=not_configured`.
- Otherwise `StartRedemption` → 302 to:
  - `/#/appsumo/redeem?token=…`
  - `?status=already_linked&org=…`
  - or `?error=…`

**Redemption info:** `POST /api/v1/appsumo/redemptions/lookup` with body `{token}`, behind
`RequireAuth`.
- A POST body, not a path parameter, so the token never shows up in proxy access logs.
- Returns the tier, LOC, and the orgs the user can claim into.
- Those orgs are ones where the user is an active **member** with the owner role. A super admin's
  global role does **not** list every org.

**Claim:** `POST /api/v1/appsumo/redemptions/claim`, body `{token}`.
- Session JWT only; API keys are rejected.
- Middleware chain: `RequireAuth` → `BuildOrgContextFromHeader` → `ValidateOrgAccess` →
  `BuildPermissionContext`.
- The role must be owner of that org, taken from `PermissionContext`, never from the client.
- Registered with `s.audited(...)`, action `appsumo.license.claim`.

**GitHub sign-in with `src=appsumo`** (`internal/api/github_app_auth.go`). This is the same flow as
the launch-trial `/gh-login`:
- Allow `appsumo` as a `src` value: `SRC_PATTERN` in `ui/src/pages/Auth/GhLogin.tsx`, and wherever
  the server validates `state.Src`.
- When `state.Src == "appsumo"`, the callback lands on `/#/appsumo/redeem` instead of
  `/get-started/github`. That includes the "nothing installed yet → install on GitHub" round trip,
  which already carries `state.Src` through (`redirectToGitHub(c, state.Src, …)`).
- **Do not** call `grantLaunchTrialManagedAI` for `src=appsumo`. The allowance is granted at claim
  time, only after a valid license is bound.
- Every other `src` value behaves exactly as today. Test this for `launch-trial` and `direct`.

**License info:** `GET /api/v1/appsumo/license`. Org-scoped (full chain). Returns the tier, status
and `change_plan_url` from the DB.

**Admin (super admin, session only):**
- `GET /api/v1/admin/appsumo/licenses`
- `POST /api/v1/admin/appsumo/licenses/:key/unbind`
- `POST /api/v1/admin/appsumo/licenses/:key/rebind`
- `POST /api/v1/admin/appsumo/licenses/:key/tier`

All registered with `s.audited(...)`.

**Why the routes don't depend on configuration.** Registration doesn't wait for the env vars, because
AppSumo issues the private key only from `set_licensing_urls`, and the client credentials only after
both URLs validate. Configuration gaps answer explicitly (503, or an error redirect). That is not a
fallback.

**Env.** Documented in `.env.example` as cloud-only:
- `APPSUMO_PRIVATE_KEY`: the webhook HMAC key, which is also the Licensing API key.
- `APPSUMO_PRIVATE_KEY_PREVIOUS` (optional, for rotation).
- `APPSUMO_CLIENT_ID`, `APPSUMO_CLIENT_SECRET`, `APPSUMO_REDIRECT_URI`.

**Deploy env verification** (`scripts/deployment_checks/`):
- Add an `optional_keys` list to `deploy_env_keys.json` (allowed to be absent or empty) and support it
  in `verify_deploy.py`.
- Register all five `APPSUMO_*` keys there for `prod`.
- *Why: unregistered keys are rejected and registered keys must be non-empty, but the first deploy
  happens before AppSumo issues the key.*
- After editing `.env.prod`, run `make upload-secrets`.

**Audit catalog.** Add these to `internal/auditlog/catalog.go` and `docs/audit-events.md`:
- `appsumo.license.claim`
- `appsumo.webhook.apply`
- `appsumo.tier.change`
- `appsumo.license.deactivate`
- `appsumo.admin.unbind`
- `appsumo.admin.rebind`
- `appsumo.admin.set_tier`

### 8. UI (`ui/src/`). Cloud only, via `utils/deploymentMode.ts`

**`pages/Billing/AppSumoRedeem.tsx`**, route `/appsumo/redeem` in `App.tsx`. It's a public route,
styled like the launch-trial page (`pages/Auth/GhLogin.tsx` / `GetStartedGitHub.tsx`).
- **Logged out:** an AppSumo welcome page.
  - Primary button: "Sign in with GitHub" (`githubAppSignInUrl("appsumo")`).
  - Secondary link: the existing cloud login.
  - GitLab gets a button once a GitLab app exists (see "Later phase"). Don't show a disabled button
    now.
  - Before leaving, save the token in `sessionStorage` under `appsumoRedemptionToken`. Both sign-in
    flows stay in the same tab, so it survives the round trip.
  - The cloud login path is also covered by the existing `redirectAfterLogin` capture
    (`App.tsx:131-146` → `Cloud.tsx:164`). The GitHub path comes back through the `src=appsumo`
    callback (step 7).
- **Logged in:**
  - Read the token from the URL, falling back to `sessionStorage`.
  - Remove it from the URL with `history.replaceState`.
  - Clear `appsumoRedemptionToken` and `redirectAfterLogin` once it has been read.
- **What-you-get copy** (this is where BYOK is explained; the listing doesn't mention it):
  - "AppSumo Tier N · X LOC/month · lifetime · unlimited users"
  - "Your first 30K LOC of reviews run on our model, free. After that, add your own AI key (OpenAI,
    Gemini, Anthropic, DeepSeek, OpenRouter, Ollama) to keep reviewing."
- `status=already_linked`: if the user is a member of that org, switch to it and go to the dashboard.
  Otherwise explain who to ask.
- Call `lookup`. Show "AppSumo Tier N · X LOC/month · lifetime · unlimited users" and an org picker
  (orgs the user owns; personal org by default).
- Claim → success screen. Show the 409/410/502 reasons verbatim.
- After a successful claim, show next steps:
  - connect GitHub repos (reuse `components/GitHubApp/GitHubAppNextSteps.tsx`)
  - "Reviews run on our model for your first 30K LOC"
  - a link to AI Settings for adding a key

**Allowance display:**
- Add `appsumo_managed_loc_allowance` and `appsumo_managed_loc_remaining` to `GET /api/v1/appsumo/license`.
- Show "Our model: N of 30K free LOC left" in:
  - the SubscriptionTab AppSumo view
  - the AI Settings managed-model card (`pages/Settings/ManagedAITab.tsx`), only for AppSumo orgs
- When 0 is left, show "Free allowance used. Add your own AI key." with a link.

**`SubscriptionTab.tsx`:**
- Replace `isTeamPlan = !isFree` (`:583`) with three states: `isFree`, `isAppSumo`
  (`source==='appsumo'` on the current plan) and `isRazorpay`. Check every existing `isTeamPlan` use
  (`:1500`, `:1510`, `:1698`, `:1800`, `:1849-1854`) so the Razorpay rendering stays exactly the same.
- **AppSumo view:**
  - shows a lifetime badge, the tier, a LOC usage bar, the AI mode for the chosen option, and an
    "Upgrade on AppSumo" link (`change_plan_url`)
  - shows no cancel, renew, seat, currency, trial or Razorpay buttons, and **no expiry date**
- **Filter before deriving.** Build `purchasablePlans = available_plans.filter(p => p.purchasable)`
  and use it for:
  - the default choices (`:744-759`)
  - `sortedPlansByLoc`, `maxPaidTrialDays`, `currentPlanIndex`, `upgradeHierarchyPlans` and
    `downgradeOptions` (`:1404-1431`)
  - the card grid (`:2137`)

  Use the full list only to look up `currentPlan` (`:579`, `:1482`).
  - When the current plan isn't purchasable (AppSumo), don't render the upgrade or downgrade sections.
  - Free and Razorpay orgs must see exactly today's cards.

**Other UI:**
- `Navbar.tsx` and `Dashboard.tsx` keep using `available_plans` (which still contains the current
  plan). Label `appsumo_*` as "AppSumo Tier N" in Navbar's label map (`:89-90`) and SubscriptionTab's
  (`:1352-1359`).
- `TeamCheckout.tsx`: if the current plan is AppSumo, show "Upgrade your tier on AppSumo" instead of
  the checkout. The backend also returns 409.
- Expiry: hide `license_expires_at` for AppSumo orgs wherever it is shown for the current org.
- Leave `PlanBadge.tsx` (not rendered) and `LicenseAssignment.tsx` (Razorpay seats) unchanged.
- Do **not** write `user_roles.plan_type` for AppSumo orgs, because Razorpay's expiry jobs own that
  column.
- Admin: an "AppSumo licenses" panel in `pages/Admin/BillingPortfolio.tsx` (list, unbind, rebind, set
  tier), plus a `source` column.

**Mega menu:**
- No entry for the redeem page, since it is reached only through the AppSumo redirect. Say this in
  the PR.
- The billing changes sit under the existing Settings → Subscription entry.
- The admin panel lives inside the existing Billing Portfolio entry.

**Docs:**
- New `internal/docindex/docs/routes_guide/licenses/appsumo-redeem.md`.
- Update the subscription page doc and the billing-portfolio doc.

**Verify** with `npx tsc --noEmit`. No full UI build without asking.

### 9. Tests

**Unit:**
- Signature: the known-answer vector (clock injected); stale, future and non-numeric timestamps; no
  key; the previous key accepted.
- Ordering matrix:
  - a duplicate activate does nothing (outcome `duplicate`, no lifecycle or audit rows)
  - an activate/deactivate tie ends deactivated
  - upgrade → deactivate(prev) keeps the new tier
  - a refund on a claimed key → `free_30k`
  - deactivate on an unclaimed or superseded key → no org change
  - test events → no writes besides the ledger
  - an unknown tier → error
  - a payload with `parent_license_key` → ignored
  - **a purchase after an OAuth upsert or claim → still `active` and still bound**
  - **upgrade when the new key was already claimed into org Y → Y keeps it, X is untouched until
    deactivate(prev)**
  - upgrade with an unknown prev key → 200, no org change
- AI selection (AppSumo):
  - own key present → BYOK, even with allowance left
  - no key, allowance left → managed, with `ai_execution_source = appsumo_trial`
  - no key, allowance used up → the "add your key" error, never `hosted_auto` or the managed default
    tier
  - the launch-trial grant set on an AppSumo org → ignored
  - helper skipped when the allowance is used up
  - chat skips managed connectors when the allowance is used up
- AI selection (existing plans): the table test shows every existing plan code unchanged, including
  `free_30k` with the launch-trial grant.
- Allowance:
  - only ledger rows of `appsumo_trial` reviews count; chat and BYOK reviews don't
  - set once at the first claim
  - a re-claim after a refund doesn't reset it
  - an AppSumo tier upgrade doesn't reset it
  - a review that starts at 29K finishes (soft cap), and the next one is refused
- GitHub callback: `src=appsumo` lands on `/#/appsumo/redeem` and grants no launch-trial AI.
  `src=launch-trial` and `src=direct` are unchanged.
- Quota: `team_32usd` settlement output is identical before and after `metering_price_usd`.
  `appsumo_t1` meters context like `team_32usd`.

**Claim:**
- A brand-new org with no billing row gets the tier.
- An expired-trial org gets the tier, and `trial_readonly` stays false after a preflight.
- Each blocking Razorpay state → 409.
- An org with only a `created` subscription → that subscription is cancelled and the claim succeeds.
  If the Razorpay cancel fails → 502 and nothing changes.
- An org that already has a bound license → 409.
- A member who isn't owner → 403.
- A super admin who isn't a member → the org is not offered, and the claim is 403.
- An API key → rejected.
- A consumed or expired token → 410.
- A concurrent claim and `CreateSubscription` on the same org → exactly one succeeds.

**Regression:**
- Characterization tests for `ApplyImmediatePlanUpgrade` pass before and after the refactor.
- Every billing endpoint rejects `appsumo_*` targets.
- An AppSumo org gets 409 on `CreateSubscription`, `ConfirmPurchase`, upgrade, checkout and
  downgrade.
- **Each Razorpay writer leaves `org_billing_state` unchanged for an AppSumo org:**
  - charged/activated
  - captured charge
  - confirm-purchase
  - terminal cancel
  - expiry reconcile
  - scheduled change

  It still updates `subscriptions`/`user_roles` and writes the skip log row.
- The same writers for a non-AppSumo org behave exactly as today.
- The `available_plans` snapshot is unchanged except for the new fields, and the order is
  deterministic.
- Existing `internal/license/payment` tests pass (run with `-run` filters).
- aiselection table test: every existing plan code resolves as it does today.

**Handler (httptest):** the 401, 503, 200 and 5xx contract; GET callback without `code` → 200; the
callback rate limit.

**Self-hosted:** the routes return 404 and no AppSumo cards appear.

**Commands** (targeted; never bare `go test ./...` or the whole `./internal/api`):
- `go test ./internal/license/appsumo/... ./storage/appsumo/... -count=1 -timeout 120s`
- `go test ./storage/license/... ./internal/license/... -run 'PlanChange|Quota|Catalog' -count=1 -timeout 120s`
- `go test ./internal/aiselection/... -count=1`
- `go test ./internal/auditlog/... -count=1`
- `go test ./internal/api/ -run 'Billing|AppSumo|AvailablePlans' -count=1 -timeout 60s`
- `go test ./internal/license/payment/... -run '<targeted>' -count=1 -timeout 120s`
- `go build ./...`
- `make check-status-doc`

---

## Rollout order
1. **Release 1: guards and characterization tests, no new plans.** Ship the following on their own:
   - deterministic sort
   - `purchasable`/`source` fields
   - the `IsRazorpayTarget` target checks
   - the Razorpay-writer lock helper (a no-op while no AppSumo plan exists)
   - `metering_price_usd` (NULL for every existing plan)
   - the `ApplyImmediatePlanUpgrade` characterization tests
   - the UI "filter before deriving" change

   None of this changes behaviour for existing users.
2. **Release 2: catalog, migrations, AppSumo backend and UI together.** The new plans appear in
   `available_plans` only once the UI already filters them out.
   - *Why: shipping the catalog before the UI filter would show $0 AppSumo cards and could make one
     the default upgrade choice.*
   - Includes `deploy_env_keys.json` with `optional_keys`.
3. **Start the AppSumo submission through Jarrett's link**
   (`partners.appsumo.com/self-submission/?via=jarrett`). Continue it through the AppSumo MCP
   (`list_submissions` → `update_submission`), never with `submit_url`.
4. Set the redemption type to licensing, with plans = the 4 tiers. Confirm the tier numbering.
5. Deploy Release 2 to cloud prod (https). The webhook answers 503 until the key is set.
6. Call `set_licensing_urls` **once**:
   - webhook: `https://<cloud>/api/v1/webhooks/appsumo`
   - redirect: `https://<cloud>/api/v1/appsumo/oauth/callback`

   Put the returned key into `APPSUMO_PRIVATE_KEY` (prod env only), run `make upload-secrets`, and
   reload. Don't call `set_licensing_urls` again, because each call invalidates validation.
7. Run `test_licensing` until it's valid, then `run_licensing_conformance` (bad signature, stale
   timestamp, duplicate activate, upgrade, downgrade, deactivate).
8. The client id and secret appear. Set them in env, upload secrets, reload, and run the OAuth test
   (`get_oauth_test`).
9. Go live end-to-end with developer credits:
   - buy → redeem → sign in with GitHub (new user **and** existing user), and once more through the
     cloud login → claim
   - review on our model → check the "N of 30K left" display → use up the allowance → review fails
     with "add your key" → add a key → reviews resume on BYOK
   - check the monthly LOC cap still applies with BYOK, and that context is metered
   - upgrade on AppSumo → check that the new tier is applied and the old key is superseded
   - refund → org back on `free_30k`
   - redeem again → `already_linked`
10. Preview, get sign-off, then `submit_for_review`.

## Verification
- All tests in step 9 pass.
- Local run with `LIVEREVIEW_IS_CLOUD=true`:
  - Send signed fake webhooks (a small HMAC script) for purchase → activate, plus a duplicate and an
    add-on payload.
  - Run the callback with a stubbed network client and claim in the UI (logged-out start, to exercise
    the existing redirect).
  - Confirm:
    - `org_billing_state.current_plan_code = appsumo_tN`
    - `trial_ends_at IS NULL`
    - a `quota_batch_settlements` row is written after a review
    - the LOC limit and the AppSumo view render with no expiry date
- An existing Razorpay test org still upgrades, downgrades and cancels exactly as before, and its plan
  cards and default choices are the same as before.
- Self-hosted run: no AppSumo routes or cards.
- The AppSumo conformance run is green before submitting.

## Later phase (not in this release)
- **LOC credit packs for AppSumo orgs.** This is Jarrett's upsell path; Hexmos keeps 100%.
  - Reuse `upgrade_loc_grant_current_cycle` / `upgrade_loc_grant_expires_at`, which the preflight
    already adds to the limit.
  - Sell them as Razorpay one-time orders, not subscriptions, so the mutual-exclusion rule for
    subscriptions still holds.
- Moving an AppSumo org onto a Razorpay subscription, with license unbind and proration rules.
- A GitLab sign-in button on the AppSumo page once a GitLab app sign-in exists. GitLab can already be
  connected as a provider after sign-in through the normal Git Providers page.

## Test baseline (taken before implementation)
- Results are in `docs/test-baseline/`: the Go per-package results and UI `tsc` + `jest`, recorded at
  commit `614ba9b1`.
- After each implementation step, rerun the same script and compare. **A test that passed in the
  baseline and fails afterwards is a regression.** A test that already failed in the baseline is
  tracked, not blamed on this work.

## As built (Release 2): where the code differs from the steps above
- **`ApplyImmediatePlanUpgrade` is untouched.** It was not turned into a wrapper.
  `ApplyImmediatePlanChangeTx` is a new, separate function. The characterization tests pin the old
  function's behaviour, which with no billing row is to silently do nothing, so changing it would be a
  regression for its existing callers.
- **Claim role check.** The user must be a member of that org with the `owner` or `super_admin` role,
  checked in the database (`storage/appsumo.IsClaimableOrg`). The org picker uses the same query.
  `PermissionContext.Role` alone can't tell whether a super admin is actually a member.
- **Allowance accounting key.** Every review path stores the leader's source as
  `leader_ai_execution_source`. The top-level `ai_execution_source` key's writer is unused. The
  allowance query reads `COALESCE(leader_ai_execution_source, ai_execution_source)`.
- **Allowance display** is on the "LiveReview AI Model" connector card (`ConnectorCard.tsx`, through
  `AppSumoAllowanceNote`), not `ManagedAITab.tsx`. That tab is super-admin system configuration.
  `GitHubAppNextSteps` shows AppSumo-specific copy (one-time 30K, then own key).
- **Lookup endpoint** has its own audit action, `billing.appsumo_redemption.lookup`.
- **Audit action names** follow the catalog's `category.resource.verb` style:
  - `billing.appsumo_license.claim`
  - `billing.appsumo_license.tier_change`
  - `billing.appsumo_license.deactivate`
  - `billing.appsumo_license.admin_unbind`, `billing.appsumo_license.admin_rebind`,
    `billing.appsumo_license.admin_set_tier`
  - `billing.appsumo_webhook.apply`
  - `billing.appsumo_redemption.lookup`

  Audit rows store a short license-key reference (`…last8`), never the full key.
- **Callback rate limit** is one global bucket (1 per second, burst 30), not per IP. Echo's IP
  extraction trusts spoofable `X-Forwarded-For` (see the subscription limiter's note).
- **Webhook edge cases:**
  - An unknown event type is recorded with outcome `error` and answered 200. Retrying would not help.
  - `migrate`, and any payload with `parent_license_key`, is recorded as `addon_ignored`.
  - A body over 64 KB gets 413.
- **Admin routes:**
  - `GET /api/v1/admin/appsumo/licenses?limit&offset` (returns `total`)
  - `POST /api/v1/admin/appsumo/licenses/:key/{unbind,rebind,tier}`

  All are session-only and super-admin. The panel lives at the bottom of Billing Portfolio
  (`AppSumoLicensesAdmin`, `ClientTable` with server-side pagination).
- **Signed-out redeem page** is `AppSumoWelcome`, rendered by `App.tsx` before the router (like
  `GhLogin`). GitHub sign-in uses `src=appsumo`. The callback sets `lr_gh_next=appsumo`, which
  `index.tsx` maps to `#/appsumo/redeem`. The token waits in `sessionStorage.appsumoRedemptionToken`.
- **Claim switches the selected org first.** `apiClient` always sends the selected org as
  `X-Org-Context`, so the page switches to the chosen org and then claims.
- **Verified against the AppSumo docs (2026-11-28):**
  - The Licensing API is `https://api.licensing.appsumo.com/v2/licenses/:key`; the rate limit is
    20 requests per minute.
  - The docs' signature known-answer vector verifies. It is pinned as
    `TestVerifySignatureAppSumoDocsVector`.
  - The full test plan, including how AppSumo expects partners to test (there is no sandbox), is in
    [appsumo-test-plan.md](appsumo-test-plan.md).

## Known issues

- **Older pull requests can be skipped if a repository's first import fails.** Repository discovery sets
  `repositories.last_synced_at = now()` (`UpsertRepository`) before any PR is fetched. If the initial
  backfill job then fails for good, a later incremental sync stops at that time, reports `ok`, and never
  imports the earlier PRs (for Azure DevOps, the earlier closed ones). Affects every provider with Explore
  sync; older than this release. A fix would set `last_synced_at` only after a successful PR sync. Until
  then, run `cmd/backfill-existing-connector-repositories -connector-id=N`, which does a full backfill.

