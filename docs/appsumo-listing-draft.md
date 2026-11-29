# AppSumo listing draft: LiveReview (submission 227281)

> **Superseded.** This was the first draft. The listing was filled in on AppSumo from it, and the live
> submission 227281 is now the source of truth: the `[CONFIRM]` and `[NEEDED]` markers below were resolved
> there and are kept only as history. Read the current copy with the AppSumo `get_submission` tool.

This is written to AppSumo's listing brief (partners.appsumo.com/docs/listing-brief.md). Every label
matches a field in the editor at `https://partners.appsumo.com/self-submission/227281/build`.

The brief's voice rules are followed throughout:
- sentence case
- no em dashes and no exclamation marks
- no filler words
- no monthly pricing, trial or free tier in the copy

Searchable values below are the exact options from AppSumo's lists, as `display name (slug)`.

**Before pasting, check the items marked `[CONFIRM]`.** Fill in the items marked `[NEEDED]`; AppSumo
won't approve without them, and they must not be invented.

---

## Basic information

**Product name:** LiveReview

**Category:** Developer Tools (`developer-tools`), subcategory Dev Utilities (`dev-utilities`)

**Tagline** (100 max, currently 66):
AI code review for GitHub and GitLab pull requests, ranked by risk

**Unique selling proposition** (15 to 40, currently 37):
Review the risky lines, skip the rest

**Intro sentence** (205 max, currently 189):
AI writes more of your code than your team can read line by line. LiveReview reviews every pull request and ranks each change by how much of your app it can break, so reviewers start there.

**TL;DR:**
- Get AI review comments on every pull request in GitHub, GitLab, Bitbucket and Gitea
- See which hunks of a diff reach the most code and the database, ranked first

**Alternative to:**
- CodeRabbit is not in AppSumo's list, so put it in "suggest an option" (free text, which staff review).
- From the list: Sonarqube (`sonarqube`), GitHub Copilot via Microsoft Copilot (`microsoft-copilot`). `[CONFIRM]` Is the Microsoft Copilot option close enough? Otherwise suggest "GitHub Copilot code review" as free text.

**Integrations:** GitHub (`github`), Gitlab (`gitlab`), Google Gemini (`google-gemini`), OpenAI
(`openai`), Claude (`claude`)

**Best for:** Developers (`developers`), SaaS (`saas`), Product teams (`product-teams`)

---

## Media

Four product screenshots plus a hero, at least 960×540, real UI with realistic data (not an empty
state). Take them from cloud prod with a demo org that has real reviews.

| Slot | Shows | Alt text |
|---|---|---|
| Hero | A review detail page: a real PR diff with AI comments and the risk/priority ranking side panel | Pull request risk review |
| Gallery 1 (story 1) | AI review comments posted on a GitHub PR (the PR page on GitHub) | AI comments on pull request |
| Gallery 2 (story 2) | The blast radius / review priority view in the diff viewer | Risk ranked diff hunks |
| Gallery 3 (story 3) | The Git providers page with GitHub and GitLab connected, plus the `lrc` pre-commit review in a terminal | Connected git providers |
| Gallery 4 (story 4) | Livi chat answering a question with a chart, or the reviews analytics page | Review analytics chat |

**Icon:** the LiveReview logo mark (512×512). **Logo:** the full horizontal LiveReview logo.
`ui/src/assets` or `assets/gfx/png/logo-with-text.png` in the repo are candidates. `[CONFIRM]` which
files to use.

---

## Highlighted features

**Section header:** What changes when every pull request gets a risk-aware review

### Story 1: Get a first review on every pull request within minutes
- **Install the GitHub App** and LiveReview comments on each new pull request, line by line
- **Connect GitLab, Bitbucket or Gitea** the same way, so every repo gets the same review
- **Teach it your standards** once: accepted and rejected comments become team learnings it applies to later reviews
- **Re-run a review** after new commits, and see what changed since the last one

Screenshot to pair: Gallery 1

### Story 2: Start with the change that can break the most
- **Rank every hunk** in a diff by blast radius: how many callers reach it, whether it writes to the database, and whether it has tests
- **Catch the 3-line change** to a shared auth check before the 300-line UI tweak
- **Open the score breakdown** to see each factor behind a ranking, not a black box number

Screenshot to pair: Gallery 2

### Story 3: Review code before it is even committed
- **Run `git lrc`** and get the same AI review on your staged changes, in the terminal, before the commit lands
- **Keep one review history** for commits and pull requests, so nothing is reviewed twice
- **Bring the whole team** with unlimited users on every tier

Screenshot to pair: Gallery 3

### Story 4: Ask your review history questions in plain English
- **Ask Livi** "which repos had the most rejected comments last month" and get the answer as a chart
- **Track review volume and outcomes** per repo and per team member
- **Export an audit log** of every review and setting change

Screenshot to pair: Gallery 4

`[CONFIRM]` every bullet is available on the Cloud AppSumo tiers, especially blast radius (server-side
job), `git lrc` and Livi chat. Remove anything that isn't. The site's "auto-approve 50% of PRs" claim
is left out on purpose: it needs the ML model trained on the customer's own production signals, and a
buyer can't check it on day one. Add it back only if the AppSumo tiers include auto-approve.

---

## Pricing

**Pricing model:** Licensing (4 tiers, one-time price, upgrade on AppSumo between tiers)

| Tier | Name | Price |
|---|---|---|
| 1 | Tier 1 | $59 |
| 2 | Tier 2 | $119 |
| 3 | Tier 3 | $239 |
| 4 | Tier 4 | $479 |

Original prices (crossed out) are optional and must be greater than the deal price. `[CONFIRM]` whether
to show them; if so, use the real 12-month price of the equivalent regular plan, not a made-up number.

**Feature matrix:**
- Reviewed lines of code per month: 100K / 200K / 400K / 800K
- Users: unlimited in all plans
- Repositories: unlimited in all plans `[CONFIRM]`
- GitHub, GitLab, Bitbucket and Gitea: in all plans
- Risk-ranked diff review: in all plans `[CONFIRM]`
- `git lrc` pre-commit review: in all plans `[CONFIRM]`

**Tooltips:**
- Reviewed lines of code per month: the added and changed lines LiveReview reviews in a calendar month. The count resets on the 1st.

**Mark as recommended:** Tier 2 `[CONFIRM]`

**Entry price note (from AppSumo's brief):** AppSumo says a first tier at $49 or less converts better
and is more likely to be accepted. $59 was agreed with Jarrett, so keep it unless you want to revisit.
If you do, a $49 tier at 75K LOC would fit the same per-LOC price.

**Redemption:**
- **Support email:** `[NEEDED]`
- **Redemption instructions** (AppSumo's two steps first, word for word, then ours; our steps match the button labels in the app):
  1. Activate your product and grant access if prompted.
  2. You'll be redirected to our partner's site to complete registration.
  3. On the LiveReview sign-in page, click Continue with GitHub (or log in to your existing LiveReview account).
  4. Pick the organization that should get the license and click Activate license.
  5. Click Connect repositories to install the LiveReview GitHub App on your repos.
- **Licensing:**
  - webhook URL `https://<cloud-domain>/api/v1/webhooks/appsumo`
  - redirect URL `https://<cloud-domain>/api/v1/appsumo/oauth/callback`
  - Tested: no. These get set once Release 2 is live on prod; see `appsumo-test-plan.md` L4.

**BYOK and the 30K allowance are deliberately not in the copy (your decision).** Buyers will find out on
the post-redeem page and the AI page. Expect "do I need my own AI key?" in AppSumo questions, and have
a reply ready.

---

## Product story

**Headline:** Why we built LiveReview `[CONFIRM]`

**Founder narrative:** `[NEEDED]` This must be first-person and true, at least 2 paragraphs, so it has to
come from the founder. Suggested outline:
1. The problem the team hit (reviewing AI-written code at Hexmos).
2. Why ranking by risk instead of reviewing everything.
3. What's next.

**Name / Role / LinkedIn:** `[NEEDED]`

**Founded** (YYYY-MM-DD): `[NEEDED]`
**Headquarters:** `[NEEDED]` (a city from the list, not "Remote")
**Team size:** `[NEEDED]` 1-10 | 11-50 | 51-200 | 201-500 | 501+
**Stage:** `[NEEDED]` Startup | Growth | Expansion | Established
**Funding:** `[NEEDED]` Bootstrapped | Pre-Seed | Seed | Series A | Series B | Series C+ | Public Company | Acquired

---

## FAQ

**Q: Is this lifetime access?**
A: Yes. You pay once and keep your tier's monthly review allowance and features for the life of the product.

**Q: What counts toward the monthly lines of code?**
A: The added and changed lines LiveReview reviews in pull requests and commits. The count resets on the 1st of every month.

**Q: What happens if I reach my monthly limit?**
A: New reviews pause until the next month starts, or you can upgrade to a higher tier on AppSumo at any time.

**Q: Which git providers does it work with?**
A: GitHub, GitLab, Bitbucket, Gitea and Azure DevOps. You can sign in with GitHub, Google, LinkedIn or email, and connect any of these providers.

**Q: How many people can use it?**
A: Unlimited users on every tier.

**Q: Can I upgrade later?**
A: Yes. Upgrade from your AppSumo purchase page, and the new monthly limit applies to your organization right away.

**Q: Is this the cloud version or self-hosted?**
A: This deal is for LiveReview Cloud. The self-hosted edition isn't included.

**Q: What is the refund window?**
A: AppSumo's 60-day refund policy applies. If you refund, your organization moves back to the free plan.

**Helpful links:**
- Docs: https://hexmos.com/livereview/docs/
- Website: https://hexmos.com/livereview/

Both links checked: they return 200.
