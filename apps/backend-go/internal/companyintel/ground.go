package companyintel

import (
	"strings"
	"unicode"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/aicol"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers/firmo"
)

type fieldKind string

const (
	kindOverview    fieldKind = "company_overview"
	kindBizModel    fieldKind = "business_model"
	kindProduct     fieldKind = "products"
	kindService     fieldKind = "services"
	kindIndustry    fieldKind = "target_industries"
	kindSegment     fieldKind = "customer_segments"
	kindIntegration fieldKind = "integrations_and_partners"
	kindCustomer    fieldKind = "customers_and_partnerships"
	kindCaseStudy   fieldKind = "case_studies"
	kindCompliance  fieldKind = "certifications_and_compliance"
)

// Pure generic web/language/protocol terms that must never be classified as
// third-party product integrations or technology partners.
var neverIntegrationTerms = map[string]bool{
	"html": true, "html5": true, "css": true, "css3": true, "javascript": true, "js": true,
	"typescript": true, "ts": true, "react": true, "reactjs": true, "react.js": true,
	"angular": true, "vue": true, "vuejs": true, "vue.js": true, "svelte": true,
	"next.js": true, "nextjs": true, "nuxt": true, "tailwind": true, "tailwindcss": true,
	"bootstrap": true, "jquery": true, "webpack": true, "vite": true,
	"python": true, "go": true, "golang": true, "java": true, "rust": true, "ruby": true,
	"php": true, "c++": true, "c#": true, "node": true, "nodejs": true, "node.js": true,
	"sql": true, "nosql": true, "graphql": true, "rest": true, "rest api": true,
	"json": true, "xml": true, "yaml": true, "http": true, "https": true,
	"ssl": true, "tls": true, "dns": true, "cdn": true, "tcp": true,
	"linux": true, "windows": true, "macos": true, "ios": true, "android": true,
	"ai": true, "ml": true, "machine learning": true, "deep learning": true,
	"cloud": true, "saas": true, "web": true, "mobile": true, "api": true,
}

// Generic infrastructure platforms that require explicit integration/partner
// wording in the grounded quote before being accepted as IntegrationsAndPartners.
var conditionalInfraTerms = map[string]bool{
	"aws": true, "amazon web services": true, "azure": true, "microsoft azure": true,
	"gcp": true, "google cloud": true, "google cloud platform": true,
	"docker": true, "kubernetes": true, "k8s": true, "terraform": true,
	"postgres": true, "postgresql": true, "mysql": true, "redis": true, "mongodb": true,
	"kafka": true, "elasticsearch": true, "snowflake": true, "databricks": true,
}

var integrationRelationHints = []string{
	"integrat", "connector", "plugin", "plug-in", "marketplace", "partner",
	"sync", "bi-directional", "bidirectional", "webhook", "extension", "add-on",
	"addon", "works with", "connects with", "connect to", "connect with", "native",
}

var awardRejectSignals = []string{
	"award", "g2 leader", "g2 high performer", "g2 best", "forbes", "inc 5000", "inc. 5000",
	"fast 50", "fast 500", "deloitte fast", "best workplace", "best places to work",
	"great place to work", "winner", "nominee", "finalist", "ranked #", "top startup",
	"cool vendor", "magic quadrant", "forrester wave", "capterra", "fortune 500",
	"recognized as", "named a leader", "best software",
}

var complianceRequiredSignals = []string{
	"soc 1", "soc 2", "soc 3", "soc1", "soc2", "soc3",
	"iso 27001", "iso27001", "iso/iec 27001", "iso 27701", "iso 27017", "iso 27018", "iso 9001",
	"hipaa", "gdpr", "ccpa", "cpra", "pci", "pci dss", "pci-dss",
	"fedramp", "hitrust", "csa star", "nist", "fips", "ferpa", "coppa",
	"sox", "tisax", "cyber essentials", "type i", "type ii", "type 1", "type 2",
	"certified", "certification", "compliant", "compliance", "attestation", "audited",
}

var genericAudienceTerms = map[string]bool{
	"everyone": true, "anyone": true, "all users": true, "users": true,
	"general public": true, "public": true, "people": true, "individuals": true,
	"businesses": true, "all businesses": true, "companies": true, "all companies": true,
	"organizations": true, "customers": true, "clients": true, "teams": true,
	"worldwide": true, "global": true, "modern teams": true, "growing businesses": true,
}

var tokenStopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true,
	"by": true, "for": true, "from": true, "has": true, "have": true, "in": true, "into": true,
	"is": true, "it": true, "its": true, "of": true, "on": true, "or": true, "our": true,
	"that": true, "the": true, "their": true, "this": true, "to": true, "we": true, "with": true,
}

// GroundAndPartition deterministically validates every LLM claim against
// crawled URLs (aicol.ValidCitation) and page text (aicol.GroundedQuote),
// merges conservative JSON-LD structured metadata, and strictly partitions
// results into Verified, Unverified, and Supplementary buckets.
func GroundAndPartition(
	bundle CrawlEvidenceBundle,
	raw RawExtraction,
	fetchedAt string,
) (verified IntelligenceFields, unverified IntelligenceFields, supplementary SupplementaryFields) {
	// Track normalized verified keys per category so deduplication favors
	// verified_structured_data > verified_grounded > unverified_inferred.
	verSeen := map[fieldKind]map[string]bool{}
	unverSeen := map[fieldKind]map[string]bool{}
	for _, k := range []fieldKind{
		kindOverview, kindBizModel, kindProduct, kindService, kindIndustry,
		kindSegment, kindIntegration, kindCustomer, kindCaseStudy, kindCompliance,
	} {
		verSeen[k] = map[string]bool{}
		unverSeen[k] = map[string]bool{}
	}

	addVerified := func(k fieldKind, fact SourcedFact) {
		nk := normFactKey(fact.Value)
		if nk == "" || verSeen[k][nk] {
			return
		}
		verSeen[k][nk] = true
		appendField(&verified, k, fact)
	}
	addUnverified := func(k fieldKind, fact SourcedFact) {
		nk := normFactKey(fact.Value)
		if nk == "" || verSeen[k][nk] || unverSeen[k][nk] {
			return
		}
		unverSeen[k][nk] = true
		appendField(&unverified, k, fact)
	}

	// Step 1: Merge deterministic first-party JSON-LD structured facts first
	// (highest precision, never confuses knowsAbout or awards).
	capSeen := map[string]bool{}
	awardSeen := map[string]bool{}
	for _, p := range bundle.Pages {
		u := strings.TrimSpace(p.SourceURL)
		sf, ok := bundle.StructuredFacts[u]
		if !ok {
			continue
		}
		trunc := bundle.PageTruncated[u]
		conf := 0.85
		if trunc {
			conf = 0.65
		}
		for _, prod := range sf.Products {
			addVerified(kindProduct, SourcedFact{
				Value:            prod.Name,
				Details:          prod.Description,
				Category:         firstNonEmpty(prod.Category, prod.RawType),
				SourceURL:        u,
				Quote:            structuredQuote(prod),
				EvidenceType:     EvidenceFirstPartyStructured,
				Confidence:       conf,
				ValidationStatus: StatusVerifiedStructuredData,
				Extractor:        "jsonld",
				FetchedAt:        fetchedAt,
				PageTruncated:    trunc,
			})
		}
		for _, svc := range sf.Services {
			addVerified(kindService, SourcedFact{
				Value:            svc.Name,
				Details:          svc.Description,
				Category:         firstNonEmpty(svc.Category, svc.RawType),
				SourceURL:        u,
				Quote:            structuredQuote(svc),
				EvidenceType:     EvidenceFirstPartyStructured,
				Confidence:       conf,
				ValidationStatus: StatusVerifiedStructuredData,
				Extractor:        "jsonld",
				FetchedAt:        fetchedAt,
				PageTruncated:    trunc,
			})
		}
		// knowsAbout -> Supplementary.Capabilities ONLY (never Products or Integrations).
		for _, capItem := range sf.Capabilities {
			nk := normFactKey(capItem.Name)
			if nk == "" || capSeen[nk] {
				continue
			}
			capSeen[nk] = true
			supplementary.Capabilities = append(supplementary.Capabilities, SourcedFact{
				Value:            capItem.Name,
				Category:         "knowsAbout",
				SourceURL:        u,
				Quote:            capItem.Name,
				EvidenceType:     EvidenceFirstPartyStructured,
				Confidence:       conf,
				ValidationStatus: StatusVerifiedStructuredData,
				Extractor:        "jsonld",
				FetchedAt:        fetchedAt,
				PageTruncated:    trunc,
			})
		}
		// award / awards -> Supplementary.Awards ONLY (never Certifications).
		for _, aw := range sf.Awards {
			nk := normFactKey(aw.Name)
			if nk == "" || awardSeen[nk] {
				continue
			}
			awardSeen[nk] = true
			supplementary.Awards = append(supplementary.Awards, SourcedFact{
				Value:            aw.Name,
				Category:         "award",
				SourceURL:        u,
				Quote:            aw.Name,
				EvidenceType:     EvidenceFirstPartyStructured,
				Confidence:       conf,
				ValidationStatus: StatusVerifiedStructuredData,
				Extractor:        "jsonld",
				FetchedAt:        fetchedAt,
				PageTruncated:    trunc,
			})
		}
	}

	// Step 2: Validate and partition every LLM-returned claim across all
	// categories.
	processCategory := func(k fieldKind, items []RawFact) {
		for _, item := range items {
			fact, ok := groundRawFact(k, item, bundle, fetchedAt)
			if !ok {
				continue
			}
			if fact.IsVerified() {
				addVerified(k, fact)
			} else {
				addUnverified(k, fact)
			}
		}
	}

	processCategory(kindOverview, raw.CompanyOverview)
	processCategory(kindBizModel, raw.BusinessModel)
	processCategory(kindProduct, raw.Products)
	processCategory(kindService, raw.Services)
	processCategory(kindIndustry, raw.TargetIndustries)
	processCategory(kindSegment, raw.CustomerSegments)
	processCategory(kindIntegration, raw.IntegrationsAndPartners)
	processCategory(kindCustomer, raw.CustomersAndPartnerships)
	processCategory(kindCaseStudy, raw.CaseStudies)
	processCategory(kindCompliance, raw.CertificationsAndCompliance)

	return verified, unverified, supplementary
}

func groundRawFact(k fieldKind, item RawFact, bundle CrawlEvidenceBundle, fetchedAt string) (SourcedFact, bool) {
	val := strings.TrimSpace(item.Value)
	if val == "" {
		return SourcedFact{}, false
	}

	// Gate 1: Citation URL MUST be an actually crawled http/https URL.
	sourceURL, validURL := resolveCrawledURL(item.SourceURL, bundle.FetchedURLs)
	if !validURL {
		return SourcedFact{}, false
	}
	pageText := bundle.FetchedText[sourceURL]
	if strings.TrimSpace(pageText) == "" {
		return SourcedFact{}, false
	}
	pageTrunc := bundle.PageTruncated[sourceURL]

	// Gate 2: Domain anti-misclassification guards applied before promotion.
	switch k {
	case kindIntegration:
		if isNeverIntegration(val) {
			return SourcedFact{}, false
		}
	case kindCompliance:
		if isAwardNotCertification(val, item.Quote) {
			return SourcedFact{}, false
		}
	case kindSegment:
		if isGenericAudience(val) {
			return SourcedFact{}, false
		}
	}

	// Gate 3: Verbatim quote verification via aicol.GroundedQuote.
	groundedQuote := aicol.GroundedQuote(strings.TrimSpace(item.Quote), pageText)
	quoteOK := groundedQuote != "" && valueSupportedByText(val, groundedQuote, pageText, k)

	// Conditional infrastructure terms (AWS, Kubernetes, Docker, etc.) require
	// explicit integration/partner phrasing in the grounded quote.
	if k == kindIntegration && isConditionalInfra(val) {
		if !quoteOK || !containsAnyLower(groundedQuote, integrationRelationHints) {
			return SourcedFact{}, false
		}
	}

	// Certifications require an explicit compliance/security standard signal.
	if k == kindCompliance && !hasComplianceSignal(val, groundedQuote) {
		return SourcedFact{}, false
	}

	// Rule B: Grounded first-party page quote -> Verified (unless explicitly
	// marked inferred by the LLM).
	if quoteOK && !item.Inferred {
		conf := 0.80
		if pageTrunc {
			conf = 0.65
		}
		return SourcedFact{
			Value:            val,
			Details:          strings.TrimSpace(item.Details),
			Category:         strings.TrimSpace(item.Category),
			SourceURL:        sourceURL,
			Quote:            groundedQuote,
			EvidenceType:     EvidenceFirstPartyPageQuote,
			Confidence:       conf,
			ValidationStatus: StatusVerifiedGrounded,
			Extractor:        "llm",
			FetchedAt:        fetchedAt,
			PageTruncated:    pageTrunc,
		}, true
	}

	// Rule C & D: Without a passing verbatim grounded quote (or when marked
	// inferred), NEVER promote to Verified. Quarantine in Unverified ONLY if
	// the source page text itself actually supports the claim's core tokens.
	if !pageHasClaimSupport(val, pageText, k) {
		return SourcedFact{}, false
	}
	if k == kindCompliance && !hasComplianceSignal(val, pageText) {
		return SourcedFact{}, false
	}

	conf := 0.40
	if pageTrunc {
		conf = 0.30
	}
	return SourcedFact{
		Value:            val,
		Details:          strings.TrimSpace(item.Details),
		Category:         strings.TrimSpace(item.Category),
		SourceURL:        sourceURL,
		Quote:            groundedQuote, // empty if quote failed grounding
		EvidenceType:     EvidenceAIInference,
		Confidence:       conf,
		ValidationStatus: StatusUnverifiedInferred,
		Extractor:        "llm",
		FetchedAt:        fetchedAt,
		PageTruncated:    pageTrunc,
	}, true
}

func resolveCrawledURL(raw string, fetched map[string]bool) (string, bool) {
	u := strings.TrimSpace(raw)
	if aicol.ValidCitation(u, fetched) {
		return u, true
	}
	if canon, _, ok := leadweb.NormalizePageURL(u); ok && aicol.ValidCitation(canon, fetched) {
		return canon, true
	}
	return "", false
}

func isNeverIntegration(val string) bool {
	return neverIntegrationTerms[strings.ToLower(strings.TrimSpace(val))]
}

func isConditionalInfra(val string) bool {
	return conditionalInfraTerms[strings.ToLower(strings.TrimSpace(val))]
}

func isGenericAudience(val string) bool {
	return genericAudienceTerms[strings.ToLower(strings.TrimSpace(val))]
}

func isAwardNotCertification(val, quote string) bool {
	combined := strings.ToLower(val + " " + quote)
	if containsAnyLower(combined, awardRejectSignals) && !hasComplianceSignal(val, "") {
		return true
	}
	return false
}

func hasComplianceSignal(val, quote string) bool {
	return containsAnyLower(val+" "+quote, complianceRequiredSignals)
}

func containsAnyLower(text string, needles []string) bool {
	low := strings.ToLower(text)
	for _, n := range needles {
		if strings.Contains(low, n) {
			return true
		}
	}
	return false
}

// valueSupportedByText checks that the extracted value actually corresponds to
// the grounded quote (preventing pairing an unrelated real quote with an
// invented entity).
func valueSupportedByText(val, quote, pageText string, k fieldKind) bool {
	valToks := significantTokens(val)
	if len(valToks) == 0 {
		return false
	}
	lowQuote := strings.ToLower(quote)
	lowPage := strings.ToLower(pageText)

	quoteMatches := 0
	pageMatches := 0
	for _, t := range valToks {
		if strings.Contains(lowQuote, t) {
			quoteMatches++
		}
		if strings.Contains(lowPage, t) {
			pageMatches++
		}
	}

	// Sensitive entity categories must appear directly in the cited quote itself.
	switch k {
	case kindIntegration, kindCompliance, kindCustomer, kindProduct, kindService:
		if len(valToks) == 1 {
			return quoteMatches == 1
		}
		return quoteMatches >= max(1, (len(valToks)+1)/2)
	case kindCaseStudy:
		return quoteMatches >= 1 && pageMatches >= max(1, len(valToks)/2)
	default:
		// Overview, business model, industries, segments: allow concise
		// paraphrasing as long as quote shares at least one anchor token and
		// page backs the rest.
		return quoteMatches >= 1 && pageMatches >= max(1, len(valToks)/2)
	}
}

func pageHasClaimSupport(val, pageText string, k fieldKind) bool {
	valToks := significantTokens(val)
	if len(valToks) == 0 {
		return false
	}
	lowPage := strings.ToLower(pageText)
	matches := 0
	for _, t := range valToks {
		if strings.Contains(lowPage, t) {
			matches++
		}
	}
	switch k {
	case kindIntegration, kindCompliance, kindCustomer:
		return matches == len(valToks)
	default:
		return matches >= max(1, (len(valToks)+1)/2)
	}
}

func significantTokens(s string) []string {
	raw := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var out []string
	seen := map[string]bool{}
	for _, t := range raw {
		if len(t) < 2 || tokenStopwords[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func normFactKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}

func structuredQuote(item firmo.StructuredItem) string {
	if item.Description != "" {
		return item.Name + ": " + item.Description
	}
	return item.Name
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func appendField(f *IntelligenceFields, k fieldKind, fact SourcedFact) {
	switch k {
	case kindOverview:
		f.CompanyOverview = append(f.CompanyOverview, fact)
	case kindBizModel:
		f.BusinessModel = append(f.BusinessModel, fact)
	case kindProduct:
		f.Products = append(f.Products, fact)
	case kindService:
		f.Services = append(f.Services, fact)
	case kindIndustry:
		f.TargetIndustries = append(f.TargetIndustries, fact)
	case kindSegment:
		f.CustomerSegments = append(f.CustomerSegments, fact)
	case kindIntegration:
		f.IntegrationsAndPartners = append(f.IntegrationsAndPartners, fact)
	case kindCustomer:
		f.CustomersAndPartnerships = append(f.CustomersAndPartnerships, fact)
	case kindCaseStudy:
		f.CaseStudies = append(f.CaseStudies, fact)
	case kindCompliance:
		f.CertificationsAndCompliance = append(f.CertificationsAndCompliance, fact)
	}
}
