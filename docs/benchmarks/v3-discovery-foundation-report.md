# OpenGTM Blueprint V3 — Discovery Foundation Report

**Date:** 2026-12-01  
**Scope:** Discovery Foundation inside `apps/backend-go/internal/leadweb` per `OPENGTM_REVISED_IMPLEMENTATION_BLUEPRINT_V3.md`.  
**Strict scope respected:** Zero new services, zero new databases or migrations, zero new Go/Python dependencies, zero changes to `firmo/robots.go`, `collect.NormalizeURL`, intelligence extraction/persistence, APIs, frontend, or bulk enrichment.

---

## 1. Files Changed

### Modified Existing Files
| File | Changes |
|---|---|
| `apps/backend-go/internal/leadweb/leadweb.go` | Wired `leadweb.New`'s existing egress-guarded `public *http.Client` into `Fetcher.SetRawHTTP(public)` so `FetchRaw` reuses the existing SSRF-hardened client. |
| `apps/backend-go/internal/leadweb/fetch.go` | Added `SetRawHTTP`, `RawFetchOptions`, `RawFetchResult`, and `Fetcher.FetchRaw` with per-hop SSRF egress checks, manual redirect validation, per-domain rate limiter/circuit-breaker checks, timeouts, MIME content-type filtering, and bounded response-size caps without triggering Chromium/browser escalation. |
| `apps/backend-go/internal/leadweb/htmltext.go` | Added `HeadingSection`, `InternalLink`, `CleanedPage`, and `ExtractCleanedPage` preserving `<h1>`–`<h6>` heading hierarchy and inline link context, stripping nav/header/footer/script/style/cookie overlays from `CleanText`, collecting normalized boundary-checked `InternalLinks` (including nav/footer discovery links), computing FNV-1a `ContentHash`, and recording `Truncated`. Existing `ExtractVisibleText`, `ScanSite`, `Meta`, and `Links` are unchanged. |

### Added Files
| File | Purpose |
|---|---|
| `apps/backend-go/internal/leadweb/urlnorm.go` | `DiscoveryCacheVersion = 1`, `WithWorkspace` / `WorkspaceFrom`, `NormalizePageURL` (preserving `?ref=`, unknown query params, and internal repeated slashes `//`), `ClassifyHostBoundary` (3-tier subdomain policy), `IsExcludedCrawlPath`, and `DeduplicateURLs`. |
| `apps/backend-go/internal/leadweb/robots.go` | `OriginKey` (`scheme://hostname[:port]`), `ParseRobots` (UA groups, `Allow`/`Disallow` longest-match + `*` + `$`, clamped `Crawl-delay`, `Sitemap:` directives), and workspace-isolated, schema-versioned `OriginRobotsCache` with leader-cancellation-safe singleflight and conservative status handling. |
| `apps/backend-go/internal/leadweb/classify.go` | Path + anchor-text-only `ClassifyPageURL` (strictly ignoring query strings) and `PrioritizeCandidates` budget selector with per-category and secondary-subdomain caps plus truncation tracking. |
| `apps/backend-go/internal/leadweb/sitemap.go` | `DiscoverSitemapURLs` (`robots.txt` `Sitemap:` + standard fallbacks, `<sitemapindex>` recursion, `<urlset>` streaming XML, `.xml.gz` gzip decompression with compressed/uncompressed byte caps, HTML soft-404 rejection, child sitemap priority scoring, priority-based URL retention, bounded concurrency, explicit truncation flags) and workspace-isolated, versioned `SitemapCache`. |
| `apps/backend-go/internal/leadweb/fetch_raw_test.go` | Focused tests for `FetchRaw`: redirects, SSRF blocking on initial & redirect hops, size limits (strict & truncate modes), content-type filtering, timeouts, and zero browser escalation. |
| `apps/backend-go/internal/leadweb/robots_test.go` | Focused tests for `OriginKey`, `ParseRobots`, origin isolation, conservative status handling (`200`, `404`/`410`, `401`/`403`, `5xx` retry/defer, network failure retry/stop), workspace isolation, and singleflight leader cancellation. |
| `apps/backend-go/internal/leadweb/urlnorm_test.go` | Focused tests for `NormalizePageURL` (`?ref=`, `//`, unknown params, tracking param stripping, ports), 3-tier subdomain classification, excluded paths, and deduplication. |
| `apps/backend-go/internal/leadweb/sitemap_test.go` | Focused tests for sitemap indexes, `.xml.gz`, priority child selection over blog/image/author sitemaps, priority URL retention under truncation, HTML soft-404 rejection, SSRF child blocking, 403 robots halt, and workspace-isolated `SitemapCache`. |
| `apps/backend-go/internal/leadweb/classify_clean_test.go` | Focused tests for query-ignoring `ClassifyPageURL`, `PrioritizeCandidates` category/subdomain budgets, and `ExtractCleanedPage` heading preservation, link context, boilerplate/cookie stripping, `InternalLinks`, `ContentHash`, and truncation. |

---

## 2. Functionality Implemented

1. **`FetchRaw` (`fetch.go`):**
   - Bounded HTTP `GET` (`DefaultRawMaxBytes = 5 MiB`, `DefaultRawTimeout = 10s`, `DefaultRawMaxRedirects = 6`).
   - Walks redirects manually (`ErrUseLastResponse`), validating every initial and redirect hop against `egress.CheckURLFor` and respecting `RateLimiter` circuit breakers.
   - Optional `AllowedContentTypes` MIME validation before reading the full body, strict or prefix-truncating byte limits (`Truncated` flag), and timeout classification (`TimedOut`).
   - Completely bypasses `Fetcher.Fetch`'s `< 500`-rune challenge escalation to headless Chromium so small `robots.txt` and binary `.xml.gz` files are never HTML-wrapped or UTF-8-corrupted.

2. **Origin-Keyed Robots Handling (`robots.go`):**
   - `OriginKey` canonicalizes `scheme://hostname[:port]` (lowercased scheme/host, default `:80`/`:443` omitted, custom ports preserved) so `example.com`, `www.example.com`, `blog.example.com`, `docs.example.com`, and alternate ports are cached independently.
   - `OriginRobotsCache` salts cache & singleflight keys with `workspaceID + "\x00v" + DiscoveryCacheVersion + "\x00" + origin`, bounds size (`512` entries) and TTL (`15m` parsed / `2m` 5xx defer / `1m` unreachable), and isolates shared fetches from individual caller cancellation via `context.WithoutCancel` + `15s` timeout.
   - Conservative status policy:
     - `200 OK`: `allowed_parsed` (enforces UA rules, longest-match `Allow`/`Disallow` with `*` and `$`, `Crawl-delay` clamped `0..5s`, and captures `Sitemap:` directives; caps body at RFC 9309 512 KiB and records `Truncated`).
     - `404` / `410`: `unavailable_404` (proceed).
     - `401` / `403` (and unexpected 4xx): `restricted_403` (halt origin).
     - `5xx`: bounded retry (`1` retry with delay), then `server_error_5xx` (stop/defer; never fails open).
     - Network/timeout: bounded retry (`1` retry), then `unreachable_timeout` (stop; never fails open).

3. **Safe URL Normalization (`urlnorm.go`):**
   - `NormalizePageURL` accepts only `http`/`https`, lowercases scheme/host, strips default ports and `#fragment`, trims only a single optional trailing `/` on non-root paths without collapsing internal or trailing `//`, strips only curated marketing/analytics tracking parameters (`utm_*`, `hsa_*`, `fbclid`, `gclid`, `gbraid`, `wbraid`, `dclid`, `msclkid`, `mc_cid`, `mc_eid`, `_hsenc`, `_hsmi`, `mkt_tok`, `yclid`, `twclid`, `igshid`, `_ga`, `_gl`, `oly_enc_id`, `oly_anon_id`, `vero_id`), and explicitly preserves `ref` and all unknown query parameters sorted deterministically.

4. **Sitemap Discovery & Priority-Based Discovery (`sitemap.go`, `classify.go`):**
   - Reads `Sitemap:` directives from the origin's `RobotsPolicy` first, falling back to `/sitemap.xml`, `/sitemap_index.xml`, `/sitemap-index.xml`, `/wp-sitemap.xml` when none are declared.
   - Streams XML (`encoding/xml.NewDecoder`) for both `<sitemapindex>` (up to `MaxIndexDepth = 2`) and `<urlset>`, decompresses `.xml.gz` / gzip magic bytes (`0x1f 0x8b`) with bounded `5 MiB` compressed / `10 MiB` uncompressed caps, strips UTF-8 BOM, and rejects HTML `200 OK` soft-404 responses.
   - Scores child sitemaps (`scoreSitemapURL`) so product, service, solution, company, page, customer, case-study, integration, partner, security, trust, compliance, and pricing sitemaps are fetched before blog/post/news/author/image/video/media sitemaps (`MaxLowPriorityChildSitemaps = 2`, `MaxChildSitemaps = 10`, bounded `Concurrency = 2`).
   - Ranks discovered URLs by category priority rather than XML document order before applying `MaxDiscoveredURLs` (`500`), recording `TruncatedChildSitemaps`, `TruncatedURLs`, and `TruncatedPayload` explicitly.
   - `PrioritizeCandidates` provides reusable priority-budget selection (`MaxPages`, `MaxPerCategory`, `MaxSubdomainPages`, `MaxPerSubdomainHost`, `Truncated`).
   - `SitemapCache` provides workspace-isolated, versioned caching (`ws + "\x00v1\x00" + origin + "\x00" + optsDigest`).

5. **Three-Tier Subdomain Policy (`urlnorm.go`):**
   - `HostPrimary`: seed host and `www.` equivalence (`example.com` <-> `www.example.com`).
   - `HostSecondaryUseful`: same registrable org domain (`SameOrganizationDomain`) + allowlisted useful subdomain (`blog`, `docs`, `developer`, `developers`, `support`, `help`, `kb`, `careers`, `jobs`, `customers`, `partners`, `trust`, `security`) with no excluded labels.
   - `HostExcluded`: auth/infra/staging subdomains (`login`, `auth`, `signin`, `accounts`, `sso`, `oauth`, `webmail`, `mail`, `cdn`, `static`, `assets`, `media`, `api`, `dev`, `staging`, `sandbox`, `status`, `admin`, `billing`, etc.), off-org domains, `IsPlatformOrDirectoryDomain` hosts, and non-allowlisted subdomains.

6. **Page Classification (`classify.go`):**
   - `ClassifyPageURL` evaluates ONLY `parsed.Path` + normalized `anchorText` (and secondary subdomain label when path is generic/root), never inspecting `parsed.RawQuery`, preventing query-string noise (`?product=123`, `?category=services`) from distorting discovery priority.

7. **Clean Page Text (`htmltext.go`):**
   - `ExtractCleanedPage` parses HTML once (`parseHTML`), strips `script`, `style`, `template`, `noscript`, `iframe`, `svg`, `nav`, `header`, `footer`, and cookie/GDPR/OneTrust/Cookiebot consent overlays from `CleanText`, preserves `<h1>`–`<h6>` headings as structured `Headings` and `#`..`######` lines, preserves compact inline link context (`Anchor (/path)` / `Anchor (host/path)`), collects normalized discovery links across the full page (including nav/header/footer while excluding auth/junk/consent overlays) into `InternalLinks`, computes FNV-1a `ContentHash`, and flags `Truncated`.

---

## 3. Tests Executed and Results

All tests were executed in `golang:1.27.3` with `/repo/apps/backend-go` mounted.

| Command | Scope | Result |
|---|---|---|
| `gofmt -w` + `gofmt -l` on all 12 new/modified `internal/leadweb` files | Formatting check | **PASS** (0 diffs on touched files) |
| `go vet ./internal/leadweb/...` | Static analysis | **PASS** |
| `go test -race -v -run 'TestFetchRaw\|TestOriginKey\|TestParseRobots\|TestOriginRobotsCache\|TestNormalizePageURL\|TestClassifyHostBoundary\|TestIsExcludedCrawlPath\|TestDiscoverSitemap\|TestClassifyPageURL\|TestPrioritizeCandidates\|TestExtractCleanedPage' ./internal/leadweb/...` | All 11 new Discovery Foundation test functions (24+ subtests) under race detector | **PASS** (`1.220s`, 0 races) |
| `go test ./internal/leadweb/...` | Full `internal/leadweb` package suite | **PASS** (`3.406s`) |
| `go test -run 'TestRobotsVectors' ./internal/providers/firmo/...` | Legacy `firmo/robots.go` vector parity | **PASS** (`0.019s`) |
| `go vet ./internal/providers/scrape/... ./internal/collect/... && go test ./internal/providers/scrape/... ./internal/collect/...` | Downstream `leadweb` consumers | **PASS** (`scrape` `0.177s`, `collect` `2.045s`) |

---

## 4. Important Architectural Decisions

1. **Zero-cycle Layer-1 placement in `internal/leadweb`:** Placing `FetchRaw`, `robots.go`, `urlnorm.go`, `sitemap.go`, `classify.go`, and `ExtractCleanedPage` directly in `internal/leadweb` avoids any import cycle (`leadweb` imports only stdlib, `golang.org/x/net/html`, `browserclient`, `config`, and `egress`) and makes every primitive immediately reusable by the upcoming recursive crawler (`CrawlSite`), `deep_scraper`, and `companyintel`.
2. **Preserving existing parity invariants:** `internal/providers/firmo/robots.go` (`TestRobotsVectors`) and `internal/collect/validate.go` (`collect.NormalizeURL`) were left completely untouched so existing deduplication and Python-parity vectors remain intact.
3. **Separate link-collection pass vs. boilerplate-stripped content pass in `ExtractCleanedPage`:** Navigation bars and footers are stripped from `CleanText` so boilerplate never pollutes downstream intelligence prompts, while `InternalLinks` still extracts and classifies `<nav>`/`<header>`/`<footer>` links (excluding cookie banners and auth/junk paths) so high-value discovery targets like `/products`, `/services`, `/customers`, and `/case-studies` are never missed.
4. **Process-local cache versioning & workspace isolation:** Both `OriginRobotsCache` and `SitemapCache` key entries by `workspaceID + "\x00v" + DiscoveryCacheVersion + "\x00" + origin` (+ options digest for sitemaps), deep-clone returned policies/results, and use bounded TTLs and capacities.

---

## 5. Remaining Limitations

1. **No recursive page crawler wired yet (`CrawlSite`):** Per strict scope, this cycle delivers the Discovery Foundation primitives only; recursive BFS page fetching, `IsAuthOrSoft404Page`, `deep_scraper` migration, `companyintel`, and API/UI wiring are deferred to subsequent phases.
2. **Secondary-origin robots enforcement during bulk sitemap ingestion:** `DiscoverSitemapURLs` immediately enforces the seed origin's `robots.txt` on all same-origin `<url><loc>` entries without issuing speculative `robots.txt` requests for every secondary subdomain mentioned in a large sitemap. Secondary subdomains (`docs.`, `blog.`, etc.) must still pass `OriginRobotsCache.Allows(ctx, targetURL)` when the crawler selects them for fetching.
3. **Raw HTTP-only sitemap/robots fetching:** `FetchRaw` intentionally uses Go's egress-guarded `http.Client` (no Playwright/browser escalation) to keep XML/gzip payloads uncorrupted and protect browser pool capacity. Hosts that block standard Go HTTP TLS fingerprints on `/robots.txt` or `/sitemap.xml` with `403` will follow the conservative `restricted_403` halt policy unless future telemetry justifies adding raw-byte `impersonate` support to `browser-service`.
4. **No live Phase 0 benchmark rerun:** Per instructions, live 5-website benchmarking was not rerun during this Discovery Foundation cycle.
