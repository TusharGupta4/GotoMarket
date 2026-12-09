# OpenGTM Blueprint V3 — Phase 1, Task 1 Hardening Follow-up Report

**Date:** 2026-12-01  
**Scope:** Hardening follow-up across all four code-review areas for Phase 1, Task 1 before approval and before starting Discovery Foundation.  
**Guardrails respected:** No new services, no new DB tables or migrations, no sitemap/recursive crawling/structured company intelligence started, Phase 0 baseline artifacts and benchmark leads/workbooks untouched.

---

## 1. Confirmed Defects Fixed

### 1.1 Reasoning Safety (Critical)
- **Orphan closing tags (`</think>`, `</think >`, `</thinking>`, `</thought>`):** Models that omit the opening `<think>` tag (prefilled reasoning) previously leaked internal thoughts before the closing tag. `llm.SanitizeReasoning` now resets emitted output when a closing reasoning tag appears at `depth == 0`, discarding prefilled reasoning.
- **Nested `<think>` blocks:** Replaced flat `strings.Index` scanning with a depth counter (`depth++` on open tags, `depth--` on matching close tags) so nested blocks cannot close prematurely and leak outer reasoning.
- **Multiple reasoning blocks & whitespace/case tag variants:** `matchReasoningTag` handles repeated blocks, arbitrary ASCII case (`<THINK>`, `<Thinking>`, `<thought>`), and internal whitespace variants (`<think >`, `< think\n>`, `</think >`, `</ think >`).
- **Unclosed reasoning blocks:** Any trailing text remaining with `depth > 0` at EOF is discarded.
- **Unicode byte-offset mismatch / potential slice panics:** Replaced `strings.ToLower(s)` byte-index slicing (which changes UTF-8 byte length on characters such as Turkish `İ` U+0130 -> `i` + U+0307, causing misaligned indices or out-of-bounds panics) with `asciiLowerBytes` that guarantees `len(low) == len(s)` byte-for-byte.
- **Inline reasoning leakage on streaming paths (Copilot/chat & `web_research`):**
  - `internal/llm/stream.go` buffers `delta.content` for the round and sanitizes through `llm.SanitizeReasoning` prior to emitting `FrameContent` (at `[DONE]`, `FrameToolCalls`, EOF, and mid-stream transport error), preventing un-retractable emission of prefilled reasoning before an orphan `</think>` tag. `delta.reasoning` is never read or emitted.
  - `internal/copilot/llmround.go` sanitizes native Anthropic `resp.Text()` through `llm.SanitizeReasoning` so non-OpenAI Copilot turns apply the same guarantees.
  - `internal/api/leadenrich.go` replaced `streamThinkFilter` with buffered reading (still bounded by `enrichStreamIdle`, `enrichStreamTotal`, `enrichStreamMaxBytes`, and `enrichTextMax*2` raw buffer cap), sanitizing via `llm.SanitizeReasoning` before emitting `step: token` or persisting to `leads.description`.
- **Empty reasoning-only web research streams:** When `web_research` receives `200 OK` with reasoning-only content (or empty sanitized text), it now emits `step: error` (`"AI provider returned no usable response content"`) and returns without emitting tokens or persisting to `leads.description`.

### 1.2 Research Grounding (High Priority)
- **Untrusted prior CRM description fenced:** `researchPrompt` no longer injects `l.Description` raw into the trusted prompt header. When non-empty, it is bounded and wrapped via `aicol.Guard.Untrusted(..., "prior_crm_description")` and explicitly labeled as unverified legacy CRM data.
- **Final redirected URLs recorded:** `fetchPageEvidence` now inspects `resp.Request.URL` after redirects, re-checks the final URL with `egress.CheckURLFor`, deduplicates redirected targets against already-fetched URLs, and records the actual final URL retrieved.
- **Verified search-result URLs retained:** `gatherResearchEvidence` validates search-result `Href` values via `verifiedHTTPURL` (requiring valid `http`/`https` scheme and non-empty host), dropping non-HTTP/malformed links (e.g. `javascript:`) while keeping verified search-result URLs.
- **Post-generation evidence validation using existing `aicol` helpers:** Exported `aicol.ValidCitation` and `aicol.GroundedQuote` in `internal/aicol/research.go` (delegated from the existing internal helpers) and wired `validateAndGroundResearch` in `internal/api/leadenrich.go` to:
  - Strip any LLM-authored `Sources` section so fabricated links cannot masquerade as retrieved sources.
  - Validate inline URLs with `aicol.ValidCitation` against backend-retrieved URLs and replace unretrieved/fabricated URLs with `[unverified URL omitted]`.
  - Validate quoted excerpts (`"..."`, 20–300 chars) with `aicol.GroundedQuote` against retrieved source text and flag ungrounded quotes with `[unverified quote]`.
  - Detect uncorroborated high-risk factual claims (stock exchange tickers like `NASDAQ: ...`, ownership claims like `privately held` / `publicly traded`, dollar revenue/funding claims, and numeric employee counts) absent from retrieved evidence and flag them inline with `[unverified — not in retrieved sources]`.
  - Append a deterministic backend-generated `## Sources Retrieved` footer listing every actual final fetched URL and verified search-result URL (plus a concise `**Grounding Note:**` when omissions/flags occurred).

### 1.3 JSON-LD Truncation and Data Validation
- **Explicit inspection of `Response.Truncated` & parse-time truncation:** `jsonldFirmo.fetchFields` inspects `resp.Truncated`, rune-cap truncation (`utf8.RuneCountInString(decoded) > jsonldCap`), `meta.unclosedJSONLD` (unclosed `<script type="application/ld+json">` or mid-`<script` tag at EOF), and `meta.unclosedMeta` (mid-`<meta` tag at EOF).
- **No silent promotion of incomplete/truncated data as `0.85` canonical JSON-LD:**
  - Truncated page without a complete Organization JSON-LD block (e.g., weak early `og:*` metadata when authoritative JSON-LD appeared after cutoff or was cut mid-script/mid-meta) now returns `fail("truncated_incomplete_metadata")` instead of promoting partial OG metadata at `0.85`.
  - Truncated page where a complete Organization JSON-LD block was already parsed before the cutoff lowers confidence from `0.85` to `0.65` and records provenance metadata in `Output.Extra` (`"jsonld_truncated": true`, `"jsonld_completeness": "truncated_body"` or `"truncated_partial"`).
- **Aligned bounded read cap (`jsonldMaxBody` vs `jsonldCap`):** Changed `jsonldMaxBody` from `2 << 20` (2,097,152 bytes) to `jsonldCap * utf8.UTFMax` (1,200,000 bytes, ~1.14 MiB), matching the exact worst-case 4-byte UTF-8 size of `jsonldCap = 300,000` runes without reading ~900 KiB of bytes only to discard them.
- **Multi-byte UTF-8 boundary handling:** Added `trimIncompleteTrailingUTF8` for truncated response bodies so a multi-byte UTF-8 rune split across the byte cap does not inject a spurious `U+FFFD` replacement character.
- **JSON-LD email & phone validation without import cycles:** `internal/providers/firmo` now imports `internal/leadweb` directly (verified cycle-free) and validates extracted JSON-LD `email` and `phone` via `leadweb.IsPlausibleEmail` and `leadweb.IsPlausiblePhone`, stripping placeholder/garbage values (`test@example.com`, `0000-000000`, `1234567890`, timestamps, etc.).

### 1.4 JSON-LD Cache Isolation (Critical)
- **Workspace-scoped cache & in-flight keys:** `jsonldCacheKey` prefixes every cache and singleflight key with `providers.WorkspaceFrom(ctx) + "\x00" + canonURL`.
- **Canonical URL key & fetch target (`canonicalJSONLDURL` in `internal/providers/firmo/pyurl.go`):**
  - Lowercases scheme and hostname.
  - Strips default ports (`:80` for `http`, `:443` for `https`) while preserving custom ports.
  - Preserves meaningful URL paths (collapsing root `/` to `""` and trimming trailing slashes on non-root paths) so different companies hosted on shared platforms (e.g. `sites.google.com/view/company-a` vs `/view/company-b`) never collide.
  - Preserves unknown meaningful query parameters in deterministic sorted order while stripping only known analytics/tracking parameters (`utm_*`, `fbclid`, `gclid`, `gbraid`, `wbraid`, `msclkid`, `mc_cid`, `mc_eid`, `igshid`) and fragments.
- **Singleflight leader-cancellation isolation & bounded fetch timeout:** Shared fetches now execute in a dedicated goroutine under `context.WithTimeout(context.WithoutCancel(ctx), jsonldFetchTimeout)` (`30s`), preserving `providers.WorkspaceFrom(ctx)` while isolating the shared fetch from any individual caller's cancellation. Both leader and followers wait on `select { case <-call.done: ... case <-ctx.Done(): ... }`.
- **Mutable-value safety in `cloneOfields`:** Implemented recursive `cloneValue` deep-cloning slices (`[]any`, `[]string`), maps (`map[string]any`), `*providers.Obj`, `ofields`, and `jo`, and caching `jsonldResult` (including truncation flags) rather than raw `ofields`.

---

## 2. Files Changed

| File | Summary of Changes |
|---|---|
| `apps/backend-go/internal/llm/openai.go` | Replaced `stripThinkBlocks` with byte-safe ASCII case-insensitive `SanitizeReasoning` supporting nested tags, multiple blocks, whitespace variants, unclosed blocks, and orphan closing tags. |
| `apps/backend-go/internal/llm/stream.go` | Buffered streaming `delta.content` chunks and sanitized via `SanitizeReasoning` before emitting `FrameContent`; preserves empty-content retry trigger for `custom_openai`. |
| `apps/backend-go/internal/llm/behaviour_test.go` | Updated `TestStreamCancelEndsWithoutFurtherFrames` to wait on `<-started` before cancelling so cancellation semantics remain verified with buffered sanitization. |
| `apps/backend-go/internal/llm/reasoning_safety_test.go` | Added regression tests for orphan `</think>`, nested tags, multiple blocks, whitespace/case variants, unclosed blocks, Turkish `İ` Unicode safety, 1-byte streaming boundaries, and empty reasoning-only streams. |
| `apps/backend-go/internal/copilot/llmround.go` | Applied `llm.SanitizeReasoning` to native Anthropic `resp.Text()` in `anthropicRound`. |
| `apps/backend-go/internal/aicol/research.go` | Exported `ValidCitation` and `GroundedQuote` (existing internal helpers delegate directly to them). |
| `apps/backend-go/internal/api/leadenrich.go` | Buffered + sanitized `webResearch` SSE output; error on empty reasoning-only stream; fenced `prior_crm_description`; captured final redirected URLs via `resp.Request.URL`; retained verified HTTP/HTTPS search URLs; added `validateAndGroundResearch` with `aicol.ValidCitation`, `aicol.GroundedQuote`, claim verification flags, and backend-generated `## Sources Retrieved` footer. |
| `apps/backend-go/internal/api/leadenrich_research_test.go` | Added regression tests for empty reasoning-only web research streams, orphan `</think>` + Turkish `İ`, redirects (`resp.Request.URL`), untrusted prior CRM description injection, fabricated URLs (inline & Sources section), unsupported claims/quotes, and missing Sources sections. |
| `apps/backend-go/internal/api/llmroutes_test.go` | Fixed `fakeSearcher.Search` test helper to propagate `r["href"]` into `SearchHit.Href`. |
| `apps/backend-go/internal/providers/firmo/htmlmeta.go` | Tracked `unclosedJSONLD` and `unclosedMeta` flags when HTML ends inside an unclosed JSON-LD `<script>` block or mid-`<meta`/`<script` tag. |
| `apps/backend-go/internal/providers/firmo/pyurl.go` | Added `canonicalJSONLDURL` (scheme/host lowercasing, default port removal, meaningful path & query preservation, tracking param stripping) while keeping `normalizeWebsiteURL` intact for existing vectors and `tech_stack`. |
| `apps/backend-go/internal/providers/firmo/jsonld.go` | Aligned `jsonldMaxBody = jsonldCap * utf8.UTFMax`; added `trimIncompleteTrailingUTF8`; inspected `Response.Truncated` + rune/tag truncation; rejected truncated partial non-JSON-LD promotion; lowered confidence (`0.65`) and recorded `jsonld_truncated` / `jsonld_completeness` on truncated JSON-LD; validated email/phone via `leadweb`; isolated cache/singleflight by workspace + canonical URL; fixed leader-cancellation singleflight via `context.WithoutCancel` + `30s` bounded timeout; deep-cloned mutable values in `cloneOfields`. |
| `apps/backend-go/internal/providers/firmo/transcript_test.go` | Documented and matched the intentional hardening deviation on the initial HTTP request URL of `jsonld_firmographics` (preserving `/contact` instead of stripping paths like legacy Python) while keeping all 15 `jsonld_firmographics` transcript replays active. |
| `apps/backend-go/internal/providers/firmo/jsonld_cache_test.go` | Added 11 new regression tests covering JSON-LD truncation, multi-byte UTF-8 boundary, weak early OG + late JSON-LD, placeholder email/phone rejection, workspace cache isolation, shared-host path & query isolation, hostname/port canonicalization, singleflight leader cancellation + workspace preservation, TTL expiry/eviction, and concurrent/mutable-clone safety. |

---

## 3. Implementation Decisions

1. **Buffer-before-emit on streaming reasoning safety:** Because an SSE/frame stream cannot retract tokens already sent if an orphan `</think>` tag arrives later in the stream, both `internal/llm/stream.go` and `internal/api/leadenrich.go` buffer `delta.content` for the round and run `llm.SanitizeReasoning` before emitting. When no reasoning tags occur in `llm.Stream`, the original chunk framing is replayed so existing streaming vector tests remain green.
2. **Heuristic claim validation + deterministic backend source footer (no new service or DB schema):** `validateAndGroundResearch` reuses `aicol.ValidCitation` and `aicol.GroundedQuote` and adds targeted deterministic checks for high-risk factual hallucinations (exchange tickers, ownership assertions, dollar funding/revenue figures, headcounts) plus a backend-authored `## Sources Retrieved` footer.
3. **Preserving `normalizeWebsiteURL` and `extractFirmographics` parity while hardening `jsonld_firmographics`:** Keeping `normalizeWebsiteURL` untouched preserves 100% parity for `TestJSONLDNormalizeAndHostnames` and `tech_stack`, while `jsonld_firmographics` uses `canonicalJSONLDURL` for both fetch target and cache key so shared-host companies do not collide or fetch the wrong landing page. Similarly, `extractFirmographics` keeps 500+ raw HTML parser vectors green while `fetchFields` applies `leadweb` plausibility validation and truncation gating.
4. **Confidence downgrade + provenance keys on truncated JSON-LD:** Rather than either silently returning `0.85` or discarding valid `<head>` JSON-LD from legitimate multi-MiB SaaS homepages (e.g. Linear, Cloudflare), complete Organization JSON-LD parsed before a body cutoff returns confidence `0.65` with `jsonld_truncated: true` and `jsonld_completeness: "truncated_body"` / `"truncated_partial"`. Any truncated page lacking complete Organization JSON-LD returns `fail("truncated_incomplete_metadata")` so weak early OG tags are never promoted.

---

## 4. Regression Tests and Results

All checks were executed in `golang:1.27.3` with the full repository mounted at `/repo/apps/backend-go`.

### Static Checks
- `gofmt -l` across all 14 modified/added Go files: **0 unformatted files**.
- `go vet ./internal/llm/... ./internal/copilot/... ./internal/aicol/... ./internal/leadweb/... ./internal/providers/... ./internal/api/...`: **exit 0 (0 warnings/errors)**.

### Full Package Test Suite (`go test`)
- `internal/llm`: **PASS** (`7.888s`)
- `internal/aicol`: **PASS** (`0.304s`)
- `internal/leadweb`: **PASS** (`5.496s`)
- `internal/providers`: **PASS** (`0.150s`)
- `internal/providers/contact`: **PASS** (`6.738s`)
- `internal/providers/firmo`: **PASS** (`9.085s` — all 150+ provider transcripts, all 500+ JSON-LD vectors, all 14 `TestJSONLD*` tests)
- `internal/providers/scrape`: **PASS** (`0.349s`)
- `internal/api`: **PASS** (`35.313s`)
- `internal/copilot` (`-run 'TestNative|TestAnthropic|TestTurn'`): **PASS** (`0.479s`) *(Note: `TestCatalogDriftGuard` and `TestSystemPromptMatchesPython` in `internal/copilot` have pre-existing failures from unrelated working-tree changes outside this hardening task.)*

### Race Detector Regression Tests (`go test -race -v`)
- **`internal/llm` (`1.329s`, PASS):**
  - `TestSanitizeReasoningEdgeCases` (8 subtests: orphan close, orphan-only, nested blocks, multiple blocks, whitespace/case variants, unclosed block, Turkish `İ` before/inside reasoning, Turkish `İ` with orphan close)
  - `TestStreamSanitizesReasoningIncludingOneByteChunksAndOrphanClose` (4 subtests: orphan close 1-byte chunks, nested + multiple 1-byte chunks, Unicode `İ` 1-byte chunks, reasoning-only stream)
  - `TestStreamCancelEndsWithoutFurtherFrames`
  - All `TestCustomOpenAI*` tests (15 tests, including retry-on-empty and never-leaks-reasoning)
- **`internal/providers/firmo` (`3.055s`, PASS):**
  - `TestJSONLDOversizedHTMLBoundedReadAndParse`
  - `TestJSONLDCacheReusesHomepageAcrossFieldsAndConcurrentCalls`
  - `TestJSONLDDoesNotCacheTransportError`
  - `TestJSONLDTruncatedAcrossJSONLDScriptNotPromoted`
  - `TestJSONLDTruncatedAcrossMetaTagNotPromoted`
  - `TestJSONLDWeakEarlyMetadataWithAuthoritativeJSONLDAfterCutoff`
  - `TestJSONLDMultiByteUTF8AtResponseBoundary`
  - `TestJSONLDRejectsPlaceholderEmailsAndPhones`
  - `TestJSONLDCacheIsolatedByWorkspace`
  - `TestJSONLDCacheSeparatesSharedHostPathsAndMeaningfulQueryParams`
  - `TestJSONLDCacheCanonicalizesHostnameCaseAndDefaultPorts`
  - `TestJSONLDSingleflightLeaderCancellationDoesNotFailFollowerAndPreservesWorkspace`
  - `TestJSONLDCacheTTLExpiryAndEviction`
  - `TestJSONLDCacheConcurrentAccessAndCloneSafety`
  - `TestJSONLDExtractionVectors` & `TestJSONLDNormalizeAndHostnames`
- **`internal/api` (`3.878s`, PASS):**
  - `TestEnrichStreamTotalDeadline`
  - `TestEnrichStreamByteCap`
  - `TestWebResearchNoEvidenceReturnsLimitationWithoutCallingLLM`
  - `TestWebResearchGroundsInLiveEvidenceTracksUsageStripsThinkAndDoesNotTruncate2000`
  - `TestWebResearchEmptyReasoningOnlyStreamReturnsErrorAndDoesNotSave`
  - `TestWebResearchGroundingRedirectsFabricatedURLsUnsupportedClaimsAndUntrustedPriorDescription`
  - `TestValidateAndGroundResearchStripsFabricatedLLMSourcesSectionAndAppendsVerifiedFooter`

---

## 5. Remaining Limitations

1. **Streaming latency trade-off:** Buffering `delta.content` in `llm.Stream` and `webResearch` until sanitization completes trades token-by-token streaming latency for strict prevention of prefilled/orphan `</think>` leakage. Tool-call rounds and short answers remain fast, while long prose responses emit once sanitized.
2. **Regex-based factual claim verification in `web_research`:** Post-generation claim checking deterministically catches fabricated URLs, ungrounded verbatim quotes, uncorroborated exchange tickers, ownership assertions, dollar funding/revenue claims, and headcount claims, and appends a backend-verified `## Sources Retrieved` footer. Subtle semantic paraphrases (e.g. an unsupported qualitative product claim without numbers, quotes, or URLs) cannot be exhaustively verified without a separate entailment/verification pass.
3. **JSON-LD provenance keys in `Output.Extra`:** On truncated pages where complete Organization JSON-LD was still extracted, `jsonld_truncated` and `jsonld_completeness` are stored inside `Output.Extra` alongside extracted fields because `providers.Output` has no separate `Metadata` field. Downstream workbook cells select requested columns by name, so these keys do not overwrite lead columns, though callers inspecting raw `Output.Extra` will see them on truncated responses.
4. **Pre-existing unrelated failures in `internal/copilot`:** `TestCatalogDriftGuard` and `TestSystemPromptMatchesPython` fail due to pre-existing uncommitted changes in the workspace unrelated to this hardening task and were not modified.

---

## 6. Decisions Requiring Your Approval

1. **Confidence score (`0.65`) and `Output.Extra` truncation keys (`jsonld_truncated`, `jsonld_completeness`):** Confirm whether keeping `0.65` + `Output.Extra` metadata keys on truncated pages with complete Organization JSON-LD (and returning `truncated_incomplete_metadata` when truncated without Organization JSON-LD) matches your desired trust policy, or if you prefer adding a dedicated `Metadata` struct field to `providers.Output` in a later phase.
2. **Legacy `jsonld_firmographics` transcript URL deviation:** `jsonld_firmographics` now preserves meaningful URL paths and query parameters (`https://www.acme.com/contact` instead of stripping to `https://www.acme.com`) to prevent shared-host collisions, reflected via an explicit deviation check in `internal/providers/firmo/transcript_test.go`. Confirm this intentional departure from legacy Python `normalize_website_url` behavior is approved.
3. **Approval to proceed:** Ready for your review of Task 1 + Hardening before proceeding to Discovery Foundation.
