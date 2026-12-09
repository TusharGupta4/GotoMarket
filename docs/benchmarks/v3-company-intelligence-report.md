# OpenGTM V3 — Structured Company Intelligence Report

**Date:** 2026-12-01  
**Scope:** Structured Company Intelligence extraction, deterministic grounding, and split persistence layer in `apps/backend-go/internal/companyintel` (+ conservative JSON-LD helper in `apps/backend-go/internal/providers/firmo/jsonld.go`)  
**Blueprint Reference:** `OPENGTM_REVISED_IMPLEMENTATION_BLUEPRINT_V3.md` (§6.8–§6.10, §8.2, §9.1–§9.2)

---

## 1. Summary

Implemented the on-demand, evidence-grounded structured company intelligence layer inside `apps/backend-go/internal/companyintel` on top of `leadweb.CrawlSite`, `llm.Client.ExtractJSON`, `aicol.Guard.Untrusted`, `aicol.ValidCitation`, `aicol.GroundedQuote`, `firmo.ExtractStructuredFacts`, `enrichcache`, `tenancy.InWorkspace`, `opengtm_record_accept`, and `workbook.MergeFieldProvenance`.

No new database tables, migrations, external dependencies, services, bulk enrichment jobs, API endpoints, or frontend screens were introduced.

---

## 2. Implementation Details

### 2.1 Conservative JSON-LD Helper (`apps/backend-go/internal/providers/firmo/jsonld.go`)

Added exported `StructuredItem`, `StructuredFacts`, and `ExtractStructuredFacts(htmlText, pageURL)` reusing `parseHTMLMeta` and `iterJSONLD` without altering existing `jsonld_firmographics` behavior:
- **Products** are extracted only from explicit `@type: Product`, `SoftwareApplication`, `WebApplication`, `MobileApplication`, or `ProductGroup` nodes (including nested `hasOfferCatalog`/`makesOffer`/`itemOffered` nodes that explicitly carry those types).
- **Services** are extracted only from explicit `@type: Service`, `ProfessionalService`, `ITService`, `FinancialService`, or `GovernmentService` nodes.
- **`knowsAbout`** is mapped strictly to `Capabilities` and is never promoted to products or integrations.
- **`award` / `awards`** is mapped strictly to `Awards` and is never promoted to certifications.
- Generic **`audience`** metadata is intentionally excluded from `CustomerSegments`.
- Propagates `Truncated` when unclosed JSON-LD or meta tags are detected.

### 2.2 Schema & Category Model (`apps/backend-go/internal/companyintel/schema.go`)

- Versioned contract: `SchemaVersion = 1`, `CacheFieldName = "company_intelligence:v1"`, `DefaultCacheTTL = 7 days`, `RecordAcceptSource = "provider:company_intelligence"`.
- Every extracted claim (`SourcedFact`) carries: `Value`, `Details`, `Category`, `SourceURL`, `Quote`, `EvidenceType`, `Confidence`, `ValidationStatus`, `Extractor`, `FetchedAt`, and `PageTruncated`.
- Covers all 8 V3 intelligence areas inside `IntelligenceFields` (with missing categories remaining empty rather than invented):
  1. `company_overview` & `business_model`
  2. `products`
  3. `services`
  4. `target_industries` & `customer_segments`
  5. `integrations_and_partners`
  6. `customers_and_partnerships`
  7. `case_studies`
  8. `certifications_and_compliance`
- Keeps `knowsAbout` (`Supplementary.Capabilities`) and `award` (`Supplementary.Awards`) isolated from primary intelligence fields.

### 2.3 Multi-Page Evidence Bundling & LLM Extraction (`apps/backend-go/internal/companyintel/extract.go`)

- **`BuildCrawlEvidenceBundle(crawl, maxChars)`:**
  - Prioritizes multiple crawled pages by category weight (`homepage` > `offerings` > `about` > `customers` > `tech_and_trust` > `careers_contact` > `other`), priority, and depth.
  - Allocates proportional per-page character budgets under the `18,000`-rune ceiling so multiple high-value pages (products, services, customers, integrations, security) are always included instead of only the homepage.
  - Strips raw HTML/boilerplate by using `CleanedPage` (`Title`, `MetaDesc`, `Headings`, `CleanText`), wraps each page block with `aicol.Guard{On: true}.Untrusted(body, sourceURL)` prefixed by `[SOURCE_URL: <exact_url>]`, and injects an explicit truncation warning whenever a page was truncated.
  - Builds exact verification lookup maps (`FetchedURLs`, `FetchedText`, `PageTruncated`, `StructuredFacts`) preserving each claim's link to its source page.
- **`ExtractWithLLM(ctx, extractor, companyName, bundle, maxTokens)`:**
  - Accepts `JSONExtractor` (satisfied directly by `*llm.Client.ExtractJSON`), runs a single bounded synthesis call (`DefaultLLMMaxTokens = 1800`) with `aicol.UntrustedNotice` appended to the system prompt, and tolerates nil/empty/malformed partial JSON structures gracefully.

### 2.4 Evidence Grounding & Partitioning (`apps/backend-go/internal/companyintel/ground.go`)

`GroundAndPartition` enforces zero-trust deterministic verification before any claim enters `Verified` or `Unverified`:

| Decision Rule | Behavior |
| :--- | :--- |
| **Source URL gate** | Every claim's `source_url` must pass `aicol.ValidCitation` against crawled `bundle.FetchedURLs` (with canonical normalization fallback). Uncrawled or malformed URLs are immediately discarded. |
| **Verbatim quote gate** | `aicol.GroundedQuote(quote, pageText)` must confirm verbatim whitespace-normalized presence on the cited page **and** `valueSupportedByText` must confirm the claimed entity/value aligns with the cited quote/page. |
| **First-party vs. external distinction** | First-party site claims are tagged `verified_grounded` (`first_party_page_text_citation`) or `verified_structured_data` (`first_party_structured_metadata`) — **never** `independently_verified` (`external_verified_source`). |
| **Inferred / unquoted quarantine** | Claims lacking a verbatim grounded quote or explicitly marked `inferred: true` are never promoted to `Verified`; if page text still supports their core tokens, they are quarantined in `Result.Unverified` (`unverified_inferred`, `ai_inference`, confidence `<= 0.40`). Completely unbacked claims are discarded. |
| **Integrations vs. generic technologies** | Generic languages/frameworks/protocols (`React`, `TypeScript`, `HTML5`, `CSS`, `Python`, `Go`, `REST`, `JSON`, etc.) are unconditionally rejected as integrations. Conditional infrastructure platforms (`AWS`, `Google Cloud`, `Azure`, `Kubernetes`, `Docker`, etc.) are rejected unless the verbatim grounded quote explicitly states an integration/connector/marketplace/partner relationship. |
| **Certifications vs. awards** | Award/ranking phrases (`G2 Leader`, `Forbes`, `Inc 5000`, `Best Workplace`, `Cool Vendor`, etc.) are rejected from `certifications_and_compliance`. Verified certifications require explicit compliance/security standard signals (`SOC 2`, `ISO 27001`, `HIPAA`, `GDPR`, `PCI DSS`, `FedRAMP`, etc.). |
| **Customer segments vs. generic audience** | Vague terms (`everyone`, `businesses`, `all users`, `companies`, `global`, etc.) are rejected from `customer_segments`. |
| **Truncation awareness** | Claims sourced from truncated pages (`RawTruncated`, `Cleaned.Truncated`, or unclosed JSON-LD) carry `PageTruncated: true` and downgraded confidence (`0.85 -> 0.65` for JSON-LD, `0.80 -> 0.65` for page quotes). |
| **Deduplication** | Normalized per-category deduplication prioritizes `verified_structured_data` > `verified_grounded` > `unverified_inferred` and never duplicates a verified claim into `Unverified`. |

### 2.5 Split Persistence & On-Demand Service (`store.go`, `service.go`)

- **`PGStore` (zero DDL, reuses existing PostgreSQL tables inside `tenancy.InWorkspace`):**
  1. **`enrichment_cache` (`SaveCached` / `LoadCached`):** Stores full `CompanyIntelligenceResult` (including quotes, `Verified`, `Unverified`, `Supplementary`, `Discovery`) under versioned `CacheFieldName = "company_intelligence:v1"` and `enrichcache.CanonicalKey`. Reads validate `SchemaVersion == SchemaVersion`, `WorkspaceID == workspaceID`, and normalized `Website`; mismatches miss cleanly. Failed/robots-blocked/0-page/`llm_error_structured_only` runs are never persisted into 7-day cache.
  2. **`company_entities.accepted_fields` (`SaveVerifiedToEntity`):** Writes verified canonical facts **only** via `CanonicalVerifiedPayload` (defensively filtering `!f.IsVerified()`) using `opengtm_record_accept(ws, 'company', entityID, verifiedJSON, 'provider:company_intelligence', false)` so higher-priority manual edits are preserved and audit rows are recorded.
  3. **`leads.field_provenance` (`MergeLeadProvenance`):** Locks the lead row with `gen.New(tx).LockLeadFieldProvenance` and merges only a compact `ProvenanceSummary` (`< 1 KiB`) under `"company_intelligence"` via `workbook.MergeFieldProvenance`, never duplicating claim arrays, quotes, or unverified text.
- **`MemoryStore`:** In-memory reference implementation of `Store` enforcing the same workspace isolation, cache versioning, verified-only promotion, and `< 1 KiB` provenance contracts for deterministic unit tests.
- **`Service.AnalyzeLead`:** On-demand single-lead pipeline (`cache check` -> `leadweb.CrawlSite` -> `BuildCrawlEvidenceBundle` -> `ExtractWithLLM` -> `GroundAndPartition` -> 3-way split persistence). When the LLM fails or returns invalid JSON, deterministic JSON-LD verified facts are preserved with `Status: "llm_error_structured_only"` and recorded errors without polluting the 7-day cache.

---

## 3. Verification

Ran static checks and race-enabled tests once inside `golang:1.27.3` on the directly affected packages:

```sh
gofmt -s -w internal/companyintel/*.go internal/providers/firmo/jsonld.go internal/providers/firmo/jsonld_structured_test.go
go vet ./internal/companyintel/... ./internal/providers/firmo/...
go test -race -count=1 -v ./internal/companyintel/...
go test -race -count=1 ./internal/providers/firmo/...
```

**Results:**
- `go vet ./internal/companyintel/... ./internal/providers/firmo/...`: **PASS**
- `ok github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel 1.240s` (**PASS** with `-race`)
  - `TestMultiPageExtractionAndGroundingAcrossAllCategories`
  - `TestEvidenceURLValidationGroundedVsUnsupportedAndInferredQuarantine`
  - `TestTruncatedPagesDowngradeConfidenceAndRecordMetadata`
  - `TestInvalidLLMJSONPartialResponsesAndProviderFailures` (provider error, nil JSON, malformed partial fields)
  - `TestPersistenceSplitWorkspaceIsolationAndCacheVersioning`
- `ok github.com/debpalash/OpenGTM/apps/backend-go/internal/providers/firmo 25.026s` (**PASS** with `-race`, including `TestExtractStructuredFactsConservativeMapping` and all existing `firmo` vector tests)

---

## 4. Remaining Limitations

1. **API & frontend integration:** done; see section 6. (Originally deferred from this task.)
2. **PostgreSQL live-DB test:** done; see section 6.3. (Originally exercised only through `MemoryStore`.)
3. **First-party self-attestation boundary:** All website-derived claims remain tagged as first-party (`first_party_page_text_citation` / `first_party_structured_metadata`). Third-party external verification (e.g., independent SOC 2 registry checks) is not performed and claims are never labeled `independently_verified`.
4. **No bulk enrichment:** `Service.AnalyzeLead` operates strictly on an individual lead on demand; bulk company enrichment remains excluded.

---

## 5. Files Changed

- `apps/backend-go/internal/providers/firmo/jsonld.go` *(modified)* — added exported `StructuredItem`, `StructuredFacts`, and `ExtractStructuredFacts`.
- `apps/backend-go/internal/providers/firmo/jsonld_structured_test.go` *(new)* — unit tests for conservative JSON-LD mapping.
- `apps/backend-go/internal/companyintel/schema.go` *(new)* — V3 schema types, versioned cache constants, evidence/verification enums, and compact `ProvenanceSummary`.
- `apps/backend-go/internal/companyintel/extract.go` *(new)* — multi-page `BuildCrawlEvidenceBundle` (bounded, fenced via `aicol.Guard.Untrusted`) and single-pass `ExtractWithLLM`.
- `apps/backend-go/internal/companyintel/ground.go` *(new)* — deterministic `GroundAndPartition` reusing `aicol.ValidCitation` & `aicol.GroundedQuote` with anti-misclassification guards and JSON-LD merge.
- `apps/backend-go/internal/companyintel/store.go` *(new)* — `Store` interface, `PGStore` (zero-DDL split persistence across `enrichment_cache`, `company_entities.accepted_fields`, `leads.field_provenance`), and `MemoryStore`.
- `apps/backend-go/internal/companyintel/service.go` *(new)* — on-demand single-lead `Service.AnalyzeLead` orchestrating `leadweb.CrawlSite`, extraction, grounding, and split persistence.
- `apps/backend-go/internal/companyintel/companyintel_test.go` *(new)* — focused unit & `-race` tests covering multi-page extraction, grounding, anti-misclassification, truncation, LLM failures, workspace isolation, cache versioning, and split persistence.
- `docs/benchmarks/v3-company-intelligence-report.md` *(new)* — this report.

---

## 6. API and Frontend Integration (2026-12-01)

### 6.1 What was wired

| Layer | Change |
|---|---|
| `POST /api/lead/{lead_id}/enrich?action=company_intelligence[&force_refresh=true]` | New action on the **existing** enrich SSE route (`leadenrich.go`). Same auth chain as the other enrich actions (`Authenticate` -> `Workspace` -> `RequireRole tables.write/editor/admin`). Frames: `start`, `result` (full payload, `cached`, `message`), `saved` (verified/unverified counts), `done`. A seed-level stop emits `result` and then an `error` frame. |
| `GET /api/lead/{lead_id}/intelligence` | New read route (`companyintel.go`), registered beside the enrich route behind the same `GO_LLM_ROUTES_ENABLED` switch and `Authenticate` + `Workspace` middleware. Returns the latest workspace-scoped cached result, or `{"status":"not_analyzed"}` (HTTP 200) when the lead has no website or no valid cache entry. Unknown lead -> 404, no auth -> 401, foreign workspace header -> 403. |
| Execution | Both call `companyintel.Service.AnalyzeLead` with `companyintel.NewPGStore(pool)`. The crawler and extraction code are not touched by the integration (one crawler fix, section 6.4). |
| Deduplication | In-process single-flight keyed `workspace|lead_id`. A second click, tab or caller that arrives while a run is in flight waits for that run's result instead of starting a second crawl or LLM call. After the run, `AnalyzeLead` serves the 7-day cache; `force_refresh=true` bypasses it. |
| Frontend | `CompanyIntelligencePanel` on the Lead Detail Research tab, an "Analyze Company" button in the Enrich panel, `useLeadIntelligence` / `useAnalyzeCompany` hooks, `fetchLeadIntelligence`, `EnrichAction` extended. |

No new tables, migrations, services or dependencies. Stored data reuses `enrichment_cache` (full result, key `company_intelligence:v1`), `company_entities.accepted_fields` (verified claims only, via `opengtm_record_accept(..., replace_values=false)` so manual edits win) and `leads.field_provenance` (compact summary).

### 6.2 User-visible behavior

- **Analyze Company** (Research tab, or Enrich panel which switches to the Research tab). The button is disabled while a run is pending; the other Enrich buttons are disabled too.
- States: loading skeleton, "Crawling ... This can take up to a minute", empty ("Not analyzed yet" / "This lead has no website"), error banner with retry (load) or the server message (analyze), cached ("Cached result - Analyzed <time>", button becomes **Re-analyze**, which sends `force_refresh=true`).
- Ten categories are shown: company overview, business model, products, services, target industries, customer segments, integrations and partners, customers and partnerships, case studies, certifications and compliance.
- Every claim shows a status badge, its exact quote (when different from the value), a source link, confidence, and a truncated-page flag. Only `http(s)` URLs become links.
- **Verified vs unverified are separate blocks.** "Supported by the company's website (N)" and a dashed amber "Unverified or inferred (N)" block that states these are not saved to the company record.
- Website claims are labelled "Quoted on company site" or "Site structured data" and the panel states they are first-party and **not independently verified**. The label "Independently verified" is only rendered for the reserved `independently_verified` status, which website content never produces.
- A seed-level stop explains the real cause (refused address, unreachable site, robots) instead of always saying "robots".

### 6.3 Verification

| Check | Result |
|---|---|
| `go build ./...`, `go vet` (api, leadweb, companyintel, identity) | clean |
| `go test ./internal/api/ ./internal/leadweb/` (full repo mounted, so docs-presence tests run) | PASS |
| `go test -race ./internal/companyintel/ ./internal/identity/ ./internal/leadweb/` | PASS |
| `TestLeadCompanyIntelligenceHTTPFlowAndDeduplication` | PASS: GET before analysis is `not_analyzed`; 4 concurrent identical POSTs produce exactly 1 LLM call; GET after returns the cached result; workspace B sees nothing; `force_refresh=true` calls the LLM again |
| Route-table tests (`TestLLMRoutePatterns`, `TestRegisterLLMRoutesFlagOff`) | updated from 4 to 5 routes, PASS |
| `TestPGStorePersistenceSplitIsolationAndManualEditProtection` (`-tags integration`, real PostgreSQL 16, FORCE RLS as a NOBYPASSRLS role) | PASS: cache round trip, workspace isolation, expiry miss, non-cacheable status not stored, stale `schema_version` miss, entity resolution scoped to workspace, manual edit survives, unverified claim never reaches `accepted_fields`, cross-workspace entity write rejected, lead provenance merge keeps other keys and stays under 2 KiB |
| Existing LLM and enrich integration tests on `internal/api` (`-tags integration`) | PASS |
| `bun test tests/company-intelligence.test.tsx` (6 tests) and `tsc -b` | PASS: verified/unverified separation, source links, first-party wording, cached/empty/loading/error/analyzing states, non-http link neutralised, SSE payload parsing, `force_refresh` query |

Test databases were throwaway databases created in the local PostgreSQL container (`ci_intel_it`, `ci_intel_e2e`); the dev database was not written to.

### 6.4 End-to-end run

Stack: a freshly built `opengtm-api-go` image (embedded UI included), migrated with the repo's `migrate` image into a fresh PostgreSQL database, FORCE RLS as the `app_rls_test` NOBYPASSRLS role, `APP_ENV=test` with `EGRESS_ALLOW_HOSTS` so the crawler may reach the fixture, a fixture "company website" (4 linked pages plus robots.txt) and an OpenAI-compatible stub LLM served through the real `custom_openai` provider code path. Driven through the in-app browser.

Flow: Lead Detail -> Research tab (empty state) -> Analyze Company (double-click) -> `POST .../enrich?action=company_intelligence` -> `CrawlSite` -> LLM extraction -> grounding -> PostgreSQL -> UI.

- Fixture saw **1** LLM call and **1** fetch per page for the double-click (dedup works end to end).
- Result: 4 pages analyzed, **7 verified** claims, all "Quoted on company site" with exact quotes and source links.
- The stub deliberately returned a fabricated certification ("ISO 27001", quote not on the page) and an inference with no page support; both were **dropped**, neither appeared as verified.
- Page reload showed "Cached result" with **0** crawl or LLM calls (state served from `enrichment_cache`).
- Re-analyze (`force_refresh`) ran a new crawl; an inference supported by page text but without a verbatim quote (stubbed) appeared in the separate **Unverified or inferred** block with the "Unverified - AI inference" badge.
- PostgreSQL after the run: `enrichment_cache` row `company_intelligence:v1`; `company_entities.accepted_fields` gained `company_overview`, `products`, `integrations_and_partners`, `customers_and_partnerships`, `case_studies`, `certifications_and_compliance` owned by `provider:company_intelligence` (priority 20, below `manual` 100 and `import:` 50); no unverified text in `accepted_fields`; `leads.field_provenance` carries a compact `company_intelligence` summary with counts only.
- Auth: no token -> 401 on both routes; unknown lead -> 404; foreign `X-Workspace-ID` -> 403.

**Integration blocker found and fixed (crawler):** `leadweb.New` passes a nil `*browserclient.Client` as a non-nil `Browser` interface when no browser service is configured (`docker-compose.lite.yml`). `fetchCrawlPage` then took the browser tier for every page and every page failed, so the crawl returned `no_pages` (and robots.txt checks could trip the per-domain circuit breaker). `crawl.go` now uses `browserAvailable()`, which treats an unconfigured client as absent and uses the raw HTTP path. Regression test: `TestCrawlSiteUnconfiguredBrowserFallsBackToRawHTTP`.

### 6.5 Remaining limitations

1. **Public sites only, by design.** The crawler's egress guard refuses private and loopback addresses; the `EGRESS_ALLOW_HOSTS` exemption applies only when `APP_ENV` is `test` or `bench`. The end-to-end run used `APP_ENV=test` for this reason. Real runs against third-party sites over the internet and with a real LLM provider were not performed: the environment has no provider key, so extraction quality on real sites is unmeasured.
2. **Not independently verified.** Every claim is a first-party statement. There is no third-party registry check.
3. **Entity fields only grow.** `opengtm_record_accept(..., replace_values=false)` protects manual edits but also keeps previously accepted verified claims when a later run no longer finds them. A re-analysis never removes facts from `company_entities`.
4. **Single-flight is per API process.** With several API replicas two concurrent requests on different replicas can both run; the second then overwrites the same cache key. The leader request's context drives the crawl, so if the leader disconnects, waiting callers receive its cancellation error and can retry.
5. **Latency.** Per-domain rate limiting makes a small site take roughly 25-45 s. The 45 s site budget can cut a crawl short on slow sites; one end-to-end run covered 3 of 4 pages without a truncation flag. This is crawler behavior from the earlier task and was left unchanged.
6. **Failed runs are not cached.** `robots_blocked`, `no_pages` and LLM-failure results are returned to the caller but not stored, so a later GET reports `not_analyzed` and the UI shows the last result only until it refetches.
7. **Frontend scope.** Only the Lead Detail page was changed. `lead-detail-sheet.tsx` and bulk surfaces do not show intelligence. The web app has no component-test harness, so the panel is covered by server-render tests, `tsc -b` and the browser run, not by interaction tests.
8. **Supplementary fields** (`capabilities`, `awards`) are returned by the API but not rendered.

### 6.6 Files changed in the integration

- `apps/backend-go/internal/api/companyintel.go` *(new)* � GET handler, `enrichRun.companyIntelligence`, single-flight, SSE JSON frames, `crawlStopMessage`.
- `apps/backend-go/internal/api/companyintel_test.go` *(new)* � HTTP flow, dedup, isolation, `force_refresh`.
- `apps/backend-go/internal/api/llmroutes.go` *(modified)* � wiring (`Intel` extractor, store, fetcher, single-flight state, new GET route).
- `apps/backend-go/internal/api/leadenrich.go` *(modified)* � `company_intelligence` action and `force_refresh` parsing.
- `apps/backend-go/internal/api/llmroutes_test.go` *(modified)* � route count 4 -> 5.
- `apps/backend-go/internal/identity/workspace_ctx_helper.go` *(new)* � `ContextWithWorkspace`, used by the handler tests.
- `apps/backend-go/internal/companyintel/pgstore_integration_test.go` *(new, `integration` tag)* � real-PostgreSQL persistence test.
- `apps/backend-go/internal/leadweb/crawl.go`, `crawl_test.go` *(modified)* � unconfigured-browser fix and regression test.
- `apps/web/src/components/company-intelligence-panel.tsx` *(new)* � panel.
- `apps/web/src/pages/lead-detail.tsx`, `src/lib/api.ts`, `src/lib/hooks.ts`, `src/lib/query-client.ts` *(modified)*.
- `apps/web/tests/company-intelligence.test.tsx` *(new)*.
- `docs/benchmarks/v3-company-intelligence-report.md` *(this section)*.
