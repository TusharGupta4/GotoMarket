// Package wsprofiles persists versioned Business and Target profiles per workspace.
// Approved profiles are immutable; edits create drafts and approvals mint new versions.
package wsprofiles

import (
	"encoding/json"
	"time"
)

// Profile kinds matching the blueprint CHECK constraint.
const (
	KindBusiness         = "business"
	KindCustomerICP      = "customer_icp"
	KindInvestorTarget   = "investor_target"
	KindCompetitorTarget = "competitor_target"
	KindPartnerTarget    = "partner_target"
)

// Profile lifecycle statuses.
const (
	StatusDraft    = "draft"
	StatusApproved = "approved"
	StatusArchived = "archived"
)

// Provenance source values for Business Profile fields and product facts.
const (
	ProvenanceUserEntered      = "user_entered"
	ProvenanceAIInferred       = "ai_inferred"
	ProvenanceMerged           = "merged"
	ProvenanceDocExtracted     = "doc_extracted"
	ProvenanceWebsiteExtracted = "website_extracted"
)

// FieldProvenance tags a top-level data field as user-entered or AI-inferred.
type FieldProvenance struct {
	Source string `json:"source"` // user_entered | ai_inferred | merged | doc_extracted | website_extracted
}

// FactProvenance records page/section/doc grounding for a structured product fact.
type FactProvenance struct {
	Source    string `json:"source"` // user_entered | ai_inferred | website_extracted | doc_extracted | merged
	DocID     string `json:"doc_id,omitempty"`
	Filename  string `json:"filename,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
	Page      *int   `json:"page,omitempty"`
	Section   string `json:"section,omitempty"`
	Quote     string `json:"quote,omitempty"`
}

// Fact is one grounded capability / problem / use-case / workflow / persona item.
type Fact struct {
	Text       string         `json:"text"`
	Provenance FactProvenance `json:"provenance,omitempty"`
}

// DocRef links a product/module to an uploaded business document.
type DocRef struct {
	DocID    string `json:"doc_id"`
	Filename string `json:"filename,omitempty"`
}

// Module is an optional product module under a Product.
type Module struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Capabilities   []Fact   `json:"capabilities,omitempty"`
	ProblemsSolved []Fact   `json:"problems_solved,omitempty"`
	UseCases       []Fact   `json:"use_cases,omitempty"`
	Workflows      []Fact   `json:"workflows,omitempty"`
	Personas       []Fact   `json:"personas,omitempty"`
	Keywords       []string `json:"keywords,omitempty"`
	Docs           []DocRef `json:"docs,omitempty"`
}

// Product is a structured product under the Business Profile.
type Product struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Capabilities   []Fact   `json:"capabilities,omitempty"`
	ProblemsSolved []Fact   `json:"problems_solved,omitempty"`
	UseCases       []Fact   `json:"use_cases,omitempty"`
	Workflows      []Fact   `json:"workflows,omitempty"`
	Personas       []Fact   `json:"personas,omitempty"`
	Keywords       []string `json:"keywords,omitempty"`
	Modules        []Module `json:"modules,omitempty"`
	Docs           []DocRef `json:"docs,omitempty"`
}

// BusinessData is the structured Business & Product Profile payload.
type BusinessData struct {
	CompanyName       string                     `json:"company_name,omitempty"`
	Website           string                     `json:"website,omitempty"`
	OneLiner          string                     `json:"one_liner,omitempty"`
	ProductSummary    string                     `json:"product_summary,omitempty"`
	ValueProposition  string                     `json:"value_proposition,omitempty"`
	Industries        []string                   `json:"industries,omitempty"`
	Geography         []string                   `json:"geography,omitempty"`
	PricingModel      string                     `json:"pricing_model,omitempty"`
	IdealCustomerNote string                     `json:"ideal_customer_note,omitempty"`
	FundraisingNote   string                     `json:"fundraising_note,omitempty"`
	Products          []Product                  `json:"products,omitempty"`
	FieldProvenance   map[string]FieldProvenance `json:"field_provenance,omitempty"`
}

// TargetData is the shared shape for customer/investor/competitor/partner target profiles.
type TargetData struct {
	Mode                  string                     `json:"mode,omitempty"` // user_defined | ai_recommended
	HardRequirements      map[string]any             `json:"hard_requirements,omitempty"`
	SoftPreferences       map[string]any             `json:"soft_preferences,omitempty"`
	Exclusions            map[string]any             `json:"exclusions,omitempty"`
	InvestmentStage       []string                   `json:"investment_stage,omitempty"`
	Sectors               []string                   `json:"sectors,omitempty"`
	TargetSegments        []string                   `json:"target_segments,omitempty"`
	ProblemHypotheses     []string                   `json:"problem_hypotheses,omitempty"`
	ChequeSize            string                     `json:"cheque_size,omitempty"`
	RecencyWindow         string                     `json:"recency_window,omitempty"`
	Keywords              []string                   `json:"keywords,omitempty"`
	DecisionMakers        []string                   `json:"decision_makers,omitempty"`
	Notes                 string                     `json:"notes,omitempty"`
	AIRationale           string                     `json:"ai_rationale,omitempty"`
	InferredAssumptions   []string                   `json:"inferred_assumptions,omitempty"`
	ParentProductVersions map[string]int             `json:"parent_product_versions,omitempty"`
	FieldProvenance       map[string]FieldProvenance `json:"field_provenance,omitempty"`
	// EntityMode is the intended buyer organization kind for Customer discovery
	// (e.g. educational_institution | generic_company). Optional; inferred when empty.
	// Never confuse with the seller's industry or product category.
	EntityMode string `json:"entity_mode,omitempty"`
}

// Profile is one versioned workspace_profiles row.
type Profile struct {
	ID                    string          `json:"id"`
	WorkspaceID           string          `json:"workspace_id"`
	Kind                  string          `json:"kind"`
	Name                  string          `json:"name"`
	Version               int             `json:"version"`
	Status                string          `json:"status"`
	StaleContext          bool            `json:"stale_context"`
	ScopeKey              string          `json:"scope_key"`
	ProductID             string          `json:"product_id,omitempty"`
	ModuleID              string          `json:"module_id,omitempty"`
	ParentBusinessVersion *int            `json:"parent_business_version,omitempty"`
	Data                  json.RawMessage `json:"data"`
	ApprovedAt            *time.Time      `json:"approved_at,omitempty"`
	CreatedAt             time.Time       `json:"created_at"`
	UpdatedAt             time.Time       `json:"updated_at"`
}

// SuggestRequest is the AI suggestion input for a Business Profile.
type SuggestRequest struct {
	Website          string                     `json:"website"`
	ProductSummary   string                     `json:"product_summary"`
	CompanyName      string                     `json:"company_name,omitempty"`
	ValueProposition string                     `json:"value_proposition,omitempty"`
	Industries       []string                   `json:"industries,omitempty"`
	Geography        []string                   `json:"geography,omitempty"`
	FieldProvenance  map[string]FieldProvenance `json:"field_provenance,omitempty"`
	ExistingDraftID  string                     `json:"existing_draft_id,omitempty"`
}

// UpsertDraftRequest creates or updates the single draft for a kind+scope.
type UpsertDraftRequest struct {
	Kind                  string          `json:"kind"`
	Name                  string          `json:"name"`
	Data                  json.RawMessage `json:"data"`
	ScopeKey              string          `json:"scope_key,omitempty"`
	ProductID             string          `json:"product_id,omitempty"`
	ModuleID              string          `json:"module_id,omitempty"`
	ParentBusinessVersion *int            `json:"parent_business_version,omitempty"`
}

// RecommendTargetRequest asks the AI for a draft Target Strategy (never auto-approved).
type RecommendTargetRequest struct {
	Kind      string `json:"kind"`
	ProductID string `json:"product_id,omitempty"`
	ModuleID  string `json:"module_id,omitempty"`
}

// ValidKind reports whether k is a supported profile kind.
func ValidKind(k string) bool {
	switch k {
	case KindBusiness, KindCustomerICP, KindInvestorTarget, KindCompetitorTarget, KindPartnerTarget:
		return true
	}
	return false
}

// IsTargetKind reports whether k is a target profile (not business).
func IsTargetKind(k string) bool {
	switch k {
	case KindCustomerICP, KindInvestorTarget, KindCompetitorTarget, KindPartnerTarget:
		return true
	}
	return false
}

// DecodeBusiness unmarshals profile data as BusinessData.
func DecodeBusiness(raw json.RawMessage) (BusinessData, error) {
	var d BusinessData
	if len(raw) == 0 || string(raw) == "null" {
		return d, nil
	}
	err := json.Unmarshal(raw, &d)
	return d, err
}

// DecodeTarget unmarshals profile data as TargetData.
func DecodeTarget(raw json.RawMessage) (TargetData, error) {
	var d TargetData
	if len(raw) == 0 || string(raw) == "null" {
		return d, nil
	}
	err := json.Unmarshal(raw, &d)
	return d, err
}

// ICPBlock renders a markdown ICP block for copilot/campaign prompts.
func (d BusinessData) ICPBlock() string {
	var b string
	vp := d.ValueProposition
	if vp == "" {
		vp = d.OneLiner
	}
	if vp == "" {
		vp = d.ProductSummary
	}
	if vp != "" {
		b += "**Value Proposition:** " + vp + "\n"
	}
	if d.CompanyName != "" {
		b += "**Company:** " + d.CompanyName + "\n"
	}
	if d.Website != "" {
		b += "**Website:** " + d.Website + "\n"
	}
	if len(d.Industries) > 0 {
		b += "**Target Industries:** " + joinComma(d.Industries) + "\n"
	}
	if len(d.Geography) > 0 {
		b += "**Geography:** " + joinComma(d.Geography) + "\n"
	}
	if d.IdealCustomerNote != "" {
		b += "**Ideal Customer:** " + d.IdealCustomerNote + "\n"
	}
	if d.FundraisingNote != "" {
		b += "**Fundraising:** " + d.FundraisingNote + "\n"
	}
	if len(d.Products) > 0 {
		b += "**Products:** "
		for i, p := range d.Products {
			if i > 0 {
				b += "; "
			}
			b += p.Name
			if len(p.Modules) > 0 {
				b += " ("
				for j, m := range p.Modules {
					if j > 0 {
						b += ", "
					}
					b += m.Name
				}
				b += ")"
			}
		}
		b += "\n"
	}
	return trimTrailingNL(b)
}

func joinComma(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

func trimTrailingNL(s string) string {
	for len(s) > 0 && s[len(s)-1] == '\n' {
		s = s[:len(s)-1]
	}
	return s
}
