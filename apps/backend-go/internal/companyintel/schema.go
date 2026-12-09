package companyintel

import (
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

const (
	// SchemaVersion versions both enrichment_cache field_name and payload
	// compatibility. Bumping SchemaVersion cleanly invalidates older cached
	// intelligence entries without requiring manual cache purges.
	SchemaVersion = 1

	// CacheFieldName is the versioned enrichment_cache.field_name key.
	CacheFieldName = "company_intelligence:v1"

	// DefaultCacheTTL is the freshness window for completed company intelligence
	// results in workspace-scoped enrichment_cache.
	DefaultCacheTTL = 7 * 24 * time.Hour

	// RecordAcceptSource identifies canonical writes to company_entities via
	// opengtm_record_accept (lower priority than manual user edits).
	RecordAcceptSource = "provider:company_intelligence"

	// DefaultMaxBundleChars bounds total cleaned text sent to the LLM across
	// all prioritized pages.
	DefaultMaxBundleChars = 18_000

	// DefaultLLMMaxTokens bounds the single synthesis LLM completion.
	DefaultLLMMaxTokens = 4096
)

// ValidationStatus classifies the verification state of an extracted claim.
type ValidationStatus string

const (
	// StatusVerifiedStructuredData marks first-party structured JSON-LD
	// metadata verified directly on a crawled page.
	StatusVerifiedStructuredData ValidationStatus = "verified_structured_data"

	// StatusVerifiedGrounded marks a first-party claim backed by an exact
	// verbatim quote (aicol.GroundedQuote) on a crawled URL (aicol.ValidCitation).
	StatusVerifiedGrounded ValidationStatus = "verified_grounded"

	// StatusUnverifiedInferred marks an AI-inferred or weakly supported claim
	// quarantined in Result.Unverified and NEVER promoted to canonical storage.
	StatusUnverifiedInferred ValidationStatus = "unverified_inferred"

	// StatusIndependentlyVerified is reserved exclusively for third-party
	// external registries; first-party website claims never use this status.
	StatusIndependentlyVerified ValidationStatus = "independently_verified"
)

// EvidenceType identifies the provenance class of a claim, keeping first-party
// website statements strictly separate from AI inference and third-party
// verification.
type EvidenceType string

const (
	EvidenceFirstPartyStructured EvidenceType = "first_party_structured_metadata"
	EvidenceFirstPartyPageQuote  EvidenceType = "first_party_page_text_citation"
	EvidenceAIInference          EvidenceType = "ai_inference"
	EvidenceExternalRegistry     EvidenceType = "external_verified_source"
)

// SourcedFact is a single evidence-backed claim extracted from a crawled page.
type SourcedFact struct {
	Value            string           `json:"value"`
	Details          string           `json:"details,omitempty"`
	Category         string           `json:"category,omitempty"`
	SourceURL        string           `json:"source_url"`
	Quote            string           `json:"quote,omitempty"`
	EvidenceType     EvidenceType     `json:"evidence_type"`
	Confidence       float64          `json:"confidence"`
	ValidationStatus ValidationStatus `json:"validation_status"`
	Extractor        string           `json:"extractor"` // "jsonld" or "llm"
	FetchedAt        string           `json:"fetched_at,omitempty"`
	PageTruncated    bool             `json:"page_truncated,omitempty"`
}

// IsVerified reports whether the fact passed deterministic first-party or
// independent grounding and is eligible for canonical company storage.
func (f SourcedFact) IsVerified() bool {
	return f.ValidationStatus == StatusVerifiedGrounded ||
		f.ValidationStatus == StatusVerifiedStructuredData ||
		f.ValidationStatus == StatusIndependentlyVerified
}

// IntelligenceFields groups all eight V3 structured company intelligence
// categories. Missing categories remain empty rather than invented.
type IntelligenceFields struct {
	CompanyOverview             []SourcedFact `json:"company_overview"`
	BusinessModel               []SourcedFact `json:"business_model"`
	Products                    []SourcedFact `json:"products"`
	Services                    []SourcedFact `json:"services"`
	TargetIndustries            []SourcedFact `json:"target_industries"`
	CustomerSegments            []SourcedFact `json:"customer_segments"`
	IntegrationsAndPartners     []SourcedFact `json:"integrations_and_partners"`
	CustomersAndPartnerships    []SourcedFact `json:"customers_and_partnerships"`
	CaseStudies                 []SourcedFact `json:"case_studies"`
	CertificationsAndCompliance []SourcedFact `json:"certifications_and_compliance"`
}

// Counts returns per-category item counts for compact provenance metadata.
func (f IntelligenceFields) Counts() map[string]int {
	counts := map[string]int{}
	add := func(k string, n int) {
		if n > 0 {
			counts[k] = n
		}
	}
	add("company_overview", len(f.CompanyOverview))
	add("business_model", len(f.BusinessModel))
	add("products", len(f.Products))
	add("services", len(f.Services))
	add("target_industries", len(f.TargetIndustries))
	add("customer_segments", len(f.CustomerSegments))
	add("integrations_and_partners", len(f.IntegrationsAndPartners))
	add("customers_and_partnerships", len(f.CustomersAndPartnerships))
	add("case_studies", len(f.CaseStudies))
	add("certifications_and_compliance", len(f.CertificationsAndCompliance))
	return counts
}

// TotalCount returns the total number of facts across all categories.
func (f IntelligenceFields) TotalCount() int {
	return len(f.CompanyOverview) +
		len(f.BusinessModel) +
		len(f.Products) +
		len(f.Services) +
		len(f.TargetIndustries) +
		len(f.CustomerSegments) +
		len(f.IntegrationsAndPartners) +
		len(f.CustomersAndPartnerships) +
		len(f.CaseStudies) +
		len(f.CertificationsAndCompliance)
}

// SupplementaryFields holds conservative structured metadata that must never be
// conflated with primary categories (knowsAbout -> Capabilities, award -> Awards).
type SupplementaryFields struct {
	Capabilities []SourcedFact `json:"capabilities,omitempty"`
	Awards       []SourcedFact `json:"awards,omitempty"`
}

// DiscoveryMeta captures crawl, robots, sitemap, and truncation transparency.
type DiscoveryMeta struct {
	SeedURL           string                           `json:"seed_url"`
	FinalSeedURL      string                           `json:"final_seed_url,omitempty"`
	RobotsOutcome     leadweb.RobotsOutcome            `json:"robots_outcome,omitempty"`
	RobotsOrigins     map[string]leadweb.RobotsOutcome `json:"robots_origins,omitempty"`
	SitemapURLsFound  int                              `json:"sitemap_urls_found"`
	SitemapTruncated  bool                             `json:"sitemap_truncated,omitempty"`
	PagesAnalyzed     []string                         `json:"pages_analyzed"`
	TruncatedPages    []string                         `json:"truncated_pages,omitempty"`
	CrawlTruncated    bool                             `json:"crawl_truncated,omitempty"`
	BundleTruncated   bool                             `json:"bundle_truncated,omitempty"`
	TruncationReasons []string                         `json:"truncation_reasons,omitempty"`
}

// CompanyIntelligenceResult is the full intelligence artifact stored in
// workspace-scoped enrichment_cache.
type CompanyIntelligenceResult struct {
	SchemaVersion   int                 `json:"schema_version"`
	WorkspaceID     string              `json:"workspace_id,omitempty"`
	Website         string              `json:"website"`
	CompanyName     string              `json:"company_name,omitempty"`
	CompanyEntityID string              `json:"company_entity_id,omitempty"`
	Status          string              `json:"status"` // complete, partial_truncated, robots_blocked, no_pages, llm_error_structured_only
	Cached          bool                `json:"cached"`
	ExtractedAt     string              `json:"extracted_at"`
	Discovery       DiscoveryMeta       `json:"discovery"`
	Verified        IntelligenceFields  `json:"verified"`
	Unverified      IntelligenceFields  `json:"unverified"`
	Supplementary   SupplementaryFields `json:"supplementary"`
	Errors          []string            `json:"errors,omitempty"`
}

// ProvenanceSummary is the compact (< 1 KiB) status object merged into
// leads.field_provenance["company_intelligence"]. It never duplicates claim
// arrays, quotes, or unverified text.
type ProvenanceSummary struct {
	Status          string         `json:"status"`
	SchemaVersion   int            `json:"schema_version"`
	CacheKey        string         `json:"cache_key,omitempty"`
	EntityID        string         `json:"entity_id,omitempty"`
	ExtractedAt     string         `json:"extracted_at"`
	PagesAnalyzed   int            `json:"pages_analyzed"`
	CrawlTruncated  bool           `json:"crawl_truncated,omitempty"`
	RobotsOutcome   string         `json:"robots_outcome,omitempty"`
	VerifiedCounts  map[string]int `json:"verified_counts,omitempty"`
	UnverifiedCount int            `json:"unverified_count"`
}
