package companyintel

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/aicol"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers/firmo"
)

// JSONExtractor is the minimal LLM interface satisfied by *llm.Client.
type JSONExtractor interface {
	ExtractJSON(ctx context.Context, prompt, system string, maxTokens int) (map[string]any, error)
}

// RawFact is an unverified claim emitted by the LLM before deterministic
// citation and quotation grounding.
type RawFact struct {
	Value     string
	Details   string
	Category  string
	SourceURL string
	Quote     string
	Inferred  bool
}

// RawExtraction holds ungrounded LLM output across all eight intelligence
// categories.
type RawExtraction struct {
	CompanyOverview             []RawFact
	BusinessModel               []RawFact
	Products                    []RawFact
	Services                    []RawFact
	TargetIndustries            []RawFact
	CustomerSegments            []RawFact
	IntegrationsAndPartners     []RawFact
	CustomersAndPartnerships    []RawFact
	CaseStudies                 []RawFact
	CertificationsAndCompliance []RawFact
}

// CrawlEvidenceBundle packages prioritized crawled pages, their cleaned text
// lookup maps for citation/quote verification, conservative JSON-LD facts, and
// a bounded prompt-injection-guarded LLM prompt payload.
type CrawlEvidenceBundle struct {
	Pages           []leadweb.CrawledPage
	FetchedURLs     map[string]bool
	FetchedText     map[string]string
	PageTruncated   map[string]bool
	StructuredFacts map[string]firmo.StructuredFacts
	IncludedPages   []string
	TruncatedPages  []string
	PromptText      string
	BundleTruncated bool
}

func categoryExtractionWeight(cat leadweb.PageCategory) int {
	switch cat {
	case leadweb.CatHomepage:
		return 100
	case leadweb.CatOfferings:
		return 95
	case leadweb.CatAbout:
		return 90
	case leadweb.CatCustomers:
		return 85
	case leadweb.CatTechAndTrust:
		return 80
	case leadweb.CatCareersContact:
		return 65
	default:
		return 40
	}
}

// BuildCrawlEvidenceBundle prioritizes multi-page crawl outputs, extracts
// conservative JSON-LD structured metadata per page, and constructs a bounded,
// prompt-injection-fenced LLM context preserving exact [SOURCE_URL: ...] links.
func BuildCrawlEvidenceBundle(crawl leadweb.CrawlResult, maxChars int) CrawlEvidenceBundle {
	if maxChars <= 0 {
		maxChars = DefaultMaxBundleChars
	}
	bundle := CrawlEvidenceBundle{
		FetchedURLs:     make(map[string]bool, len(crawl.Pages)),
		FetchedText:     make(map[string]string, len(crawl.Pages)),
		PageTruncated:   make(map[string]bool, len(crawl.Pages)),
		StructuredFacts: make(map[string]firmo.StructuredFacts, len(crawl.Pages)),
	}
	if len(crawl.Pages) == 0 {
		return bundle
	}

	pages := make([]leadweb.CrawledPage, len(crawl.Pages))
	copy(pages, crawl.Pages)
	sort.SliceStable(pages, func(i, j int) bool {
		wi, wj := categoryExtractionWeight(pages[i].Category), categoryExtractionWeight(pages[j].Category)
		if wi != wj {
			return wi > wj
		}
		if pages[i].Priority != pages[j].Priority {
			return pages[i].Priority > pages[j].Priority
		}
		if pages[i].Depth != pages[j].Depth {
			return pages[i].Depth < pages[j].Depth
		}
		return pages[i].SourceURL < pages[j].SourceURL
	})
	bundle.Pages = pages

	// Populate exact verification maps and conservative JSON-LD extraction for
	// every crawled page.
	for _, p := range pages {
		u := strings.TrimSpace(p.SourceURL)
		if u == "" {
			continue
		}
		bundle.FetchedURLs[u] = true
		pageText := buildGroundingCorpus(p)
		bundle.FetchedText[u] = pageText

		sf := firmo.ExtractStructuredFacts(p.RawHTML, u)
		bundle.StructuredFacts[u] = sf

		trunc := p.RawTruncated || p.Cleaned.Truncated || sf.Truncated
		bundle.PageTruncated[u] = trunc
		if trunc {
			bundle.TruncatedPages = append(bundle.TruncatedPages, u)
		}
	}

	// Allocate per-page character budgets proportionally so multi-page evidence
	// across categories is represented instead of letting one huge page crowd
	// out products, customers, integrations, or security pages.
	guard := aicol.Guard{On: true}
	var promptBuilder strings.Builder
	remaining := maxChars

	// Overhead per page for header/fence wrapper (~220 runes).
	const fenceOverhead = 220
	perPageBase := max((maxChars/max(len(pages), 1))-fenceOverhead, 600)
	if perPageBase > 3200 {
		perPageBase = 3200
	}

	for i, p := range pages {
		u := strings.TrimSpace(p.SourceURL)
		if u == "" {
			continue
		}
		if remaining <= fenceOverhead+120 {
			bundle.BundleTruncated = true
			break
		}
		pagesLeft := len(pages) - i
		budget := perPageBase
		if dynamic := (remaining / pagesLeft) - fenceOverhead; dynamic > budget {
			budget = min(dynamic, 3600)
		}
		if budget > remaining-fenceOverhead {
			budget = remaining - fenceOverhead
		}
		if budget < 150 {
			bundle.BundleTruncated = true
			break
		}

		body, cut := formatPageForPrompt(p, budget, bundle.PageTruncated[u])
		if cut {
			bundle.BundleTruncated = true
		}
		fenced := guard.Untrusted(body, u)
		block := fmt.Sprintf("[SOURCE_URL: %s]\n%s\n\n", u, fenced)
		blockRunes := utf8.RuneCountInString(block)
		if blockRunes > remaining && promptBuilder.Len() > 0 {
			bundle.BundleTruncated = true
			break
		}
		promptBuilder.WriteString(block)
		remaining -= blockRunes
		bundle.IncludedPages = append(bundle.IncludedPages, u)
	}

	bundle.PromptText = strings.TrimSpace(promptBuilder.String())
	return bundle
}

// buildGroundingCorpus combines page title, meta description, headings, and
// cleaned text so verbatim quotes drawn from any visible element on the page
// verify deterministically via aicol.GroundedQuote.
func buildGroundingCorpus(p leadweb.CrawledPage) string {
	var parts []string
	if t := strings.TrimSpace(p.Cleaned.Title); t != "" {
		parts = append(parts, t)
	}
	if d := strings.TrimSpace(p.Cleaned.MetaDesc); d != "" {
		parts = append(parts, d)
	}
	for _, h := range p.Cleaned.Headings {
		if ht := strings.TrimSpace(h.Text); ht != "" {
			parts = append(parts, ht)
		}
	}
	if ct := strings.TrimSpace(p.Cleaned.CleanText); ct != "" {
		parts = append(parts, ct)
	}
	return strings.Join(parts, "\n")
}

func formatPageForPrompt(p leadweb.CrawledPage, maxRunes int, pageTruncated bool) (string, bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "Category: %s | Depth: %d\n", p.Category, p.Depth)
	if pageTruncated {
		b.WriteString("Note: Source page content was truncated; do not assume omitted sections exist.\n")
	}
	if t := strings.TrimSpace(p.Cleaned.Title); t != "" {
		fmt.Fprintf(&b, "Title: %s\n", t)
	}
	if d := strings.TrimSpace(p.Cleaned.MetaDesc); d != "" {
		fmt.Fprintf(&b, "Meta Description: %s\n", d)
	}
	if len(p.Cleaned.Headings) > 0 {
		b.WriteString("Headings: ")
		limit := min(len(p.Cleaned.Headings), 12)
		hs := make([]string, 0, limit)
		for _, h := range p.Cleaned.Headings[:limit] {
			if ht := strings.TrimSpace(h.Text); ht != "" {
				hs = append(hs, ht)
			}
		}
		b.WriteString(strings.Join(hs, " | "))
		b.WriteByte('\n')
	}
	if ct := strings.TrimSpace(p.Cleaned.CleanText); ct != "" {
		b.WriteString("Content:\n")
		b.WriteString(ct)
	}
	full := b.String()
	if utf8.RuneCountInString(full) <= maxRunes {
		return full, false
	}
	return truncRunes(full, maxRunes), true
}

func truncRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return strings.TrimSpace(s[:i])
		}
		n++
	}
	return s
}

const extractionSystemPrompt = `You are a strict evidence-grounded B2B company intelligence extractor.
Extract structured facts ONLY from the provided crawled company website pages.

STRICT RULES:
1. Return a single JSON object with these exact keys (each an array of objects, empty [] when no evidence exists):
   - "company_overview"
   - "business_model"
   - "products"
   - "services"
   - "target_industries"
   - "customer_segments"
   - "integrations_and_partners"
   - "customers_and_partnerships"
   - "case_studies"
   - "certifications_and_compliance"
2. Each object MUST have:
   - "value": concise extracted name or claim (string)
   - "details": optional brief description/outcome supported by the page (string)
   - "category": optional subtype (e.g., "product", "solution", "integration", "technology_partner", "customer", "strategic_partner", "compliance")
   - "source_url": exact URL copied verbatim from a [SOURCE_URL: ...] header above
   - "quote": exact verbatim short quote (10-240 chars) copied directly from that same page supporting the claim
   - "inferred": boolean — set true if the claim is a synthesis/inference not stated verbatim on the page
3. NEVER invent missing information. Leave any unsupported category as [].
4. NEVER list generic programming languages, web frameworks, or general infrastructure (e.g., React, HTML, CSS, Python, Go, JavaScript, REST, JSON) under "integrations_and_partners". Only include explicit third-party integrations, connectors, apps, or technology partners.
5. NEVER list awards, rankings, or press accolades (e.g., G2 Leader, Inc 5000, Forbes, Best Workplace) under "certifications_and_compliance". Only include security standards, audits, or regulatory compliance (e.g., SOC 2, ISO 27001, HIPAA, GDPR, PCI DSS, FedRAMP).
6. NEVER emit vague audiences ("everyone", "businesses", "all users") as "customer_segments".
7. Respect truncation notices: never guess content that was truncated.`

// ExtractWithLLM runs one bounded LLM JSON extraction call over the fenced
// CrawlEvidenceBundle. Returns parsed RawExtraction and an error if the LLM
// call failed or returned invalid/empty JSON.
// businessContext is optional seller/business profile text for fit-aware extraction.
func ExtractWithLLM(ctx context.Context, extractor JSONExtractor, companyName string, bundle CrawlEvidenceBundle, maxTokens int, businessContext ...string) (RawExtraction, error) {
	if extractor == nil {
		return RawExtraction{}, errors.New("llm extractor not configured")
	}
	if strings.TrimSpace(bundle.PromptText) == "" {
		return RawExtraction{}, errors.New("empty evidence bundle")
	}
	if maxTokens <= 0 {
		maxTokens = DefaultLLMMaxTokens
	}

	system := extractionSystemPrompt + "\n\n" + aicol.UntrustedNotice
	target := strings.TrimSpace(companyName)
	if target == "" {
		target = "the target company"
	}
	biz := ""
	if len(businessContext) > 0 {
		biz = strings.TrimSpace(businessContext[0])
	}
	bizBlock := ""
	if biz != "" {
		bizBlock = "Our business context (for relevance only — do NOT invent facts about the target):\n" + biz + "\n\n"
	}
	prompt := fmt.Sprintf(
		"%sExtract structured, evidence-grounded company intelligence for %s from the following %d crawled website pages.\n"+
			"Copy every source_url exactly from [SOURCE_URL: ...] and copy every quote verbatim from that page.\n\n%s",
		bizBlock, target, len(bundle.IncludedPages), bundle.PromptText,
	)

	rawMap, err := extractor.ExtractJSON(ctx, prompt, system, maxTokens)
	if err != nil {
		return RawExtraction{}, err
	}
	if rawMap == nil {
		return RawExtraction{}, errors.New("llm returned invalid or empty json")
	}
	return parseRawExtraction(rawMap), nil
}

func parseRawExtraction(m map[string]any) RawExtraction {
	return RawExtraction{
		CompanyOverview:             parseRawFactList(m["company_overview"]),
		BusinessModel:               parseRawFactList(m["business_model"]),
		Products:                    parseRawFactList(m["products"]),
		Services:                    parseRawFactList(m["services"]),
		TargetIndustries:            parseRawFactList(m["target_industries"]),
		CustomerSegments:            parseRawFactList(m["customer_segments"]),
		IntegrationsAndPartners:     parseRawFactList(m["integrations_and_partners"]),
		CustomersAndPartnerships:    parseRawFactList(m["customers_and_partnerships"]),
		CaseStudies:                 parseRawFactList(m["case_studies"]),
		CertificationsAndCompliance: parseRawFactList(m["certifications_and_compliance"]),
	}
}

func parseRawFactList(v any) []RawFact {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]RawFact, 0, len(list))
	for _, elem := range list {
		obj, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		val := strField(obj, "value", "name", "claim", "title")
		if val == "" {
			continue
		}
		rf := RawFact{
			Value:     val,
			Details:   strField(obj, "details", "description", "summary", "outcome"),
			Category:  strField(obj, "category", "type"),
			SourceURL: strField(obj, "source_url", "url"),
			Quote:     strField(obj, "quote", "supporting_text", "evidence", "quoted_text"),
			Inferred:  boolField(obj, "inferred"),
		}
		out = append(out, rf)
	}
	return out
}

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		low := strings.ToLower(strings.TrimSpace(t))
		return low == "true" || low == "1" || low == "yes"
	}
	return false
}
