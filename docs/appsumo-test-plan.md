# AppSumo licensing: test plan

This plan covers how to test everything built in Release 1 and Release 2 of
[appsumo-licensing-plan.md](appsumo-licensing-plan.md). Every check has an ID, so a run can be ticked
off and reported (for example "L2-07 pass").

Run the levels in order. Each level assumes the levels before it passed.

| Level | What | Where | Who |
|---|---|---|---|
| L0 | Regression gate against the baseline | local | Claude or dev |
| L1 | Automated Go and UI tests (existing ones, plus the ones still to write) | local | Claude or dev |
| L2 | Manual end-to-end on a local cloud-mode server, using signed fake webhooks | local | dev |
| L3 | Existing users and self-hosted are unchanged (manual) | local | dev |
| L4 | AppSumo's own validation tools against our live server | prod (https) | dev, via the AppSumo MCP |
| L5 | Real purchase with AppSumo developer credits | prod | dev, plus AppSumo support |
| L6 | Monitoring after launch | prod | dev |

---

## 1. How AppSumo expects partners to test

Sources:
- docs.licensing.appsumo.com: Quick start, Webhook (getting started, connect, security), Licensing
  (getting started), API, FAQ
- the AppSumo partner MCP tools

**There is no sandbox.** AppSumo has no test host and no separate test credentials. The Licensing API
base URL (`https://api.licensing.appsumo.com/v2/`) is production. All AppSumo-side testing runs
against **our live, public https server**, so Release 2 must be deployed to cloud prod first. Until the
private key is set, the webhook answers 503, which is harmless.

AppSumo gives partners four ways to test, from cheapest to most realistic:

1. **The test webhook when the URL is saved.** Saving the webhook URL (through `set_licensing_urls`, or
   the Partner Portal's "Send test webhook" button) POSTs a test event:
   - The body contains `"test": true`, and the event is signed the same way with the same key.
   - We must answer 2xx with `{"success": true}`.
   - The docs say: "Do not change real accounts for a test event, but you must still send a successful
     (200) response."
   - Test payloads use the fixed key `00000000-aaaa-1111-bbbb-abcdef012345`.
   - Their `license_status` can differ from live payloads (for example `ACTIVE` on a test purchase),
     which is why we act on `event` and never on `license_status`.
2. **`test_licensing` (MCP).** This is the check that sets the submission's licensing **validity**,
   which `submit_for_review` requires.
   - It GETs the redirect URL, which must answer 2xx without redirecting.
   - It sends one synthetic event to the webhook: `upgrade`, because we have more than one plan.
3. **`run_licensing_conformance` (MCP).** The full check:
   1. The redirect URL answers 2xx.
   2. The Licensing API accepts our current private key.
   3. `activate`.
   4. The same `activate` again, which must be safe to repeat.
   5. A **bad signature, which must be refused.** Accepting it is a FAIL.
   6. A timestamp more than 5 minutes old, which should be refused.
   7. `upgrade`.
   8. `downgrade`.
   9. `deactivate`.
   10. OAuth: it returns a `callback_url` to open, and then `get_oauth_test` reports the token swap and
       the license fetch.
   11. Speed: a warning above 10 s.

   All events are `test: true`. The tool returns each step's `test_license_key` and `expected_state`,
   and **we are expected to query our own DB afterwards** to confirm the server didn't just answer
   success and do nothing. It never marks licensing valid; only `test_licensing` does. It is
   rate-limited.
4. **A real purchase with developer credits.** The Quick start says partners buy through "the buy button
   within your Product Detail Page on AppSumo ... using the developer credits assigned to you by our
   Launch Operations team".
   - Ask Jarrett / Launch Ops for credits.
   - **Refunds, upgrades and downgrades cannot be self-served.** The webhook FAQ says not to trigger them
     manually and to contact support (self-listed partners: support@appsumo.com; Select partners: the
     `_customer-support` Slack). Plan the refund and upgrade steps of L5 with AppSumo support ahead of
     time.

**Other AppSumo rules our tests must cover:**
- They retry about every 5 minutes, up to 5 times (about 25 minutes in total), after:
  - no answer within 30 s,
  - any 4xx or 5xx,
  - an answer without `success: true`.
- `migrate` is never retried.
- Duplicate events happen. Order by `created_at`; `event_timestamp` changes on every retry.
- Licensing API rate limit: **20 requests per minute**. We only call it during a redemption that has no
  tier yet, so normal traffic stays far below this.

**Already checked against the docs (2026-11-28):**
- The docs' signature example (key `c73455d8-…`, ts `1625165884119`, exact body bytes, signature
  `461692df…`) **verifies with our code**. It is now pinned as `TestVerifySignatureAppSumoDocsVector`.
  This closes the open "known-answer vector" item in the plan.
- Base URL `https://api.licensing.appsumo.com` + `/v2/licenses/:key` and the header
  `X-AppSumo-Licensing-Key` match `network/appsumo/client.go`.
- The OAuth endpoints `https://appsumo.com/openid/token/` and `/openid/license_key/` match.

**Still to confirm with AppSumo:**
- the tier numbering on our submission (tier 1–4 → `appsumo_t1`–`t4`)
- the developer-credit amount
- who triggers the L5 refund and upgrade

---

## 2. L0: regression gate

Run these after any change, and before every commit.

```bash
cd LiveReview
docs/test-baseline/run_db.sh   . /tmp/after-db  && python3 docs/test-baseline/compare.py docs/test-baseline/raw-db /tmp/after-db
docs/test-baseline/run_nodb.sh . /tmp/after     && python3 docs/test-baseline/compare.py docs/test-baseline/raw    /tmp/after
cd ui && npx tsc --noEmit && npx jest --silent
make check-status-doc
go build ./... && go vet ./internal/license/... ./internal/api/ ./storage/... ./network/appsumo/ ./internal/aiselection/
go test ./internal/auditlog/... ./internal/docindex/... -count=1
```

| ID | Pass condition |
|---|---|
| L0-01 | `compare.py` (DB run) reports **0 regressions**. The known failures are the 3 baseline tests only. |
| L0-02 | `compare.py` (no-DB run) reports **0 regressions**. |
| L0-03 | `tsc` clean; `jest` 124/124, or more once the new UI tests exist. |
| L0-04 | `check-status-doc`, build, vet, auditlog and docindex all pass. |

Last result (after Release 2): DB 644 pass / 3 baseline failures; no-DB 1124 pass / 2; UI clean; 0
regressions.

---

## 3. L1: automated tests

### 3.1 Tests that exist and pass

| Area | File | Covers |
|---|---|---|
| Plan helpers and catalog | `internal/license/appsumo_plan_test.go` | Existing plans unchanged. AppSumo prefix/flag/unlisted rules. Catalog sync carries `listed` and `metering_price_usd`. Tier mapping. Startup check for a missing tier. |
| Plan list order | `internal/api/billing_plan_list_test.go` | Existing order and fields unchanged; sort is deterministic on ties. |
| Plan change and quota | `storage/license/plan_change_store_test.go` | Characterization of `ApplyImmediatePlanUpgrade` (with and without a billing row); metering price. |
| Razorpay guard | `storage/payment/appsumo_guard_test.go` | `SyncOrgBillingStateToFreeTx`: Razorpay org unchanged, AppSumo org skipped. |
| Signature | `internal/license/appsumo/signature_test.go` | **AppSumo docs vector.** Every rejection case. Key rotation. |
| AppSumo HTTP client | `network/appsumo/client_test.go` | Code exchange form. Token never appears in errors. Licensing key header. |
| Service, DB | `internal/license/appsumo/service_db_test.go` (14 tests) | Webhooks: ordering, duplicates, ties, late purchase, upgrade (both orders), refund, unclaimed deactivate, test/add-on/unknown tier. Claim: before webhook, Razorpay blocking, unpaid checkout cancel, second license in the same org, expired token, org with no billing row. Allowance counting. |
| Handlers | `internal/api/appsumo_handlers_test.go` | Webhook 503, 401 (bad and stale signature), 413, signed test event → 200. Callback without `code` → 200. No routes on self-hosted. |
| AI selection | `internal/aiselection/appsumo_selection_test.go` | Own key wins. Used-up or never-granted allowance → `ErrAppSumoAllowanceUsed`, with no hosted fallback. Managed model while allowance remains. Helper/chat filter. |

`TestAppSumoLeaderManagedWhileAllowanceRemains` **skips** when the managed connector isn't configured in
the local DB. Configure it, or treat the L2 review step as its coverage.

### 3.2 Tests still to write

Each one names its file and its assertion.

| ID | Test | File | Assert |
|---|---|---|---|
| L1-01 | Trial-window upsert guard | `internal/license/payment/…_test.go` (DB) | Run the webhook trial-window path for an `appsumo_t1` org: plan unchanged, and a `license_log` row `razorpay_write_skipped_appsumo`. For a `team_32usd` org, the row is written exactly as before. |
| L1-02 | Captured-charge upsert guard | same | The same pair for `payment.captured`. |
| L1-03 | Confirm-purchase guard | `subscription_service` test (DB) | AppSumo org: plan unchanged and **no managed connector provisioned**. Razorpay org: unchanged behaviour. |
| L1-04 | Expiry reconcile guard | `storage/payment/subscription_store_test.go` (DB) | `ReconcileExpiredPendingCancellations` leaves an AppSumo org's plan **and its managed connector** alone, and still downgrades a Razorpay org. |
| L1-05 | Razorpay endpoints refuse AppSumo orgs | `internal/api` (`-run AppSumo`) | `CreateSubscription`, preview/execute upgrade and schedule downgrade → 409 `ErrMsgAppSumoPlan`. `appsumo_tN` as a *target* plan is rejected for any org. `free_30k` is still a valid downgrade target. |
| L1-06 | Claim authorization | `appsumo_handlers_test.go` | Member role → 403. Owner of a *different* org (X-Org-Context set to an org they're not in) → 403. API key instead of session → 401/403. Super admin who is not a member → 403. |
| L1-07 | Claim against a concurrent checkout | `service_db_test.go` | Two goroutines: claim, and a Razorpay `ConfirmPurchase` for the same org. Exactly one wins: either the plan is `appsumo_tN` and the payment is recorded and refused, or a Razorpay plan with claim → `BlockedError`. Never a mixed state. |
| L1-08 | Lookup | `service_db_test.go` | Peek does not consume the token. It lists only claimable orgs and flags `has_appsumo_license`. Expired, used and unknown tokens map to the right error codes. |
| L1-09 | Admin actions | `service_db_test.go` + handler | Unbind: org → `free_30k`, key claimable again, audit row. Rebind to an org that already has a license → `ErrOrgHasLicense`. Rebind moves the old org to Free. Tier: plan follows, unknown tier rejected. Non-super-admin → 403. List pagination and `total`. |
| L1-10 | Chat gating | `internal/api` webchat test | `resolveOrgConnector` for an AppSumo org with the allowance used and only the managed connector → "add your key" error. With an own key → own key. With allowance left → managed. Team plan unchanged. |
| L1-11 | GitHub `src=appsumo` | `internal/api` github app auth test | `src=appsumo` sets next=`appsumo` and **grants no launch trial**. `src=launch-trial` and `direct` behave exactly as before. |
| L1-12 | OAuth callback with a code | `appsumo_handlers_test.go` with stub network | Success → 302 to `/#/appsumo/redeem?token=…`. Deactivated license → `?error=license_deactivated`. Already bound → `already_linked`. Token never logged. |
| L1-13 | Webhook unknown event / migrate / 5xx | handler test | Unknown event → 200, outcome `error`. `migrate` → `addon_ignored`. An unknown tier on a live event → 5xx (so AppSumo retries). |
| L1-14 | Re-claim after refund keeps the allowance | `service_db_test.go` | Claim → use 10K → refund → new license claimed into the same org: allowance **not** reset (COALESCE), remaining = 20K. |
| L1-15 | UI: redeem page | `ui/src/pages/AppSumo/__tests__/AppSumoRedeem.test.tsx` | Signed out → `AppSumoWelcome`, and the token is stored in sessionStorage. Signed in → org picker. Claim switches org before posting. Every error code maps to its message. |
| L1-16 | UI: plan panel | `components/AppSumo/__tests__` | No expiry, cancel or seat controls. "Upgrade on AppSumo" opens `change_plan_url`. Allowance text in both states. |
| L1-17 | UI: subscription filtering | `SubscriptionTab` test | AppSumo plans never appear as upgrade/downgrade options or defaults for a Razorpay org; the existing default choice is unchanged. |
| L1-18 | UI: admin table | `AppSumoLicensesAdmin` test | Actions hidden for deactivated or superseded rows. Unbind confirm. Move needs an org id. Error toast. |

---

## 4. L2: manual end-to-end on a local cloud-mode server

### 4.1 Setup (once)

1. Use the local DB, with all migrations applied (`dbmate status` shows no pending migrations).
2. In **local** `.env` only (never commit, never upload):
   ```
   LIVEREVIEW_IS_CLOUD=true
   APPSUMO_PRIVATE_KEY=local-test-key
   ```
   - Leave `APPSUMO_CLIENT_ID`/`SECRET` empty.
   - The real OAuth exchange can't run locally (AppSumo only redirects to the registered https URL). The
     callback with a code is covered by L1-12 and by L4's OAuth test.
   - Lookup and claim don't need OAuth credentials.
3. Start the API (`make develop`) and the UI dev server. Startup must log no AppSumo schema or plan
   errors (this checks the startup checks).
4. In the shell where you send webhooks: `export APPSUMO_PRIVATE_KEY=local-test-key`.
5. Have three test users ready:
   - **A**: owner of org OA (fresh Free org)
   - **B**: member, not owner, of OA
   - **C**: owner of org OC, which has an active Razorpay test subscription
6. Have a super admin S.

**Mint a redemption token** (this stands in for the OAuth callback). It needs the license row from a
webhook first:

```bash
TOKEN=$(python3 -c 'import secrets;print(secrets.token_urlsafe(32))')
HASH=$(printf %s "$TOKEN" | sha256sum | cut -d' ' -f1)
psql "$DATABASE_URL" -c "INSERT INTO appsumo_redemptions (token_hash, license_key, expires_at) VALUES ('$HASH', '$K', NOW() + INTERVAL '30 minutes')"
echo "http://localhost:8081/#/appsumo/redeem?token=$TOKEN"
```

**DB check queries** (`$K` = license key, `$ORG` = org id):

```sql
SELECT license_key, tier, status, org_id, superseded_by, prev_license_key, test FROM appsumo_licenses WHERE license_key = '$K';
SELECT event, outcome, applied, test FROM appsumo_webhook_events WHERE license_key = '$K' ORDER BY id;
SELECT current_plan_code, trial_ends_at, loc_blocked, appsumo_managed_loc_allowance FROM org_billing_state WHERE org_id = $ORG;
SELECT action, details FROM audit_events WHERE action LIKE 'billing.appsumo%' ORDER BY id DESC LIMIT 10;
```

### 4.2 Webhooks

Use a fresh UUID per scenario: `K=$(python3 -c 'import uuid;print(uuid.uuid4())')`.

| ID | Steps | Expect |
|---|---|---|
| L2-01 | `purchase --key $K --tier 1` | 200 `{"success":true}`. License `inactive`, tier 1, org NULL. Ledger `applied`. |
| L2-02 | `activate --key $K --tier 1` | `active`. |
| L2-03 | Repeat L2-02 | 200. Ledger `duplicate`. Nothing else changes. |
| L2-04 | `purchase` again for the now-active key | 200. Status stays `active` (a purchase never lowers it). |
| L2-05 | `--bad-signature` | **401.** No ledger row. |
| L2-06 | `--age-sec 600` | **401.** |
| L2-07 | Unset the key on the server and restart | 503. Restore it afterwards. |
| L2-08 | `--test` on a new key | 200. Ledger `test`. **No row in `appsumo_licenses`.** |
| L2-09 | `--parent $K` on a new key | 200. `addon_ignored`. |
| L2-10 | `migrate` | 200. `addon_ignored`. |
| L2-11 | `bogus` event | 200. Outcome `error`. |
| L2-12 | `activate --tier 9` (live) | **5xx.** Outcome `error`. ERROR log line. |
| L2-13 | Out of order: `activate` with `--created-at-ms` = now, then `purchase` with an older `created_at` | The final state is `active`. The older event is `stale`. |
| L2-14 | Body over 64 KB (`curl` with padding) | 413. |
| L2-15 | Response time | Each call is well under 10 s. |

### 4.3 Redemption and claim (browser)

| ID | Steps | Expect |
|---|---|---|
| L2-20 | Webhook `purchase` + `activate` tier 1 for `$K`. Mint a token. Open the link **signed out**. | The `AppSumoWelcome` page has a GitHub sign-in button and no mention of BYOK pricing. The token is kept in sessionStorage. |
| L2-21 | Sign in with GitHub as A (new user). | The GitHub callback lands back on `#/appsumo/redeem` (`src=appsumo`). **No launch-trial grant**: `free_managed_ai_granted_at` is not newly set by this sign-in. |
| L2-22 | Repeat L2-21 with an existing user, and once through the normal cloud login instead of GitHub. | Same result. |
| L2-23 | The org picker shows only orgs where A is owner/super_admin; pick OA and claim. | Success screen. OA: `current_plan_code = appsumo_t1`, `trial_ends_at` NULL, allowance 30000. License `org_id` = OA. Audit `billing.appsumo_license.claim` with key `…last8` only. |
| L2-24 | Reuse the same link. | "expired or already used". |
| L2-25 | Mint a token for the same key and open it as A. | `already_linked` (goes to OA). As B (member of OA): sent to OA. As a non-member: "linked to another org, contact its owner". |
| L2-26 | Second license, claimed into OA (which already has one). | Rejected (`ErrOrgHasLicense`). |
| L2-27 | As B (member only), open a fresh token. | OA is not claimable (empty list, or a message to ask an owner). |
| L2-28 | As C, claim into OC (active Razorpay subscription). | Blocked, with a "cancel your subscription first" style message. OC's subscription and plan are untouched. |
| L2-29 | Org with an unpaid Razorpay checkout (`created`): claim. | Claim succeeds. The checkout is cancelled and `cancelled_unpaid_checkouts = 1`. |
| L2-30 | Expired token (set `expires_at` in the past). | "expired" message. |
| L2-31 | Token for a key that is `deactivated`. | `license_deactivated`. |

### 4.4 The AppSumo org's day to day

| ID | Steps | Expect |
|---|---|---|
| L2-40 | Settings → Subscription for OA. | `AppSumoPlanPanel`: "AppSumo Tier 1", Lifetime, unlimited users, 100K/month, usage bar. **No** expiry, renew, cancel, seats, currency or Razorpay upgrade. "Upgrade on AppSumo" appears only if `change_plan_url` is cached. |
| L2-41 | Navbar and plan labels. | Show the AppSumo tier, not "Free" or "Team". |
| L2-42 | AI page → "LiveReview AI Model" card. | Allowance note "N of 30,000 LOC left". |
| L2-43 | Run a review with no own key (needs the managed connector configured locally). | The review runs on our model. Review metadata `leader_ai_execution_source = appsumo_trial`. The remaining allowance goes down by the review's LOC. A `quota_batch_settlements` row is written (context metered at the $32 equivalent). |
| L2-44 | Use up the allowance: `UPDATE org_billing_state SET appsumo_managed_loc_allowance = <used so far>` (simulates 30K used), then review. | The review fails with "add your own AI key". It never silently falls back to a hosted default. |
| L2-45 | Chat (Livi) and helper model with the allowance used. | Chat asks for an own key. With allowance left, chat works on the managed model. |
| L2-46 | Add an own key (for example Gemini) and review again. | Runs on BYOK: `ai_execution_source = connector`. Also when the allowance remains: the own key is used first. |
| L2-47 | Monthly cap: set `loc_used_month` near 100K and review. | It blocks exactly like a Team plan at its cap, even with BYOK. |
| L2-48 | TeamCheckout / any Razorpay purchase page while on AppSumo. | Guard message, no checkout. API calls → 409. |

### 4.5 Tier changes and refunds

| ID | Steps | Expect |
|---|---|---|
| L2-50 | `upgrade --key $K2 --prev $K --tier 2`, then `deactivate --key $K` (AppSumo's real order). | OA → `appsumo_t2` (200K). `$K.superseded_by = $K2`. `$K2.org_id = OA`. The deactivate of `$K` does **not** move OA to Free. Allowance unchanged. |
| L2-51 | The other order: the buyer redeems `$K2` into OA before the upgrade webhook arrives. | Both end on t2. The old key's deactivate frees nothing it doesn't hold. |
| L2-52 | `downgrade --key $K3 --prev $K2 --tier 1`, then `deactivate $K2`. | OA → `appsumo_t1`. |
| L2-53 | Refund: `deactivate --key $K3` (the key that holds OA). | OA → `free_30k`. License `org_id` NULL. Audit `…deactivate`. The Subscription page returns to the normal Free view. Normal Free rules apply; there is no AppSumo allowance path. |
| L2-54 | Upgrade with an unknown `prev` key (what the conformance run sends). | 200. The new license is stored. No org changes. |

### 4.6 Super admin panel

| ID | Steps | Expect |
|---|---|---|
| L2-60 | As S: Billing Portfolio → AppSumo licenses. | Every license shown, with tier, status (superseded shown as such), org and claimed date. Pagination with 20/50/100 per page and the correct total. Test rows tagged. |
| L2-61 | Unbind a bound license. | Confirm modal → the org goes to Free → the key can be claimed again → audit `admin_unbind`, with actor capacity admin. |
| L2-62 | Move to another org id: a valid org; an org that already has a license; an org id that doesn't exist. | Moved, with the old org going to Free; rejected; rejected. |
| L2-63 | Change tier. | The bound org's plan follows immediately. |
| L2-64 | Non-super-admin calls the `/admin/appsumo/*` endpoints with `curl`. | 403. API key → rejected. |
| L2-65 | Audit log page as the OA owner. | Sees the claim; does **not** see super-admin-capacity actions. |

---

## 5. L3: existing users and self-hosted are unchanged

| ID | Steps | Expect |
|---|---|---|
| L3-01 | Razorpay test org (non-AppSumo): open Subscription. | Plan cards, order and default upgrade/downgrade choices are identical to master. No AppSumo cards. |
| L3-02 | Razorpay test mode: upgrade, downgrade (including to `free_30k`), cancel, resubscribe. | Each behaves exactly as before. The webhooks still write `org_billing_state`. |
| L3-03 | Launch-trial GitHub sign-in (`src=launch-trial`). | Grant applied exactly as before. |
| L3-04 | Free org review on the managed model. | Unchanged (launch-trial rules). |
| L3-05 | Start with `LIVEREVIEW_IS_CLOUD=false` (self-hosted). | Server starts with no AppSumo startup checks. `/api/v1/webhooks/appsumo` and `/appsumo/*` → 404. No AppSumo UI route, panel or admin table. |
| L3-06 | `deploy_env_keys.json` check for prod with the AppSumo keys absent. | `verify_deploy.py` passes (keys are optional). Other required keys are still enforced. |

---

## 6. L4: AppSumo validation tools (prod)

Prerequisites:
- Release 2 deployed to cloud prod
- migrations applied there
- `plan_catalog.json` live
- the submission created through Jarrett's link, licensing type, 4 plans

| ID | Step | Expect |
|---|---|---|
| L4-01 | `get_auth_status`, then `list_submissions` → submission id. | Authenticated. |
| L4-02 | `set_licensing_urls` **once**: webhook `https://<cloud>/api/v1/webhooks/appsumo`, redirect `https://<cloud>/api/v1/appsumo/oauth/callback`. | Returns `private_key`. Put it in prod `APPSUMO_PRIVATE_KEY` only, then `make upload-secrets` and reload. Don't call it again: each call invalidates validation. |
| L4-03 | AppSumo's save-time test webhook arrives. | Prod ledger has a `test` row for `00000000-aaaa-1111-bbbb-abcdef012345`, answered 200. Before the key was set, 503 is expected. |
| L4-04 | `test_licensing`. | `is_valid: true`. The redirect GET answers 200 with no redirect (callback without `code` → 200). The synthetic upgrade answers 200. |
| L4-05 | `get_fulfillment`. | No `licensing_not_validated` warning. Client id and secret are available. Set `APPSUMO_CLIENT_ID`, `APPSUMO_CLIENT_SECRET`, `APPSUMO_REDIRECT_URI` → `upload-secrets` → reload. |
| L4-06 | `run_licensing_conformance` (`submission_id`). | All steps pass. Step 5 (bad signature) is refused with 401. Step 6 (stale) is refused, so no warning. Step 2 has no "previous key" warning. Speed under 10 s. |
| L4-07 | Check the DB against the conformance `expected_state` for each `test_license_key`. | **Our handler deliberately skips test events.** AppSumo allows "mark or skip test accounts". So the correct state is: every conformance event is in `appsumo_webhook_events` with outcome `test` (the repeated activate in step 4 may show `duplicate` instead, because of the delivery unique key); there is no `appsumo_licenses` row for those keys; no org changed. Record this reasoning in the submission notes if staff ask. |
| L4-08 | Open the conformance `callback_url` (OAuth step), then `get_oauth_test`. | `pass`: code issued, swapped at `/openid/token/` with the current secret, license fetched. A `warn` means the swap used the previous secret. `pending`: wait a few seconds and check again. The test stays open 30 minutes. In the browser it lands on the redeem page, which then shows the test key's status. |
| L4-09 | Key rotation drill (optional, before launch). | Put the old key in `APPSUMO_PRIVATE_KEY_PREVIOUS` and the new one in `APPSUMO_PRIVATE_KEY`, then run conformance again. Step 2 has no warning, and events signed with either key are accepted. |

Rerun L4-06 to L4-08 after **any** licensing code change or deploy that touches these routes.

---

## 7. L5: real purchase with developer credits (prod)

Prerequisites:
- L4 green
- developer credits from Launch Ops
- AppSumo support lined up for the refund and the upgrade
- use a throwaway GitHub account and a real org

| ID | Step | Expect |
|---|---|---|
| L5-01 | Buy Tier 1 on the Product Detail Page with credits. | `purchase` (+ `activate`) arrive and are applied. The license is `active`, tier 1, unclaimed. |
| L5-02 | Click Redeem on AppSumo → AppSumo consent → our callback. | Redirect to `/#/appsumo/redeem?token=…`. Signed out: the welcome page. |
| L5-03 | Sign in with GitHub as a **new** user → claim into the new org. | Plan `appsumo_t1`, allowance 30K, success screen, audit row. |
| L5-04 | Repeat redeem with an **existing** user and the normal cloud login. (Needs a second credit purchase, or unbind with the admin panel and redeem again.) | Same result. |
| L5-05 | Connect a repo through the GitHub App and run a real PR review with no own key. | Runs on our model. "N of 30K left" goes down on the AI page and the Subscription page. |
| L5-06 | Exhaust the allowance (for real, or by `UPDATE` on that one org with a note in the log). | The next review fails with "add your key", visible in the PR comment or review status. Chat asks for a key. |
| L5-07 | Add an own key. | Reviews resume on BYOK. The monthly 100K cap still counts. Context is metered (`quota_batch_settlements`). |
| L5-08 | Upgrade to Tier 2 on AppSumo (through support, or the buyer's own upgrade button if credits allow). | New key `upgrade` + old key `deactivate`. The org is on `appsumo_t2` (200K). The old key is superseded. `change_plan_url` works. |
| L5-09 | Redeem the same purchase again. | `already_linked`. |
| L5-10 | Refund through AppSumo support. | `deactivate` → the org is on `free_30k`. The panel returns to the normal Free view. |
| L5-11 | Check retries were not needed. | `appsumo_webhook_events` has no `error` outcomes for live keys; prod logs show no 5xx on `/webhooks/appsumo`. |
| L5-12 | Then: `preview_listing` → sign-off → `submit_for_review`. | |

---

## 8. L6: monitoring after launch

Run daily during the launch window, then weekly.

```sql
-- Webhook failures: AppSumo retries these and gives up after about 25 minutes
SELECT outcome, count(*) FROM appsumo_webhook_events WHERE received_at > NOW() - INTERVAL '1 day' GROUP BY 1;
SELECT license_key, event, payload FROM appsumo_webhook_events WHERE outcome = 'error' AND NOT test ORDER BY id DESC LIMIT 20;
-- Purchased but never claimed (follow-up email candidates)
SELECT count(*) FROM appsumo_licenses WHERE org_id IS NULL AND status = 'active' AND superseded_by IS NULL AND NOT test;
-- A Razorpay write was skipped for an AppSumo org: should be 0, investigate each one
SELECT org_id, metadata, created_at FROM license_log WHERE event_type = 'razorpay_write_skipped_appsumo' ORDER BY id DESC LIMIT 20;
-- AppSumo orgs with plan drift (bound license tier != plan)
SELECT l.org_id, l.tier, b.current_plan_code FROM appsumo_licenses l JOIN org_billing_state b ON b.org_id = l.org_id
 WHERE l.superseded_by IS NULL AND l.status <> 'deactivated' AND b.current_plan_code <> 'appsumo_t' || l.tier;
```

These queries were checked against the local schema.

Alert on:
- any ERROR log line from the AppSumo webhook (unknown tier or our own errors)
- 401s from AppSumo IPs after a key change (a sign the key rotation is wrong)

---

## 9. Exit criteria (go/no-go for submission)

- [ ] L0 green: 0 regressions against the baseline.
- [ ] L1: every existing test passes, and L1-01 to L1-14 are written and passing. L1-15 to L1-18 are
  recommended before launch, and can follow in the week after.
- [ ] L2 and L3 completed locally with no open defects.
- [ ] L4: `test_licensing` valid, conformance all pass, OAuth test pass, DB state checked (L4-07).
- [ ] L5: purchase → redeem → review → allowance → BYOK → upgrade → refund all observed on prod.
- [ ] The GitHub App private key that leaked in an earlier session has been rotated.
