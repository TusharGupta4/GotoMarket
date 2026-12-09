# OpenGTM V3 — Recursive Website Crawler Report

**Date:** 2026-12-01  
**Scope:** Recursive Website Crawler (`CrawlSite`) in `apps/backend-go/internal/leadweb` + `deep_scraper` migration in `apps/backend-go/internal/providers/scrape`  
**Blueprint Reference:** `OPENGTM_REVISED_IMPLEMENTATION_BLUEPRINT_V3.md` (§5.2, §6.2–§6.7, §9.2)

---

## 1. Summary

Implemented `leadweb.CrawlSite` using the approved Discovery Foundation primitives (`FetchRaw`, `OriginRobotsCache`, `DiscoverSitemapURLs`, `NormalizePageURL`, `ClassifyHostBoundary`, `ClassifyPageURL`, `PrioritizeCandidates`, `ExtractCleanedPage`) and migrated `deep_scraper` onto `CrawlSite` while preserving existing provider interfaces, workbook compatibility, and Phase 1 contact/size extraction guards.

No new services, databases, migrations, external dependencies, structured intelligence extractors, APIs, or frontend changes were introduced.

---

## 2. Implementation Details

### 2.1 Recursive Crawler (`apps/backend-go/internal/leadweb/crawl.go`)

- **Entry point & configuration (`CrawlSite`, `CrawlOptions`):**
  - Safe zero-value defaults: `MaxPages=10`, `MaxDepth=2`, `MaxPerCategory=3`, `MaxSubdomainPages=3`, `MaxPerSubdomainHost=2`, `Concurrency=2` (clamped at `4`), `PerPageTimeout=12s`, `SiteBudget=45s`, `MaxPageBytes=2 MiB`, `MaxCleanChars=12,000`, robots respected (`SkipRobots=false`), sitemaps discovered (`SkipSitemap=false`), standard high-value fallback seeds enabled (`SkipFallbackSeeds=false`).
- **Homepage + Sitemap Discovery + Priority BFS:**
  1. Normalizes the seed URL (`NormalizePageURL`) and enforces `egress.CheckURLFor` before any request.
  2. Evaluates the seed origin's `robots.txt` via `OriginRobotsCache.EvaluateOrigin`; conservatively halts with `StoppedByRobots=true` and zero page fetches on `403`, `5xx`, timeout/unreachable, or blocked URLs.
  3. Discovers sitemap entries via `DiscoverSitemapURLs` and records sitemap truncation flags into `CrawlResult`.
  4. Fetches the homepage (`depth=0`) first, extracts `CleanedPage` via `ExtractCleanedPage`, and seeds a max-priority frontier (`container/heap` ordered by `Priority DESC, Depth ASC, Order ASC`) from homepage `InternalLinks`, prioritized sitemap candidates (`PrioritizeCandidates`), and standard fallback paths (`/about`, `/products`, `/services`, `/solutions`, `/customers`, `/case-studies`, `/integrations`, `/security`, `/contact`).
  5. Expands discovered links recursively up to `MaxDepth` with bounded concurrency (`Concurrency`) and atomic frontier scheduling (`popNext` under `stateMu`).
- **Three-tier Subdomain Policy & Per-Origin Robots Enforcement:**
  - Classifies every candidate via `ClassifyHostBoundary` (`HostPrimary`, `HostSecondaryUseful`, `HostExcluded`) and rejects excluded hosts and `IsExcludedCrawlPath` URLs.
  - Before fetching **any** page (including secondary useful subdomains such as `docs.`, `customers.`, `trust.`, `blog.`, `security.`), evaluates that page's actual origin via `OriginRobotsCache.Allows` and records its outcome in `CrawlResult.RobotsOrigins`.
  - On cross-origin redirects, re-checks `ClassifyHostBoundary`, `IsExcludedCrawlPath`, and destination-origin `robots.txt`, discarding disallowed or out-of-boundary destinations.
- **SSRF, Redirects, Crawl-Delay, Rate Limits, and Fetch Escalation:**
  - Uses `Fetcher.Fetch` (Tier 2 `impersonate` -> Tier 3 `browser` -> Tier 4 `flaresolverr` escalation, with `RateLimiter` and circuit breaker) when a browser client is configured, and falls back to bounded `Fetcher.FetchRaw` (per-hop `egress.CheckURLFor`, HTML content-type validation, Latin-1/UTF-8 decoding, `MaxPageBytes` truncation) when running HTTP-only.
  - Exposed non-breaking `FetchResult.FinalURL` in `apps/backend-go/internal/leadweb/fetch.go` so `CrawlSite` inspects post-redirect destinations on Tier 2/3/4 without breaking existing `FetchResult.URL` callers.
  - Enforces per-origin `Crawl-delay` pacing via `originPacer` (clamped at `5s`, context-cancellable) so concurrent workers honor per-origin delays without blocking unrelated origins.
- **Auth Wall & Soft-404 Filtering (`IsAuthOrSoft404Page`):**
  - Detects HTTP `401`/`403`/`404`/`410`/`5xx`, redirects to excluded auth/login paths, password-form login shells, soft-404 pages returning HTTP `200`, and parked-domain placeholders.
  - Skipped pages increment `SkippedAuthOrSoft404` and do **not** consume `MaxPages`.
- **Deduplication & Preserved Page Artifacts:**
  - Canonical URL deduplication via `visited` + `queued` maps (covering both requested and post-redirect URLs).
  - Content-hash deduplication (`CleanedPage.ContentHash`) skips catch-all SPA fallback duplicates (`SkippedDuplicates`).
  - Each `CrawledPage` preserves `RequestedURL`, `SourceURL`, `StatusCode`, `TierUsed`, `Depth`, `Category`, `Priority`, `HostTier`, `RawHTML`, `RawTruncated`, and `Cleaned` (`Title`, `MetaDesc`, `Headings`, `CleanText`, `InternalLinks`, `ContentHash`, `Truncated`).
  - `CrawlResult` surfaces explicit `Truncated` and `TruncationReasons` (`max_pages`, `max_depth`, `category_cap`, `subdomain_cap`, `site_budget_timeout`, `sitemap_truncated`, `page_body_truncated`, `clean_text_truncated`).

### 2.2 `deep_scraper` Migration (`apps/backend-go/internal/providers/scrape`)

- Migrated `deepScraper.enrich` (`website.go`) onto `leadweb.CrawlSite`:
  - Reuses the configured `*leadweb.Fetcher` when wired via `scrape.Configure` (giving production `deep_scraper` browser-service escalation, rate limiting, and egress allowlists), or wraps the caller's strict egress `*http.Client` in an HTTP-only `*leadweb.Fetcher` (`SetRawHTTP(c)`) when running standalone or in unit tests.
  - Removed the duplicated `guardedGet`, `decodeBody`, `deepHeaders`, `errTooManyRedirects`, and static `dsPages` scraping loop from `website.go`.
  - Passes workspace identity via `leadweb.WithWorkspace(ctx, providers.WorkspaceFrom(ctx))` and scopes `siteMemory` (`site_cache.go`) keys by workspace (`siteCacheKey`) so tenants never share cached site walks.
  - Preserves all existing `deep_scraper` output fields (`email`, `email_confidence`, `phone`, `company_size`, `founding_year`, `address`, `description`, `industry_tags`, `linkedin_url`, `twitter_url`, `facebook_url`, `decision_makers`, `contact_person`, `contact_title`), error messages (`"No data extracted from N pages"`), and Phase 1 accuracy protections (no `/privacy` attribution, no guessed emails, strict leadership/size filters).

---

## 3. Verification

Ran `gofmt`, `go vet`, and `go test -race -count=1` inside `golang:1.27.3` on the directly affected packages:

```sh
gofmt -s -w internal/leadweb/fetch.go internal/leadweb/crawl.go internal/leadweb/crawl_test.go \
  internal/providers/scrape/website.go internal/providers/scrape/site_cache.go \
  internal/providers/scrape/unit_test.go internal/providers/scrape/accuracy_test.go \
  internal/providers/scrape/vectors_test.go
go vet ./internal/leadweb/... ./internal/providers/scrape/...
go test -race -count=1 ./internal/leadweb/... ./internal/providers/scrape/...
```

**Results:**
- `go vet ./internal/leadweb/... ./internal/providers/scrape/...`: **PASS**
- `ok github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb 7.548s` (**PASS** with `-race`)
- `ok github.com/debpalash/OpenGTM/apps/backend-go/internal/providers/scrape 1.419s` (**PASS** with `-race`)

### Focused Crawler & Migration Test Coverage

- `internal/leadweb/crawl_test.go`:
  - `TestCrawlSiteHomepageAndSitemapPriorityBFS` — homepage + sitemap discovery, priority ordering of about/products/services/solutions/customers/case-studies/integrations/security ahead of low-priority archive/notes pages, preserved headings/clean text/internal links/hashes/truncation.
  - `TestCrawlSiteThreeTierSubdomainAndPerOriginRobots` — three-tier host boundary enforcement, independent per-origin `robots.txt` check on secondary subdomains (`403` on `docs.` halts only `docs.` while primary and `customers.` continue), `MaxSubdomainPages`/`MaxPerSubdomainHost` caps.
  - `TestCrawlSiteSeedOriginRobotsHalts` — conservative halt on seed `403` with zero page fetches.
  - `TestCrawlSiteSSRFAndRedirectValidation` — blocks `169.254.169.254` redirect hops, discards `/login` redirects, checks destination-origin `robots.txt` on cross-origin subdomain redirects, follows safe relative redirects.
  - `TestCrawlSiteCrawlDelayRespected` — enforces `Crawl-delay` pacing across concurrent workers.
  - `TestCrawlSiteAuthAndSoft404Detection` — skips password login shells and HTTP 200 soft-404 pages without consuming `MaxPages`.
  - `TestCrawlSiteURLAndContentDeduplication` — deduplicates normalized URL variants and identical-content SPA catch-all pages.
  - `TestCrawlSiteBudgetsPageDepthSizeAndTime` — enforces `MaxDepth`, `MaxPageBytes`, `MaxCleanChars`, and `SiteBudget` timeout with explicit truncation telemetry.
  - `TestCrawlSiteBrowserTierEscalationAndFinalURL` — verifies `Fetcher.Fetch` browser-tier path and `FinalURL`/`TierUsed` preservation.
  - `TestCrawlSiteConcurrentRaceSafety` — exercises `Concurrency=4` across primary and secondary subdomains under `-race`.
- `internal/providers/scrape/accuracy_test.go`, `unit_test.go`, `vectors_test.go`:
  - `TestDeepScraperUsesCrawlerSitemapAndLinkDiscovery` — confirms non-hardcoded paths (`/company/executive-leadership`) discovered via sitemap + homepage links populate leadership, contact email, and company size.
  - `TestDeepScraperRespectsRobotsTxt` — confirms `deep_scraper` halts on `403` `robots.txt` with zero page fetches.
  - `TestDeepScraperRedirectGuard` — verifies SSRF hop blocking and `/about` -> `/about-us` redirect handling through `CrawlSite`.
  - All 70+ `TestProviderVectors` scenarios (including all `deep_*` output assertions) pass with `-race`.

---

## 4. Limitations & Notes for Next Task

1. **No structured company intelligence yet:** `CrawlSite` returns cleaned, attributed, bounded `CrawledPage` outputs (`Headings`, `CleanText`, `InternalLinks`, `SourceURL`, `ContentHash`, `Truncated`) ready for the upcoming `internal/companyintel` extractor, which is intentionally deferred to the next task.
2. **Per-crawl vs. shared caches:** `CrawlSite` accepts an optional shared `*OriginRobotsCache` via `CrawlOptions.RobotsCache`; callers performing multiple site crawls in the same process (e.g., future company intelligence orchestration) can pass a shared cache to maximize `robots.txt` cache reuse across calls.
3. **Lightweight `website_scraper` unchanged:** `website_scraper` continues to use `leadweb.ScanSite` for quick contact-only scans; only `deep_scraper`'s multi-page discovery/fetch workflow was migrated to `CrawlSite` in this task.
4. **Vector call-sequence note:** Legacy `testdata/vectors.json` fixtures recorded Python `deep_scraper.py`'s static 14-path GET list (including `/privacy`). `vectors_test.go` preserves 100% strict output JSON verification for all `deep_*` scenarios while asserting the V3 crawler invariants (`/robots.txt` before homepage, `/privacy` never fetched) for `deep_scraper` call logs.

---

## 5. Files Changed in This Task

- `apps/backend-go/internal/leadweb/crawl.go` *(new)* — `CrawlSite`, `CrawlOptions`, `CrawledPage`, `CrawlResult`, `IsAuthOrSoft404Page`, priority-BFS frontier, per-origin `Crawl-delay` pacer.
- `apps/backend-go/internal/leadweb/crawl_test.go` *(new)* — focused unit and concurrency (`-race`) tests for `CrawlSite`.
- `apps/backend-go/internal/leadweb/fetch.go` *(modified)* — added non-breaking `FetchResult.FinalURL` populated from `browserclient.RenderResult.FinalURL`.
- `apps/backend-go/internal/providers/scrape/website.go` *(modified)* — migrated `deepScraper` onto `leadweb.CrawlSite`; removed duplicated `guardedGet`, `decodeBody`, `deepHeaders`, and static `dsPages` fetch loop.
- `apps/backend-go/internal/providers/scrape/site_cache.go` *(modified)* — workspace-scoped `siteCacheKey` for `siteMemory`.
- `apps/backend-go/internal/providers/scrape/accuracy_test.go` *(modified)* — added `TestDeepScraperUsesCrawlerSitemapAndLinkDiscovery` and `TestDeepScraperRespectsRobotsTxt`.
- `apps/backend-go/internal/providers/scrape/unit_test.go` *(modified)* — updated `TestDeepScraperRedirectGuard` for `CrawlSite` robots/sitemap pre-checks while keeping SSRF and `/about -> /about-us` assertions.
- `apps/backend-go/internal/providers/scrape/vectors_test.go` *(modified)* — kept strict `deep_scraper` output assertions and replaced legacy static 14-path call-list equality with V3 crawler call invariants.
- `docs/benchmarks/v3-recursive-crawler-report.md` *(new)* — this report.
