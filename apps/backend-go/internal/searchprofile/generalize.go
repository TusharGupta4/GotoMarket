package searchprofile

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

const (
	ObjectiveCompetitors = "competitors"
	TargetRoleCompetitor = "competitor"
	PresetIDCompetitors  = "competitors"
)

var (
	reCompetitorSignal     = regexp.MustCompile(`(?i)\b(competitors?|alternatives?|rivals?|competing\s+with|similar\s+(?:companies|startups|products|tools|platforms)\s+(?:to|like))\b`)
	reNumListHead          = regexp.MustCompile(`(?i)^\d[\d,+]*\s+(?:[a-z]+\s+){0,4}(?:startup|startups|saas|ai|companies|company|firms?|agencies?|concepts?|tools?|vacanc(?:y|ies)|jobs?|providers?|vendors?|colleges?|universities|investors?|funds?)\b`)
	reJobListingTitle      = regexp.MustCompile(`(?i)(?:\bjob\s+vacanc(?:y|ies)\b|\bjob\s+posting(?:\s+website)?\b|\bcareer\s+opportunities\b|\bentry[\s-]*level\b|\bwork\s+from\s+home\b|\b(?:ai|ml|saas|software|tech)\s+jobs?\s+in\b|\bhiring\s+(?:for|now|in)\b|\bopenings?\s+(?:at|in|for)\b|^(?:see|apply|browse|find)\s+\d*|^(?:careers?|jobs?)\s*(?:at|with|·|-|:)\s*)`)
	reLocationUSState      = regexp.MustCompile(`^[A-Z][A-Za-z.\s]{1,35},\s*(?:AL|AK|AZ|AR|CA|CO|CT|DE|FL|GA|HI|ID|IL|IN|IA|KS|KY|LA|ME|MD|MA|MI|MN|MS|MO|MT|NE|NV|NH|NJ|NM|NY|NC|ND|OH|OK|OR|PA|RI|SC|SD|TN|TX|UT|VT|VA|WA|WV|WI|WY|DC)$`)
	reUINoiseTitle         = regexp.MustCompile(`(?i)(?:^(?:now|login|sign\s*in|sign\s*up|register|home|about|contact|search|results|untitled|saas|graduate|ai\s+startup|ai\s+based\s+startup|top\s+companies|job\s+posting\s+website|submit\s+pitch|pitch\s+us|apply\s+now)$|^map\s+view\s+of\b|^download\s+.*\bapp\b|\bapp\s+on\s+android\b|\bcustomer\s+care\s+and\s+support(?:\s+services)?$)`)
	reDirListTitle         = regexp.MustCompile(`(?i)(?:^companies\s+(?:database|incorp\w*|registered)\b|^hr\s+head\s+list\b|\bhr\s+contact\s+details\b|^(?:popular|top|best)\s+.*\bcompanies\s+for\b|^the\s+future\s+is\s+yours\b|\bjobs\s+and$|\bblog$|^h1b\s+jobs$)`)
	reEditorialHeadline    = regexp.MustCompile(`(?i)(?:\b(?:raises?|raised|raising)\s+(?:\$|usd)?\s*\d|\bfunding\s+round\b|\bseries\s+[a-e]\s+(?:funding|raise)\b|\bbreaking\b|\breport(?:ed|s)?\b|\bnews\b|\bop-?ed\b|\bopinion\b|\bhow\s+[a-z]+\s+(?:built|raised|scaled)\b)`)
	reServiceCategory      = regexp.MustCompile(`(?i)^(?:software|web|mobile|cloud|ai|ml|it|digital)?\s*(?:development|design|engineering|consulting|staffing|recruitment)?\s*(?:services|solutions|companies|providers|agencies)\s*$`)
	reInvestorProfileNoise = regexp.MustCompile(`(?i)(?:^(?:submit\s+)?pitch(?:\s+deck)?$|^invest(?:ment)?\s+thesis$|^our\s+portfolio$|^portfolio\s+companies$|^dealflow$|^lp\s+login$)`)
	reInvestmentStage      = regexp.MustCompile(`(?i)\b(pre[-\s]*seed|seed|series\s*[a-d]|growth\s+equity|late[-\s]*stage)\b`)
	reURLPathArtifact      = regexp.MustCompile(`(?i)/(?:pitch|careers?|jobs?|blog|news|press|about|contact|login|apply|portfolio|team)(?:/|$|\?)`)

	reCleanLeadingChrome = regexp.MustCompile(`(?i)^(?:life\s+at|working\s+at|work\s+at|overview,\s*|reviews?\s+of|salaries?\s+at|career\s+opportunities\s+at|careers?\s*[·|:\-]\s*|jobs?\s*[·|:\-]\s*|welcome\s+to|about\s+|submit\s+pitch\s+(?:to|at)\s+)\s*`)
	// Directory/funding-chrome glued onto org names: "Company Profile & FundingPrist University".
	reLeadingCompanyProfileFunding = regexp.MustCompile(`(?i)^company\s+profile\s*(?:&|and)\s*funding\s*`)
	reCleanLeadingDirectoryBrand = regexp.MustCompile(`(?i)^(?:zaubacorp|tofler|crunchbase|justdial|sulekha|indiamart|yellowpages|cylex|grotal|fundoodata)(?:(?:\s*[-|:•·]\s*|\s+)(.+)|([A-Z].+))$`)
	reDanglingPrep       = regexp.MustCompile(`(?i)\s+(?:in|at|for|of|with|by|from|to)$`)
	reCleanReviewTail    = regexp.MustCompile(`(?i)(?::\s*culture.*|,\s*culture.*|\s+reviews?(?:\s+in\s+[a-z\s]+)?(?:\s*\(\d+\))?|\s+overview|\s+salary.*)$`)
	reCleanRegistryTail  = regexp.MustCompile(`(?i)\s+(?:financials|company\s+information|company\s+profile|share\s+price|director\s+details|net\s+worth|balance\s+sheet)(?:\s*[-|].*)?$`)
	rePromotionalSuffix  = regexp.MustCompile(`(?i)(?:\s+(?:offers?|offering)\s+\d+\+?\s+(?:program(?:me)?s?|courses?|degrees?)(?:\b.*)?|\s*(?:[-–—|:]\s*|\s+)(?:admissions?\s+open(?:\s+\d{4}(?:[-–]\d{2,4})?)?|apply\s+now|enrol(?:l)?\s+now|(?:best|top|leading|no\.?\s*1|#1)\s+(?:university|college|institute|institution|b-?school)\s+(?:in|of)\b.*))$`)
	reTrailingInLoc      = regexp.MustCompile(`^(.{3,}?)\s+in\s+([A-Z][A-Za-z.\s]{2,40}(?:,\s*[A-Z][A-Za-z.\s]{2,30})?)$`)
	reLeadingParenCity   = regexp.MustCompile(`^\(([A-Za-z.\s]{2,20})\)\s+(.{3,})$`)
)

// PresetCompetitors returns a generalized search profile for competitor and alternative discovery.
func PresetCompetitors() *SearchProfile {
	p := PresetB2BSaaSCustomers()
	p.ProfileID = PresetIDCompetitors
	p.Name = "Competitor Discovery"
	p.Objective = ObjectiveCompetitors
	p.TargetTypes = []string{TargetRoleCompetitor}
	p.TargetEntityKind = "company"
	p.ICPCriteria.EntityMode = EntityGenericCompany
	p.ICPCriteria.Description = "Direct product/market competitors and comparable solution vendors."
	p.DecisionMakerTitles = []string{"CEO", "Founder", "CTO", "CPO", "VP Product", "VP Sales"}
	p.SourcePreferences.ExcludedCategories = []string{"ecommerce", "freelance", "b2b_marketplace"}
	p.ExclusionRules = ExclusionRules{
		ExcludeDirectories:       true,
		ExcludeGenericCategories: true,
		ExcludeFreeWebmail:       true,
	}
	p.HardRequirements.RequireProductOverlap = true
	return p
}

// EffectiveTargetRole returns a normalized role label including competitor discovery.
func EffectiveTargetRole(p *SearchProfile) string {
	if p == nil {
		return TargetRoleCustomer
	}
	if strings.EqualFold(p.Objective, ObjectiveCompetitors) || slices.Contains(p.TargetTypes, TargetRoleCompetitor) {
		return TargetRoleCompetitor
	}
	return p.TargetRoleLabel()
}

// AnalyzePromptSmart classifies ANY user search query (short or long) into an active,
// profile-backed SearchProfile with geography, sector keywords, exclusions, and concise query.
// Unlike AnalyzePrompt, it does not silently downgrade short market searches to IsLegacyDefault.
func AnalyzePromptSmart(ctx context.Context, query string, llmExtract LLMExtractFunc) *SearchProfile {
	raw := cleanWhitespacePrompt(query)
	if raw == "" {
		return PresetB2BSaaSCustomers()
	}

	// Competitor / alternative discovery takes precedence when explicitly requested without investor/edu signals.
	base := AnalyzePrompt(ctx, raw, nil)
	if base != nil && !base.IsLegacyDefault {
		applySmartEnrichments(ctx, base, raw, llmExtract)
		return base
	}

	var p *SearchProfile
	if reCompetitorSignal.MatchString(raw) {
		p = PresetCompetitors()
	} else {
		p = PresetB2BSaaSCustomers()
		p.TargetIndustries = nil // avoid default SaaS placeholder unless query signals SaaS/software
		p.ICPCriteria.Keywords = nil
	}
	p.RawPrompt = raw
	p.IsLegacyDefault = false
	p.BusinessIdea = summarizeIdea(raw)
	applySmartEnrichments(ctx, p, raw, llmExtract)
	return p
}

// ResolveSmart resolves explicit API/profile config or dynamically analyzes the query into a
// non-legacy SearchProfile unless PresetIDLegacy was explicitly requested.
func ResolveSmart(ctx context.Context, query string, explicit *SearchProfile, llmExtract LLMExtractFunc) *SearchProfile {
	if explicit == nil || explicit.isEmpty() {
		return AnalyzePromptSmart(ctx, query, llmExtract)
	}
	if explicit.ProfileID == PresetIDLegacy {
		return Resolve(ctx, query, explicit, llmExtract)
	}
	resolved := Resolve(ctx, query, explicit, llmExtract)
	if resolved != nil && resolved.IsLegacyDefault {
		smart := AnalyzePromptSmart(ctx, query, llmExtract)
		return smart
	}
	if resolved != nil {
		// Autonomous profiles: geography/hard-req enrichments only — never append
		// dynamic sector keywords that reintroduce vendor/solution lexicon.
		if strings.EqualFold(strings.TrimSpace(resolved.DiscoveryMode), "autonomous") {
			applyAutonomousSmartEnrichments(resolved, cleanWhitespacePrompt(query))
		} else {
			applySmartEnrichments(ctx, resolved, cleanWhitespacePrompt(query), llmExtract)
		}
	}
	return resolved
}

func applyAutonomousSmartEnrichments(p *SearchProfile, raw string) {
	if p == nil {
		return
	}
	geo := extractGeographySmart(raw)
	if len(geo.Cities) > 0 {
		p.Geography.Cities = appendUniqueStrs(p.Geography.Cities, geo.Cities...)
	}
	if len(geo.Countries) > 0 {
		p.Geography.Countries = appendUniqueStrs(p.Geography.Countries, geo.Countries...)
	}
	if p.Geography.Region == "" && geo.Region != "" {
		p.Geography.Region = geo.Region
	}
	p.ExclusionRules.ExcludeDirectories = true
	p.ExclusionRules.ExcludeGenericCategories = true
	p.ICPCriteria.Keywords = FilterWeakICPKeywords(p.ICPCriteria.Keywords)
	p.DiscoveryMode = "autonomous"
}

func applySmartEnrichments(ctx context.Context, p *SearchProfile, raw string, llmExtract LLMExtractFunc) {
	if p == nil {
		return
	}
	geo := extractGeographySmart(raw)
	if len(geo.Cities) > 0 {
		p.Geography.Cities = appendUniqueStrs(p.Geography.Cities, geo.Cities...)
	}
	if len(geo.Countries) > 0 {
		p.Geography.Countries = appendUniqueStrs(p.Geography.Countries, geo.Countries...)
	}
	if p.Geography.Region == "" && geo.Region != "" {
		p.Geography.Region = geo.Region
	}
	if p.Geography.Region == "" && len(p.Geography.Countries) == 0 && len(p.Geography.Cities) == 0 {
		p.Geography.Region = "global"
	}

	inds, kws := extractDynamicSectorKeywords(raw, p.Geography)
	if len(p.TargetIndustries) == 0 && len(inds) > 0 {
		p.TargetIndustries = inds
	}
	if len(kws) > 0 {
		p.ICPCriteria.Keywords = appendUniqueStrs(p.ICPCriteria.Keywords, kws...)
	}

	p.ExclusionRules.ExcludeDirectories = true
	p.ExclusionRules.ExcludeGenericCategories = true
	if p.EffectiveEntityMode() != EntityEducationalInstitution {
		p.ExclusionRules.ExcludeFreeWebmail = true
	}
	extractHardRequirements(raw, p)

	if isDigitalOrTechQuery(raw, p.ICPCriteria.Keywords) {
		p.SourcePreferences.ExcludedCategories = appendUniqueStrs(
			p.SourcePreferences.ExcludedCategories,
			"b2b_marketplace", "ecommerce", "freelance",
		)
	}

	if llmExtract != nil && ctx != nil {
		enrichTrackWithLLM(ctx, p, raw, llmExtract)
	}
	if strings.TrimSpace(p.ConciseQuery) == "" || strings.EqualFold(p.ConciseQuery, PresetB2BSaaSCustomers().ConciseQuery) {
		p.ConciseQuery = buildSmartConciseQuery(p, raw)
	}
}

type geoRule struct {
	patterns []string
	country  string
	region   string
}

var smartCountryRules = []geoRule{
	{patterns: []string{"usa", "u.s.a", "u.s.", "united states", "america"}, country: "United States", region: "us"},
	{patterns: []string{"india", "indian"}, country: "India", region: "india"},
	{patterns: []string{"united kingdom", "uk", "u.k.", "britain", "england", "scotland"}, country: "United Kingdom", region: "uk"},
	{patterns: []string{"germany", "deutschland", "german"}, country: "Germany", region: "eu"},
	{patterns: []string{"netherlands", "holland", "dutch"}, country: "Netherlands", region: "eu"},
	{patterns: []string{"france", "french"}, country: "France", region: "eu"},
	{patterns: []string{"canada", "canadian"}, country: "Canada", region: "na"},
	{patterns: []string{"australia", "australian"}, country: "Australia", region: "apac"},
	{patterns: []string{"singapore"}, country: "Singapore", region: "apac"},
	{patterns: []string{"uae", "dubai", "abu dhabi", "united arab emirates"}, country: "United Arab Emirates", region: "mena"},
	{patterns: []string{"europe", "european"}, country: "", region: "eu"},
}

var smartExtraCities = []struct {
	match, display, country, region string
}{
	{"new york", "New York", "United States", "us"},
	{"san francisco", "San Francisco", "United States", "us"},
	{"austin", "Austin", "United States", "us"},
	{"seattle", "Seattle", "United States", "us"},
	{"boston", "Boston", "United States", "us"},
	{"chicago", "Chicago", "United States", "us"},
	{"los angeles", "Los Angeles", "United States", "us"},
	{"london", "London", "United Kingdom", "uk"},
	{"berlin", "Berlin", "Germany", "eu"},
	{"munich", "Munich", "Germany", "eu"},
	{"amsterdam", "Amsterdam", "Netherlands", "eu"},
	{"paris", "Paris", "France", "eu"},
	{"toronto", "Toronto", "Canada", "na"},
	{"sydney", "Sydney", "Australia", "apac"},
	{"singapore", "Singapore", "Singapore", "apac"},
}

func extractGeographySmart(raw string) GeographyConfig {
	geo := extractGeography(raw)
	low := " " + strings.ToLower(cleanWhitespacePrompt(raw)) + " "
	for _, c := range smartExtraCities {
		if containsPhraseBoundary(low, c.match) {
			geo.Cities = appendUniqueStrs(geo.Cities, c.display)
			geo.Countries = appendUniqueStrs(geo.Countries, c.country)
			if geo.Region == "" {
				geo.Region = c.region
			}
		}
	}
	for _, r := range smartCountryRules {
		for _, pat := range r.patterns {
			if containsPhraseBoundary(low, pat) {
				if r.country != "" {
					geo.Countries = appendUniqueStrs(geo.Countries, r.country)
				}
				if geo.Region == "" {
					geo.Region = r.region
				}
				break
			}
		}
	}
	return geo
}

func containsPhraseBoundary(hay, phrase string) bool {
	if phrase == "" {
		return false
	}
	re := regexp.MustCompile(`(?i)(?:^|[^a-z0-9])` + regexp.QuoteMeta(phrase) + `(?:$|[^a-z0-9])`)
	return re.MatchString(hay)
}

var sectorQueryStops = map[string]bool{
	"find": true, "search": true, "looking": true, "for": true, "with": true, "and": true, "the": true,
	"in": true, "of": true, "on": true, "at": true, "to": true, "from": true, "by": true, "as": true,
	"that": true, "are": true, "is": true, "be": true, "have": true, "has": true, "could": true, "can": true,
	"their": true, "this": true, "these": true, "those": true, "an": true, "or": true, "not": true,
	"mid": true, "market": true, "enterprise": true, "employees": true, "employee": true, "size": true,
	"companies": true, "company": true, "startups": true, "startup": true, "firms": true, "firm": true,
	"agencies": true, "agency": true, "businesses": true, "business": true, "vendors": true, "providers": true,
	"solutions": true, "platform": true, "services": true, "team": true, "teams": true, "benefit": true,
	"actively": true, "recent": true, "openings": true, "growing": true, "requirements": true,
	"prioritize": true, "exclude": true, "staffing": true, "recruitment": true, "boards": true, "board": true,
	"directories": true, "directory": true, "listing": true, "websites": true, "website": true,
	"powered": true, "potential": true, "customers": true, "customer": true, "clients": true, "prospects": true,
	"competitors": true, "competitor": true, "alternatives": true, "alternative": true, "similar": true,
	"investors": true, "investor": true, "partners": true, "partner": true, "based": true, "top": true, "best": true,
	"india": true, "indian": true, "usa": true, "us": true, "united": true, "states": true, "europe": true,
	"uk": true, "germany": true, "france": true, "netherlands": true, "global": true,
}

// Generic corporate lexicon that must not prove ICP relevance or inflate buyer scores.
var weakICPKeywords = map[string]bool{
	"solutions": true, "platform": true, "software": true, "enterprise": true,
	"services": true, "careers": true, "team": true, "teams": true, "company": true,
	"companies": true, "business": true, "businesses": true,
}

// IsWeakICPKeyword reports whether a keyword is too generic to establish buyer ICP relevance.
// Reuses sector query stopwords plus an explicit corporate-nav lexicon.
func IsWeakICPKeyword(kw string) bool {
	k := strings.ToLower(strings.TrimSpace(kw))
	if k == "" {
		return true
	}
	if weakICPKeywords[k] || sectorQueryStops[k] {
		return true
	}
	return false
}

// FilterWeakICPKeywords drops generic corporate/stopword keywords from an ICP keyword list.
func FilterWeakICPKeywords(kws []string) []string {
	if len(kws) == 0 {
		return kws
	}
	out := make([]string, 0, len(kws))
	seen := map[string]bool{}
	for _, kw := range kws {
		low := strings.ToLower(strings.TrimSpace(kw))
		if low == "" || IsWeakICPKeyword(low) || seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, kw)
	}
	return out
}

var (
	reEmpRange      = regexp.MustCompile(`(?i)\b(\d{1,5}(?:,\d{3})?)\s*[-–—to]+\s*(\d{1,5}(?:,\d{3})?)\s*employees?\b`)
	reEmpPlus       = regexp.MustCompile(`(?i)\b(\d{1,5}(?:,\d{3})?)\+\s*employees?\b`)
	reRecentYears   = regexp.MustCompile(`(?i)\b(?:last|past)\s+(\d{1,2})\s+years?\b`)
)

func parseCommaInt(s string) int {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func extractHardRequirements(raw string, p *SearchProfile) {
	if p == nil {
		return
	}
	low := strings.ToLower(raw)
	role := EffectiveTargetRole(p)

	// Investor Discovery never invents hiring requirements from "hiring" noise in unrelated text.
	if role != TargetRoleInvestor {
		if m := reEmpRange.FindStringSubmatch(raw); len(m) == 3 {
			lo, hi := parseCommaInt(m[1]), parseCommaInt(m[2])
			if lo > 0 && hi >= lo {
				p.HardRequirements.MinEmployees = lo
				p.HardRequirements.MaxEmployees = hi
				if p.ICPCriteria.MinCompanySize < lo {
					p.ICPCriteria.MinCompanySize = lo
				}
			}
		} else if m := reEmpPlus.FindStringSubmatch(raw); len(m) == 2 {
			if lo := parseCommaInt(m[1]); lo > 0 {
				p.HardRequirements.MinEmployees = lo
				if p.ICPCriteria.MinCompanySize < lo {
					p.ICPCriteria.MinCompanySize = lo
				}
			}
		}
		if strings.Contains(low, "actively hiring") || strings.Contains(low, "hiring ") || strings.Contains(low, "job openings") {
			p.HardRequirements.RequireActiveHiring = true
			for _, roleKW := range []string{"software engineer", "software engineers", "engineer", "engineers", "developer", "developers", "engineering"} {
				if strings.Contains(low, roleKW) {
					p.HardRequirements.HiringRoleKeywords = appendUniqueStrs(p.HardRequirements.HiringRoleKeywords, roleKW)
				}
			}
		}
	}
	if len(p.Geography.Countries) > 0 || len(p.Geography.Cities) > 0 || (p.Geography.Region != "" && p.Geography.Region != "global") {
		p.HardRequirements.RequireGeoMatch = true
	}
	if strings.Contains(low, "exclude") {
		if strings.Contains(low, "staffing") || strings.Contains(low, "recruitment agenc") {
			p.HardRequirements.ExcludeStaffing = true
		}
		if strings.Contains(low, "job board") {
			p.HardRequirements.ExcludeJobBoards = true
		}
	}
	if role == TargetRoleInvestor {
		p.HardRequirements.RequireInvestorEvidence = true
		if m := reRecentYears.FindStringSubmatch(raw); len(m) == 2 {
			if yrs := parseCommaInt(m[1]); yrs > 0 {
				p.HardRequirements.RecentInvestmentYears = yrs
			}
		} else if strings.Contains(low, "documented investments") || strings.Contains(low, "recent investments") || strings.Contains(low, "actively deploying") {
			p.HardRequirements.RecentInvestmentYears = 3
		}
	}
	if strings.Contains(low, "growth") || strings.Contains(low, "growing") {
		p.HardRequirements.SoftPreferences = appendUniqueStrs(p.HardRequirements.SoftPreferences, "company_growth")
	}

	switch role {
	case TargetRoleInvestor:
		p.HardRequirements.RequireInvestorIdentity = true
		p.HardRequirements.RequirePortfolioEvidence = true
		if len(p.InvestmentStage) > 0 || reInvestmentStage.MatchString(low) {
			p.HardRequirements.RequireStageMatch = true
		}
		if len(p.TargetIndustries) > 0 || len(p.ICPCriteria.Keywords) > 0 {
			p.HardRequirements.RequireSectorMatch = true
		}
		if geographyMentionsIndia(p) || strings.Contains(low, "india") {
			p.HardRequirements.RequireIndiaInvestment = true
		}
		if strings.Contains(low, "recent") || strings.Contains(low, "actively investing") || strings.Contains(low, "last 12 months") {
			p.HardRequirements.RequireRecentInvestment = true
		}
		// Never leave hiring flags set for investor modules.
		p.HardRequirements.RequireActiveHiring = false
		p.HardRequirements.HiringRoleKeywords = nil
		p.HardRequirements.MinEmployees = 0
		p.HardRequirements.MaxEmployees = 0
	case TargetRoleCompetitor:
		p.HardRequirements.RequireProductOverlap = true
		p.HardRequirements.RequireTargetMarket = p.HardRequirements.RequireGeoMatch
	case TargetRolePartner:
		p.HardRequirements.RequirePartnerEvidence = true
		if len(p.TargetIndustries) > 0 || len(p.ICPCriteria.Keywords) > 0 {
			p.HardRequirements.RequireIndustryFit = true
		}
	}
}

func geographyMentionsIndia(p *SearchProfile) bool {
	if p == nil {
		return false
	}
	if strings.EqualFold(p.Geography.Region, "india") {
		return true
	}
	for _, c := range p.Geography.Countries {
		if strings.EqualFold(c, "India") {
			return true
		}
	}
	return false
}

func extractDynamicSectorKeywords(raw string, geo GeographyConfig) (industries, keywords []string) {
	industries, keywords = extractSectorTerms(raw)
	geoStops := map[string]bool{}
	for _, c := range geo.Cities {
		for _, w := range strings.Fields(strings.ToLower(c)) {
			geoStops[w] = true
		}
	}
	for _, c := range geo.Countries {
		for _, w := range strings.Fields(strings.ToLower(c)) {
			geoStops[w] = true
		}
	}

	var rawSector []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := strings.ToLower(cur.String())
		cur.Reset()
		if len(tok) < 2 || sectorQueryStops[tok] || geoStops[tok] || isAllDigitsStr(tok) {
			return
		}
		keywords = appendUniqueStrs(keywords, tok)
		if len(rawSector) < 4 {
			rawSector = appendUniqueStrs(rawSector, strings.Title(tok)) //nolint:staticcheck // short ASCII display labels
		}
	}
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()

	// Add standard paired synonyms so general queries match real-world phrasing reliably.
	low := strings.ToLower(raw)
	if strings.Contains(low, "healthcare") && !slices.Contains(keywords, "healthtech") {
		keywords = appendUniqueStrs(keywords, "healthtech", "health", "clinical", "medical")
	}
	if strings.Contains(low, "logistics") {
		keywords = appendUniqueStrs(keywords, "supply chain", "freight", "shipping", "warehousing")
	}
	if strings.Contains(low, "cybersecurity") || strings.Contains(low, "cyber security") {
		keywords = appendUniqueStrs(keywords, "security", "cyber", "infosec", "threat")
	}
	if strings.Contains(low, "crm") {
		keywords = appendUniqueStrs(keywords, "sales", "pipeline", "customer relationship")
	}
	if len(industries) == 0 && len(rawSector) > 0 {
		industries = appendUniqueStrs(industries, strings.Join(rawSector, " "))
	}
	return industries, limitSlice(keywords, 12)
}

func isDigitalOrTechQuery(raw string, kws []string) bool {
	low := strings.ToLower(raw + " " + strings.Join(kws, " "))
	for _, sig := range []string{"saas", "software", "ai", "cybersecurity", "crm", "fintech", "healthtech", "cloud", "api", "developer", "devops", "b2b platform", "erp"} {
		if leadweb.ContainsTokenBoundary(low, sig) {
			return true
		}
	}
	return false
}

func buildSmartConciseQuery(p *SearchProfile, raw string) string {
	if len([]rune(raw)) <= 80 && !strings.ContainsAny(raw, "\n\r") {
		return raw
	}
	return buildConciseQueryForProfile(p, raw)
}

func isAllDigitsStr(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

// CleanEntityCandidate removes review/directory/registry/location framing from a raw
// discovered company title, returning the normalized brand name and any extracted city.
func CleanEntityCandidate(rawName, sourceURL, source string) (cleanName string, extractedCity string) {
	s := cleanWhitespacePrompt(rawName)
	if s == "" {
		return "", ""
	}
	if m := reLeadingParenCity.FindStringSubmatch(s); len(m) == 3 {
		tag := strings.TrimSpace(m[1])
		switch strings.ToLower(tag) {
		case "hyd":
			extractedCity = "Hyderabad"
		case "blr", "bengaluru", "bangalore":
			extractedCity = "Bangalore"
		case "del", "ncr":
			extractedCity = "Delhi"
		case "bom", "mumbai":
			extractedCity = "Mumbai"
		case "pune":
			extractedCity = "Pune"
		case "nyc":
			extractedCity = "New York"
		case "sf":
			extractedCity = "San Francisco"
		default:
			extractedCity = tag
		}
		s = strings.TrimSpace(m[2])
	}
	if stripped := strings.TrimSpace(reLeadingCompanyProfileFunding.ReplaceAllString(s, "")); stripped != s && len([]rune(stripped)) >= 3 {
		s = stripped
	}
	s = reCleanLeadingChrome.ReplaceAllString(s, "")
	if m := reCleanLeadingDirectoryBrand.FindStringSubmatch(s); len(m) == 3 {
		rest := strings.TrimSpace(m[1])
		if rest == "" {
			rest = strings.TrimSpace(m[2])
		}
		if len([]rune(rest)) >= 4 {
			s = rest
		}
	}
	s = reCleanReviewTail.ReplaceAllString(s, "")
	s = reCleanRegistryTail.ReplaceAllString(s, "")
	s = StripPromotionalSuffix(s)
	s = leadweb.CleanTitleSegment(s)

	if m := reTrailingInLoc.FindStringSubmatch(s); len(m) == 3 {
		candLeft := leadweb.CleanTitleSegment(m[1])
		loc := strings.TrimSpace(m[2])
		// Keep " in <City>" stripped so official website search and dedup operate on the company name.
		if len([]rune(candLeft)) >= 3 {
			s = candLeft
			if extractedCity == "" {
				// Use city token before comma when ", State" follows.
				extractedCity = strings.TrimSpace(strings.Split(loc, ",")[0])
			}
		}
	} else if (strings.HasPrefix(source, "registry") || source == "directory") && strings.Contains(s, ",") {
		if idx := strings.LastIndex(s, ","); idx > 3 {
			left := leadweb.CleanTitleSegment(s[:idx])
			right := strings.TrimSpace(s[idx+1:])
			rLow := strings.ToLower(strings.Trim(right, "."))
			legalAfterComma := map[string]bool{
				"inc": true, "llc": true, "ltd": true, "llp": true, "lp": true, "corp": true, "co": true,
				"pvt ltd": true, "private limited": true, "gmbh": true, "bv": true, "b.v": true, "ag": true, "sa": true, "sas": true,
			}
			if right != "" && !legalAfterComma[rLow] && len(strings.Fields(right)) <= 2 && !hasDigit(right) && len([]rune(left)) >= 4 {
				// Reject pure "City, ST" location strings downstream rather than stripping state into a "company".
				if !reLocationUSState.MatchString(s) {
					if isExplicitGeoLocation(right) {
						s = left
						if extractedCity == "" {
							extractedCity = right
						}
					} else if isCoInvestorOrOrgFragment(right) {
						// Preserve primary entity name without polluting City with a co-investor or org name.
						s = left
					}
				}
			}
		}
	}
	s = leadweb.CleanTitleSegment(s)
	s = strings.TrimSpace(strings.TrimRight(s, " ·|-:"))
	if strings.HasSuffix(s, ", .") || strings.HasSuffix(s, " .") {
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, ", ."), " ."))
	}
	return s, extractedCity
}

// StripPromotionalSuffix removes recognizable marketing/promotional taglines appended
// to an organization's listing title while preserving the core organization name.
func StripPromotionalSuffix(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	stripped := strings.TrimSpace(strings.TrimRight(rePromotionalSuffix.ReplaceAllString(s, ""), " ·|-–—:"))
	if len([]rune(stripped)) >= 4 {
		return stripped
	}
	return s
}

func hasDigit(s string) bool {
	for _, r := range s {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

var knownCityTokens = map[string]bool{
	"bangalore": true, "bengaluru": true, "mumbai": true, "delhi": true, "new delhi": true,
	"hyderabad": true, "pune": true, "chennai": true, "kolkata": true, "ahmedabad": true,
	"gurgaon": true, "gurugram": true, "noida": true, "jaipur": true, "kochi": true,
	"chandigarh": true, "surat": true, "indore": true, "nagpur": true, "coimbatore": true, "meerut": true,
	"vadodara": true, "lucknow": true, "bhopal": true, "patna": true, "nashik": true, "rajkot": true,
	"ludhiana": true, "kanpur": true, "faridabad": true, "ghaziabad": true, "thane": true, "navi mumbai": true,
	"bhubaneswar": true, "visakhapatnam": true, "mysore": true, "mysuru": true, "thiruvananthapuram": true,
	"india": true, "usa": true, "uk": true, "united states": true, "united kingdom": true,
	"new york": true, "san francisco": true, "austin": true, "seattle": true, "boston": true,
	"chicago": true, "los angeles": true, "london": true, "berlin": true, "munich": true,
	"amsterdam": true, "paris": true, "singapore": true, "dubai": true, "toronto": true, "sydney": true,
}

var orgSuffixTokens = map[string]bool{
	"capital": true, "ventures": true, "venture": true, "partners": true, "partner": true,
	"fund": true, "funds": true, "invest": true, "investments": true, "angels": true,
	"labs": true, "tech": true, "technologies": true, "solutions": true, "systems": true,
	"software": true, "advisors": true, "consulting": true, "services": true, "group": true,
	"holdings": true, "network": true,
}

func isCoInvestorOrOrgFragment(s string) bool {
	for _, w := range strings.Fields(strings.ToLower(strings.TrimSpace(s))) {
		if orgSuffixTokens[w] {
			return true
		}
	}
	return false
}

func isExplicitGeoLocation(s string) bool {
	if isCoInvestorOrOrgFragment(s) {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(s))
	if knownCityTokens[low] {
		return true
	}
	geo := extractGeographySmart(s)
	return len(geo.Cities) > 0 || len(geo.Countries) > 0
}

var genericCategoryTokens = map[string]bool{
	"ai": true, "ml": true, "artificial": true, "intelligence": true,
	"saas": true, "software": true, "cloud": true, "data": true, "big": true,
	"crm": true, "erp": true, "hrm": true, "b2b": true, "b2c": true,
	"cyber": true, "cybersecurity": true, "infosec": true, "security": true,
	"logistics": true, "supply": true, "chain": true, "freight": true, "transport": true,
	"healthcare": true, "healthtech": true, "medical": true, "clinical": true, "health": true,
	"fintech": true, "edtech": true, "medtech": true, "proptech": true, "insurtech": true,
	"tech": true, "technology": true, "technologies": true, "digital": true, "it": true,
	"startup": true, "startups": true, "company": true, "companies": true, "firm": true, "firms": true,
	"agency": true, "agencies": true, "service": true, "services": true, "solution": true, "solutions": true,
	"provider": true, "providers": true, "vendor": true, "vendors": true, "supplier": true, "suppliers": true,
	"consultant": true, "consultants": true, "consulting": true, "consultancy": true,
	"staffing": true, "recruitment": true, "recruiting": true, "hr": true, "human": true, "resources": true,
	"manpower": true, "placement": true, "outsourcing": true, "payroll": true, "hiring": true,
	"executive": true, "technical": true, "senior": true, "junior": true, "lead": true, "manager": true,
	"engineer": true, "engineers": true, "developer": true, "developers": true, "analyst": true,
	"job": true, "jobs": true, "vacancy": true, "vacancies": true, "career": true, "careers": true,
	"opening": true, "openings": true, "position": true, "posting": true, "concepts": true, "website": true,
	"based": true, "top": true, "best": true, "leading": true, "trusted": true, "verified": true,
	"global": true, "international": true, "local": true, "online": true, "free": true, "new": true, "now": true,
	"system": true, "systems": true, "platform": true, "platforms": true, "tool": true, "tools": true,
	"product": true, "products": true, "management": true, "enterprise": true, "business": true,
	"entry": true, "level": true, "remote": true, "hybrid": true, "full": true, "time": true,
	"graduate": true, "fresher": true, "intern": true, "internship": true,
	"overview": true, "reviews": true, "review": true, "salary": true, "culture": true, "financials": true,
	"india": true, "indian": true, "usa": true, "us": true, "uk": true, "europe": true,
	"bangalore": true, "bengaluru": true, "mumbai": true, "delhi": true, "hyderabad": true,
	"pune": true, "chennai": true, "noida": true, "gurgaon": true, "gurugram": true,
	"kolkata": true, "ahmedabad": true, "nederland": true, "amsterdam": true, "london": true, "berlin": true,
	"co": true, "co.": true, "ltd": true, "pvt": true, "private": true, "limited": true,
	"llp": true, "llc": true, "inc": true, "corp": true, "corporation": true, "group": true,
	"development": true, "design": true, "web": true, "engineering": true, "roles": true, "role": true,
	"application": true, "applications": true, "trends": true, "blog": true, "guide": true, "list": true,
	"in": true, "of": true, "for": true, "and": true, "the": true, "at": true, "near": true, "to": true, "on": true, "or": true,
}

func hasDistinctiveBrandToken(name string) bool {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		if len(w) < 2 || isAllDigitsStr(w) {
			continue
		}
		if !genericCategoryTokens[w] {
			return true
		}
	}
	return false
}

// ValidateEntityCandidate applies generalized entity-hygiene validation across all
// profiles and commercial searches without query-specific hardcoding.
func ValidateEntityCandidate(company, website, description string, p *SearchProfile) (bool, string) {
	c := cleanWhitespacePrompt(company)
	if len([]rune(c)) < 2 {
		return false, "name_too_short"
	}
	if strings.Contains(c, "...") || strings.Contains(c, "…") {
		return false, "truncated_title"
	}
	if reNumListHead.MatchString(c) {
		return false, "article_or_listicle_title"
	}
	if reJobListingTitle.MatchString(c) {
		return false, "job_board_listing"
	}
	if reLocationUSState.MatchString(c) {
		return false, "location_not_company"
	}
	if reUINoiseTitle.MatchString(c) || reDanglingPrep.MatchString(c) || reDirListTitle.MatchString(c) {
		return false, "generic_ui_or_page_title"
	}
	if reInvestorProfileNoise.MatchString(c) {
		return false, "investor_page_artifact"
	}
	if reServiceCategory.MatchString(c) {
		return false, "service_category_page"
	}
	if reEditorialHeadline.MatchString(c) && !hasDistinctiveBrandToken(c) {
		return false, "editorial_or_funding_headline"
	}
	if leadweb.IsPlatformOrDirectoryName(c) {
		return false, "directory_or_platform_title"
	}
	if !hasDistinctiveBrandToken(c) {
		return false, "generic_category_or_role"
	}
	// URL-path artifacts (/pitch, /careers) must not become the entity identity when the
	// candidate name is just the path segment.
	if website != "" && reURLPathArtifact.MatchString(website) {
		pathLeaf := pathLeafLabel(website)
		if pathLeaf != "" && strings.EqualFold(strings.TrimSpace(c), pathLeaf) {
			return false, "url_path_artifact_name"
		}
	}

	if p != nil && !p.IsLegacyDefault {
		if website != "" && p.EffectiveEntityMode() != EntityEducationalInstitution && leadweb.IsGovOrAcademicDomain(website) {
			return false, "gov_or_academic_portal"
		}
		hay := strings.ToLower(c + " " + description + " " + website)
		if p.HardRequirements.ExcludeJobBoards {
			if strings.Contains(hay, "job board") || strings.Contains(hay, "every open it job") || strings.Contains(hay, "curated list of companies actively hiring") {
				return false, "excluded_job_board"
			}
		}
		if p.HardRequirements.ExcludeStaffing {
			if strings.Contains(hay, "overseas consultants") || strings.Contains(hay, "recruitment agency") || strings.Contains(hay, "staffing firm") || strings.Contains(hay, "talk to our hiring experts") {
				return false, "excluded_staffing_or_recruitment"
			}
		}
		return ValidateEntity(c, website, description, p)
	}
	return true, ""
}

func pathLeafLabel(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	} else {
		return ""
	}
	s = strings.Trim(s, "/")
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, "/")
	leaf := parts[len(parts)-1]
	leaf = strings.ReplaceAll(leaf, "-", " ")
	leaf = strings.ReplaceAll(leaf, "_", " ")
	return strings.TrimSpace(leaf)
}
