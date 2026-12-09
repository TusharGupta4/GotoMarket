# OpenGTM — Module Qualification & Identity Hygiene Report

**Date:** 2026-12-02  
**Scope:** One consolidated implementation cycle — module-specific qualification, entity/website identity hygiene, geography/contact attribution, multi-module search-quality benchmarks, regression tests, verification, and deploy of `worker-go` + `api-go` only.  
**Constraint respected:** No general re-audit, no uncontrolled live searches, no historical lead mutations, no new migrations/services/databases/scoring engines.

---

## 1. Root causes fixed

1. **Single generic qualification path.** Hard criteria were limited to employee size + hiring for every search, so investor/competitor/partner/general intents could not be qualified correctly (and investor searches could inherit hiring criteria).
2. **Startup ≠ investor leakage.** Entities that *raised* funding could pass investor validation; directories/listicles lacked strong structural rejection; individual angels were under-specified.
3. **Page-title / path identity pollution.** Careers titles, editorial/funding headlines, service-category pages, and `/pitch` path leaves could become “company” names or attach to the wrong domain.
4. **Legal-suffix stripping.** Entity name extraction dropped Inc/Ltd/LLC-style suffixes.
5. **Hiring stage always ran.** Investor (and educational) discovery still executed `hiring_signals`, contradicting investor qualification policy.
6. **Contact attribution over-strictness.** Regional local-parts (`india@`, `asia@`, …) on an organization’s own domain needed explicit ownership treatment separate from third-party directory emails.
7. **Benchmark coverage gap.** Representative fixtures did not measure all five modules with the eight acceptance metrics independently.

---

## 2. Files changed

| File | Change |
|---|---|
| `apps/backend-go/internal/leadscore/qualification.go` | Module-specific qualification policies + shared evidence/provenance infrastructure |
| `apps/backend-go/internal/leadscore/qualification_module_test.go` | Regression tests for all module policies |
| `apps/backend-go/internal/leadscore/generalize_score_test.go` | Updated customer full-qualification fixture for ICP evidence |
| `apps/backend-go/internal/searchprofile/profile.go` | Extended `HardRequirements` for investor/competitor/partner |
| `apps/backend-go/internal/searchprofile/generalize.go` | Hard-requirement extraction by module; structural entity hygiene |
| `apps/backend-go/internal/searchprofile/validate.go` | Startup-vs-investor, angel support, VerifyWebsite page-type guards, preserve legal suffixes, contact attribution |
| `apps/backend-go/internal/searchprofile/presets.go` | Investor/partner hard-requirement defaults |
| `apps/backend-go/internal/searchprofile/identity_hygiene_test.go` | Identity/contact/geo regression tests |
| `apps/backend-go/internal/leadweb/site.go` | Careers/news/listicle/service/pitch structural checks; `ContactEmailOwnedBySite` |
| `apps/backend-go/internal/collect/pipeline.go` | Skip hiring stage for investor/educational discovery |
| `apps/backend-go/internal/collect/module_benchmark_test.go` | Multi-module search quality benchmark (8 metrics × 5 modules) |
| `apps/backend-go/scripts/run_yupcha_test_integration.sh` | Helper to run PG integration against `yupcha_test` |
| `docs/benchmarks/v3-module-qualification-report.md` | This report |

---

## 3. Module-specific improvements

### Customer / ICP Discovery
- Hard criteria: employee size, active hiring, geography, ICP relevance.
- Unknown hard criteria → `partially_qualified` (never labeled `qualified`).
- Contradicted size/geo → `rejected`.

### Investor Discovery
- Hard criteria: investor identity, VC/angel/network activity, portfolio/thesis, stage match, sector fit, India investment (when requested), recent investment (when requested), geography.
- Startups that raised funding → contradicted identity (not investors).
- Investor directories/listicles → rejected.
- Individual angel investors remain supported.
- Hiring is **not** used as investor evidence; hiring stage is skipped; hiring hard flags are cleared on extract.

### Competitor Discovery
- Hard criteria: verified company identity, product overlap, target-market/geo relevance.

### Partner Discovery
- Hard criteria: organization identity, partner/reseller/integration capability, industry fit, geography.

### General Company Search
- Only applies hard requirements explicitly extracted from the query.
- Does **not** invent hiring or employee-size criteria.

Shared across modules: `official_website` provenance, `criteria_status` map, `qualification_state`, `qualification_module` stamped into `field_provenance`. Incomplete evidence is never marked `verified`.

---

## 4. Test results

| Check | Result |
|---|---|
| `gofmt` (changed Go files) | PASS |
| `go vet` leadscore/searchprofile/leadweb/collect | PASS |
| `go test` leadscore/searchprofile/leadweb/collect | PASS |
| `go test -race` same packages | PASS |
| `TestRepresentativeSearchBenchmarkMetrics` | PASS |
| `TestMultiModuleSearchQualityBenchmark` | PASS |
| Frontend `bun test tests/company-intelligence.test.tsx` | PASS (6 tests) |
| `tsc -b` | PASS |
| PG integration (`yupcha_test` via `TEST_DATABASE_URL`) companyintel | PASS |

---

## 5. Before / after benchmark metrics (fixture-based)

**Do not treat these as live-search accuracy.**

### Representative suite (`ModernProfiles=true`)
| Metric | Baseline (legacy) | Improved |
|---|---|---|
| Precision | 50.0% | **100.0%** |
| False-positive rate | 50.0% | **0.0%** |
| Duplicate rate | 0.0% | **0.0%** |
| Official website accuracy | 50.0% | **100.0%** |
| Contact attribution accuracy | 50.0% | **100.0%** |

### Multi-module suite (new)
| Module | Stored | Precision | FP | Dups | Web | Contact | Hard verify | Recall | Partial mislabel |
|---|---|---|---|---|---|---|---|---|---|
| Customer | 1 | 100% | 0 | 0 | 100% | 100% | 2/3 | 1/1 | 0 |
| Investor | 1 | 100% | 0 | 0 | 100% | 100% | 7/7 | 1/1 | 0 |
| Competitor | 1 | 100% | 0 | 0 | 100% | 100% | 2/2 | 1/1 | 0 |
| Partner | 1 | 100% | 0 | 0 | 100% | 100% | 4/4 | 1/1 | 0 |
| General | 2 | 100% | 0 | 0 | 100% | 100% | 4/4 | 2/2 | 0 |
| **Total** | **6** | **100.0%** | **0.0%** | **0** | **100%** | **100%** | **95.0%** | **100%** | **0** |

Acceptance targets met on fixtures: ≥90% genuine precision, ≤5% obvious FPs, zero duplicates, zero partials mislabeled fully qualified.

---

## 6. Deployment status

| Step | Status |
|---|---|
| Active collection jobs | None running. One `signal_scan` job remained `pending` (id 40) — not interrupted |
| Rebuild | `api-go`, `worker-go` only |
| Restart | `docker compose up -d --no-deps api-go worker-go` |
| Image IDs | `opengtm-api-go:local` **d53ae1fad0de**; `opengtm-worker-go:local` **899b30562619** |
| API health | `healthy` — `{"status":"healthy","engine":"OpenGTM","version":"3.0.0"}` |
| Startup logs | Clean INFO startup for api + worker; collect pipeline wired; browser_service enabled |
| Browser | `opengtm-browser-1` **healthy** |
| Historical leads | **273** before and after deploy; pending job untouched |

Services **not** restarted: postgres, redis, nginx, browser, scheduler.

---

## 7. Remaining limitations

1. **Fixture ≠ live accuracy.** Benchmarks use mocked SERP/HTML. Live precision depends on provider coverage and site structure.
2. **Hard-criteria verification still evidence-bound.** Missing portfolio/stage/geo evidence correctly yields `partially_qualified` / `unknown`, which lowers “fully qualified” yield until enrichment fills gaps.
3. **Stage matching is lexical.** Positive/negated phrase heuristics cover common cases; exotic thesis wording may stay `unknown` rather than verified.
4. **Partner capability cues are keyword-based.** True partner-program pages without reseller/integrator language may remain partial until stronger page evidence is collected.
5. **No historical backfill.** Existing leads were not re-qualified; new qualification stamps apply to new/re-run collect jobs only.

---

## 8. Acceptance checklist

- [x] ≥90% genuine entity precision on representative fixtures (100%)
- [x] ≤5% obvious non-company/editorial FPs (0%)
- [x] Zero duplicates in benchmark
- [x] Zero partially qualified records mislabeled as fully qualified
- [x] Correct module-specific qualification (unit + module bench)
- [x] No regression in supported search workflows (collect/searchprofile/leadscore suites green)
- [x] Deployed worker-go + api-go only; historical DB untouched
