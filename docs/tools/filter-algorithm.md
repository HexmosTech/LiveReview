# Review Filter Tree & Numeric ID Algorithm

## Overview

1. **One unified tree:** Every review filter (`Source`, `Severity`, `Confidence`, `Type`, `Classification`) lives in a single append-only node table where each node has a unique integer `id` and `parent_id`.
2. **Load once:** `GET /api/v1/diff-review/:review_id` sends all findings once alongside `filter_tree` (each node carries the list of matching comment indexes).
3. **Instant UI filtering:** Toggling a parent node activates/deactivates all child nodes underneath it. The UI unions/intersects the comment index sets in memory (< 1 ms, zero extra API calls).
4. **Short URLs:** Active filter state is written to the URL as hidden node IDs (`?hide=3,13`) or a single base-36 bitmask (`?f=2hvwh`). Resetting clears the query param (`/#/reviews/:id`).
5. **Extensible:** New tools, categories, or subcategories always append at the next unused `id` — existing IDs never shift.

---

## Node ID Table

### 1. Source (IDs `1`–`29`)

| `id` | `parent_id` | Level | Label | Notes |
| ---: | ---: | :--- | :--- | :--- |
| `1` | `null` | Group | Source | Root of source filters |
| `2` | `1` | Source | AI Review | AI-generated findings |
| `3` | `1` | Source | SAST Tools | Parent of all SAST categories & tools |
| `4` | `3` | SAST Category | API & Schemas | |
| `5` | `4` | Tool | `openapi` | |
| `6` | `4` | Tool | `spectral` | |
| `7` | `3` | SAST Category | CI/CD Pipeline | |
| `8` | `7` | Tool | `actionlint` | |
| `9` | `3` | SAST Category | Code Quality | |
| `10` | `9` | Tool | `eslint` | |
| `11` | `9` | Tool | `golangci-lint` | |
| `12` | `9` | Tool | `ruff` | |
| `13` | `3` | SAST Category | Dependency Vulnerabilities | |
| `14` | `13` | Tool | `osv` | |
| `15` | `13` | Tool | `trivy` | |
| `16` | `3` | SAST Category | Infrastructure & IaC | |
| `17` | `16` | Tool | `hadolint` | |
| `18` | `16` | Tool | `tfsec` | |
| `19` | `3` | SAST Category | Secret Scanning | |
| `20` | `19` | Tool | `detect-secrets` | |
| `21` | `19` | Tool | `gitleaks` | |
| `22` | `19` | Tool | `trufflehog` | |
| `23` | `3` | SAST Category | Security Scanning | |
| `24` | `23` | Tool | `bandit` | |
| `25` | `23` | Tool | `semgrep` | |

### 2. Severity, Confidence, Type (IDs `30`–`44`)

| `id` | `parent_id` | Level | Label | Notes |
| ---: | ---: | :--- | :--- | :--- |
| `30` | `null` | Group | Severity | |
| `31` | `30` | Value | Critical | |
| `32` | `30` | Value | Warning | |
| `33` | `30` | Value | Info | |
| `34` | `null` | Group | Confidence | |
| `35` | `34` | Value | High | |
| `36` | `34` | Value | Medium | |
| `37` | `34` | Value | Low | |
| `38` | `null` | Group | Type | |
| `39` | `38` | Value | Bug | |
| `40` | `38` | Value | Risk | |
| `41` | `38` | Value | Optimization | |
| `42` | `38` | Value | Code Smell | |
| `43` | `38` | Value | Best Practice | |
| `44` | `38` | Value | Technical Debt | |

### 3. Classification: Category → Subcategory (IDs `60`–`173`)

| `id` | `parent_id` | Level | Label |
| ---: | ---: | :--- | :--- |
| `60` | `null` | Group | Classification |
| `61` | `60` | Category | Security |
| `62`–`71` | `61` | Subcategory | Authentication (`62`), Authorization (`63`), Secrets Management (`64`), Input Validation (`65`), Injection Vulnerabilities (`66`), Cryptography (`67`), Dependency Vulnerabilities (`68`), Data Exposure (`69`), Session Management (`70`), Security Logging & Auditing (`71`) |
| `72` | `60` | Category | Reliability |
| `73`–`82` | `72` | Subcategory | Error Handling (`73`), Fault Tolerance (`74`), Retry Logic (`75`), Timeout Management (`76`), Resilience Patterns (`77`), Availability Risks (`78`), Data Integrity (`79`), Race Conditions (`80`), Resource Cleanup (`81`), Failure Recovery (`82`) |
| `83` | `60` | Category | Correctness |
| `84`–`93` | `83` | Subcategory | Logic Errors (`84`), Edge Cases (`85`), Data Validation (`86`), State Management (`87`), Concurrency Bugs (`88`), Business Rule Violations (`89`), Numerical Accuracy (`90`), Null Handling (`91`), Type Safety (`92`), API Contract Violations (`93`) |
| `94` | `60` | Category | Performance |
| `95`–`104` | `94` | Subcategory | Database Efficiency (`95`), Algorithmic Complexity (`96`), Memory Usage (`97`), CPU Utilization (`98`), Network Efficiency (`99`), Caching (`100`), Concurrency (`101`), Resource Contention (`102`), Rendering Performance (`103`), Startup Performance (`104`) |
| `105` | `60` | Category | Scalability |
| `106`–`115` | `105` | Subcategory | Horizontal Scaling (`106`), Vertical Scaling (`107`), Distributed Systems (`108`), Load Balancing (`109`), Capacity Planning (`110`), Bottleneck Risks (`111`), Concurrency Limits (`112`), Service Growth Constraints (`113`), Database Scaling (`114`), Queue Backpressure (`115`) |
| `116` | `60` | Category | Compliance & Governance |
| `117`–`126` | `116` | Subcategory | Privacy (`117`), Regulatory Compliance (`118`), Auditability (`119`), Data Retention (`120`), Data Residency (`121`), Licensing (`122`), Policy Enforcement (`123`), Access Controls (`124`), Change Management (`125`), Governance Standards (`126`) |
| `127` | `60` | Category | Maintainability |
| `128`–`139` | `127` | Subcategory | Code Complexity (`128`), Readability (`129`), Documentation (`130`), Code Duplication (`131`), Dead Code (`132`), Naming Quality (`133`), Testability (`134`), Technical Debt (`135`), Refactoring Opportunities (`136`), Configuration Management (`137`), UI/UX (`138`), Accessibility (`139`) |
| `140` | `60` | Category | Architecture |
| `141`–`150` | `140` | Subcategory | Separation of Concerns (`141`), Modularity (`142`), Coupling (`143`), Cohesion (`144`), Layering Violations (`145`), Dependency Management (`146`), Service Boundaries (`147`), Domain Modeling (`148`), API Design (`149`), Extensibility (`150`) |
| `151` | `60` | Category | Developer Experience |
| `152`–`163` | `151` | Subcategory | Testing (`152`), CI/CD (`153`), Build System (`154`), Local Development (`155`), Debuggability (`156`), Observability (`157`), Deployment Process (`158`), Automation (`159`), Developer Tooling (`160`), Documentation Quality (`161`), UI/UX (`162`), Accessibility (`163`) |
| `164` | `60` | Category | Cost |
| `165`–`174` | `164` | Subcategory | Cloud Resource Waste (`165`), Infrastructure Overprovisioning (`166`), Storage Optimization (`167`), Database Cost Optimization (`168`), Excessive API Usage (`169`), Third-Party Service Costs (`170`), Redundant Computation (`171`), LLM Token Consumption (`172`), Caching Opportunities (`173`), Data Transfer Costs (`174`) |

### 4. Future Extensions (`175+`)

Any new tool, SAST category, or taxonomy category appends at `175`, `176`, ... without changing `1`–`174`.

---

## How URLs Work

| Goal | Hidden Node IDs | URL |
| :--- | :--- | :--- |
| Show all findings | none | `/#/reviews/20756` |
| Hide all `SAST Tools` (`3`) and `Info` (`33`) | `3`, `33` | `/#/reviews/20756?hide=3,33` |
| Hide `bandit` (`24`) and `Dead Code` (`132`) | `24`, `132` | `/#/reviews/20756?hide=24,132` |
| Show only **Withheld** via rule IDs (e.g. hide `AI Review` `2` and `Critical` `31`) | `2`, `31` | `/#/reviews/20756?hide=2,31` |
| Show **Withheld** skipping top 3 previewed on PR | `2`, `31` (+ `skip=3`) | `/#/reviews/20756?hide=2,31&skip=3` |
| Compact base-36 bitmask (`BigInt` of hidden node bits) | `3`, `33` | `/#/reviews/20756?f=300000w` |

## Filtering Algorithm (Frontend)

```text
1. On load: flatten `filter_tree` into `nodeMap[id] -> Set<commentIndex>`.
2. Read `hide` IDs from URL (or decode `f` base-36 bitmask into bit positions).
3. Union `nodeMap[id]` for each hidden ID into one `hiddenComments` set.
   (If a parent ID is hidden, e.g. `3` = SAST Tools, its `nodeMap[3]` already contains all child tool indexes.)
4. Render `comments.filter((_, idx) => !hiddenComments.has(idx))` (applying `skip` if present).
5. Clicking `Clear` removes `?hide` / `?f` / `?skip` and pushes history, so browser Back restores the previous filtered URL.
```
