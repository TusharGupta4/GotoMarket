// Package searchprofile defines the general-purpose configurable search profile
// model, preset library, dynamic idea/prompt analyzer, and entity/website/contact
// qualification engine used across discovery, enrichment, validation, and scoring.
package searchprofile

import (
	"encoding/json"
	"strings"
)

const (
	ObjectiveCustomers = "customers"
	ObjectiveInvestors = "investors"
	ObjectivePartners  = "partners"
	ObjectiveBoth      = "both"
	ObjectiveMultiple  = "multiple"

	TargetRoleCustomer = "customer"
	TargetRoleInvestor = "investor"
	TargetRolePartner  = "partner"

	EntityGenericCompany         = "generic_company"
	EntityEducationalInstitution = "educational_institution"
	EntityInvestor               = "investor"
	EntityPartner                = "partner"
)

// SearchProfile configures target entities, ICP/thesis criteria, decision makers,
// geography, investment stage, source preferences, exclusions, and scoring.
type SearchProfile struct {
	ProfileID           string            `json:"profile_id,omitempty"`
	Name                string            `json:"name,omitempty"`
	Objective           string            `json:"objective,omitempty"` // customers | investors | partners | both | multiple
	BusinessIdea        string            `json:"business_idea,omitempty"`
	ValueProposition    string            `json:"value_proposition,omitempty"`
	TargetTypes         []string          `json:"target_types,omitempty"`       // e.g. ["customers","investors"] or ["vc_fund"]
	TargetEntityKind    string            `json:"target_entity_kind,omitempty"` // company | educational_institution | investor | partner
	TargetIndustries    []string          `json:"target_industries,omitempty"`
	ICPCriteria         ICPCriteria       `json:"icp_criteria,omitempty"`
	DecisionMakerTitles []string          `json:"decision_maker_titles,omitempty"`
	Geography           GeographyConfig   `json:"geography,omitempty"`
	InvestmentStage     []string          `json:"investment_stage,omitempty"`
	RequiredFields      []string          `json:"required_fields,omitempty"`
	SourcePreferences   SourcePreferences `json:"source_preferences,omitempty"`
	ExclusionRules      ExclusionRules    `json:"exclusion_rules,omitempty"`
	HardRequirements    HardRequirements  `json:"hard_requirements,omitempty"`
	Scoring             ScoringConfig     `json:"scoring,omitempty"`

	// Derived runtime fields (populated by Resolve/AnalyzePrompt).
	ConciseQuery    string           `json:"concise_query,omitempty"`
	SubProfiles     []*SearchProfile `json:"sub_profiles,omitempty"`
	RawPrompt       string           `json:"raw_prompt,omitempty"`
	IsLegacyDefault bool             `json:"is_legacy_default,omitempty"`

	// Discovery context (Phase 3): product/module scope + autonomous vs exploratory.
	ProductID     string `json:"product_id,omitempty"`
	ModuleID      string `json:"module_id,omitempty"`
	DiscoveryMode string `json:"discovery_mode,omitempty"` // autonomous | exploratory
}

// ICPCriteria captures positive ideal customer / investor thesis qualification criteria.
type ICPCriteria struct {
	Description               string   `json:"description,omitempty"`
	Keywords                  []string `json:"keywords,omitempty"`
	EntityMode                string   `json:"entity_mode,omitempty"` // generic_company | educational_institution | investor | partner
	PreferredSizes            []string `json:"preferred_sizes,omitempty"`
	MinCompanySize            int      `json:"min_company_size,omitempty"`
	RequireOfficialSiteVerify bool     `json:"require_official_site_verify,omitempty"`
	RequireAcademicDomain     bool     `json:"require_academic_domain,omitempty"`
}

// HardRequirements separates mandatory search constraints from soft preferences.
// Module-specific flags are populated by extractHardRequirements / presets; EvaluateQualificationState
// only applies the criteria that the active search module requested.
type HardRequirements struct {
	MinEmployees        int      `json:"min_employees,omitempty"`
	MaxEmployees        int      `json:"max_employees,omitempty"`
	RequireActiveHiring bool     `json:"require_active_hiring,omitempty"`
	HiringRoleKeywords  []string `json:"hiring_role_keywords,omitempty"`
	RequireGeoMatch     bool     `json:"require_geo_match,omitempty"`
	ExcludeStaffing     bool     `json:"exclude_staffing,omitempty"`
	ExcludeJobBoards    bool     `json:"exclude_job_boards,omitempty"`
	SoftPreferences     []string `json:"soft_preferences,omitempty"`

	// Investor Discovery hard criteria (ignored for non-investor modules).
	RequireInvestorIdentity  bool `json:"require_investor_identity,omitempty"`
	RequirePortfolioEvidence bool `json:"require_portfolio_evidence,omitempty"`
	RequireThesisEvidence    bool `json:"require_thesis_evidence,omitempty"`
	RequireStageMatch        bool `json:"require_stage_match,omitempty"`
	RequireSectorMatch       bool `json:"require_sector_match,omitempty"`
	RequireInvestorEvidence  bool `json:"require_investor_evidence,omitempty"`
	RecentInvestmentYears    int  `json:"recent_investment_years,omitempty"`
	RequireIndiaInvestment   bool `json:"require_india_investment,omitempty"`
	RequireRecentInvestment  bool `json:"require_recent_investment,omitempty"`

	// Competitor Discovery hard criteria.
	RequireProductOverlap bool `json:"require_product_overlap,omitempty"`
	RequireTargetMarket   bool `json:"require_target_market,omitempty"`

	// Partner Discovery hard criteria.
	RequirePartnerEvidence bool `json:"require_partner_evidence,omitempty"`
	RequireIndustryFit     bool `json:"require_industry_fit,omitempty"`
}

// GeographyConfig restricts or prioritizes discovery and scoring by city, state, country, and region.
type GeographyConfig struct {
	Cities    []string `json:"cities,omitempty"`
	States    []string `json:"states,omitempty"`
	Countries []string `json:"countries,omitempty"`
	Region    string   `json:"region,omitempty"`
	Strict    bool     `json:"strict,omitempty"`
}

// SourcePreferences controls strategy selection, registry source whitelist/blacklist, and custom query templates.
type SourcePreferences struct {
	PreferredStrategies []string `json:"preferred_strategies,omitempty"`
	IncludedSources     []string `json:"included_sources,omitempty"`
	ExcludedSources     []string `json:"excluded_sources,omitempty"`
	ExcludedCategories  []string `json:"excluded_categories,omitempty"`
	QueryTemplates      []string `json:"query_templates,omitempty"`
}

// ExclusionRules lists entity patterns, blocked domains, and noise-suppression switches.
type ExclusionRules struct {
	ExcludedKeywords         []string `json:"excluded_keywords,omitempty"`
	ExcludedDomains          []string `json:"excluded_domains,omitempty"`
	ExcludeDirectories       bool     `json:"exclude_directories,omitempty"`
	ExcludeRegulators        bool     `json:"exclude_regulators,omitempty"`
	ExcludeGenericCategories bool     `json:"exclude_generic_categories,omitempty"`
	ExcludeFreeWebmail       bool     `json:"exclude_free_webmail,omitempty"`
}

// ScoringConfig customizes evidence weights and unverified contact ceilings per profile.
type ScoringConfig struct {
	Weights                     map[string]int `json:"weights,omitempty"`
	UnverifiedCap               int            `json:"unverified_cap,omitempty"`
	VerifiedEmailBonus          int            `json:"verified_email_bonus,omitempty"`
	MissingRequiredFieldPenalty int            `json:"missing_required_field_penalty,omitempty"`
}

// ExpandTracks splits a multi-target/dual ("both") profile into isolated per-target profiles
// so customers, investors, and partners are discovered, validated, and scored separately.
func (p *SearchProfile) ExpandTracks() []*SearchProfile {
	if p == nil {
		return nil
	}
	if len(p.SubProfiles) > 0 {
		return p.SubProfiles
	}
	return []*SearchProfile{p}
}

// TargetRoleLabel returns the normalized target role tag ("customer", "investor", or "partner").
func (p *SearchProfile) TargetRoleLabel() string {
	if p == nil {
		return TargetRoleCustomer
	}
	obj := strings.ToLower(strings.TrimSpace(p.Objective))
	switch {
	case obj == ObjectiveInvestors || obj == TargetRoleInvestor || p.EffectiveEntityMode() == EntityInvestor:
		return TargetRoleInvestor
	case obj == ObjectivePartners || obj == TargetRolePartner || p.EffectiveEntityMode() == EntityPartner:
		return TargetRolePartner
	default:
		return TargetRoleCustomer
	}
}

// EffectiveEntityMode resolves the validation mode from ICPCriteria, TargetEntityKind, and Objective.
func (p *SearchProfile) EffectiveEntityMode() string {
	if p == nil {
		return EntityGenericCompany
	}
	if p.ICPCriteria.EntityMode != "" {
		return p.ICPCriteria.EntityMode
	}
	switch strings.ToLower(strings.TrimSpace(p.TargetEntityKind)) {
	case EntityEducationalInstitution, "college", "university":
		return EntityEducationalInstitution
	case EntityInvestor, "vc", "fund", "angel":
		return EntityInvestor
	case EntityPartner, "reseller", "integrator":
		return EntityPartner
	}
	switch strings.ToLower(strings.TrimSpace(p.Objective)) {
	case ObjectiveInvestors, TargetRoleInvestor:
		return EntityInvestor
	case ObjectivePartners, TargetRolePartner:
		return EntityPartner
	}
	return EntityGenericCompany
}

// PrimarySpecialization returns a crisp, non-prompt category tag for storing on a lead,
// avoiding raw prompt text pollution in lead records.
func (p *SearchProfile) PrimarySpecialization() string {
	if p == nil {
		return ""
	}
	role := p.TargetRoleLabel()
	prefix := "Customer"
	if role == TargetRoleInvestor {
		prefix = "Investor"
	} else if role == TargetRolePartner {
		prefix = "Partner"
	}
	if len(p.TargetIndustries) > 0 {
		label := p.TargetIndustries[0]
		if role == TargetRoleInvestor && len(p.InvestmentStage) > 0 {
			label = p.InvestmentStage[0] + " · " + label
		}
		return prefix + " · " + label
	}
	switch p.EffectiveEntityMode() {
	case EntityEducationalInstitution:
		return prefix + " · Higher Education"
	case EntityInvestor:
		if len(p.InvestmentStage) > 0 {
			return "Investor · " + strings.Join(limitSlice(p.InvestmentStage, 2), "/")
		}
		return "Investor · Venture Capital & Angels"
	case EntityPartner:
		return "Partner · Channel & Technology"
	default:
		return prefix + " · Target Organization"
	}
}

// IndustryTagsString returns clean comma-separated industry tags (never raw prompt).
func (p *SearchProfile) IndustryTagsString() string {
	if p == nil || len(p.TargetIndustries) == 0 {
		return ""
	}
	return strings.Join(limitSlice(p.TargetIndustries, 4), ", ")
}

// UnverifiedScoreCap returns the score ceiling applied when a lead lacks verified official contacts.
func (p *SearchProfile) UnverifiedScoreCap() int {
	if p != nil && p.Scoring.UnverifiedCap > 0 {
		return p.Scoring.UnverifiedCap
	}
	return 45
}

// AllowsSource reports whether a registry source name and category match SourcePreferences.
func (p *SearchProfile) AllowsSource(name, category string) bool {
	if p == nil {
		return true
	}
	n := strings.ToLower(strings.TrimSpace(name))
	c := strings.ToLower(strings.TrimSpace(category))
	if len(p.SourcePreferences.IncludedSources) > 0 {
		matched := false
		for _, inc := range p.SourcePreferences.IncludedSources {
			if strings.EqualFold(inc, n) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, ex := range p.SourcePreferences.ExcludedSources {
		if strings.EqualFold(ex, n) {
			return false
		}
	}
	for _, exCat := range p.SourcePreferences.ExcludedCategories {
		if strings.EqualFold(exCat, c) {
			return false
		}
	}
	return true
}

// Clone returns a deep copy safe for independent per-track customization.
func (p *SearchProfile) Clone() *SearchProfile {
	if p == nil {
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		cp := *p
		return &cp
	}
	var out SearchProfile
	if err := json.Unmarshal(b, &out); err != nil {
		cp := *p
		return &cp
	}
	return &out
}

// DecodeJSON unmarshals a SearchProfile JSON payload.
func DecodeJSON(raw []byte) (*SearchProfile, error) {
	var p SearchProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func limitSlice(xs []string, n int) []string {
	if len(xs) <= n {
		return xs
	}
	return xs[:n]
}
