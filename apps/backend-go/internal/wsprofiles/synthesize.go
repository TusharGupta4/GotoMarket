package wsprofiles

import (
	"strings"
	"unicode"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// SynthesizedPlan is the immutable discovery plan snapshot stored in intent_details.
type SynthesizedPlan struct {
	Queries        []string `json:"queries"`
	QueryTemplates []string `json:"query_templates,omitempty"`
	Exclusions     []string `json:"exclusions,omitempty"`
	Geography      []string `json:"geography,omitempty"`
	Tier           int      `json:"tier"`
	TargetCount    int      `json:"target_count"`
	Track          string   `json:"track"`
	ProductName    string   `json:"product_name,omitempty"`
	ModuleName     string   `json:"module_name,omitempty"`
	// ResearchHints hold capability / problem language for post-discovery relevance
	// research — never used as primary buyer SERP templates.
	ResearchHints []string `json:"research_hints,omitempty"`
	// ModuleResearch is the Phase-3 module intelligence bundle for downstream research.
	ModuleResearch *ModuleResearchContext `json:"module_research,omitempty"`
}

// DiscoveryContext is the V4.1 immutable snapshot pinned onto collection jobs.
type DiscoveryContext struct {
	BusinessProfileVersion int             `json:"business_profile_version"`
	ProductID              string          `json:"product_id,omitempty"`
	ModuleID               string          `json:"module_id,omitempty"`
	TargetStrategyID       string          `json:"target_strategy_id"`
	TargetStrategyVersion  int             `json:"target_strategy_version"`
	BusinessObjective      string          `json:"business_objective"`
	DiscoveryTrack         string          `json:"discovery_track"` // customer | investor
	Mode                   string          `json:"mode"`            // autonomous | exploratory
	SynthesizedPlan        SynthesizedPlan `json:"synthesized_plan"`
}

// SynthesizeDiscoveryPlan builds track-independent discovery queries.
// Customer: target segments + industries + geography (never product/module as SERP core).
// Investor: investment sectors + stage + geography + thesis cues (never ProductSummary / customer-module templates).
func SynthesizeDiscoveryPlan(biz BusinessData, target TargetData, kind string, product Product, module Module, tier, targetCount int) (SynthesizedPlan, string) {
	if kind == KindInvestorTarget {
		return synthesizeInvestorPlan(biz, target, product, module, tier, targetCount)
	}
	return synthesizeCustomerPlan(biz, target, product, module, tier, targetCount)
}

func synthesizeCustomerPlan(biz BusinessData, target TargetData, product Product, module Module, tier, targetCount int) (SynthesizedPlan, string) {
	geo := preferredGeography(biz, target)
	exclusions := exclusionKeywords(target)
	entityMode := ResolveCustomerEntityMode(target)

	var parts []string
	if len(target.TargetSegments) > 0 {
		parts = append(parts, sanitizeQueryFragment(target.TargetSegments[0]))
	}
	industry := buyerIndustryForDiscovery(biz, target, entityMode)
	if industry != "" {
		parts = append(parts, sanitizeQueryFragment(industry))
	}
	if len(geo) > 0 {
		parts = append(parts, sanitizeQueryFragment(geo[0]))
	}
	// Buyer-side entity cue — not the vendor product name.
	if len(parts) == 0 {
		if note := sanitizeQueryFragment(biz.IdealCustomerNote); note != "" {
			parts = append(parts, trimRunes(note, 80))
		} else {
			parts = append(parts, "companies")
		}
	}

	core := strings.TrimSpace(strings.Join(cleanNonEmpty(parts), " "))
	templates := []string{
		"{segment} {industry} {city}",
		"{segment} in {city}",
	}
	// "{industry} companies {city}" is commercial-company phrasing — keep for
	// generic_company only. Educational buyers use institution-oriented templates.
	var researchHints []string
	if entityMode != searchprofile.EntityEducationalInstitution {
		templates = append(templates, "{industry} companies {city}")
		for _, kw := range target.Keywords {
			kw = sanitizeQueryFragment(kw)
			if kw == "" || looksLikeProductBrand(kw, product, module) {
				continue
			}
			if IsDiscoveryCapabilityKeyword(kw) {
				researchHints = appendUnique(researchHints, kw)
				continue
			}
			templates = append(templates, kw+" {city}")
			if len(templates) >= 6 {
				break
			}
		}
	} else {
		templates = append(templates, "{segment} official website {city}")
		// Additional buyer-segment variants — never capability keywords.
		for _, seg := range target.TargetSegments {
			s := sanitizeQueryFragment(seg)
			if s == "" || strings.EqualFold(s, firstOr(target.TargetSegments, "")) {
				continue
			}
			templates = append(templates, s+" {city}")
			if len(templates) >= 6 {
				break
			}
		}
		// Strategy capability keywords become research hints only.
		for _, kw := range target.Keywords {
			kw = sanitizeQueryFragment(kw)
			if kw == "" || looksLikeProductBrand(kw, product, module) {
				continue
			}
			researchHints = appendUnique(researchHints, kw)
		}
	}

	queries := expandTemplates(templates, map[string]string{
		"{segment}":  firstOr(target.TargetSegments, ""),
		"{industry}": industry,
		"{city}":     firstOr(geo, ""),
		"{q}":        core,
	}, core)

	modResearch := BuildModuleResearchContext(biz, product.ID, module.ID)
	if modResearch.ModuleID == "" && modResearch.ProductID == "" {
		// Product/module may be passed as resolved structs without being re-found in biz.
		modResearch = ModuleResearchContext{
			ProductID:      product.ID,
			ModuleID:       module.ID,
			ProductName:    product.Name,
			ModuleName:     module.Name,
			Description:    strings.TrimSpace(module.Description),
			Capabilities:   factTexts(module.Capabilities),
			ProblemsSolved: factTexts(module.ProblemsSolved),
			UseCases:       factTexts(module.UseCases),
			Workflows:      factTexts(module.Workflows),
			Personas:       factTexts(module.Personas),
			Keywords:       append([]string{}, module.Keywords...),
			ValueContext:   ModuleScopedValueContext(product, module, biz.ValueProposition),
		}
	}
	for _, c := range modResearch.Capabilities {
		researchHints = appendUnique(researchHints, c)
	}
	for _, c := range modResearch.Keywords {
		researchHints = appendUnique(researchHints, c)
	}
	var modPtr *ModuleResearchContext
	if modResearch.ModuleID != "" || modResearch.ProductID != "" || modResearch.ModuleName != "" {
		cp := modResearch
		modPtr = &cp
	}

	return SynthesizedPlan{
		Queries:          queries,
		QueryTemplates:   templates,
		Exclusions:       exclusions,
		Geography:        geo,
		Tier:             tier,
		TargetCount:      targetCount,
		Track:            "customer",
		ProductName:      product.Name,
		ModuleName:       module.Name,
		ResearchHints:    researchHints,
		ModuleResearch:   modPtr,
	}, queries[0]
}

func synthesizeInvestorPlan(biz BusinessData, target TargetData, product Product, module Module, tier, targetCount int) (SynthesizedPlan, string) {
	geo := preferredGeography(biz, target)
	exclusions := exclusionKeywords(target)
	sector := firstOr(target.Sectors, "") // do NOT fall back to biz.Industries / ProductSummary
	stage := firstOr(target.InvestmentStage, "")
	thesis := firstThesisCue(target)

	var parts []string
	parts = append(parts, "venture capital investors")
	if sector != "" {
		parts = append(parts, sanitizeQueryFragment(sector))
	}
	if stage != "" {
		parts = append(parts, sanitizeQueryFragment(stage))
	}
	if thesis != "" {
		parts = append(parts, sanitizeQueryFragment(thesis))
	}
	if len(geo) > 0 {
		parts = append(parts, sanitizeQueryFragment(geo[0]))
	}
	core := strings.TrimSpace(strings.Join(cleanNonEmpty(parts), " "))
	if core == "" {
		core = "venture capital investors"
	}

	templates := []string{
		"venture capital investors {sector} {stage} {city}",
		"{sector} seed investors {city}",
		"VC funds investing in {sector} {city}",
	}
	for _, kw := range target.Keywords {
		kw = sanitizeQueryFragment(kw)
		if kw == "" || looksLikeProductBrand(kw, product, module) || looksLikeCustomerModuleTemplate(kw) {
			continue
		}
		templates = append(templates, kw+" investors {city}")
		if len(templates) >= 6 {
			break
		}
	}

	queries := expandTemplates(templates, map[string]string{
		"{sector}": sector,
		"{stage}":  stage,
		"{city}":   firstOr(geo, ""),
		"{q}":      core,
	}, core)

	return SynthesizedPlan{
		Queries:        queries,
		QueryTemplates: templates,
		Exclusions:     exclusions,
		Geography:      geo,
		Tier:           tier,
		TargetCount:    targetCount,
		Track:          "investor",
		ProductName:    product.Name,
		ModuleName:     module.Name,
	}, queries[0]
}

// ApplySynthesizedPlanToProfile injects track-isolated templates/objective. Never merges
// cross-track keywords or legacy SaaS/edu presets.
// For Customer, pass the same TargetData used for synthesis so EntityMode is stamped
// before downstream SourcePolicy / validation (use ApplySynthesizedPlanToProfileWithTarget).
func ApplySynthesizedPlanToProfile(p *searchprofile.SearchProfile, plan SynthesizedPlan, kind string) {
	ApplySynthesizedPlanToProfileWithTarget(p, plan, kind, TargetData{})
}

// ApplySynthesizedPlanToProfileWithTarget is the preferred entry that can resolve
// Customer EntityMode from the approved target strategy.
func ApplySynthesizedPlanToProfileWithTarget(p *searchprofile.SearchProfile, plan SynthesizedPlan, kind string, target TargetData) {
	if p == nil {
		return
	}
	p.IsLegacyDefault = false
	p.ProfileID = "" // block preset re-entry via Resolve
	p.DiscoveryMode = "autonomous"
	if len(plan.QueryTemplates) > 0 {
		p.SourcePreferences.QueryTemplates = append([]string{}, plan.QueryTemplates...)
	}
	if len(plan.Queries) > 0 {
		p.ConciseQuery = plan.Queries[0]
	}
	if len(plan.Exclusions) > 0 {
		p.ExclusionRules.ExcludedKeywords = appendUnique(p.ExclusionRules.ExcludedKeywords, plan.Exclusions...)
	}
	switch kind {
	case KindInvestorTarget:
		p.Objective = searchprofile.ObjectiveInvestors
		p.TargetEntityKind = searchprofile.EntityInvestor
		p.ICPCriteria.EntityMode = searchprofile.EntityInvestor
		p.TargetTypes = []string{searchprofile.TargetRoleInvestor}
		// Strip education-buyer / customer-module contamination.
		p.ICPCriteria.Keywords = filterOutCustomerBuyerNoise(p.ICPCriteria.Keywords)
		p.DecisionMakerTitles = investorDecisionMakerTitles(p.DecisionMakerTitles)
	default:
		p.Objective = searchprofile.ObjectiveCustomers
		p.TargetTypes = []string{searchprofile.TargetRoleCustomer}
		if p.ICPCriteria.EntityMode == searchprofile.EntityInvestor {
			p.ICPCriteria.EntityMode = ""
		}
		p.ICPCriteria.Keywords = filterOutInvestorNoise(p.ICPCriteria.Keywords)
		mode := p.ICPCriteria.EntityMode
		if mode == "" {
			mode = ResolveCustomerEntityMode(target)
		}
		ApplyCustomerEntityModeToProfile(p, mode)
	}
}

// FinalizeAutonomousProfile seals an autonomous profile without merging SaaS/edu presets.
func FinalizeAutonomousProfile(p *searchprofile.SearchProfile, conciseQuery string) *searchprofile.SearchProfile {
	if p == nil {
		p = &searchprofile.SearchProfile{}
	}
	cp := *p
	out := &cp
	out.IsLegacyDefault = false
	out.ProfileID = ""
	out.DiscoveryMode = "autonomous"
	if q := strings.TrimSpace(conciseQuery); q != "" {
		out.ConciseQuery = q
		out.RawPrompt = q
	}
	return out
}

func preferredGeography(biz BusinessData, target TargetData) []string {
	if target.HardRequirements != nil {
		if g := stringSlice(target.HardRequirements["geography"]); len(g) > 0 {
			return append([]string{}, g...)
		}
	}
	if target.SoftPreferences != nil {
		if g := stringSlice(target.SoftPreferences["geography"]); len(g) > 0 {
			return append([]string{}, g...)
		}
		// Soft geography is often a bare string in AI-recommended strategies.
		if s := strings.TrimSpace(asString(target.SoftPreferences["geography"])); s != "" {
			return []string{s}
		}
	}
	return append([]string{}, biz.Geography...)
}

func exclusionKeywords(target TargetData) []string {
	if target.Exclusions == nil {
		return nil
	}
	return stringSlice(target.Exclusions["excluded_keywords"])
}

func firstThesisCue(target TargetData) string {
	if len(target.ProblemHypotheses) > 0 {
		return target.ProblemHypotheses[0]
	}
	if note := strings.TrimSpace(target.Notes); note != "" {
		return trimRunes(note, 60)
	}
	return ""
}

func firstOr(xs []string, def string) string {
	for _, x := range xs {
		if s := strings.TrimSpace(x); s != "" {
			return s
		}
	}
	return def
}

func expandTemplates(templates []string, repl map[string]string, core string) []string {
	queries := []string{core}
	for _, tmpl := range templates {
		q := tmpl
		for k, v := range repl {
			q = strings.ReplaceAll(q, k, v)
		}
		q = sanitizeQueryFragment(collapseSpaces(q))
		if q == "" {
			continue
		}
		queries = appendUnique(queries, q)
		if len(queries) >= 5 {
			break
		}
	}
	return queries
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func sanitizeQueryFragment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Drop truncated / malformed fragments (ellipses, control chars, mid-word cut markers).
	if strings.Contains(s, "...") || strings.Contains(s, "…") {
		s = strings.ReplaceAll(s, "...", " ")
		s = strings.ReplaceAll(s, "…", " ")
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	s = collapseSpaces(b.String())
	// Reject fragments that look like truncated mid-sentence garbage.
	if len([]rune(s)) < 2 {
		return ""
	}
	if strings.HasSuffix(s, "-") || strings.HasPrefix(s, "-") {
		s = strings.Trim(s, "- ")
	}
	return s
}

func looksLikeProductBrand(kw string, product Product, module Module) bool {
	low := strings.ToLower(strings.TrimSpace(kw))
	for _, name := range []string{product.Name, module.Name} {
		n := strings.ToLower(strings.TrimSpace(name))
		if n != "" && (low == n || strings.Contains(low, n) || strings.Contains(n, low)) {
			return true
		}
	}
	return false
}

func looksLikeCustomerModuleTemplate(kw string) bool {
	low := strings.ToLower(kw)
	// Capability / module-product phrasing — never tenant or brand names.
	for _, n := range []string{
		"academics management", "timetable", "campus erp", "student information",
		"university management", "attendance module", "fee management module",
		"sis software", "school software vendor", "education management software",
		"campus management software", "academic management platform",
	} {
		if strings.Contains(low, n) {
			return true
		}
	}
	return false
}

func filterOutCustomerBuyerNoise(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "" || looksLikeCustomerModuleTemplate(low) {
			continue
		}
		if strings.Contains(low, "universit") || strings.Contains(low, "college") ||
			strings.Contains(low, "registrar") || strings.Contains(low, "campus") {
			// Education-buyer keywords must not contaminate investor profiles.
			continue
		}
		out = append(out, s)
	}
	return out
}

func filterOutInvestorNoise(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "" {
			continue
		}
		if strings.Contains(low, "venture capital") || strings.Contains(low, " limited partner") ||
			(strings.Contains(low, "investor") && !strings.Contains(low, "customer")) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func investorDecisionMakerTitles(existing []string) []string {
	defaults := []string{"General Partner", "Managing Partner", "Partner", "Principal"}
	if len(existing) == 0 {
		return defaults
	}
	var out []string
	for _, t := range existing {
		low := strings.ToLower(t)
		if strings.Contains(low, "registrar") || strings.Contains(low, "dean") ||
			strings.Contains(low, "principal of") || strings.Contains(low, "vice chancellor") {
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return defaults
	}
	return out
}
