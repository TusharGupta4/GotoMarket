# OpenGTM Platform Architecture & Go-To-Market Capability Audit

> **Scope:** Strictly read-only architectural and product capability review of OpenGTM across its Go backend (`apps/backend-go/`), PostgreSQL schema (`apps/backend-go/internal/migrate/`), worker/scheduler (`cmd/worker`, `cmd/scheduler`), and React frontend (`apps/web/`).

---

## 1. Current Product Capability Matrix

| Capability | Status | Implementation Evidence (Routes, Tables, Workers, UI) | Key Gaps |
| :--- | :--- | :--- | :--- |
| **Company Discovery** | **Implemented and connected** | `POST /api/collect`, `collect.Runner.run`, 7 parallel strategies (`strategies.go`), `collection_jobs`, `collection_job_stages`, `/search/*`, `/agents/:jobId` | Single-page SERP queries without pagination; raw yield bounded (~100–380/track). |
| **Customer / ICP Discovery** | **Implemented and connected** | `SearchProfile` (`b2b_saas_customers` preset, `AnalyzePromptSmart`), `evaluateCustomerQualification` | Relies purely on current query text; missing firmographic headcount for most web-discovered companies. |
| **Investor Discovery** | **Implemented and connected** | `startup_investors` preset, `evaluateInvestorQualification`, `recentInvestmentStatusWithWindow`, `attributedDescription` | No dedicated VC/portfolio database; relies on web/directory SERP snippets (`Crunchbase`, `AngelList`, `Tracxn` via DDG/SearXNG). |
| **Competitor Discovery** | **Implemented and connected** | `PresetCompetitors`, `evaluateCompetitorQualification` (`product_overlap`, `target_market`) | No dedicated competitor feature-matrix crawler; relies on search snippets and site text. |
| **Partner Discovery** | **Implemented and connected** | `evaluatePartnerQualification` (`partner_capability`, `industry_fit`, `geography`) | Same general discovery stack; no partner-program directory connector. |
| **Company Intelligence** | **Implemented but manual** | `companyintel.Service.AnalyzeLead`, `GET /api/lead/{id}/intelligence`, `POST /api/lead/{id}/enrich?action=company_intelligence`, `enrichment_cache`, `company_entities` | Triggered manually per lead via UI/API; not executed automatically during `collect`. |
| **Website Crawling & Enrichment** | **Implemented and connected** | `leadweb.ScanSite` / `CrawlSite`, `EnrichFromWebsites`, `verifyAndEnrichProfileWebsites`, `browserclient` | Hard-capped at 15 (legacy) / 35 (profile) missing-website lookups; slow/rate-limited at scale. |
| **Contact & Decision-Maker Discovery** | **Implemented and connected** | `EnrichDecisionMakers`, `crosslinkedStage`, `EnrichPersonalEmails`, `EmailWaterfall`, `POST /api/person/enrich`, `POST /api/records/company/find-people` | `DMBudget` clamped to 8 (profile) / 15 (legacy); `crosslinked` capped at 5 / 10; `EmailWaterfallBudget` = 15. |
| **Lead Scoring & Qualification** | **Implemented and connected** | `leadscore.Score`, `scoreWithProfile`, `Tier`, `EvaluateQualificationState`, `StampQualificationProvenance`, `task-detail-card.tsx` | Predicts **search/ICP relevance + contact completeness**, not purchase probability. |
| **Buying Signals** | **Implemented and connected** | `hiringStage` (`jobspy`), `ats_hiring`, `signalscan` (`signal_scan`), `poller` (`watch_poll`), `signals`, `watch_subscriptions`, `/signals/*`, `/watches/*` | `collect` only runs `jobspy` on top 8 leads (`Score >= 50`); `watches` / SEC EDGAR / RSS / pricing-diff live in a separate polling subsystem. |
| **CRM & Workbooks** | **Implemented and connected** (Workbooks) / **Implemented but manual** (CRM sync/records) | `wbcrud`, `run_workbook`, `refresh_workbook`, `/workbooks/*`, `/companies`, `/people`, `/api/crm/hubspot/*`, `crmpush` (`HubSpot`, `Salesforce`, `Attio`) | CRM push is manual or requires explicit workbook output/automation wiring; no automatic bidirectional CRM opportunity sync. |
| **Outreach & Campaigns** | **Implemented and connected** (Sequences) / **Implemented but manual** (Campaigns) / **Partially implemented** (Drafts) | `outreach_sequences`, `outreach_enrollments`, `outreach_sends`, `outreachsend`, `schedboot.Outreach`, `POST /api/campaigns/generate`, `outreach_drafts` | `campaigns/generate` is stateless LLM text generation; `outreach_drafts` is read-only with no draft-to-send path. |
| **Replies & Meetings** | **Partially implemented** (Bounces only) / **Not implemented** (Replies & Meetings) | `outreachinbound` (IMAP DSN bounce/complaint parser), `outreach_sends.opened_at` / `replied_at` | **No** reply detection/classification, **no** `opened_at`/`replied_at` writer in Go, **no** replies inbox, **no** meeting booking or calendar tables/routes. |
| **Automations** | **Implemented and connected** | `triggers`, `trigger_runs`, `autoengine`, `autoactions` (`webhook`, `push_crm`, `re_enrich`), `schedboot.Automations`, `/automations/*` | `sequencer` and `send_email` trigger actions are blocked at rule creation (`409 legacy_outreach_disabled/unavailable`). |
| **Analytics & Reporting** | **Partially implemented** | `RegisterAnalytics` (`/api/analytics/{overview,pipeline,enrichment,collection,llm}`), `/api/signals/analytics`, `/analytics/*` | `collection` and `llm` analytics are empty stubs; `pipeline.StatusTiers`, `enrichment.AvgScore`/`ScoreDistribution`, and `overview.EmailConfidence`/`Jobs` are unpopulated. |

---

## 2. Search Pipeline — Exact Technical Behaviour

1. **Request Payload (`POST /api/collect` in `internal/api/collectroute.go`):**
   - Accepts `query`, optional `profile_id`, `search_profile`, `workspace_id`. Enqueues a `jobs` row (`type='collect'`, `executor='go'`, `3600s` worker timeout).
   - Frontend (`/search/*`, `apps/web/src/pages/search.tsx`) sends only `{ query }`.
2. **SearchProfile, TargetRole & HardRequirements (`internal/collect/pipeline.go:216`, `internal/searchprofile/generalize.go`):**
   - When `COLLECT_MODERN_PROFILES=true` (default in `config.LoadCollect`), `searchprofile.ResolveSmart` resolves explicit `SearchProfile` or runs `AnalyzePromptSmart(ctx, query, llmFn)` (LLM JSON enrichment runs only if `len(query) > 100`).
   - `EffectiveTargetRole` selects `customer`, `investor`, `competitor`, or `partner` (or `general` inside `qualificationModule` for generic market queries).
   - `extractHardRequirements` extracts `MinEmployees`, `MaxEmployees`, `RequireActiveHiring`, `HiringRoleKeywords`, `RequireGeoMatch`, `ExcludeStaffing`, `ExcludeJobBoards`, `RequireInvestorEvidence`, `RecentInvestmentYears`, and `SoftPreferences`.
3. **Parallel Discovery (`pipeline.go:235-267`, `strategies.go`):**
   - Runs 7 strategies concurrently, each bounded by `StrategyTimeout = 180s`, looping sequentially across `j.activeTracks()`:
     - `maps`, `web`, `directories`, `linkedin`, `job_boards`, `review_sites`, `registry_sources`.
4. **Validation (`validateStage`, `internal/collect/validate.go`):**
   - `ValidateAll(all, true)` runs `CleanEntityCandidate` and `ValidateEntityCandidate` (rejecting generic categories, job-board listings, `City, ST` locations, truncated titles, and excluded staffing/job boards).
5. **Deduplication (`dedupStage`, `internal/collect/dedup.go`):**
   - `Dedupe(valid, 85)` merges by non-platform `RegistrableDomain` and fuzzy `TokenSortRatio >= 85` per role, plus `ExistingCompanies` check against `leads` in Postgres.
6. **Geography Gate (`geoStage`, `internal/collect/geogate.go`):**
   - `judgeLeadGeography` drops foreign ccTLD/city contradictions while preserving multi-geography targets and leads with unknown geography.
7. **Initial Scoring (`scoreStage`, `internal/collect/ai.go`, `internal/leadscore/score.go`):**
   - `AIScoreLeads` scores sequential batches of `5` via LLM (`ExtractJSON`, `maxTokens=600`); falls back to `leadscore.Score` for zero-scored leads (e.g., when OpenRouter returns HTTP 429).
8. **Website Discovery & Enrichment (`enrichStage`, `internal/collect/enrich.go`):**
   - Missing-website search (`j.search` + `j.fetch`, `500ms` sleep) is capped at **`15` leads** (legacy) / **`35` leads** (profile).
   - Website verification/scraping runs in batches of **`5`** (`EnrichFromWebsites` / `verifyAndEnrichProfileWebsites`) using `leadweb.ScanSite` (home + `/contact`, `/contact-us`, `/about`).
9. **Post-Validation & Rescore (`postValidateStage`, `pipeline.go:1189`):**
   - `ValidateAll(scored, false)` drops `no_contact_data`, clears invalid/platform/gov domains, re-runs `judgeLeadGeography` on newly discovered domains/cities, and recomputes `leadscore.Score` before downstream people/hiring stages.
10. **People, Email & Signal Enrichment (`pipeline.go:387-404`):**
    - `decisionMakersStage`: `DMBudget` (`15` legacy, clamped to `8` if `profileActive`), `concurrency = 2`.
    - `waterfallStage`: `EmailWaterfallBudget = 15`, sequential.
    - `personalEmailsStage`: **uncapped**, sequential (`1s` sleep/lead) over leads with `ContactPerson != "" && Website != ""`.
    - `crosslinkedStage`: `Score >= 40 && DecisionMakers == ""`, capped at **`10`** (legacy) / **`5`** (profile).
    - `hiringStage`: `Score >= 50`, capped at **`8`** (or `4` for edu); skipped for investor/edu profiles via `SkipsHiringQualification`.
    - `smtpStage`: `Score >= 40`, capped at **`10`** (legacy) / **`5`** (profile).
    - `deliverabilityStage`: `DeliverabilityBudget` (`20` legacy, clamped to `5` if `profileActive`), sequential.
11. **Qualification, Quality Gate & Storage (`qualityStage` & `store`, `pipeline.go:460-590`):**
    - `EvaluateQualificationState` computes `QualificationState` (`discovered`, `verified_company`, `partially_qualified`, `qualified`, `rejected`), `criteria_status`, and `criteria_evidence` and persists them into `FieldProvenance`.
    - `StateRejected` or `Score < 30` (`unqualified`) are rejected; `StateQualified` and `StatePartiallyQualified` are stored one-by-one via `j.store.Upsert` in `leads`.

---

## 3. Discovery Sources, Provider Inventory & Configured Limits

| Strategy (`sourcecatalog` key) | Mechanism & Auth | Queries / Track | Cap / Query | Max Raw Candidates / Track | Coverage & Cost |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`maps`** (`google_maps`) | Browser service `/v1/scrape/google_maps` (`MapsTimeout=150s`), internal token | `1` (`q` + `city`, only if `hasGeo`) | `20` | **`20`** | Local businesses; free (local Chromium) |
| **`web`** (`duckduckgo`) | Keyless `ddgs` (`/v1/search`, fallback to `KeyedEngines` if 0 hits) + `j.fetch` (8s) | Up to `4` | `15` | **`60`** | Global web; free keyless (`KeyedEngines` paid if configured) |
| **`directories`** (`directories`) | `j.search` + HTML listing parse (12s) on `clutch`, `goodfirms`, `g2`, `softwaresuggest` (30 cards/page) | `3`–`7` | `10` | `30–70` (or up to `300+` if listing pages parse, bounded by `180s` & `5` RPM) | B2B SaaS / agency / investor directories; free |
| **`linkedin`** (`linkedin`) | `j.search` (`site:linkedin.com/company` or `/school`), snippet-only | `2` | `10` | **`20`** | Global LinkedIn snippets; free |
| **`job_boards`** (`job_boards`) | `j.search` (`naukri`, `indeed`, `foundit`, `wellfound`), snippet-only | `3`–`5` | `10` | **`30–50`** | India/Global job boards; free |
| **`review_sites`** (`ambitionbox`) | `j.search` (`ambitionbox`, `glassdoor`, `g2/products`), snippet-only | `3`–`4` | `10` | **`30–40`** | India/Global review snippets; free |
| **`registry_sources`** (`directories`) | `sources.json` (`91` total, `83` enabled; `AllSources(region, true) + "global"`), batch `10`, capped at `RegistrySourceCap = 20` | `1` / source (`20` sources) | `8` | **`160`** | 59 global, 41 India, 13 US, 9 EU; free |

- **Pagination & Total Cap:** None of the search strategies paginate past page 1 (`MaxResults` 8–20). Theoretical raw output per track without directory card expansion is **`~380`** (realistically `100–250` before validation/dedup).
- **500–5,000 Candidate Feasibility:** **Not supported** by the current architecture. Single-page queries, `RegistrySourceCap = 20`, `StrategyTimeout = 180s`, `RateLimiter` (`2–10` RPM/domain), and hard downstream enrichment caps (`15/35` website lookups, `8/15` DMs, `5/10` CrossLinked, `4/8` JobSpy) prevent both discovering and enriching 500–5,000 candidates.

---

## 4. Scoring and Qualification Formulas

- **Temperature Tiers (`leadscore.Tier`):** `hot` (`75–100`), `warm` (`50–74`), `cold` (`25–49`), `unqualified` (`0–24`).
- **Profile Scoring (`scoreWithProfile` in `internal/leadscore/score.go:574`):**
  - **Website:** `has_website` (`10`) + `verified_official_bonus` (`8` if `website_verified`) + `+10` if `RequireAcademicDomain`.
  - **Contacts:** `email` verified (`10 + 5` bonus) or unverified (`+3`); `phone` verified (`10`) or unverified (`+4`); `linkedin` (`5`); `multiple_contacts` (`5` if `>= 3` verified channels).
  - **Evidence:**
    - *Customer/Partner:* `company_size_large` (`15` for `51-200`, `201-500`, `500+`), `hiring_signals` (`+5`), `specialization_match` (`20` for `>=3` boundary keyword/industry hits, `15` for `2`, `10` for `1`).
    - *Investor:* thesis hits (`>=3 -> +20`, `2 -> +15`, `1 -> +8`), stage match (`+15` or `+10`).
  - **Geography & DMs:** `tier1_city` / target city (`10` or `5`); `decision_maker_found` (`15`) + title match (`+3`) + `>= 2` DMs (`+5`); `founded_year` (`+3`); `revenue_range` (`+3`).
  - **Ceilings & Reliability:** `directory_only` / unverified capped at `45` (or `24` if `unqualifiedUnverified`); `websiteVerified && !emailVerified` capped at `68`; `ApplyReliability` nudges by `±4` (`ReliabilitySwing = 8`).
- **What the score measures:** It measures **search/ICP relevance + contact completeness**, **not** purchase probability or verified buying intent.
- **Qualification (`EvaluateQualificationState` in `internal/leadscore/qualification.go`):**
  - `StateRejected` (any `CriterionContradicted` or `score < 30`) → `StateDiscovered` (`!websiteVerified`) → `StatePartiallyQualified` (any `CriterionUnknown`) → `StateQualified` (all requested module criteria `CriterionVerified`).

---

## 5. Business / Product Profile Capabilities

- **Finding:** OpenGTM has **no persistent founder, product, or workspace ICP profile table** in PostgreSQL (`workspaces` stores only `name`, `slug`, `description`, `icon`; `workspace_settings` stores integration/provider keys).
- **Search behavior:** `POST /api/collect`, unified search, and Copilot `start_collection` use **only the current search query** (or explicit `search_profile` JSON in the API payload). Legacy fallback scoring (`icp.json`) and Copilot (`internal/copilot/prompt.go`) still embed a static `"Yupcha Superadmin Console"` prompt template rather than a configurable workspace product profile.
- **Reusable schemas:** `searchprofile.SearchProfile` (`TargetIndustries`, `ICPCriteria`, `HardRequirements`, `Geography`, `DecisionMakerTitles`, `ExclusionRules`) already models the entire ICP/product target structure and can be persisted per workspace without inventing a new schema.

---

## 6. Buying Intent and Customer Need

OpenGTM distinguishes signals across two disconnected layers:
1. **Inline during `collect` (`hiringStage`, `jobspy`):** Queries Indeed/Naukri (`max_jobs = 3`) for up to `8` leads (`Score >= 50`), classifies `growth_signal` (`hiring`, `growing`, `rapid_growth`, `hypergrowth`) and tech keywords in job text (`adopting`/`expanding`/`using`), and adds `score_boost` (`+5` to `+25`). This is an **observed hiring event / inferred potential need**, not verified purchase intent.
2. **Standalone `signalscan` & `watches`/`poller` (`INTENT_POLLER_ENABLED`):** Supports SEC EDGAR Form D (`company_funded`, `executive_hired`), `ats_hiring` (Greenhouse/Lever/Ashby), RSS news, LinkedIn job-change tracking (`ddgs`), `tech_stack` HTML diff, and `/pricing` page SHA-256 diff (`pricing_page_change`).
- **Gap:** `ats_hiring`, SEC EDGAR, `tech_stack`, and pricing diffs are **not** integrated into `collect`, and no composite **buying-intent score** exists.

---

## 7. End-to-End Go-To-Market Automation Gaps

`Business profile (MISSING)` → `ICP definition (MANUAL per-query)` → `Discovery (AUTOMATED)` → `Company intelligence (MANUAL per-lead)` → `Buying signals (PARTIAL: hiring only on top 8; watches separate)` → `Decision-makers (AUTOMATED, capped 5–15)` → `Lead prioritization (AUTOMATED relevance score + qualification state)` → `Outreach (HYBRID: sequences automated; campaigns/drafts manual)` → `Replies (MISSING: bounce-only IMAP)` → `Meetings (MISSING)` → `Customers / CRM (MANUAL / output-col push)` → `GTM analytics (PARTIAL: collection/LLM stubs)`.

---

## 8. Scale, Cost and Performance Limitations

- **Concurrency & Timeouts:** `GO_WORKER_CONCURRENCY = 4`, `BROWSER_MAX_CONCURRENCY = 4`, `collectLimit = 3600s`, `StrategyTimeout = 180s`, `dbStatementTimeout = 60s`.
- **LLM Usage:** Serial `AIScoreLeads` batches of `5` (`maxTokens = 600`); local `openrouter/free` frequently hits `HTTP 429` daily rate limits, forcing heuristic fallback mid-job.
- **Process-Local Cache & Rate Limiter:** `leadweb.Cache` (`2000` entries, `10m` TTL; bypassed by `Searcher.WebSearch`) and `leadweb.RateLimiter` (`2–10` RPM/domain, 5-failure `15m` circuit breaker) are per-process, not shared across worker replicas.
- **O(N²) Fuzzy Dedup & Serial Upserts:** `Dedupe` compares `TokenSortRatio` across kept records; `EnrichPersonalEmails` runs uncapped with `1s` sleeps; `store` executes 1 DB transaction per lead.

---

## 9. Existing Reusable Components

- `internal/searchprofile` (`SearchProfile`, `HardRequirements`, `ResolveSmart`, `CleanEntityCandidate`, `ValidateEntityCandidate`)
- `internal/leadscore` (`scoreWithProfile`, `EvaluateQualificationState`, `StampQualificationProvenance`)
- `internal/companyintel` (grounded multi-page crawl + JSON-LD + `enrichment_cache` + `company_entities` split storage)
- `internal/providers/firmo/atshiring.go` & `secedgar.go` (structured, keyless, high-trust hiring and funding APIs)
- `internal/wbcrud`, `internal/outreachsend`, `internal/autoengine`, `internal/poller` (execution, sequence sending, trigger engine, and watch polling)

---

## 10. Top Five Architectural Bottlenecks

1. **No Persistent Product / ICP Context:** Every search starts cold from a raw query string, forcing generic keyword guessing instead of grounded founder/product positioning.
2. **Single-Page SERP Discovery Without Pagination or Structured Sources:** `max 8–20` results per query + `RegistrySourceCap = 20` + `180s` strategy timeout physically cap discovery far below 500–5,000 candidates and rely on noisy directory snippets.
3. **Hard-Capped, Sequential Enrichment & `BROWSER_MAX_CONCURRENCY = 4`:** Website discovery (`15/35`), DMs (`8/15`), CrossLinked (`5/10`), and serial `AIScoreLeads` / `EnrichPersonalEmails` throttle throughput and leave most leads unenriched.
4. **Disconnected Buying Signals & Company Intelligence:** `companyintel`, `ats_hiring` (Greenhouse/Lever/Ashby), and `poller` (SEC EDGAR, pricing diffs) do not feed into `collect` scoring/qualification.
5. **Broken Engagement Feedback Loop:** Outreach ends at SMTP send + bounce detection; missing reply classification, meeting tracking, and live collection/LLM analytics prevent closed-loop GTM attribution.

---

## 11. Prioritized Roadmap

| Priority | Initiative | Why It Matters | Existing / Missing | Expected Impact & Complexity |
| :--- | :--- | :--- | :--- | :--- |
| **P0** | **Workspace Business & Product Profile** | Grounds every search, Company Intel, and campaign in what the founder sells. | **Reuse:** `SearchProfile`, `workspace_settings`, `copilot/prompt.go`. **Missing:** CRUD UI/API + automatic merge into `ResolveSmart` and `campaigngen`. | **Impact:** High (eliminates `icp.json` legacy bias & prompt guesswork). **Complexity:** Low–Medium. |
| **P0** | **Paginated Batch Discovery + Structured Sources (`ats_hiring`, SEC EDGAR)** | Breaks the ~100–250 raw lead ceiling and cuts `registry_sources` snippet noise. | **Reuse:** `atshiring.go`, `secedgar.go`, `leadweb.Searcher`. **Missing:** SERP page/offset cursoring and batch job fan-out for 500–5,000 leads. | **Impact:** High (scalable recall + verified headcount/hiring/funding). **Complexity:** Medium–High. |
| **P1** | **Unify `companyintel` & Signal Intent Scoring** | Separates relevance from actual buying intent (`adopting` + `pricing_page_change` + `ats_hiring`). | **Reuse:** `companyintel.Service`, `poller`, `signals`. **Missing:** Async post-collect `companyintel` queue + composite `intent_score`. | **Impact:** High (actionable prioritization). **Complexity:** Medium. |
| **P1** | **Scale Pipeline Concurrency & Shared Redis Cache/Limiter** | Eliminates O(N²) dedup, serial LLM/email bottlenecks, and duplicate domain hits across replicas. | **Reuse:** `redis` already in `docker-compose.yml`, `leadweb.Cache`, `RateLimiter`. **Missing:** Parallel LLM batching, LSH/blocking in `Dedupe`, Redis-backed cache/limiter, batch DB upserts. | **Impact:** High (enables 500–5,000 lead runs). **Complexity:** Medium–High. |
| **P2** | **Close the Engage-to-Analytics Loop (Replies, Meetings, Live Analytics)** | Connects outreach to replies, booked meetings, and real funnel conversion metrics. | **Reuse:** `outreachinbound`, `outreach_sends.replied_at`, `analytics` routes. **Missing:** IMAP reply classifier, calendar/meeting table, `analytics/collection` & `analytics/llm` SQL queries. | **Impact:** Medium–High (end-to-end GTM attribution). **Complexity:** Medium. |
