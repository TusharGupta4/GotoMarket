# OpenGTM V3 — Phase 1, Task 1: Reliability & Safety Fixes Report

**Date:** 2026-12-01  
**Scope:** Phase 1 — Task 1 only (Reliability & Safety Fixes). No sitemap discovery, recursive crawling, structured company intelligence, new services, database migrations, or unrelated frontend changes were introduced.  
**Guardrails Verified:**
- `OPENGTM_REVISED_IMPLEMENTATION_BLUEPRINT_V3.md`, `docs/benchmarks/v3-phase0-baseline.md`, and `docs/benchmarks/v3-phase0-baseline-2026-12-01.json` were **not modified**.
- Original leads (`id <= 136`, count = `136`), Phase 0 tagged benchmark leads (`source = 'phase0_baseline'`, count = `5`), and Phase 0 workbooks (`name LIKE '[Phase0]%'`, count = `4`) remain intact in Postgres.

---

## 1. Problems Identified

From the Phase 0 baseline (`docs/benchmarks/v3-phase0-baseline.md` and `v3-phase0-baseline-2026-12-01.json`), five reliability and safety defects were targeted:

1. **Chain-of-thought leakage (`internal/llm/openai.go`):** Reasoning models (e.g. `openrouter/free`) that exhausted tokens in `message.reasoning` and returned empty/null `message.content` had their raw internal chain-of-thought returned as user-facing content and persisted into `workbook_enrichments.value`.
2. **Web research hallucination, untracked LLM calls, and truncation (`internal/api/leadenrich.go`):** `POST /api/lead/{id}/enrich?action=web_research` generated company profiles solely from existing lead columns without live evidence (producing fabricated claims such as `Postmark (NASDAQ: POSTM)` and DigitalOcean `"privately held"`), bypassed `llm_usage_daily` accounting (`0` calls recorded), and truncated saved `leads.description` at 2,000 runes mid-sentence.
3. **Contact extraction false positives & dropped social URLs (`internal/leadweb/htmltext.go`, `internal/providers/scrape/website.go`, `internal/api/leadenrich.go`):**
   - Placeholders (`0000-000000`) and tracking IDs / Unix timestamps (`1495738492`, `1700000000`) were extracted as phone numbers.
   - Sentry DSNs (`examplePublicKey@o0.ingest.sentry.io`) and package version strings with numeric TLDs (`my-project-name@2.3.12`) were extracted as company emails.
   - HTML section headings (`"Meet the teambehind Linear"`, `"DigitalOcean in the news"`, `"The Humans Behind the Code"`) were extracted as `contact_person` / `decision_makers`.
   - `deep_scraper` fabricated unverified `pattern_guess` emails (e.g. `meet.linear@linear.app`) and promoted them directly into `email`.
   - Parent-company footer/privacy contacts (`info@activecampaign.com`, `facebook.com/activecampaign` on `postmarkapp.com`) and personal LinkedIn profiles (`linkedin.com/in/karrisaarinen/` on `linear.app`) were attributed as company contacts/socials.
   - `scrapeWebsite()` in `leadenrich.go` silently dropped `linkedin_url`, `twitter_url`, and `facebook_url` returned by the scraper.
4. **Company size misclassification (`internal/providers/scrape/website.go`):** Generic keyword matching (`small|startup|early.?stage` -> `"1-10"`, `mid.?size|medium|growing` -> `"11-50"`, `large|enterprise|global` -> `"200+"`) misclassified Postmark, Linear, and DigitalOcean as `1-10` employees.
5. **JSON-LD 1 MiB response failure & repeated homepage fetches (`internal/providers/pyhttp.go`, `internal/providers/firmo/jsonld.go`):**
   - `providers.MaxBody` (`1 MiB`) caused `jsonld_firmographics` to fail 100% of cells on `linear.app` and `www.cloudflare.com` even though `jsonld.go` only parses the first `300,000` characters.
   - `jsonld_firmographics` had no process-local homepage cache, triggering `70` repeated homepage GETs across 5 rows (10–20 identical requests per website).

---

## 2. Files Modified

### Modified Production Files (7)
1. `apps/backend-go/internal/llm/openai.go`
2. `apps/backend-go/internal/api/llmroutes.go`
3. `apps/backend-go/internal/api/leadenrich.go`
4. `apps/backend-go/internal/leadweb/htmltext.go`
5. `apps/backend-go/internal/providers/scrape/website.go`
6. `apps/backend-go/internal/providers/pyhttp.go`
7. `apps/backend-go/internal/providers/firmo/jsonld.go`

### Modified Existing Test Files (8)
8. `apps/backend-go/internal/llm/vectors_test.go`
9. `apps/backend-go/internal/leadweb/extract_test.go`
10. `apps/backend-go/internal/providers/firmo/limits_test.go`
11. `apps/backend-go/internal/providers/firmo/transcript_test.go`
12. `apps/backend-go/internal/providers/scrape/site_cache_test.go`
13. `apps/backend-go/internal/providers/scrape/vectors_test.go`
14. `apps/backend-go/internal/api/leadenrich_caps_test.go`
15. `apps/backend-go/internal/api/llmroutes_test.go`

### Added Regression Test Files (5)
16. `apps/backend-go/internal/llm/reasoning_safety_test.go`
17. `apps/backend-go/internal/leadweb/contact_validation_test.go`
18. `apps/backend-go/internal/providers/firmo/jsonld_cache_test.go`
19. `apps/backend-go/internal/providers/scrape/accuracy_test.go`
20. `apps/backend-go/internal/api/leadenrich_research_test.go`

---

## 3. Root Causes Confirmed

1. **Chain-of-thought leakage:** `callOpenAIOnce` (`internal/llm/openai.go`) had an explicit legacy fallback `if s, ok := m.Reasoning.(string); ok && s != "" { return strings.TrimSpace(s), true, nil }`. Because `callOpenAI` only retried `contentEmpty` for `custom_openai`, non-custom providers like `openrouter` returned raw `m.Reasoning` with `err == nil`, and `aicol/research.go` stored it in `workbook_enrichments.value`.
2. **Web research grounding & tracking:** `webResearch()` (`internal/api/leadenrich.go`) called `e.h.httpc.Do` directly against `/chat/completions` without fetching live website or search evidence, without passing `llm.PgUsage` / `UsageRecorder`, and truncated saved text via `runeHead(full.String(), 2000)`.
3. **Contact extraction accuracy:**
   - `leadweb/htmltext.go` used `[\w\.\-\+]+@[\w\.\-]+\.\w{2,}` (matching numeric TLDs and Sentry DSNs) and accepted any 7–13 digit match without rejecting zeros, repeating digits, sequential runs, dates, IPs, or Unix timestamps.
   - `providers/scrape/website.go` accepted any `h2/h3/h4/h5/strong` inside a `card|profile|bio|team|...` container even with no role/title (`title = "N/A"`), then fabricated `first.last@domain` (`email_confidence = "pattern_guess"`), crawled `/privacy` picking up parent-company contacts/socials, and treated `linkedin.com/in/` identically to `linkedin.com/company/`.
   - `api/leadenrich.go:scrapeWebsite()` only iterated over `{"email", "phone", "description", "contact_person"}`, dropping `linkedin_url`, `twitter_url`, and `facebook_url`.
4. **Company size misclassification:** `dsSize` (`providers/scrape/website.go`) appended three weak keyword regexes (`small|startup|early.?stage`, `mid.?size|medium|growing`, `large|enterprise|global`) after numeric patterns; marketing copy on SaaS sites routinely mentions `"startups"` or `"small businesses"`.
5. **JSON-LD body limit & caching:** `providers/pyhttp.go:Do` always errored when `len(b) > limit` (`1 MiB`), with no bounded-prefix mode for HTML parsers; `firmo/jsonld.go` performed a fresh HTTP GET on every workbook cell without per-URL caching or in-flight deduplication.

---

## 4. Fixes Implemented

### 1. Chain-of-thought leakage (`internal/llm/openai.go`)
- Removed the `m.Reasoning` fallback completely; `callOpenAIOnce` now extracts text exclusively via `extractMessageContent(data.Choices[0].Message.Content)`.
- Supports both string `message.content` and OpenAI-compatible structured content part arrays (`[{"type":"text","text":...}]`).
- Strips inline `<think>...</think>` blocks (including unclosed trailing `<think>` blocks) via `stripThinkBlocks`.
- Treats empty, `null`, whitespace-only, missing, or `<think>`-only content as empty (`"", true, nil`), preserving `custom_openai` disable-thinking retry and causing `Complete()` to fail over to the next provider or return `ErrEmptyResponse` (`"LLM returned an empty response"`).
- Documented the deliberate safety deviation on the legacy `reasoning_fallback` vector in `internal/llm/vectors_test.go`.

### 2. Web research grounding & usage tracking (`internal/api/llmroutes.go`, `internal/api/leadenrich.go`, `internal/leadweb/htmltext.go`)
- Added `Usage llm.UsageRecorder` to `llmBundle` and wired `&llm.PgUsage{Pool: h.d.Pool}` in `defaultLLM`.
- Added `leadweb.ExtractVisibleText` (keeping HTML parsing inside `internal/leadweb` to preserve OpenGTM's package boundaries enforced by `TestNoGoHandlerImportsScraperDeps`).
- Added live evidence collection (`gatherResearchEvidence()`) fetching the lead's website (`/` and `/about`) over `e.h.userHTTP` with `egress.CheckURLFor` + 1 MiB bounded read, plus `e.h.searcher` web results when configured.
- Fenced all untrusted web/search evidence with `aicol.Guard{On: true}` (`Untrusted(...)` + `Notice()`) and updated system/user prompts to require inline source URL citations and `"Not verified from available evidence"` when data is absent.
- When zero live evidence can be obtained, `webResearch()` emits an explicit limitation message and finishes without calling the LLM or overwriting `leads.description` with invented facts.
- Added `"stream_options": {"include_usage": true}` to `/chat/completions`, parsed streamed `usage` + rate-limit headers, and recorded calls through `b.Usage.Record(...)` (`llm_usage_daily`).
- Added `streamThinkFilter` to strip `<think>...</think>` blocks across SSE chunk boundaries (while ignoring `delta.reasoning`), preventing reasoning exposure in streamed responses.
- Removed the arbitrary `runeHead(full.String(), 2000)` truncation; full trimmed output is saved (bounded safely by `enrichTextMax = 256 KiB`).

### 3. Contact extraction accuracy (`internal/leadweb/htmltext.go`, `internal/providers/scrape/website.go`, `internal/api/leadenrich.go`)
- Added exported `leadweb.IsPlausibleEmail` (rejects Sentry DSNs, numeric TLDs like `@2.3.12`, asset extensions, hex public-key local parts, placeholders, and invalid characters/delimiters) and `leadweb.IsPlausiblePhone` (rejects all-zero/leading-`0000` placeholders like `0000-000000`, `<3` distinct digits, sequential runs, ISO dates, IPs, and bare unformatted 10-digit timestamps/tracking IDs starting with `0`/`1` like `1495738492` and `1700000000`).
- Applied both validators across `leadweb.ScanSite`, `deep_scraper`, and `api.extractPhone`.
- Hardened `teamMembers()` in `providers/scrape/website.go` with `isPlausiblePersonName` (2–4 properly capitalized tokens, heading/marketing stopword rejection) and required a non-empty supporting role/title (eliminating `"N/A"` heading cards).
- Removed `pattern_guess` email fabrication completely; discovered site emails are explicitly marked `email_confidence = "discovered"`.
- Prevented parent-company / third-party leakage by skipping email/social extraction on `/privacy`, restricting `deep_scraper` primary emails to `leadweb.SameOrganizationDomain(emailDomain, targetDomain)`, and restricting company `linkedin_url` to `linkedin.com/company` (preferring company pages over personal `/in/` profiles).
- Updated `scrapeWebsite()` in `internal/api/leadenrich.go` to persist `linkedin_url`, `twitter_url`, `facebook_url`, and `email_confidence` (when `email` is updated).

### 4. Company size accuracy (`internal/providers/scrape/website.go`)
- Removed the three weak keyword patterns (`small|startup|early.?stage`, `mid.?size|medium|growing`, `large|enterprise|global`) from `dsSize`.
- Reordered `dsSize` so explicit numeric employee ranges (`50-200 employees`) match before single-number patterns (`200 employees`).
- Preserves unknown (`""`, omitted) when no explicit numeric employee count/range or structured JSON-LD `numberOfEmployees` is present.

### 5. JSON-LD response handling & caching (`internal/providers/pyhttp.go`, `internal/providers/firmo/jsonld.go`)
- Preserved `providers.MaxBody` (`1 MiB`) and strict rejection (`"response body exceeds 1048576 bytes"`) as the default for all providers.
- Added opt-in `Req.TruncateBody` + `Response.Truncated` in `providers/pyhttp.go`: `io.LimitReader(resp.Body, int64(limit)+1)` strictly bounds wire reads while returning the leading `limit` bytes instead of failing.
- Configured `jsonld_firmographics` to use `jsonldMaxBody = 2 MiB` with `truncateBody: true` (covering `jsonldCap = 300,000` UTF-8 chars safely even on multi-MiB pages like Linear and Cloudflare).
- Added `jsonldMemory` (process-local 2-minute TTL cache, max 512 entries, keyed by normalized URL, with per-URL in-flight deduplication so concurrent workbook columns share 1 HTTP fetch, never caching transport/context errors, and preserving per-call `lead["company"]` filtering).

---

## 5. Tests Added and Their Results

Because `go` is not installed natively on Windows PATH, all formatting, static analysis, and unit tests were executed inside the official `golang:1.27.3` Docker image against `/repo/apps/backend-go`.

### Static Analysis & Formatting
- `gofmt -w` on all 20 modified/added Go files: **PASSED**
- `go vet ./internal/llm/... ./internal/leadweb/... ./internal/providers/... ./internal/aicol/... ./internal/api/...`: **PASSED (0 issues)**

### Full Package Unit & Contract Test Suite
| Package | Result | Duration |
|---|---|---|
| `internal/llm` | **PASS** | 9.53s |
| `internal/leadweb` | **PASS** | 12.55s |
| `internal/providers` | **PASS** | 0.09s |
| `internal/providers/contact` | **PASS** | 6.51s |
| `internal/providers/firmo` | **PASS** | 10.22s |
| `internal/providers/scrape` | **PASS** | 0.15s |
| `internal/aicol` | **PASS** | 0.36s |
| `internal/api` | **PASS** | 35.19s |

### Targeted New Regression Tests (All Passing)
- `internal/llm/reasoning_safety_test.go`:
  - `TestOpenAINeverLeaksReasoningAsContent` (7 subtests: empty string, null, whitespace, missing content + `reasoning_content`, inline `<think>` only, unclosed `<think>`, empty choices) — **PASS**
  - `TestOpenAIStripsInlineThinkAndSupportsStructuredContent` (2 subtests) — **PASS**
  - `TestOpenAIFailsOverWhenFirstProviderReturnsOnlyReasoning` — **PASS**
  - `TestCustomOpenAIRetryStillNeverLeaksReasoning` — **PASS**
  - `TestCompleteVectors/reasoning_fallback` — **PASS**
- `internal/leadweb/contact_validation_test.go`:
  - `TestIsPlausibleEmailRejectsPhase0FalsePositives` (`examplePublicKey@o0.ingest.sentry.io`, `my-project-name@2.3.12`, assets, placeholders) — **PASS**
  - `TestIsPlausiblePhoneRejectsPhase0FalsePositives` (`0000-000000`, `1495738492`, `1700000000`, `1234567890`, dates, IPs) — **PASS**
  - `TestScanSiteRejectsPhase0FalsePositivesAndPrefersCompanyLinkedIn` — **PASS**
- `internal/providers/scrape/accuracy_test.go`:
  - `TestDeepScraperRejectsPhase0ContactAndSizeFalsePositives` (4 subtests modeling Postmark, Linear, DigitalOcean, and positive explicit-evidence controls) — **PASS**
  - `TestCompanySizeRequiresExplicitEvidence` — **PASS**
- `internal/providers/firmo/jsonld_cache_test.go` + `limits_test.go`:
  - `TestJSONLDOversizedHTMLBoundedReadAndParse` (4.5 MiB HTML page; verifies parsed fields and exact wire bytes read `<= 2 MiB + 1`) — **PASS**
  - `TestJSONLDCacheReusesHomepageAcrossFieldsAndConcurrentCalls` (6 calls across 5 fields + `company` removal = 1 HTTP GET) — **PASS**
  - `TestJSONLDDoesNotCacheTransportError` — **PASS**
  - `TestHTMLBodyCap` (verifies `tech_stack` keeps strict 1 MiB error while `jsonld_firmographics` stays bounded at `<= 2 MiB + 1`) — **PASS**
- `internal/api/leadenrich_research_test.go` + `leadenrich_caps_test.go`:
  - `TestWebResearchNoEvidenceReturnsLimitationWithoutCallingLLM` — **PASS**
  - `TestWebResearchGroundsInLiveEvidenceTracksUsageStripsThinkAndDoesNotTruncate2000` (verifies live website fetch, `aicol.Guard` fencing & injection sanitization, `stream_options.include_usage`, `UsageRecorder`, `<think>` stripping across chunks, and >2,000-rune persistence) — **PASS**
  - `TestScrapeWebsitePersistsSocialURLsAndEmailConfidence` — **PASS**
  - `TestExtractPhoneRejectsTrackingIDsAndPlaceholders` — **PASS**
  - `TestEnrichStreamTotalDeadline` & `TestEnrichStreamByteCap` — **PASS**

### Tests Not Executed
- `*_integration_test.go` tests (which require a dedicated test Postgres DSN / isolated test schema via `TEST_DATABASE_URL` and destructive test fixtures) were **not** executed against the live local Postgres instance in order to avoid touching the existing 136 leads or Phase 0 benchmark records.
- Live end-to-end Docker stack rebuild & re-benchmark against `http://localhost:3010` was **not** performed yet pending your review and approval of the Task 1 code changes.

---

## 6. Before / After Behaviour

| Area | Before (Phase 0 Baseline) | After (Phase 1 Task 1 — Unit Verified) |
|---|---|---|
| Reasoning-only LLM reply (`content: ""` + `reasoning: "..."`) | Returned raw chain-of-thought and persisted it to `workbook_enrichments.value` (3/5 rows on `openrouter/free`) | Returns `ErrEmptyResponse`, fails over to next provider, or leaves cell with `no_answer`; never persists reasoning |
| `web_research` grounding | Zero live evidence; hallucinated `NASDAQ: POSTM` and `"privately held"` | Fetches live website (`/` + `/about`) and search evidence fenced by `aicol.Guard`; refuses to hallucinate when no live evidence exists |
| `web_research` LLM usage tracking | `0` calls recorded in `llm_usage_daily` | Recorded via `llm.PgUsage` (`UsageRecorder`) with token counts (`stream_options.include_usage`) and rate-limit headers |
| `web_research` saved description length | Hard-truncated at `2,000` runes (5/5 responses cut mid-sentence) | Full trimmed response saved (bounded safely by `enrichTextMax = 256 KiB`) |
| Contact extraction (emails/phones) | Accepted `0000-000000`, `1495738492`, `examplePublicKey@o0.ingest.sentry.io`, `my-project-name@2.3.12` | Rejected by `leadweb.IsPlausiblePhone` / `leadweb.IsPlausibleEmail` |
| People extraction & `pattern_guess` | Headings (`"Meet the teambehind Linear"`, `"DigitalOcean in the news"`) extracted as contacts; fabricated `meet.linear@linear.app` | Headings rejected; supporting title required; `pattern_guess` fabrication removed; discovered emails tagged `email_confidence = "discovered"` |
| Parent-company / social attribution | `info@activecampaign.com` & `facebook.com/activecampaign` leaked from `/privacy`; `linkedin.com/in/karrisaarinen/` saved as company LinkedIn; `scrapeWebsite` dropped all social URLs | `/privacy` excluded from contact/social extraction; off-domain emails filtered; company `linkedin_url` restricted to `/company`; `scrapeWebsite` persists `linkedin_url`, `twitter_url`, `facebook_url`, `email_confidence` |
| Company size inference | Keyword fallback misclassified Postmark, Linear, DigitalOcean as `1-10` | Generic keyword rules removed; requires explicit numeric employee count/range or JSON-LD `numberOfEmployees`; preserves unknown otherwise |
| JSON-LD on >1 MiB HTML & repeated fetches | 100% failure on Linear/Cloudflare (`response body exceeds 1048576 bytes`); 70 homepage GETs for 5 rows | Bounded `2 MiB` prefix read (`TruncateBody: true`) parses JSON-LD/meta safely without OOM; per-URL 2-min TTL cache + in-flight dedup reduces multi-column row fetches from N to 1 |

---

## 7. Remaining Limitations

1. **JS-rendered websites in `web_research`:** `web_research` currently fetches `/` and `/about` via `e.h.userHTTP` (fast HTTP GET). Sites behind heavy JS rendering or bot challenges still fall back to `e.h.searcher` (when configured) or return an explicit insufficient-evidence limitation. Full browser-escalated fetching / sitemap crawling is intentionally deferred to later Phase 1 tasks.
2. **Streaming usage reporting on providers that omit SSE `usage`:** Some OpenAI-compatible gateways ignore `stream_options.include_usage`; in those cases `llm_usage_daily` still accurately increments `calls` and records rate-limit headers, though `prompt_tokens`/`completion_tokens` may remain `0`.
3. **Live container image not rebuilt yet:** The running `opengtm-backend-go` Docker container still runs the pre-Task-1 binary until rebuilt/restarted after your review.
4. **Cross-process cache:** `jsonldMemory` is process-local (matching `scrape/site_cache.go`), which eliminates repeated fetches within a single backend/worker process run; cross-process caching (e.g. Redis/Postgres) is out of scope for Task 1.

---

## 8. Risks & Architectural Decisions Requiring Approval

1. **Deliberate deviations from legacy Python parity vectors:**
   - `internal/llm/vectors_test.go` (`reasoning_fallback`), `internal/leadweb/extract_test.go` (`TestScanSiteMatchesPython`), `internal/providers/scrape/vectors_test.go` (`ws_full`, `deep_full`, `deep_plain`, `deep_team_only`, `deep_ldjson_variants`), and `internal/api/llmroutes_test.go` (`web_research_*`) previously asserted legacy Python bug-for-bug parity (returning `message.reasoning`, accepting Sentry DSNs / `0000000000` / `1700000000`, inferring `1-10` from `"small"`, generating `pattern_guess` emails, and ungrounded `web_research` prompts). These tests were updated with explicit documented deviations so the safety fixes are enforced. Please confirm you approve diverging from legacy Python parity on these behaviors.
2. **Strict same-organization-domain email filtering in `deep_scraper`:**
   - `deep_scraper` now requires discovered emails to match `leadweb.SameOrganizationDomain(emailDomain, targetDomain)`. This cleanly prevents parent-company/third-party leakage (`info@activecampaign.com` on `postmarkapp.com`), but means a small business whose website only lists a `@gmail.com` address would not have that Gmail picked up by `deep_scraper` (though `website_scraper` still extracts it). Let me know if you want freemail domains explicitly allowed or kept strict.
3. **Strict no-evidence refusal in `web_research`:**
   - When a lead has no reachable website and no `searcher` is wired, `web_research` now returns an explicit limitation message instead of calling the LLM. Confirm this UX aligns with your expectations before we rebuild and run the live post-Task-1 verification pass.
