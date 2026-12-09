# OpenGTM Final Product & Technical Blueprint

**Version:** 2.0 (Final Consolidated Specification)  
**Date:** 2 December 2026  
**Status:** FINAL PLANNING DOCUMENT — **Implementation has NOT started.** Do not modify source code, database schemas, migrations, or frontend files until explicit owner approval is given for Phase 1.  
**Primary Product Direction:** One unified Go + React + PostgreSQL + Redis Go-To-Market and Fundraising Operating System.

---

## 1. Executive Summary & Locked Owner Decisions

OpenGTM evolves from a query-based discovery/enrichment engine into a **Workspace-Aware Go-To-Market & Fundraising Operating System** with shared Business Context and strictly separated **Customer**, **Investor**, **Competitor**, and **Partner** workflows.

### Locked Decisions (Approved 2 Dec 2026)

1. **Investor Data Strategy:** Include a curated India + Global VC/Angel/Accelerator seed directory in Phase 2, supporting CSV/JSON imports, SEC EDGAR (`secedgar.go`), investor website research (`leadweb.CrawlSite`), and web/news discovery (`ddgs`/`KeyedEngines`). No mandatory paid API dependencies.
2. **LLM Provider Strategy:** Use **paid OpenRouter** (`openrouter`) as the preferred primary provider option (subject to final pricing/model verification), retaining `internal/llm/`'s provider abstraction and `ProviderOrder` failover (`cerebras → groq → sambanova → nvidia → mistral → openrouter → github_models → siliconflow → anthropic`). Evaluate paid **Groq** or **Mistral** as secondary fallback, with deterministic heuristic fallback (`leadscore.Score`) and workspace-level token/USD budget controls (`llm_usage_daily`, `credit_ledger_entries`). Paid OpenRouter does not guarantee uninterrupted availability; all downstream pipelines must remain resilient to 429s/outages.
3. **Outbound Approval:** **Manual human approval is mandatory by default** before any outbound message is sent. No automatic sending from AI-generated drafts or automation triggers without explicit human approval.
4. **Initial Scale Targets:** **Tier 1 = 100 candidates**, **Tier 2 = 500 candidates**. **5,000-candidate scale is deferred.**
5. **Score vs. Confidence Separation:** Keep **score** and **confidence** separate. Missing data must never be treated as positive evidence, nor should incomplete data falsely classify a candidate as definitively unsuitable (`StateRejected` is reserved for explicit contradictions or `< 30` quality failure). Every score displays `data_completeness`, `unknown_factors`, `contradictions`, and `confidence`.
6. **Business Profile Lifecycle:** Maintain **immutable approved versions**; never overwrite approved profiles automatically. Target profiles (`customer_icp`, `investor_target`, `competitor_target`, `partner_target`) are flagged `stale_context = true` for human review whenever business context changes.
7. **Buying Signals:** Only evidence-backed signals affect **Buying Intent**. Generic website edits must not increase the score. Signal freshness and confidence must be visible alongside every signal.

---

## 2. Product Vision & Complete Feature List

A founder enters their business and product context once, approves an AI-structured Business Profile, and runs independent discovery, research, qualification, and outreach tracks without re-explaining their startup:

1. Persistent Business & Product Profile (versioned, immutable when approved)
2. Customer ICP Builder (Hard Requirements, Soft Preferences, Exclusions)
3. Investor Target Profile Builder (Stage, Sector/Thesis, Geo, Cheque Size, Recency Window, Exclusions)
4. Separate **Find Customers** and **Find Investors** workflows
5. **Competitor** and **Partner** discovery reusing shared Business Context
6. Paginated, resumable Company and Investor discovery (Tier 1: 100, Tier 2: 500)
7. Automatic Company Intelligence and Investor Intelligence (budget-gated, top-K)
8. Evidence-backed Buying Signal detection and watch monitoring
9. Three separate explainable scores (**Customer ICP Fit**, **Customer Buying Intent**, **Investor Fit**) + separate Confidence & Completeness indicators
10. Decision-maker and Investor-partner discovery with role/source provenance
11. Email verification (`emailverify`) and contact-attribution hygiene
12. AI-powered personalized outreach drafts grounded in evidence
13. Mandatory human approval queue (`outreach_drafts`) prior to sending
14. Inbound reply classification (`In-Reply-To`/`References`) and automatic sequence stop on opt-out/negative replies
15. Meeting tracking (`proposed`, `booked`, `completed`, `cancelled`, `no_show`)
16. End-to-end Customer & Investor funnel analytics with explicit counts and conversion rates

---

## 3. Current vs. Future Capability Matrix

| Capability | Current Codebase State | Target Blueprint State |
| :--- | :--- | :--- |
| **Business & Product Context** | Missing (`workspaces` has only name/slug/description; legacy `icp.json` & `copilot/prompt.go` hardcode `"Yupcha Superadmin Console"`). | Versioned `workspace_profiles` (`kind='business'`), AI suggestion + human approval, injected into all tracks. |
| **Target Profiles** | Ephemeral per-query (`searchprofile.AnalyzePromptSmart`). | Persisted `workspace_profiles` (`customer_icp`, `investor_target`, `competitor_target`, `partner_target`) with `stale_context` review flags. |
| **Discovery & Scale** | 7 parallel single-page strategies (~100–250 raw leads/track, `StrategyTimeout=180s`). | Cursor/page support, durable batching in `collection_jobs.intent_details`, Redis cache/limiter, Tier 1 (100) & Tier 2 (500). |
| **Investor Sources** | DDG/SearXNG snippets (`directories`, `registry_sources`). | Curated India+Global VC seed pack + CSV/JSON import + SEC EDGAR + fund site crawls + web/news with source-tier labels. |
| **Company & Investor Intel** | Manual per-lead `companyintel.Service.AnalyzeLead` (no investor schema). | Budget-gated async post-collect `companyintel` + investor-intel schema in `enrichment_cache` / `company_entities`. |
| **Buying Signals** | `jobspy` on top 8 leads in `collect`; `atshiring`, `secedgar`, `techstack`, `poller` disconnected. | Unified evidence-backed signal ingestion with freshness decay + confidence; generic HTML changes excluded from intent. |
| **Scoring & Qualification** | Blended relevance/completeness score (`leadscore.Score`) + `EvaluateQualificationState`. | Separate `Customer ICP Fit`, `Customer Buying Intent`, `Investor Fit`, plus separate `confidence`, `completeness`, `unknowns`, and `contradictions`. |
| **Outreach & Approvals** | `outreach_sequences` automated; `outreach_drafts` read-only; `campaigns/generate` stateless. | Approval lifecycle on `outreach_drafts` (`draft → pending_approval → approved → sent`); mandatory human approval before send. |
| **Replies & Meetings** | `outreachinbound` parses DSN bounces only; `replied_at` unused; no `meetings` table. | IMAP reply matching + classifier (`interested`, `objection`, `referral`, `ooo`, `unsubscribe`, `not_interested`), auto-stop, and `meetings` table. |
| **Funnel Analytics** | `analytics/collection` & `analytics/llm` stubs; `pipeline.StatusTiers` empty. | Live SQL funnel queries across Customer & Investor stages with counts, denominators, and source/campaign attribution. |

---

## 4. Final Architecture & Database Plan

- **Core Stack:** Single Go API/Worker/Scheduler (`apps/backend-go`), React/TypeScript frontend (`apps/web`), PostgreSQL (`pgdata`), Redis (`redis`), Browser service (`browser`). No duplicate microservices or parallel databases.
- **Reused Tables:** `collection_jobs` (use `intent` + `intent_details` for track, profile version, pagination cursors), `collection_job_stages`, `leads` (`field_provenance`), `company_entities`, `person_entities`, `record_observations`, `enrichment_cache`, `outreach_sequences`, `outreach_enrollments`, `outreach_sends`, `outreach_inbound_messages`, `outreach_suppressions`, `signals`, `watch_subscriptions`, `triggers`, `workbooks`, `llm_usage_daily`, `credit_ledger_entries`.
- **Extended Existing Tables:**
  - `outreach_drafts`: add `purpose` (`'customer' | 'investor'`), `sequence_id`, `approved_by`, `approved_at`, `rejected_reason`; reuse `state` (`'draft' | 'pending_approval' | 'approved' | 'rejected' | 'sent'`).
  - `outreach_inbound_messages`: add `classification` (`interested`, `request_info`, `objection`, `referral`, `not_interested`, `ooo`, `unsubscribe`, `bounce`, `unknown`), `matched_send_id` link, and update `outreach_sends.replied_at`.
- **New Tables (Only 2):**
  1. `workspace_profiles` (Phase 1, FORCE RLS on `workspace_id`): `id`, `workspace_id`, `kind` (`business` | `customer_icp` | `investor_target` | `competitor_target` | `partner_target`), `name`, `version`, `status` (`draft` | `approved` | `archived`), `stale_context` (bool), `parent_business_version` (int), `data jsonb` (with field-level provenance), `approved_at`, `created_at`, `updated_at`.
  2. `meetings` (Phase 5, FORCE RLS on `workspace_id`): `id`, `workspace_id`, `track` (`customer` | `investor`), `lead_id`, `company_entity_id`, `person_id`, `sequence_id`, `title`, `status` (`proposed` | `booked` | `completed` | `cancelled` | `no_show`), `scheduled_at`, `calendar_provider`, `external_event_id`, `notes`, `created_at`, `updated_at`.

---

## 5. Repository Reuse Matrix

| Repository | Reuse / Adapt | Target OpenGTM Layer | Exclude |
| :--- | :--- | :--- | :--- |
| **Founder Skill** | Business evaluation, competitor framing, pricing/offer prompts | Phase 1 Business Profile AI suggestions | Simulated buyer panels as demand proof |
| **Startup Founder Skills** | Startup-context, lead-scoring, investor-research & cold-outreach prompts | Phase 1/4/5 Go prompt templates | Standalone markdown skill runner |
| **Sellbird** | Architecture benchmark for website signals, approval outbox & reply handling | Design reference for Phase 3 & Phase 5 | **Zero code copied** (AGPL-3.0 licence risk) |
| **VC Fundraising Toolkit** | Pitch review, narrative & investor Q&A methodology | Optional post-Phase 5 founder add-on | Not used for investor search or Phase 1–4 |
| **SEED & gstack** | Engineering planning, review & QA workflow tools | Developer workflow only | Zero runtime integration |

---

## 6. UX & Navigation Plan

Reuse `apps/web/src/components/app-shell/navigation.ts`:
- **Business Setup (`/settings` → Business Profile + `/overview` banner):** Enter website + product summary → AI proposes Business Profile with `user_entered` vs `ai_inferred` badges → Founder approves immutable version.
- **Discovery Launcher (`/search`):** Mode switcher (`Find Customers` | `Find Investors` | `Find Competitors` | `Find Partners`), pre-populated Target Profile with editable Hard Requirements / Soft Preferences / Exclusions and Tier 1 (100) / Tier 2 (500) budget selector.
- **Results & Review (`/agents/:jobId`, `/companies`, `/leads/:id`):** `All` / `Qualified` / `Partial` tabs (`task-detail-card.tsx`), separate `Customer ICP Fit`, `Customer Buying Intent`, or `Investor Fit` scores alongside `Confidence`, `Data Completeness`, `Unknowns`, `Contradictions`, verified evidence URLs, and verified-vs-guessed contact badges.
- **Engage & Measure (`/outreach`, `/campaigns`, `/analytics`):** Mandatory human **Approval Outbox** (`outreach_drafts`), **Reply Inbox**, **Meetings** tab, and live Customer & Investor funnel conversion dashboards.

---

## 7. Six-Phase Implementation Roadmap & Acceptance Gates

- **Phase 1 — Persistent Business & Target Profiles (P0):**
  - *Scope:* `workspace_profiles` migration, CRUD/suggest/approve APIs, `stale_context` propagation, UI builder, wiring into `searchprofile`, `companyintel`, `campaigngen`, `copilot` (preserving query-only fallback).
  - *Acceptance:* Founder saves/approves Business Profile v1; updates create v2 without overwriting v1 and flag target profiles for review; both Customer and Investor searches inherit Business Context.
- **Phase 2 — Discovery Pagination, Resumability & Investor Sources (P0):**
  - *Scope:* SERP pagination/offset where supported, batch resumability in `collection_jobs.intent_details`, Redis-backed `leadweb.Cache`/`RateLimiter`, curated India+Global VC seed directory + CSV/JSON import + SEC EDGAR + portfolio crawl.
  - *Acceptance:* Repeatable **Tier 1 (100)** and **Tier 2 (500)** benchmark runs with `0` duplicate regressions on resume and explicit source provenance on every candidate.
- **Phase 3 — Automatic Intelligence & Buying Signals (P1):**
  - *Scope:* Budget-gated async post-collect `companyintel` + investor-intel schema, unified `atshiring`/`secedgar`/`techstack`/`pricing_page_change` signals with freshness decay and confidence; exclude generic HTML edits.
  - *Acceptance:* Shortlisted top-K candidates show grounded research + signal timeline; `HTTP 429` falls back cleanly without breaking jobs.
- **Phase 4 — Separate Scoring, Confidence & Team Discovery (P1):**
  - *Scope:* Separate `Customer ICP Fit`, `Customer Buying Intent`, and `Investor Fit` scores + independent `confidence` and `completeness` indicators; investor-team role discovery (`Partner`, `Principal`, `GP`).
  - *Acceptance:* UI displays score + confidence + unknowns + contradictions separately; incomplete leads are never marked `StateRejected` solely for missing data.
- **Phase 5 — Human-Approved Outreach, Reply Intelligence & Meetings (P2):**
  - *Scope:* `outreach_drafts` approval lifecycle (mandatory human approval), `outreachinbound` `In-Reply-To`/`References` reply matching & classifier, auto-stop on `unsubscribe`/`not_interested`, and `meetings` table + UI.
  - *Acceptance:* Draft → Approve → Send → Reply → Classify → Auto-Stop / Meeting flows end-to-end with zero auto-sends on unapproved drafts or suppressed contacts.
- **Phase 6 — Funnel Analytics & Reliability Hardening (P2):**
  - *Scope:* Live SQL for `analytics/collection`, `analytics/llm`, `overview`, and `pipeline`; Customer & Investor funnel conversion reporting; parallel LLM batching + Redis/DB load validation at 100 and 500 candidates.
  - *Acceptance:* All `go vet`, `go test -short`, `-race`, `bun test tests && tsc --noEmit`, and `yupcha_test` PostgreSQL integration tests pass with `0` failures.

---

## 8. Readiness & Next Step

This specification (`OpenGTM_Final_Product_Technical_Blueprint_v2.md`) is **final and implementation-ready**. **No code, schema, migrations, or frontend files have been modified, and Phase 1 has not started.**

Please reply with your explicit approval to begin **Phase 1 (Persistent Business & Target Profiles)** when ready.
