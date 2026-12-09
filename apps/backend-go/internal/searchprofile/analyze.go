package searchprofile

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

// LLMExtractFunc matches collect.LLM.ExtractJSON so analyze avoids importing collect.
type LLMExtractFunc func(ctx context.Context, prompt, system string, maxTokens int) (map[string]any, error)

var (
	reInvestorSignal = regexp.MustCompile(`(?i)\b(investors?|venture\s+capital|\bvc\b|\bvcs\b|angel\s+network|angel\s+investors?|seed\s+fund|micro[\s-]*vc|family\s+office|fundraising|raise\s+funding|raising\s+capital|pre[\s-]*seed|series\s+[a-d]|early[\s-]*stage\s+fund|backers)\b`)
	rePartnerSignal  = regexp.MustCompile(`(?i)\b(channel\s+partners?|resellers?|system\s+integrators?|implementation\s+partners?|strategic\s+partners?|affiliate\s+partners?|distributors?)\b`)
	reCustomerSignal = regexp.MustCompile(`(?i)\b(customers?|clients?|buyers?|prospects?|selling\s+to|potential\s+users?|companies\s+hiring|who\s+need|target\s+companies)\b`)
	reEduBuyerSignal = regexp.MustCompile(`(?i)\b(icloudems|campus\s+erp|university\s+management\s+system|deemed\s+universit|private\s+universit|engineering\s+(colleges?|universit)|management\s+institutes?|higher[\s-]*education\s+institutions?|(?:colleges?|universities)\s+(?:in|across|as\s+(?:potential\s+)?customers)|(?:for|to|targeting)\s+(?:[a-z]+\s+){0,2}(?:universities|colleges|higher[\s-]*education\s+institutes))\b`)
	reLegacyNoise    = regexp.MustCompile(`(?i)\b(we\s+built|our\s+startup|our\s+product|our\s+platform|idea|investors?|customers?|partners?|exclude|avoid|prioritize|target\s+entities|decision[\s-]*makers?)\b`)
	reExcludeClause  = regexp.MustCompile(`(?i)\b(?:exclude|avoid|without|no)\s+([^\.\n;]+)`)

	knownCityPatterns = []struct{ match, display, country, region string }{
		{"bangalore", "Bangalore", "India", "india"}, {"bengaluru", "Bangalore", "India", "india"},
		{"mumbai", "Mumbai", "India", "india"}, {"delhi", "Delhi", "India", "india"},
		{"new delhi", "New Delhi", "India", "india"}, {"hyderabad", "Hyderabad", "India", "india"},
		{"pune", "Pune", "India", "india"}, {"chennai", "Chennai", "India", "india"},
		{"noida", "Noida", "India", "india"}, {"gurgaon", "Gurgaon", "India", "india"},
		{"gurugram", "Gurgaon", "India", "india"}, {"kolkata", "Kolkata", "India", "india"},
		{"ahmedabad", "Ahmedabad", "India", "india"}, {"jaipur", "Jaipur", "India", "india"},
		{"san francisco", "San Francisco", "United States", "us"}, {"new york", "New York", "United States", "us"},
		{"austin", "Austin", "United States", "us"}, {"boston", "Boston", "United States", "us"},
		{"london", "London", "United Kingdom", "eu"}, {"berlin", "Berlin", "Germany", "eu"},
		{"amsterdam", "Amsterdam", "Netherlands", "eu"}, {"singapore", "Singapore", "Singapore", "global"},
	}

	knownStages = []struct{ needle, label string }{
		{"pre-seed", "Pre-Seed"}, {"pre seed", "Pre-Seed"},
		{"seed", "Seed"},
		{"series a", "Series A"}, {"series b", "Series B"}, {"series c", "Series C"},
		{"growth", "Growth"}, {"angel", "Angel"},
	}

	sectorExtractors = []struct {
		pattern    string
		industry   string
		keyword    string
		queryToken string
	}{
		{`ai|artificial intelligence|llm|genai|machine learning`, "Artificial Intelligence", "ai", "AI"},
		{`edtech|ed-tech|learning|tutoring|upskilling|curriculum|student`, "EdTech", "edtech", "EdTech"},
		{`recruit|hiring|talent acquisition|applicant tracking|\bats\b|hr tech|hrtech|interview`, "HR Tech & Recruitment", "hiring", "hiring tech"},
		{`saas|b2b software|cloud software`, "B2B SaaS", "saas", "SaaS"},
		{`fintech|payments|lending|banking`, "FinTech", "fintech", "FinTech"},
		{`healthtech|healthcare|clinical|medical tech`, "HealthTech", "healthtech", "HealthTech"},
		{`cybersecurity|infosec|security`, "Cybersecurity", "security", "cybersecurity"},
		{`devtools|developer tools|engineering teams|software engineer`, "Software Engineering", "engineering", "technology companies"},
	}
)

// Resolve builds the effective SearchProfile for a collection job by combining explicit
// configuration (or preset ID) with dynamic prompt understanding (and optional LLM assist).
// Short single-line legacy queries without explicit config stay on IsLegacyDefault=true.
func Resolve(ctx context.Context, query string, explicit *SearchProfile, llmExtract LLMExtractFunc) *SearchProfile {
	raw := cleanWhitespacePrompt(query)
	// 1. Explicit configuration supplied by API/UI/caller.
	if explicit != nil && !explicit.isEmpty() {
		// Autonomous buyer profiles must not be re-based onto SaaS/edu presets
		// (that re-injects solutions/platform/software ICP keywords).
		if strings.EqualFold(strings.TrimSpace(explicit.DiscoveryMode), "autonomous") {
			out := explicit.Clone()
			if out == nil {
				out = &SearchProfile{}
			}
			out.RawPrompt = raw
			out.IsLegacyDefault = false
			out.DiscoveryMode = "autonomous"
			out.ProfileID = ""
			if out.BusinessIdea == "" {
				out.BusinessIdea = raw
			}
			if out.ConciseQuery == "" {
				out.ConciseQuery = buildConciseQueryForProfile(out, raw)
			}
			out.ICPCriteria.Keywords = FilterWeakICPKeywords(out.ICPCriteria.Keywords)
			return out
		}
		base := resolveExplicitBase(ctx, raw, explicit, llmExtract)
		merged := mergeProfiles(base, explicit)
		merged.RawPrompt = raw
		merged.IsLegacyDefault = false
		if merged.BusinessIdea == "" {
			merged.BusinessIdea = raw
		}
		if merged.ConciseQuery == "" {
			merged.ConciseQuery = buildConciseQueryForProfile(merged, raw)
		}
		if errBuild := maybeBuildDualSubProfiles(merged, raw); errBuild {
			return merged
		}
		return merged
	}

	// 2. Dynamic prompt analysis when no explicit profile object was passed.
	return AnalyzePrompt(ctx, raw, llmExtract)
}

// resolveExplicitBase chooses the merge base for an explicit SearchProfile.
// With a profile_id, behaviour is unchanged (preset lookup + objective fallback).
// Without a profile_id, the original query is analysed first so educational /
// sector intent is not overwritten by PresetB2BSaaSCustomers.
func resolveExplicitBase(ctx context.Context, raw string, explicit *SearchProfile, llmExtract LLMExtractFunc) *SearchProfile {
	if explicit.ProfileID != "" {
		if base := PresetByID(explicit.ProfileID); base != nil {
			return base
		}
		return presetFallbackForObjective(explicit.Objective)
	}
	analyzed := AnalyzePrompt(ctx, raw, llmExtract)
	if isUsableAnalyzedBase(analyzed) {
		return analyzed
	}
	return presetFallbackForObjective(explicit.Objective)
}

func presetFallbackForObjective(objective string) *SearchProfile {
	switch strings.ToLower(strings.TrimSpace(objective)) {
	case ObjectiveInvestors:
		return PresetStartupInvestors()
	case ObjectivePartners:
		return PresetChannelPartners()
	default:
		return PresetB2BSaaSCustomers()
	}
}

// isUsableAnalyzedBase reports whether AnalyzePrompt produced a profile worth
// merging as the Resolve base. Nil / empty shells fall back to objective presets.
func isUsableAnalyzedBase(p *SearchProfile) bool {
	if p == nil {
		return false
	}
	if p.IsLegacyDefault {
		// Short plain market searches still provide a usable ConciseQuery (= raw).
		return strings.TrimSpace(p.ConciseQuery) != "" || strings.TrimSpace(p.RawPrompt) != ""
	}
	if p.EffectiveEntityMode() != "" {
		return true
	}
	if len(p.TargetIndustries) > 0 || strings.TrimSpace(p.ConciseQuery) != "" {
		return true
	}
	if p.Objective != "" || p.TargetEntityKind != "" {
		return true
	}
	return false
}

// AnalyzePrompt dynamically understands the user's business idea, product, project, or search
// query to determine objectives (customers/investors/partners/both), target entities, DMs,
// geography, investment stage, exclusions, and concise discovery queries.
func AnalyzePrompt(ctx context.Context, query string, llmExtract LLMExtractFunc) *SearchProfile {
	raw := cleanWhitespacePrompt(query)
	hasInv := reInvestorSignal.MatchString(raw)
	hasPart := rePartnerSignal.MatchString(raw)
	hasCust := reCustomerSignal.MatchString(raw)
	hasEduBuyer := reEduBuyerSignal.MatchString(raw)

	// Legacy fast-path: short single-line plain search queries preserve golden vector exactness.
	isLongOrRich := len([]rune(raw)) > 80 || strings.ContainsAny(query, "\n\r") || reLegacyNoise.MatchString(raw)
	if !hasInv && !hasPart && !hasEduBuyer && !isLongOrRich {
		p := PresetB2BSaaSCustomers()
		p.ProfileID = PresetIDLegacy
		p.Name = "Legacy Market Search"
		p.RawPrompt = raw
		p.ConciseQuery = raw
		p.IsLegacyDefault = true
		return p
	}

	// Dual target: user asks for BOTH customers and investors (e.g. from the same startup idea).
	if hasInv && (hasCust || hasEduBuyer) {
		custTrack := buildSingleAnalyzedTrack(ctx, raw, ObjectiveCustomers, hasEduBuyer, nil)
		invTrack := buildSingleAnalyzedTrack(ctx, raw, ObjectiveInvestors, false, nil)
		out := custTrack.Clone()
		out.ProfileID = "multi_customer_investor"
		out.Name = "Customers & Investors Discovery"
		out.Objective = ObjectiveBoth
		out.TargetTypes = []string{TargetRoleCustomer, TargetRoleInvestor}
		out.SubProfiles = []*SearchProfile{custTrack, invTrack}
		out.IsLegacyDefault = false
		out.RawPrompt = raw
		return out
	}

	// Investor-only search (note: AI/EdTech startup looking for investors routes HERE, never into college-buyer mode!).
	if hasInv {
		p := buildSingleAnalyzedTrack(ctx, raw, ObjectiveInvestors, false, llmExtract)
		return p
	}

	// Partner search.
	if hasPart && !hasCust && !hasEduBuyer {
		return buildSingleAnalyzedTrack(ctx, raw, ObjectivePartners, false, llmExtract)
	}

	// Education institution buyer search (iCloudEMS / university/college ERP preset, activated ONLY when seeking education institutions).
	if hasEduBuyer {
		return buildSingleAnalyzedTrack(ctx, raw, ObjectiveCustomers, true, llmExtract)
	}

	// General dynamic customer discovery (e.g. AI recruitment platform finding hiring companies as customers).
	return buildSingleAnalyzedTrack(ctx, raw, ObjectiveCustomers, false, llmExtract)
}

func buildSingleAnalyzedTrack(ctx context.Context, raw, objective string, eduBuyer bool, llmExtract LLMExtractFunc) *SearchProfile {
	var p *SearchProfile
	switch {
	case objective == ObjectiveInvestors:
		p = PresetStartupInvestors()
	case objective == ObjectivePartners:
		p = PresetChannelPartners()
	case eduBuyer:
		p = PresetEducationICloudEMS()
	default:
		p = PresetB2BSaaSCustomers()
	}

	p.RawPrompt = raw
	p.IsLegacyDefault = false
	p.BusinessIdea = summarizeIdea(raw)
	geo := extractGeography(raw)
	if len(geo.Cities) > 0 || len(geo.States) > 0 || len(geo.Countries) > 0 || geo.Region != "" {
		if len(geo.Cities) > 0 {
			p.Geography.Cities = geo.Cities
		}
		if len(geo.States) > 0 {
			p.Geography.States = geo.States
		}
		if len(geo.Countries) > 0 {
			p.Geography.Countries = geo.Countries
		}
		if geo.Region != "" {
			p.Geography.Region = geo.Region
		}
	}

	stages := extractStages(raw)
	if objective == ObjectiveInvestors && len(stages) > 0 {
		p.InvestmentStage = stages
	}

	industries, keywords := extractSectorTerms(raw)
	if objective == ObjectiveInvestors {
		var thesisInd []string
		for _, ind := range industries {
			thesisInd = append(thesisInd, ind+" Investors")
		}
		thesisInd = appendUniqueStrs(thesisInd, "Venture Capital", "Angel & Seed Funds")
		p.TargetIndustries = thesisInd
		p.ICPCriteria.Keywords = appendUniqueStrs(p.ICPCriteria.Keywords, keywords...)
		p.ICPCriteria.Keywords = appendUniqueStrs(p.ICPCriteria.Keywords, toLowerSlice(stages)...)
	} else if !eduBuyer {
		if len(industries) > 0 {
			p.TargetIndustries = industries
		}
		if isRecruitmentBuyerPrompt(raw) {
			p.TargetIndustries = []string{"Technology & SaaS Employers", "Hiring Companies", "Talent Acquisition"}
			p.DecisionMakerTitles = []string{"Head of Talent Acquisition", "CHRO", "VP HR", "CTO", "VP Engineering", "CEO"}
			p.ICPCriteria.Description = "Companies actively recruiting engineering or business talent that benefit from automated AI screening."
			p.ICPCriteria.Keywords = appendUniqueStrs(p.ICPCriteria.Keywords, "careers", "hiring", "engineering", "software", "platform", "jobs", "recruiters", "company", "team")
			p.SourcePreferences.IncludedSources = nil
		} else if len(keywords) > 0 {
			p.ICPCriteria.Keywords = appendUniqueStrs(p.ICPCriteria.Keywords, keywords...)
		}
	}

	// Extract any explicit exclusions requested by the user ("Exclude directories, agencies...").
	if exs := extractExplicitExclusions(raw); len(exs) > 0 {
		p.ExclusionRules.ExcludedKeywords = appendUniqueStrs(p.ExclusionRules.ExcludedKeywords, exs...)
	}
	if dms := extractExplicitDecisionMakersForTrack(raw, objective, eduBuyer); len(dms) > 0 {
		p.DecisionMakerTitles = limitSlice(appendUniqueStrs(dms, p.DecisionMakerTitles...), 8)
	}

	// Optional LLM enrichment of structured fields (never fatal if unavailable / 429).
	if llmExtract != nil && ctx != nil && (len(raw) > 80 || (!eduBuyer && objective != ObjectiveCustomers)) {
		enrichTrackWithLLM(ctx, p, raw, llmExtract)
	}

	p.ConciseQuery = buildConciseQueryForProfile(p, raw)
	return p
}

func isRecruitmentBuyerPrompt(raw string) bool {
	low := strings.ToLower(raw)
	return (strings.Contains(low, "recruit") || strings.Contains(low, "hiring") || strings.Contains(low, "talent") || strings.Contains(low, "ats")) &&
		(strings.Contains(low, "companies") || strings.Contains(low, "customers") || strings.Contains(low, "employers") || strings.Contains(low, "teams"))
}

func extractGeography(raw string) GeographyConfig {
	low := strings.ToLower(raw)
	var geo GeographyConfig
	for _, c := range knownCityPatterns {
		if strings.Contains(low, c.match) {
			if !slices.Contains(geo.Cities, c.display) {
				geo.Cities = append(geo.Cities, c.display)
			}
			if c.country != "" && !slices.Contains(geo.Countries, c.country) {
				geo.Countries = append(geo.Countries, c.country)
			}
			if geo.Region == "" {
				geo.Region = c.region
			}
		}
	}
	if states := ExtractIndianStates(raw); len(states) > 0 {
		geo.States = states
		geo.Countries = appendUniqueStrs(geo.Countries, "India")
		if geo.Region == "" {
			geo.Region = "india"
		}
	}
	switch {
	case strings.Contains(low, "india") && geo.Region == "":
		geo.Countries = appendUniqueStrs(geo.Countries, "India")
		geo.Region = "india"
	case (strings.Contains(low, "usa") || strings.Contains(low, "united states")) && geo.Region == "":
		geo.Countries = appendUniqueStrs(geo.Countries, "United States")
		geo.Region = "us"
	case strings.Contains(low, "europe") && geo.Region == "":
		geo.Region = "eu"
	}
	return geo
}

func extractStages(raw string) []string {
	low := strings.ToLower(raw)
	var out []string
	for _, st := range knownStages {
		if strings.Contains(low, st.needle) && !slices.Contains(out, st.label) {
			out = append(out, st.label)
		}
	}
	return out
}

func extractSectorTerms(raw string) (industries, keywords []string) {
	low := strings.ToLower(raw)
	for _, s := range sectorExtractors {
		rx := regexp.MustCompile(`(?i)\b(` + s.pattern + `)\b`)
		if rx.MatchString(low) {
			industries = appendUniqueStrs(industries, s.industry)
			keywords = appendUniqueStrs(keywords, s.keyword)
		}
	}
	return industries, keywords
}

func extractExplicitExclusions(raw string) []string {
	var out []string
	for _, m := range reExcludeClause.FindAllStringSubmatch(raw, -1) {
		if len(m) < 2 {
			continue
		}
		clause := m[1]
		for _, part := range strings.Split(clause, ",") {
			part = strings.TrimSpace(strings.TrimPrefix(part, "and "))
			for _, sub := range strings.Split(part, " and ") {
				tok := strings.ToLower(strings.Trim(sub, " .;:"))
				if len(tok) >= 3 && len(tok) <= 40 && tok != "inventing contact details" {
					out = appendUniqueStrs(out, tok)
				}
			}
		}
	}
	return out
}

var dmDictionary = []struct{ needle, title, scope string }{
	{"vice chancellor", "Vice Chancellor", "edu"},
	{"registrar", "Registrar", "edu"},
	{"controller of examinations", "Controller of Examinations", "edu"},
	{"dean", "Dean", "edu"},
	{"principal", "Principal", "edu_or_investor"},
	{"head of talent", "Head of Talent Acquisition", "customer"},
	{"talent acquisition", "Head of Talent Acquisition", "customer"},
	{"chro", "CHRO", "customer"},
	{"vp engineering", "VP Engineering", "customer"},
	{"vp hr", "VP HR", "customer"},
	{"it/erp head", "CIO", "customer"},
	{"it head", "CIO", "customer"},
	{"cio", "CIO", "customer"},
	{"cto", "CTO", "customer"},
	{"ceo", "CEO", "customer"},
	{"director", "Director", "customer"},
	{"founder", "Founder", "customer"},
	{"managing partner", "Managing Partner", "investor"},
	{"general partner", "General Partner", "investor"},
	{"angel investor", "Angel Investor", "investor"},
	{"partner", "Partner", "investor_or_partner"},
}

func extractExplicitDecisionMakersForTrack(raw, objective string, eduBuyer bool) []string {
	low := strings.ToLower(raw)
	var out []string
	for _, d := range dmDictionary {
		if !strings.Contains(low, d.needle) {
			continue
		}
		switch objective {
		case ObjectiveInvestors:
			if d.scope != "investor" && d.scope != "investor_or_partner" && d.scope != "edu_or_investor" {
				continue
			}
		case ObjectivePartners:
			if d.scope != "investor_or_partner" && d.scope != "customer" {
				continue
			}
		default:
			if eduBuyer {
				if d.scope != "edu" && d.scope != "edu_or_investor" && d.needle != "director" && d.needle != "cio" {
					continue
				}
			} else if d.scope != "customer" {
				continue
			}
		}
		out = appendUniqueStrs(out, d.title)
	}
	return out
}

func enrichTrackWithLLM(ctx context.Context, p *SearchProfile, raw string, llmExtract LLMExtractFunc) {
	prompt := `Analyze this B2B / startup discovery request and extract a clean structured target profile.
Request: ` + "`" + raw + "`" + `

Return JSON with concise arrays (no explanation):
{
  "concise_query": "short 4-8 word web search query to find actual official organization websites (NO listicles)",
  "target_industries": ["concise industry labels"],
  "decision_maker_titles": ["relevant titles"],
  "keywords": ["domain keywords expected on genuine target websites"],
  "excluded_keywords": ["off-target terms to reject"]
}`
	res, err := llmExtract(ctx, prompt, "You extract concise B2B target discovery configurations in JSON.", 300)
	if err != nil || len(res) == 0 {
		return
	}
	if q, _ := res["concise_query"].(string); strings.TrimSpace(q) != "" && len([]rune(q)) <= 90 {
		p.ConciseQuery = cleanWhitespacePrompt(q)
	}
	if xs := strSliceAny(res["target_industries"]); len(xs) > 0 {
		p.TargetIndustries = limitSlice(xs, 4)
	}
	if xs := strSliceAny(res["decision_maker_titles"]); len(xs) > 0 {
		p.DecisionMakerTitles = limitSlice(xs, 7)
	}
	if xs := strSliceAny(res["keywords"]); len(xs) > 0 {
		p.ICPCriteria.Keywords = appendUniqueStrs(p.ICPCriteria.Keywords, xs...)
	}
	if xs := strSliceAny(res["excluded_keywords"]); len(xs) > 0 {
		p.ExclusionRules.ExcludedKeywords = appendUniqueStrs(p.ExclusionRules.ExcludedKeywords, xs...)
	}
}

func strSliceAny(v any) []string {
	xs, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, x := range xs {
		if s, ok := x.(string); ok {
			s = cleanWhitespacePrompt(s)
			if s != "" && len(s) <= 60 {
				out = appendUniqueStrs(out, s)
			}
		}
	}
	return out
}

func buildConciseQueryForProfile(p *SearchProfile, fallbackRaw string) string {
	if p.ConciseQuery != "" {
		return p.ConciseQuery
	}
	if p.EffectiveEntityMode() == EntityEducationalInstitution {
		return leadweb.ConciseEduQuery(fallbackRaw)
	}
	cityPart := ""
	if len(p.Geography.Cities) > 0 {
		cityPart = p.Geography.Cities[0]
	} else if len(p.Geography.States) > 0 {
		cityPart = p.Geography.States[0]
	} else if len(p.Geography.Countries) > 0 {
		cityPart = p.Geography.Countries[0]
	}
	if p.TargetRoleLabel() == TargetRoleInvestor {
		parts := []string{"venture capital", "seed investors"}
		if len(p.InvestmentStage) > 0 {
			parts = []string{p.InvestmentStage[0], "venture capital investors"}
		}
		_, kws := extractSectorTerms(fallbackRaw)
		for _, k := range kws {
			if k == "edtech" || k == "ai" || k == "saas" || k == "fintech" || k == "healthtech" {
				parts = appendUniqueStrs(parts, k)
			}
		}
		if cityPart != "" {
			parts = appendUniqueStrs(parts, cityPart)
		}
		return strings.Join(parts, " ")
	}
	if isRecruitmentBuyerPrompt(fallbackRaw) {
		q := "software technology companies hiring engineers"
		if cityPart != "" {
			q += " " + cityPart
		}
		return q
	}
	if len(p.TargetIndustries) > 0 {
		q := strings.Join(limitSlice(p.TargetIndustries, 2), " ") + " companies"
		if p.TargetRoleLabel() == TargetRolePartner {
			q = strings.Join(limitSlice(p.TargetIndustries, 2), " ") + " partners"
		}
		if cityPart != "" {
			q += " " + cityPart
		}
		return q
	}
	if len([]rune(fallbackRaw)) <= 80 && !strings.ContainsAny(fallbackRaw, "\n\r") {
		return fallbackRaw
	}
	return truncRunes(fallbackRaw, 75)
}

func maybeBuildDualSubProfiles(merged *SearchProfile, raw string) bool {
	obj := strings.ToLower(strings.TrimSpace(merged.Objective))
	if obj != ObjectiveBoth && obj != ObjectiveMultiple && len(merged.TargetTypes) < 2 {
		return false
	}
	wantsCust := obj == ObjectiveBoth || slices.Contains(merged.TargetTypes, TargetRoleCustomer) || slices.Contains(merged.TargetTypes, ObjectiveCustomers)
	wantsInv := obj == ObjectiveBoth || slices.Contains(merged.TargetTypes, TargetRoleInvestor) || slices.Contains(merged.TargetTypes, ObjectiveInvestors)
	wantsPart := slices.Contains(merged.TargetTypes, TargetRolePartner) || slices.Contains(merged.TargetTypes, ObjectivePartners)
	var subs []*SearchProfile
	if wantsCust {
		eduBuyer := reEduBuyerSignal.MatchString(raw) || merged.TargetEntityKind == EntityEducationalInstitution || merged.ICPCriteria.EntityMode == EntityEducationalInstitution
		ct := merged.Clone()
		if eduBuyer {
			ct = mergeProfiles(PresetEducationICloudEMS(), ct)
		} else if ct.ICPCriteria.EntityMode == "" || ct.ICPCriteria.EntityMode == EntityInvestor {
			ct.ICPCriteria.EntityMode = EntityGenericCompany
		}
		ct.Objective = ObjectiveCustomers
		ct.TargetEntityKind = "company"
		if eduBuyer {
			ct.TargetEntityKind = EntityEducationalInstitution
		}
		ct.SubProfiles = nil
		ct.InvestmentStage = nil
		ct.ConciseQuery = ""
		ct.ConciseQuery = buildConciseQueryForProfile(ct, raw)
		subs = append(subs, ct)
	}
	if wantsInv {
		it := mergeProfiles(PresetStartupInvestors(), merged.Clone())
		it.Objective = ObjectiveInvestors
		it.TargetEntityKind = EntityInvestor
		it.ICPCriteria.EntityMode = EntityInvestor
		if len(merged.InvestmentStage) > 0 {
			it.InvestmentStage = slices.Clone(merged.InvestmentStage)
		}
		if len(merged.Geography.Cities) > 0 || len(merged.Geography.Countries) > 0 {
			it.Geography = merged.Geography
		}
		it.SubProfiles = nil
		it.ConciseQuery = ""
		it.ConciseQuery = buildConciseQueryForProfile(it, raw)
		subs = append(subs, it)
	}
	if wantsPart {
		pt := mergeProfiles(PresetChannelPartners(), merged.Clone())
		pt.Objective = ObjectivePartners
		pt.TargetEntityKind = EntityPartner
		pt.ICPCriteria.EntityMode = EntityPartner
		pt.SubProfiles = nil
		pt.ConciseQuery = ""
		pt.ConciseQuery = buildConciseQueryForProfile(pt, raw)
		subs = append(subs, pt)
	}
	if len(subs) >= 2 {
		merged.SubProfiles = subs
		return true
	}
	return false
}

func (p *SearchProfile) isEmpty() bool {
	return p.ProfileID == "" && p.Objective == "" && p.BusinessIdea == "" &&
		len(p.TargetTypes) == 0 && len(p.TargetIndustries) == 0 &&
		len(p.DecisionMakerTitles) == 0 && len(p.InvestmentStage) == 0 &&
		len(p.RequiredFields) == 0 && len(p.Geography.Cities) == 0 &&
		p.Geography.Region == "" && p.ICPCriteria.Description == "" &&
		len(p.ExclusionRules.ExcludedKeywords) == 0
}

func mergeProfiles(base, over *SearchProfile) *SearchProfile {
	out := base.Clone()
	if out == nil {
		out = &SearchProfile{}
	}
	if over.ProfileID != "" {
		out.ProfileID = over.ProfileID
	}
	if over.DiscoveryMode != "" {
		out.DiscoveryMode = over.DiscoveryMode
	}
	if over.Name != "" {
		out.Name = over.Name
	}
	if over.Objective != "" {
		out.Objective = over.Objective
	}
	if over.BusinessIdea != "" {
		out.BusinessIdea = over.BusinessIdea
	}
	if over.ValueProposition != "" {
		out.ValueProposition = over.ValueProposition
	}
	if len(over.TargetTypes) > 0 {
		out.TargetTypes = slices.Clone(over.TargetTypes)
	}
	if over.TargetEntityKind != "" {
		out.TargetEntityKind = over.TargetEntityKind
	}
	if len(over.TargetIndustries) > 0 {
		out.TargetIndustries = slices.Clone(over.TargetIndustries)
	}
	if over.ICPCriteria.Description != "" {
		out.ICPCriteria.Description = over.ICPCriteria.Description
	}
	if len(over.ICPCriteria.Keywords) > 0 {
		out.ICPCriteria.Keywords = appendUniqueStrs(out.ICPCriteria.Keywords, over.ICPCriteria.Keywords...)
	}
	if over.ICPCriteria.EntityMode != "" {
		out.ICPCriteria.EntityMode = over.ICPCriteria.EntityMode
	}
	if over.ICPCriteria.MinCompanySize > 0 {
		out.ICPCriteria.MinCompanySize = over.ICPCriteria.MinCompanySize
	}
	if len(over.ICPCriteria.PreferredSizes) > 0 {
		out.ICPCriteria.PreferredSizes = slices.Clone(over.ICPCriteria.PreferredSizes)
	}
	if len(over.DecisionMakerTitles) > 0 {
		out.DecisionMakerTitles = slices.Clone(over.DecisionMakerTitles)
	}
	if len(over.Geography.Cities) > 0 {
		out.Geography.Cities = slices.Clone(over.Geography.Cities)
	}
	if len(over.Geography.States) > 0 {
		out.Geography.States = slices.Clone(over.Geography.States)
	}
	if len(over.Geography.Countries) > 0 {
		out.Geography.Countries = slices.Clone(over.Geography.Countries)
	}
	if over.Geography.Region != "" {
		out.Geography.Region = over.Geography.Region
	}
	if over.Geography.Strict {
		out.Geography.Strict = true
	}
	if len(over.InvestmentStage) > 0 {
		out.InvestmentStage = slices.Clone(over.InvestmentStage)
	}
	if len(over.RequiredFields) > 0 {
		out.RequiredFields = slices.Clone(over.RequiredFields)
	}
	if len(over.SourcePreferences.PreferredStrategies) > 0 {
		out.SourcePreferences.PreferredStrategies = slices.Clone(over.SourcePreferences.PreferredStrategies)
	}
	if len(over.SourcePreferences.IncludedSources) > 0 {
		out.SourcePreferences.IncludedSources = slices.Clone(over.SourcePreferences.IncludedSources)
	}
	if len(over.SourcePreferences.ExcludedSources) > 0 {
		out.SourcePreferences.ExcludedSources = appendUniqueStrs(out.SourcePreferences.ExcludedSources, over.SourcePreferences.ExcludedSources...)
	}
	if len(over.SourcePreferences.ExcludedCategories) > 0 {
		out.SourcePreferences.ExcludedCategories = appendUniqueStrs(out.SourcePreferences.ExcludedCategories, over.SourcePreferences.ExcludedCategories...)
	}
	if len(over.SourcePreferences.QueryTemplates) > 0 {
		out.SourcePreferences.QueryTemplates = slices.Clone(over.SourcePreferences.QueryTemplates)
	}
	if len(over.ExclusionRules.ExcludedKeywords) > 0 {
		out.ExclusionRules.ExcludedKeywords = appendUniqueStrs(out.ExclusionRules.ExcludedKeywords, over.ExclusionRules.ExcludedKeywords...)
	}
	if len(over.ExclusionRules.ExcludedDomains) > 0 {
		out.ExclusionRules.ExcludedDomains = appendUniqueStrs(out.ExclusionRules.ExcludedDomains, over.ExclusionRules.ExcludedDomains...)
	}
	if over.ExclusionRules.ExcludeDirectories {
		out.ExclusionRules.ExcludeDirectories = true
	}
	if over.ExclusionRules.ExcludeRegulators {
		out.ExclusionRules.ExcludeRegulators = true
	}
	if over.ExclusionRules.ExcludeGenericCategories {
		out.ExclusionRules.ExcludeGenericCategories = true
	}
	if over.ExclusionRules.ExcludeFreeWebmail {
		out.ExclusionRules.ExcludeFreeWebmail = true
	}
	if len(over.Scoring.Weights) > 0 {
		if out.Scoring.Weights == nil {
			out.Scoring.Weights = map[string]int{}
		}
		for k, v := range over.Scoring.Weights {
			out.Scoring.Weights[k] = v
		}
	}
	if over.Scoring.UnverifiedCap > 0 {
		out.Scoring.UnverifiedCap = over.Scoring.UnverifiedCap
	}
	if over.ConciseQuery != "" {
		out.ConciseQuery = over.ConciseQuery
	}
	return out
}

func summarizeIdea(raw string) string {
	s := cleanWhitespacePrompt(raw)
	if idx := strings.Index(s, "."); idx > 20 && idx < 180 {
		return strings.TrimSpace(s[:idx+1])
	}
	return truncRunes(s, 180)
}

func cleanWhitespacePrompt(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func truncRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return strings.TrimSpace(string(rs[:max]))
}

func appendUniqueStrs(dst []string, items ...string) []string {
	for _, it := range items {
		t := strings.TrimSpace(it)
		if t == "" {
			continue
		}
		found := false
		for _, cur := range dst {
			if strings.EqualFold(cur, t) {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, t)
		}
	}
	return dst
}

func toLowerSlice(xs []string) []string {
	out := make([]string, len(xs))
	for i, s := range xs {
		out[i] = strings.ToLower(s)
	}
	return out
}
