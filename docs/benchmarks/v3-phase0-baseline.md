# OpenGTM Phase 0 Baseline Verification Report (V3 Blueprint Gate)

**Execution date:** 2026-12-01 (UTC `05:46:48Z` – `05:56:01Z`)  
**Blueprint reference:** [`OPENGTM_REVISED_IMPLEMENTATION_BLUEPRINT_V3.md`](../../OPENGTM_REVISED_IMPLEMENTATION_BLUEPRINT_V3.md) — Section 14 (Phase 0 Baseline Methodology)  
**Raw benchmark data:** [`v3-phase0-baseline-2026-12-01.json`](v3-phase0-baseline-2026-12-01.json)  
**Scope:** Unmodified OpenGTM runtime verification (**zero code, schema, migration, configuration, user, or existing-record changes**).

---

## 1. Executive Summary

OpenGTM's unmodified runtime was benchmarked sequentially against five publicly accessible reference websites (`postmarkapp.com`, `linear.app`, `www.digitalocean.com`, `sentry.io`, `www.cloudflare.com`) across six existing enrichment paths:

1. Lead `POST /api/lead/{id}/enrich?action=scrape_website` (`website_scraper`)
2. Workbook `website_scraper` (8 target columns x 5 sites = 40 cells)
3. Workbook `deep_scraper` (13 target columns x 5 sites = 65 cells)
4. Workbook `jsonld_firmographics` (10 target columns x 5 sites = 50 cells)
5. Lead `POST /api/lead/{id}/enrich?action=web_research` (streaming OpenRouter LLM)
6. Workbook `research` column (1 `research` column x 5 sites = 5 cells)

### Key Baseline Findings

- **Zero structured company-intelligence coverage:** Across all 5 sites, deterministic scrapers (`scrape_website`, `website_scraper`, `deep_scraper`, `jsonld_firmographics`) populated **`0/5` (`0.0%`)** structured fields for products, services, business model, target customer segments, integrations, case studies, or compliance certifications.
- **High noise / false-positive rate in heuristic scrapers:**
  - `website_scraper` / `scrape_website` marked `17/40` (`42.5%`) workbook cells `complete`, of which **3/17** were false positives (`0000-000000` phone on Postmark; `examplePublicKey@o0.ingest.sentry.io` DSN email and `my-project-name@2.3.12` npm version on Sentry), leaving **14/40 (`35.0%`)** verified accurate.
  - `deep_scraper` marked `39/65` (`60.0%`) workbook cells `complete`, but **`3/3` `decision_makers` and `contact_person` extractions were page headings** (`"Meet the teambehind Linear"`, `"DigitalOcean in the news"`, `"The Humans Behind the Code"`), triggering a **fabricated `pattern_guess` email (`meet.linear@linear.app`)** on Linear, `3/5` sites received `"1-10"` `company_size` via keyword regex (`small`/`startup`), and Postmark pulled parent ActiveCampaign's `info@activecampaign.com` and Facebook link.
- **`1 MiB` response cap breaks `jsonld_firmographics` on large modern pages:** `Linear` and `Cloudflare` failed on **`20/20` (`100%`)** cells (`provider_error: jsonld_firmographics: response body exceeds 1048576 bytes`), causing `40` failed homepage HTTP attempts (after retry pass) and leaving the `jsonld_firmographics` workbook in `status="failed"`. Without a per-run cache (`siteMemory`), `jsonld_firmographics` executed **`70` homepage GETs** across 5 rows (`16/50 = 32.0%` filled).
- **Ungrounded LLM `web_research` hallucinates & skips token telemetry:** `action=web_research` executed `0` web requests, `0` browser ops, logged `0` calls in `llm_usage_daily`, truncated all `5/5` outputs mid-sentence at `2,000` runes, and produced verified factual hallucinations (`"Postmark (NASDAQ: POSTM)"`; DigitalOcean claimed `"privately held, no public filing"` despite trading on NYSE: DOCN).
- **Workbook `research` column leaked model reasoning on `5/5` cells:** Every `research` cell (`5/5`) under `openrouter/free` saved raw chain-of-thought reasoning preamble (`"The user wants me to research..."` / `"We need answer based only notes..."`) truncated at `1,188–1,325` chars instead of a clean final summary, while `5/9` (`55.6%`) `browser-service` searches returned `no_results`, DuckDuckGo (`202`) and Brave (`429`) entered 300s cooldowns, and `cell_metadata` stayed `null` (zero persisted citations).

---

## 2. Environment Verification & Data Integrity

### Runtime & Git State

| Component / Check | Verified State |
| --- | --- |
| Git commit HEAD | `5c82b3fa067fb897566695bdd9dc49c342dc34dd` (pre-existing working-tree state untouched; zero runtime/config edits) |
| Entry URL | `http://localhost:3010` (`opengtm-nginx-1` -> `opengtm-api-go-1:8000`) |
| Containers running | `opengtm-api-go-1`, `opengtm-worker-go-1`, `opengtm-scheduler-go-1`, `opengtm-browser-1` (capacity `4`), `opengtm-postgres-1`, `opengtm-redis-1`, `opengtm-nginx-1` |
| Active feature flags (`api-go`) | `APP_ENV=local`, `GO_ALL_NATIVE=true`, `PG_LEAD_STORE=true`, `GO_AI_BATCH_ENABLED=true`, `KEENABLE_ENABLED=true`, `ENRICH_TARGET_SITE_TIMEOUT=30`, `BROWSER_MAX_CONCURRENCY=4` |
| LLM setting (`app_settings`) | `OPENROUTER_API_KEY` configured (length 191), `OPENROUTER_MODEL=openrouter/free` |
| Proxy pool / rate limiter | `proxy_pool.total=0`; `rate_limiter.tripped_domains=[]` pre- and post-run |

### Authentication & Access Verification

| Step | Endpoint | HTTP Status | Verified Result |
| --- | --- | ---: | --- |
| 1. Open UI | `GET http://localhost:3010/` | `200` | SPA HTML served (`<title>` present) |
| 2. Login | `POST http://localhost:3010/auth/token` | `200` | Bearer `access_token` obtained in memory (token & password never logged or written to disk) |
| 3. Verify identity | `GET http://localhost:3010/auth/me` | `200` | Existing account verified: `id=1`, `username="tushar"`, `role="admin"`, `is_admin=true` |
| 4. Workspace | `X-Workspace-Id` | — | `ed5d4ca8-7437-4ca4-a17f-80ddeb5bb58c` (`Main`) |

### Non-Destructive Integrity Check

- **Existing leads (`id` 1..136):** Pre-run count `136`, post-run count `136`, pre-run and post-run MD5 digest of `(id, company, website, email, description)` identical (`effa3bace9fde9045cdfcfecf49fb8a2`, `existing_leads_untouched=true`).
- **Pre-existing workbooks:** `0` rows pre-run; `0` deleted or modified.
- **Temporary benchmark records created (kept clearly tagged for inspection):**
  - 5 leads (`source="phase0_baseline"`): IDs `137` (Postmark), `138` (Linear), `139` (DigitalOcean), `140` (Sentry), `141` (Cloudflare).
  - 4 workbooks:
    - `e0fc6a47-19a5-40f1-adb3-f90530940f12` — `[Phase0] website_scraper baseline` (`complete`)
    - `ffe14d20-58ee-49a2-b847-b6575b70c741` — `[Phase0] deep_scraper baseline` (`complete`)
    - `d41a75d5-5823-483c-aedd-45ccfbb277f3` — `[Phase0] jsonld_firmographics baseline` (`failed`)
    - `7ec71976-db13-4b1c-bbc2-d9c28062f841` — `[Phase0] research_column baseline` (`complete`)

---

## 3. Test Websites

| # | Company | Target URL | Architecture Category | Structural Characteristics |
| --- | --- | --- | --- | --- |
| 1 | Postmark | `https://postmarkapp.com` | Static / SSR marketing site | Flat `sitemap.xml`, SSR HTML, JSON-LD `Organization`/`WebSite`/`SoftwareApplication`, parent ActiveCampaign links in footer |
| 2 | Linear | `https://linear.app` | JS-rendered SPA site | >1 MiB raw HTML shell (`response body exceeds 1048576 bytes` on `guardedGet`), minimal SSR visible body, `llms.txt` & `.md` docs |
| 3 | DigitalOcean | `https://www.digitalocean.com` | Multi-sitemap corporate site | `sitemapindex` (38 child sitemaps), JSON-LD `Organization`/`WebSite`/`FAQPage`, rich trust/marketplace ecosystem |
| 4 | Sentry | `https://sentry.io` | Subdomain-split SaaS site | Root redirects to `/welcome/`, links `docs.`, `blog.`, `help.`, `status.sentry.io`, JSON-LD `Organization` with address/email/sameAs, DSN snippets in HTML |
| 5 | Cloudflare | `https://www.cloudflare.com` | Product/service/compliance-rich enterprise B2B site | >1 MiB raw HTML (>1,048,576 bytes), `llms.txt`, broad product/compliance/developer pages |

---

## 4. Execution Methodology & Telemetry Observability

### Execution Protocol

1. **Sequential isolation:** All 5 target sites were run **one at a time** per capability (`>= 2.5s–6.0s` pacing between requests) to prevent rate-limiter 429s (`20/min` on `/workbooks/{id}/run`, `30/min` on `/lead/{id}/enrich`, OpenRouter free-tier RPM) and ensure clean per-site log/stat attribution.
2. **Cache isolation:** Each CSV workbook used distinct `company_id` values (`p0-ws-<domain>`, `p0-ds-<domain>`, `p0-jld-<domain>`, `p0-res-<domain>`) so `enrichment_cache` keys (`record:<sha256>`) did not cross-contaminate across providers.
3. **Email verification isolation:** `verify: false` was set on workbook `email` columns so scraper fill rates were measured independently of SMTP/Reacher verification.
4. **Clean `web_research` baseline:** Before Suite 5, `PUT /api/lead/{id}` cleared `description=""` strictly on temporary leads `137..141` so `web_research` prompts did not echo prior `scrape_website` descriptions.
5. **Research column template:** Prompt used OpenGTM's single-brace placeholder syntax (`{company}`, `{website}`) with `max_steps: 4`, requesting core products/services, target customers/use cases, integrations/ecosystem, security/compliance certifications, and source URLs.

### Observability Matrix (No Fabricated Metrics)

Unmodified OpenGTM exposes partial telemetry depending on the execution path:

| Metric | Observable in Unmodified Runtime? | Exact Source / Gap |
| --- | --- | --- |
| 1. Pages discovered | **Not exposed** | `leadweb.ScanSite` probes 4 fixed paths; `deepScraper` probes fixed `dsPages` + nav links up to `MaxPages=8` without persisting discovered URL counts; `research` search result counts are not stored per cell. |
| 2. Pages successfully fetched | **Partially exposed** | `opengtm-browser-1` logs `POST /v1/render` (`200`), `/v1/extract` (`200`), and `/v1/search` (`200`), and `jsonld_firmographics` performs 1 `guardedGet` per `provider_stats.attempts`. Internal Go `http.Client` fetch counts inside `deep_scraper` (`deepMemory`) and upstream HTML HTTP status codes behind `/v1/render` are **not logged or persisted**. |
| 3. Cleaned text length | **Only final saved text** | Intermediate scraped page text sizes are **not exposed**. Final saved `description` (`lead_web_research`) and `res_profile` (`wb_research_column`) character lengths are measured directly. |
| 4. Headings & links extracted | **Not exposed** | Providers emit only final social URL fields (`linkedin_url`, `twitter_url`, `facebook_url`); extracted headings/navigation links are not exposed. |
| 5. Products & services discovered | **Directly measurable** | Observed from saved lead fields, workbook cells, and `research` outputs. |
| 6. Company information extracted | **Directly measurable** | Observed from `leads` rows, `workbook_enrichments`, and `workbook_rows.enrichments`. |
| 7. HTTP request counts | **Partially exposed** | `browser-service` `egress.sessions` (`52`) and `jsonld_firmographics` `attempts` (`70`) are directly observed; direct Go `http.Client` sub-page requests inside `deep_scraper` and search-engine requests inside `/v1/search` are **unobserved**. |
| 8. Browser-service invocations | **100% observed** | Observed via `GET /api/system-stats` (`browser.ops`, `browser.egress`) and timestamp-bounded `opengtm-browser-1` logs (`render`, `search`, `extract`). |
| 9. LLM calls & token usage | **Workbook only (`lead_web_research` unobserved)** | `wb_research_column` is 100% tracked in `llm_usage_daily` (`calls`, `prompt_tokens`, `completion_tokens`, `total_tokens`) and workbook cost ledger. `lead_web_research` streams directly from OpenRouter and **does not write `llm_usage_daily`** (only SSE event counts are observable). |
| 10. Execution time & failures | **100% observed** | Client wall-clock duration, job start/completion timestamps, HTTP/SSE errors, cell errors, `browser-service` stderr/access logs, and `worker-go` logs. |

---

## 5. Individual Website Results

### 5.1 Lead Action: `POST /api/lead/{id}/enrich?action=scrape_website`

Executes `website_scraper` (`leadweb.ScanSite` via `browser-service` `POST /v1/render`, `Tier: 2`), then merges only `{"email", "phone", "description", "contact_person"}` onto the lead (`apps/backend-go/internal/api/leadenrich.go:487`).

| Website | Wall (s) | Browser Renders | `fields_updated` | Saved `email` | Saved `phone` | Saved `description` len | Social Saved | Products / Compliance | Errors / Notes |
| --- | ---: | ---: | --- | --- | --- | ---: | --- | --- | --- |
| Postmark (`137`) | 4.80 | 4 | `phone`, `description`, `last_enriched_at` | `""` | `0000-000000` *(false positive)* | 158 | `""` *(dropped)* | None | Regex matched dummy `0000-000000`; `linkedin_url`/`twitter_url` extracted by scraper were dropped by `leadenrich.go` |
| Linear (`138`) | 4.47 | 4 | `email`, `description`, `last_enriched_at` | `hello@linear.app` | `""` | 64 | `""` *(dropped)* | None | Clean tagline description + valid `hello@linear.app` |
| DigitalOcean (`139`) | 2.89 | 4 | `description`, `last_enriched_at` | `""` | `""` | 137 | `""` *(dropped)* | None | `linkedin_url`/`twitter_url`/`facebook_url` dropped by `leadenrich.go` |
| Sentry (`140`) | 8.63 | 4 | `email`, `description`, `last_enriched_at` | `examplePublicKey@o0.ingest.sentry.io` *(false positive)* | `""` | 169 | `""` *(dropped)* | None | Captured Sentry SDK DSN snippet as company `email` |
| Cloudflare (`141`) | 5.27 | 4 | `description`, `last_enriched_at` | `""` | `""` | 66 | `""` *(dropped)* | None | Only meta title/description tagline captured |

---

### 5.2 Workbook Provider: `website_scraper` (8 target columns per site)

Target fields: `email` (`verify: false`), `phone`, `description`, `linkedin_url`, `twitter_url`, `facebook_url`, `secondary_emails`, `secondary_phones`.

| Website | Wall (s) | Browser Renders | Complete Cells | `no_data` Cells | Extracted Values (Verbatim) | False Positives / Notes |
| --- | ---: | ---: | ---: | ---: | --- | --- |
| Postmark | 4.44 | 4 | **4 / 8** (50.0%) | 4 | `description` (158c), `linkedin_url` (`.../company/postmarkapp/`), `twitter_url` (`x.com/postmarkapp`), `phone` (`0000-000000`) | `phone="0000-000000"` is a false positive (accurate: **3/8**) |
| Linear | 5.91 | 4 | **3 / 8** (37.5%) | 5 | `description` (64c), `email` (`hello@linear.app`), `twitter_url` (`https://x.com/linear`) | Missed `linkedin_url` |
| DigitalOcean | 3.05 | 4 | **4 / 8** (50.0%) | 4 | `description` (137c), `linkedin_url`, `twitter_url`, `facebook_url` | Missed `email` and `phone` |
| Sentry | 8.63 | 4 | **5 / 8** (62.5%) | 3 | `description` (169c), `linkedin_url` (`.../company/getsentry/`), `twitter_url` (`x.com/sentry/`), `email` (`examplePublicKey@o0.ingest.sentry.io`), `secondary_emails` (`my-project-name@2.3.12`) | **Both** `email` and `secondary_emails` are regex false positives (accurate: **3/8**) |
| Cloudflare | 5.66 | 4 | **1 / 8** (12.5%) | 7 | `description` (`Welcome to Cloudflare - Powering the next generation of applications`) | Missed all contact and social fields |

---

### 5.3 Workbook Provider: `deep_scraper` (13 target columns per site)

Target fields: `email` (`verify: false`), `phone`, `description`, `company_size`, `founding_year`, `address`, `industry_tags`, `linkedin_url`, `twitter_url`, `facebook_url`, `decision_makers`, `contact_person`, `contact_title`. Uses plain Go `http.Client` only (`0` browser-service invocations across all 5 sites).

| Website | Wall (s) | Browser Ops | Complete Cells | `no_data` | Extracted Firmographics & Contact | Accuracy Issues Observed |
| --- | ---: | ---: | ---: | ---: | --- | --- |
| Postmark | 9.67 | 0 | **8 / 13** (61.5%) | 5 (`address`, `industry_tags`, `decision_makers`, `contact_person`, `contact_title`) | `description`, `company_size="1-10"`, `founding_year="2010"`, `email="info@activecampaign.com"`, `phone="+18668515211"`, `linkedin_url`, `twitter_url`, `facebook_url=".../activecampaign"` | `company_size="1-10"` false regex (`small`/`startup`); `email` & `facebook_url` belong to parent ActiveCampaign |
| Linear | 5.61 | 0 | **8 / 13** (61.5%) | 5 (`phone`, `address`, `industry_tags`, `facebook_url`, `contact_title`) | `description`, `company_size="1-10"`, `founding_year="2019"`, `email="meet.linear@linear.app"`, `linkedin_url=".../in/karrisaarinen/"`, `twitter_url`, `decision_makers="Meet the teambehind Linear"`, `contact_person="Meet the teambehind Linear"` | **Heading parsed as person** (`Meet the teambehind Linear`), triggering fabricated **`pattern_guess` email `meet.linear@linear.app`**; `linkedin_url` is personal founder profile; `company_size="1-10"` wrong |
| DigitalOcean | 12.31 | 0 | **9 / 13** (69.2%) | 4 (`phone`, `address`, `industry_tags`, `contact_title`) | `description`, `company_size="1-10"`, `founding_year="2012"`, `email="recops@digitalocean.com"`, `linkedin_url`, `twitter_url`, `facebook_url`, `decision_makers="DigitalOcean in the news +3 more"`, `contact_person="DigitalOcean in the news"` | **Heading parsed as person** (`DigitalOcean in the news`); `company_size="1-10"` wrong (public enterprise); `email` is recruiting ops (`recops@`) |
| Sentry | 12.27 | 0 | **9 / 13** (69.2%) | 4 (`phone`, `address`, `industry_tags`, `contact_title`) | `description`, `company_size="200"`, `founding_year="2011"`, `email="media@sentry.io"`, `linkedin_url`, `twitter_url`, `facebook_url`, `decision_makers="The Humans Behind the\u00a0Code"`, `contact_person="The Humans Behind the\u00a0Code"` | **Heading parsed as person** (`The Humans Behind the Code` with UTF-8 NBSP artifact) |
| Cloudflare | 15.00 | 0 | **5 / 13** (38.5%) | 8 (`email`, `phone`, `address`, `industry_tags`, `facebook_url`, `decision_makers`, `contact_person`, `contact_title`) | `description`, `company_size="3800"`, `founding_year="2009"`, `linkedin_url`, `twitter_url` | Cleanest subset among the 5, though zero contact/address/industry/product data extracted |

---

### 5.4 Workbook Provider: `jsonld_firmographics` (10 target columns per site)

Target fields: `description`, `email` (`verify: false`), `phone`, `address`, `founding_year`, `linkedin_url`, `twitter_url`, `facebook_url`, `city`, `state`. Executes 1 homepage `guardedGet` per column (no `siteMemory` cache; `0` browser-service calls).

| Website | Wall (s) | HTTP Homepage GETs (Attempts) | Complete Cells | Cell Errors | Extracted JSON-LD / Meta Fields | Failure Root Cause |
| --- | ---: | ---: | ---: | --- | --- | --- |
| Postmark | 5.66 | 10 | **3 / 10** (30.0%) | 7 `no_data` | `description`, `linkedin_url`, `twitter_url` | Only `sameAs` social + `description` matched JSON-LD Org parser |
| Linear | 19.00 | 20 *(10 + 10 retry)* | **0 / 10** (0.0%) | **10 `provider_error`** | None | `provider_error: jsonld_firmographics: response body exceeds 1048576 bytes` |
| DigitalOcean | 1.70 | 10 | **4 / 10** (40.0%) | 6 `no_data` | `description`, `linkedin_url`, `twitter_url`, `facebook_url` | `sameAs` + `description` only |
| Sentry | 15.13 | 10 | **9 / 10** (90.0%) | 1 `no_data` (`phone`) | `address` (`45 Fremont St, San Francisco, CA, 94105, US`), `city` (`San Francisco`), `state` (`CA`), `description`, `email` (`media@sentry.io`), `founding_year` (`2011`), `linkedin_url`, `twitter_url`, `facebook_url` | Highest accuracy of all deterministic runs when HTML <= 1 MiB and JSON-LD `Organization` is complete |
| Cloudflare | 21.55 | 20 *(10 + 10 retry)* | **0 / 10** (0.0%) | **10 `provider_error`** | None | `provider_error: jsonld_firmographics: response body exceeds 1048576 bytes` (marked workbook `status="failed"`) |

---

### 5.5 Lead Action: `POST /api/lead/{id}/enrich?action=web_research`

Streams a single OpenRouter (`openrouter/free`) completion using only `Company`, `City`, `Website`, `Specialization`, and `Current description` (which were reset to empty on leads `137..141`), saving up to `2,000` runes to `leads.description`.

| Website | Wall (s) | SSE Events | Web Fetches / Browser Ops | Tracked `llm_usage_daily` Calls | Saved Length (Chars) | Grounded Citations | Quality / Hallucination Findings |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| Postmark (`137`) | 8.16 | 620 | 0 / 0 | 0 *(untracked)* | 2,000 *(truncated mid-sentence)* | 0 | **Hallucinated `Postmark (NASDAQ: POSTM)`** and `"2,500–3,000 full-time employees"` / `"10 million accounts"` (Postmark is not NASDAQ-listed; owned by ActiveCampaign) |
| Linear (`138`) | 25.09 | 219 | 0 / 0 | 0 *(untracked)* | 2,000 *(truncated mid-sentence)* | 0 | Unverified claims (`~50–80 employees`, `2024` stats) from parametric memory; cut off mid-word `"Hiring senior GTM talent: He"` |
| DigitalOcean (`139`) | 35.70 | 581 | 0 / 0 | 0 *(untracked)* | 2,000 *(truncated mid-sentence)* | 0 | **Hallucinated `"privately held, no public filing"`** and `"~500–700 employees"` (DigitalOcean has been publicly listed on **NYSE: DOCN** since 2021) |
| Sentry (`140`) | 29.67 | 162 | 0 / 0 | 0 *(untracked)* | 2,000 *(truncated mid-sentence)* | 0 | Unverified prose from parametric memory; cut off mid-sentence `"Reference Sentry'"` |
| Cloudflare (`141`) | 19.44 | 145 | 0 / 0 | 0 *(untracked)* | 2,000 *(truncated mid-sentence)* | 0 | Unverified prose from parametric memory; cut off mid-sentence |

---

### 5.6 Workbook Column: `research` (`openrouter/free`, `max_steps: 4`)

Executes the Go ReAct research loop using `browser-service` (`/v1/search`, `/v1/render`, `/v1/extract`) and OpenRouter `openrouter/free`, persisting spend-ledger receipts and `llm_usage_daily`.

| Website | Wall (s) | `/v1/search` (`no_results`) | `/v1/render` | `/v1/extract` | LLM Calls | Prompt / Completion / Total Tokens | Catalog Cost (USD) | Saved Chars | `cell_metadata` | Output Quality Assessment |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- | --- |
| Postmark | 32.83 | 2 (`1`) | 1 | 1 | 4 | 3,848 / 784 / **4,632** | $0.0777 | 1,194 | `null` | **Failed output format:** Saved raw chain-of-thought reasoning (`"The user wants me to research Postmark based on the provided notes only..."`) cut off mid-draft at `"- Bulk API ("` |
| Linear | 15.45 | 1 (`1`) | 1 | 1 *(error)* | 3 | 2,425 / 822 / **3,247** | $0.0653 | 1,218 | `null` | **Failed output format:** Saved raw reasoning (`"The user wants a concise factual final answer..."`); `/v1/extract` logged `trafilatura` `empty HTML tree: None` on `linear.app/security.md` |
| DigitalOcean | 11.80 | 2 (`1`) | 0 | 0 | 4 | 2,823 / 674 / **3,497** | $0.0620 | 1,188 | `null` | **Failed output format:** Saved raw reasoning (`"We need to extract from the provided notes..."`) cut off mid-URL; never fetched live pages |
| Sentry | 31.94 | 2 (`1`) | 1 | 1 | 4 | 4,045 / 523 / **4,568** | $0.0666 | 1,298 | `null` | **Failed output format:** Saved raw reasoning (`"The user wants me to research Sentry..."`), truncated before compliance/URLs |
| Cloudflare | 25.27 | 2 (`1`) | 0 | 0 | 3 | 2,289 / 738 / **3,027** | $0.0597 | 1,325 | `null` | **Failed output format:** Saved raw reasoning (`"We need answer based only notes..."`), truncated during Search 1 snippet list |

---

## 6. Aggregated Baseline Metrics

### 6.1 Suite-Level Summary

| Suite / Capability | Runs (Sites) | Total Wall (s) | Mean / Median Wall (s) | Raw Cell Fill Rate | Verified Accurate Fill Rate | Browser Render / Search / Extract | LLM Calls (Tracked + Untracked) | Tracked LLM Tokens |
| --- | ---: | ---: | ---: | --- | --- | --- | ---: | ---: |
| `lead_scrape_website` | 5 | 26.05 | 5.21 / 4.80 | 5/5 desc, 2/5 email, 1/5 phone, 0/5 social | 5/5 desc, 1/5 email, 0/5 phone, 0/5 social | 20 / 0 / 0 | 0 | 0 |
| `wb_website_scraper` | 5 (40 cells) | 27.67 | 5.53 / 5.66 | **17 / 40 (42.5%)** | **14 / 40 (35.0%)** | 20 / 0 / 0 | 0 | 0 |
| `wb_deep_scraper` | 5 (65 cells) | 54.86 | 10.97 / 12.27 | **39 / 65 (60.0%)** | **26 / 65 (40.0%)*** | 0 / 0 / 0 | 0 | 0 |
| `wb_jsonld_firmographics` | 5 (50 cells) | 63.03 | 12.61 / 15.13 | **16 / 50 (32.0%)** | **16 / 50 (32.0%)** | 0 / 0 / 0 | 0 | 0 |
| `lead_web_research` | 5 | 118.06 | 23.61 / 25.09 | 5 / 5 text (100%, all truncated at 2,000c) | Unverified / 2 major hallucinations observed | 0 / 0 / 0 | 0 + 5 untracked | Not recorded |
| `wb_research_column` | 5 (5 cells) | 117.28 | 23.46 / 25.27 | 5 / 5 `complete` (100%) | **0 / 5 usable final summaries** *(5/5 leaked reasoning)* | 3 / 9 / 3 | 18 tracked | **18,971** (`15,430` in / `3,541` out) |
| **Totals** | **30 runs** | **406.95** | — | — | — | **43 / 9 / 3 (`52` egress sessions)** | **18 tracked + 5 untracked** | **18,971** |

*\*`wb_deep_scraper` verified count excludes: 3 heading-as-person `contact_person` + 3 heading `decision_makers`, 1 fabricated `meet.linear@linear.app`, 1 personal founder LinkedIn URL on Linear company field, 2 ActiveCampaign parent fields on Postmark (`email`, `facebook_url`), and 3 bogus `"1-10"` keyword `company_size` matches (`13` inaccurate cells).*

### 6.2 Company Intelligence Readiness Baseline (Target Blueprint Dimensions)

| Intelligence Dimension | `website_scraper` / `scrape_website` | `deep_scraper` | `jsonld_firmographics` | `lead_web_research` | `wb_research_column` |
| --- | --- | --- | --- | --- | --- |
| Products & services | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 (0%) | Ungrounded prose (5/5 truncated) | 0 / 5 clean output *(reasoning leaked)* |
| Business model | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 (0%) | Ungrounded prose | 0 / 5 clean output |
| Target customer segments | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 (0%) | Ungrounded prose | 0 / 5 clean output |
| Integrations & ecosystem | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 (0%) | Ungrounded prose | 0 / 5 clean output |
| Case studies / proof | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 | 0 / 5 clean output |
| Certifications & compliance | 0 / 5 (0%) | 0 / 5 (0%) | 0 / 5 (0%) | Ungrounded prose | 0 / 5 clean output |
| Grounded source URLs / citations | 0 / 5 | 0 / 5 | 0 / 5 | 0 / 5 | 0 / 5 structured (`cell_metadata=null`) |

---

## 7. Errors, Accuracy Failures, and Architectural Limitations Observed

1. **`response body exceeds 1048576 bytes` hard cap in `jsonld_firmographics`:** Both `linear.app` and `www.cloudflare.com` exceeded Go's `1 MiB` `guardedGet` response cap, causing 100% failure across all 20 cells plus retry passes (`40` wasted homepage requests) and marking the workbook `failed`.
2. **Duplicate uncached fetches in `jsonld_firmographics`:** Because `jsonld_firmographics` has no `siteMemory` cache, a 10-column row triggers 10–20 separate homepage requests (`70` total attempts across 5 rows, `4.6s–7.6s` cumulative latency per field across 5 sites).
3. **Aggressive regex false positives & fabricated emails:**
   - `website_scraper` captured `0000-000000` (Postmark phone), `examplePublicKey@o0.ingest.sentry.io` (Sentry DSN), and `my-project-name@2.3.12` (Sentry secondary email).
   - `deep_scraper` turned HTML section headings (`"Meet the teambehind Linear"`, `"DigitalOcean in the news"`, `"The Humans Behind the Code"`) into `contact_person` and `decision_makers`, then fabricated `meet.linear@linear.app` via `pattern_guess`.
   - `deep_scraper` assigned `company_size="1-10"` to Postmark, Linear, and DigitalOcean via naive keyword matching (`small|startup|early-stage`).
4. **Cross-brand footer leakage:** On `postmarkapp.com`, `deep_scraper`'s fixed `dsPages` walk (`/privacy`, etc.) extracted parent ActiveCampaign's `info@activecampaign.com` and `facebook.com/activecampaign` instead of Postmark's own contact metadata.
5. **Silent field discard in `lead_scrape_website`:** `leadenrich.go:487` copies only `email`, `phone`, `description`, `contact_person`, silently dropping `linkedin_url`, `twitter_url`, and `facebook_url` even when `website_scraper` extracted them.
6. **Zero browser fallback in `deep_scraper` & `jsonld_firmographics`:** Both bypass `browser-service` (`0` `/v1/render` calls), while `website_scraper` / `scrape_website` blindly invoke Chromium (`POST /v1/render`) on all 4 static paths (`20` renders per 5 sites) even on static SSR sites.
7. **`wb_research_column` reasoning leakage & search degradation:**
   - `openrouter/free` routed to a reasoning model whose chain-of-thought leaked directly into `content` and hit token truncation before emitting a final answer (`5/5` cells unusable).
   - `browser-service` search logged `duckduckgo` (`HTTP 202`, 300s cooldown) and `brave` (`HTTP 429`, 300s cooldown), leaving `mojeek` + `yahoo` where `5/9` (`55.6%`) searches returned `no_results`.
   - `trafilatura` in `/v1/extract` errored on `https://linear.app/security.md` (`parsed tree length: 0, wrong data type or not valid HTML`) because Markdown is not HTML.
   - `cell_metadata` remained `null` on all `research` cells (no citations or execution trace persisted).
8. **`lead_web_research` ungrounded hallucinations & missing telemetry:** Runs with `0` live web fetches, truncates at `2,000` runes mid-sentence, bypasses `llm_usage_daily`, and hallucinated public/private status (`Postmark NASDAQ: POSTM`, `DigitalOcean privately held`).
9. **`provider_stats` hit inflation:** Because `website_scraper` and `deep_scraper` return `found` when *any* field matches, `provider_stats` recorded `hits=5/5` even for `deep_scraper:address` and `deep_scraper:industry_tags` (`0/5` actual cell hits).

---

## 8. Existing System Capabilities Working Well (To Preserve)

1. **`siteMemory` intra-row deduplication:** After column 1 walked the site (`2.1s–6.7s` for `website_scraper`; `4.6s–13.1s` for `deep_scraper`), subsequent columns in the same row completed in **`0.05–0.65 ms`** via process-local `websiteMemory` / `deepMemory`.
2. **Browser concurrency & stability:** All `43` `/v1/render`, `9` `/v1/search`, and `3` `/v1/extract` calls returned HTTP `200` with `0` browser crashes, `0` blocked egress sessions, and `0` upstream transport failures inside `browser-service`.
3. **Tenant-scoped `enrichment_cache` & spend accounting:** `72` cache rows (`17 website_scraper`, `39 deep_scraper`, `16 jsonld_firmographics`) persisted cleanly under workspace RLS, and `wb_research_column` cleanly tracked `llm_usage_daily` (`18` calls, `18,971` tokens) and catalog cost (`$0.3313` USD).
4. **JSON-LD precision when within limits:** On `sentry.io` (valid `Organization` JSON-LD under `1 MiB`), `jsonld_firmographics` accurately extracted `9/10` firmographic fields (`address`, `city`, `state`, `email`, `founding_year`, `description`, `linkedin_url`, `twitter_url`, `facebook_url`) with zero regex noise.

---

## 9. Reproducibility Instructions

### Prerequisites

- Local OpenGTM stack running and healthy at `http://localhost:3010` (`docker compose ps`).
- Existing OpenGTM admin credentials supplied interactively or via runtime-only environment/prompt (never hardcoded in scripts, logs, or Git).
- Clean DB baseline (`provider_stats`, `llm_usage_daily`, `enrichment_cache`, `leads` checksum captured prior to execution).

### Steps to Reproduce

1. Verify `GET http://localhost:3010/` returns HTTP `200`.
2. Authenticate once via `POST http://localhost:3010/auth/token` (`application/x-www-form-urlencoded`, keeping tokens strictly in memory) and verify `GET http://localhost:3010/auth/me` returns HTTP `200`.
3. Capture pre-run snapshots of `GET /api/system-stats`, `provider_stats`, `llm_usage_daily`, `enrichment_cache`, and `leads` checksum.
4. Create 5 tagged temporary leads (`source="phase0_baseline"`) for `postmarkapp.com`, `linear.app`, `www.digitalocean.com`, `sentry.io`, and `www.cloudflare.com`.
5. Run sequentially with `>= 2.5s–6.0s` pacing:
   - `POST /api/lead/{id}/enrich?action=scrape_website` across the 5 leads.
   - Four `source="csv"` workbooks (unique `company_id` per row, `verify: false` on `email`) executed row-by-row (`POST /api/workbooks/{id}/run` with `{"row_ids":[row_id],"fill_missing":false}`): `website_scraper`, `deep_scraper`, `jsonld_firmographics`, and `research` (`max_steps: 4`, `{company}` / `{website}` placeholders).
   - Clear `description=""` on the 5 temporary leads via `PUT /api/lead/{id}`, then run `POST /api/lead/{id}/enrich?action=web_research` across the 5 leads.
6. Diff `GET /api/system-stats`, `provider_stats`, `llm_usage_daily`, `enrichment_cache`, `workbook_enrichments`, and timestamp-bounded `docker logs` for `opengtm-browser-1` and `opengtm-worker-go-1`, and verify existing leads (`id <= 136`) match pre-run MD5 checksum.

### Read-Only Postgres Inspection Queries

```sql
-- Verify pre-existing leads remained untouched
SELECT count(*), min(id), max(id),
       md5(COALESCE(string_agg(id::text || ':' || coalesce(company,'') || ':' || coalesce(website,'') || ':' || coalesce(email,'') || ':' || coalesce(description,''), '|' ORDER BY id), '')) AS digest
FROM leads WHERE id <= 136;

-- Inspect Phase 0 workbooks
SELECT id, name, status, total_rows, completed_rows, budget_spent_usd
FROM workbooks
WHERE name LIKE '[Phase0]%'
ORDER BY created_at;

-- Inspect daily LLM usage recorded on benchmark day
SELECT provider, model, date, calls, prompt_tokens, completion_tokens, total_tokens
FROM llm_usage_daily
WHERE date = '2026-12-01';
```
