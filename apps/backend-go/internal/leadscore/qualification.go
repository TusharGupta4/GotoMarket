package leadscore

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// QualificationState represents the evidence-backed lifecycle state of a lead.
type QualificationState string

const (
	StateDiscovered         QualificationState = "discovered"
	StateVerifiedCompany    QualificationState = "verified_company"
	StatePartiallyQualified QualificationState = "partially_qualified"
	StateQualified          QualificationState = "qualified"
	StateNeedsReview        QualificationState = "needs_review"
	StateRejected           QualificationState = "rejected"
)

// CriterionStatus represents whether a hard requirement is verified, contradicted, or unknown.
type CriterionStatus string

const (
	CriterionVerified     CriterionStatus = "verified"
	CriterionContradicted CriterionStatus = "contradicted"
	CriterionUnknown      CriterionStatus = "unknown"
)

// CriterionEvidence records provenance for a verified or contradicted criterion.
type CriterionEvidence struct {
	SourceURL      string `json:"source_url,omitempty"`
	SourceDomain   string `json:"source_domain,omitempty"`
	Claim          string `json:"claim,omitempty"`
	Excerpt        string `json:"excerpt,omitempty"`
	InvestmentDate string `json:"investment_date,omitempty"`
}

// QualificationAssessment summarizes hard-criteria verification and resulting state.
type QualificationAssessment struct {
	State          QualificationState           `json:"qualification_state"`
	CriteriaStatus map[string]CriterionStatus   `json:"criteria_status"`
	Evidence       map[string]CriterionEvidence `json:"criteria_evidence,omitempty"`
	Module         string                       `json:"module,omitempty"`
}

// ParseEmployeeBandBounds returns conservative [min, max] bounds for a normalized size band.
// Returns (0, 0, false) when unknown; never fabricates headcount from marketing text.
func ParseEmployeeBandBounds(band string) (int, int, bool) {
	switch strings.TrimSpace(strings.ToLower(band)) {
	case "1-10":
		return 1, 10, true
	case "11-50", "10-50":
		return 11, 50, true
	case "51-200":
		return 51, 200, true
	case "201-500":
		return 201, 500, true
	case "500+":
		return 501, 0, true
	}
	switch strings.ToLower(NormalizeBand(band)) {
	case "1-10":
		return 1, 10, true
	case "11-50":
		return 11, 50, true
	case "51-200":
		return 51, 200, true
	case "201-500":
		return 201, 500, true
	case "500+":
		return 501, 0, true
	default:
		return 0, 0, false
	}
}

// EvaluateQualificationState separates entity discovery/verification from hard-criteria qualification
// using the active search module's policy. Unknown requested criteria stay unknown; contradicted hard
// requirements reject; incomplete evidence is never labeled verified or fully qualified.
func EvaluateQualificationState(l Lead, p *searchprofile.SearchProfile, score int) QualificationAssessment {
	get := func(k string) any {
		if l == nil {
			return nil
		}
		v, _ := l.Get(k)
		return v
	}
	prov := parseScoreProvenance(get("field_provenance"))
	websiteVerified := provBool(prov, "website_verified")
	criteria := map[string]CriterionStatus{}
	module := qualificationModule(p)

	if websiteVerified {
		criteria["official_website"] = CriterionVerified
	} else {
		criteria["official_website"] = CriterionUnknown
	}

	if p == nil || p.IsLegacyDefault {
		// Phase 4: low/incomplete scores are never StateRejected without contradictions.
		st := StateDiscovered
		if score >= 30 {
			st = StateQualified
		} else if score > 0 {
			st = StatePartiallyQualified
		}
		return QualificationAssessment{State: st, CriteriaStatus: criteria, Module: module}
	}

	contradicted := false
	unknownHard := false
	mark := func(key string, st CriterionStatus) {
		criteria[key] = st
		switch st {
		case CriterionContradicted:
			contradicted = true
		case CriterionUnknown:
			unknownHard = true
		}
	}

	evidence := map[string]CriterionEvidence{}
	srcURL := strField(get, "source_url")
	if srcURL == "" {
		srcURL = strField(get, "website")
	}
	srcDom := strField(get, "website")
	if od, ok := prov["official_domain"].(string); ok && od != "" {
		srcDom = od
	}
	excerpt := attributedDescription(get)
	if len(excerpt) > 180 {
		excerpt = excerpt[:180]
	}
	markWithEvidence := func(key string, st CriterionStatus) {
		mark(key, st)
		if st == CriterionVerified {
			ev := CriterionEvidence{
				SourceURL:    srcURL,
				SourceDomain: srcDom,
				Claim:        key,
				Excerpt:      excerpt,
			}
			if key == "recent_investment" {
				if ym := reYear4.FindString(excerpt); ym != "" {
					ev.InvestmentDate = ym
				}
			}
			evidence[key] = ev
		}
	}

	autonomousCustomer := isAutonomousCustomerDiscovery(p, module)

	// Org-class contradictions (directories, vendors, funding trackers) reject without
	// inventing positive verification for unknowns.
	applyOrgClassToQualification(prov, module, autonomousCustomer, markWithEvidence)

	switch module {
	case searchprofile.TargetRoleInvestor:
		evaluateInvestorQualification(get, prov, p, markWithEvidence)
	case searchprofile.TargetRoleCompetitor:
		evaluateCompetitorQualification(get, prov, p, markWithEvidence)
	case searchprofile.TargetRolePartner:
		evaluatePartnerQualification(get, prov, p, markWithEvidence)
	case "general":
		evaluateGeneralQualification(get, prov, p, markWithEvidence)
	default: // customer / ICP discovery
		evaluateCustomerQualification(get, prov, p, autonomousCustomer, markWithEvidence)
	}

	// Phase 4 acceptance: StateRejected only for explicit contradictions — never
	// for low score / missing data alone (incomplete → partial / discovered).
	_ = score
	if contradicted {
		return QualificationAssessment{State: StateRejected, CriteriaStatus: criteria, Evidence: evidence, Module: module}
	}
	if !websiteVerified {
		// Autonomous customer only: preserve directory-sourced institutions as partial.
		// Exploratory keeps prior behaviour (discovered when website unverified).
		if autonomousCustomer {
			if class, _ := prov["org_class"].(string); class == searchprofile.ClassPotentialCustomer {
				return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
			}
		}
		return QualificationAssessment{State: StateDiscovered, CriteriaStatus: criteria, Evidence: evidence, Module: module}
	}
	if unknownHard {
		return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
	}
	// Stricter buyer full-qualify gate applies to autonomous Customer Discovery only —
	// Exploratory Search retains prior qualification outcomes.
	if autonomousCustomer {
		class, _ := prov["org_class"].(string)
		if class != searchprofile.ClassPotentialCustomer {
			return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
		}
		if st, ok := criteria["org_class"]; ok && st != CriterionVerified {
			return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
		}
		if st, ok := criteria["icp_relevance"]; ok && st != CriterionVerified {
			return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
		}
	}
	// Investor full qualification requires positive investable-organization evidence.
	// Unknown / non-investable classes stay partial — never auto-rejected here.
	if module == searchprofile.TargetRoleInvestor {
		class, _ := prov["org_class"].(string)
		if !searchprofile.IsInvestableClass(class) {
			return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
		}
		if st, ok := criteria["org_class"]; ok && st != CriterionVerified {
			return QualificationAssessment{State: StatePartiallyQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
		}
	}
	return QualificationAssessment{State: StateQualified, CriteriaStatus: criteria, Evidence: evidence, Module: module}
}

// isAutonomousCustomerDiscovery reports whether the stricter buyer qualification gate applies.
// Exploratory customer searches must not inherit autonomous-only gates.
func isAutonomousCustomerDiscovery(p *searchprofile.SearchProfile, module string) bool {
	if module != searchprofile.TargetRoleCustomer && module != "" && module != "customer" {
		return false
	}
	if p == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(p.DiscoveryMode), "autonomous")
}

func qualificationModule(p *searchprofile.SearchProfile) string {
	if p == nil {
		return searchprofile.TargetRoleCustomer
	}
	role := searchprofile.EffectiveTargetRole(p)
	switch role {
	case searchprofile.TargetRoleInvestor, searchprofile.TargetRoleCompetitor, searchprofile.TargetRolePartner:
		return role
	}
	hr := p.HardRequirements
	// Customer / ICP Discovery: explicit customer objective, buyer ICP, or hard employee/hiring constraints.
	isCustomer := strings.EqualFold(p.Objective, searchprofile.ObjectiveCustomers) ||
		strings.EqualFold(p.Objective, searchprofile.ObjectiveBoth) ||
		strings.TrimSpace(p.BusinessIdea) != "" ||
		strings.TrimSpace(p.ValueProposition) != "" ||
		hr.MinEmployees > 0 || hr.MaxEmployees > 0 || hr.RequireActiveHiring ||
		strings.Contains(strings.ToLower(p.Name), "customer")
	if isCustomer {
		return searchprofile.TargetRoleCustomer
	}
	// General Company Search: market queries with only soft sector/geo cues — no invented hard criteria.
	return "general"
}

func applyOrgClassToQualification(prov map[string]any, module string, autonomousCustomer bool, mark func(string, CriterionStatus)) {
	class, _ := prov["org_class"].(string)
	track := "customer"
	if module == searchprofile.TargetRoleInvestor {
		track = "investor"
	}
	// ClassUnknown: autonomous customer + all investor tracks treat missing investable/
	// buyer evidence as hard-unknown (→ partial). Exploratory customer keeps prior behaviour.
	if class == "" || class == searchprofile.ClassUnknown {
		if track == "investor" || (track == "customer" && autonomousCustomer) {
			mark("org_class", CriterionUnknown)
		}
		return
	}
	if searchprofile.ClassBlocksQualification(class, track) {
		mark("org_class", CriterionContradicted)
		return
	}
	if track == "investor" && searchprofile.IsInvestableClass(class) {
		mark("org_class", CriterionVerified)
		return
	}
	if track == "customer" && class == searchprofile.ClassPotentialCustomer {
		mark("org_class", CriterionVerified)
		return
	}
	if track == "investor" {
		// Non-blocking, non-investable class → unknown (never invents investable evidence).
		mark("org_class", CriterionUnknown)
		return
	}
	if track == "customer" && autonomousCustomer {
		mark("org_class", CriterionUnknown)
	}
}

func evaluateCustomerQualification(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile, autonomousCustomer bool, mark func(string, CriterionStatus)) {
	mark("company_identity", companyIdentityStatus(get, prov))
	hr := p.HardRequirements
	if hr.MinEmployees > 0 || hr.MaxEmployees > 0 {
		mark("employee_size", employeeSizeStatus(get, hr.MinEmployees, hr.MaxEmployees))
	}
	if hr.RequireActiveHiring {
		mark("active_hiring", activeHiringStatus(get))
	}
	if hr.RequireGeoMatch || len(p.Geography.States) > 0 {
		mark("geography", geographyStatus(get, prov, p))
	}
	// Autonomous customer: always assess ICP relevance (generics never satisfy).
	// Exploratory: only when keywords/industries are configured (prior behaviour).
	if autonomousCustomer || len(buyerICPKeywords(p)) > 0 || len(p.TargetIndustries) > 0 {
		mark("icp_relevance", icpRelevanceStatus(get, prov, p))
	}
}

// buyerICPKeywords returns ICP keywords excluding offering:/capability: soft-pref leakage
// and generic corporate stopwords that must not prove buyer relevance alone.
func buyerICPKeywords(p *searchprofile.SearchProfile) []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.ICPCriteria.Keywords))
	for _, kw := range p.ICPCriteria.Keywords {
		low := strings.ToLower(strings.TrimSpace(kw))
		if low == "" || strings.HasPrefix(low, "offering:") || strings.HasPrefix(low, "capability:") {
			continue
		}
		if searchprofile.IsWeakICPKeyword(low) {
			continue
		}
		out = append(out, kw)
	}
	return out
}

func evaluateInvestorQualification(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile, mark func(string, CriterionStatus)) {
	hr := p.HardRequirements
	// Investor Discovery never uses hiring as qualification evidence.
	_ = hr.RequireActiveHiring

	identity := investorIdentityStatus(get, prov)
	mark("investor_identity", identity)
	if identity == CriterionContradicted {
		return
	}
	// Unverified identity must stay insufficient_evidence — do not let article
	// keyword hits verify stage/sector/portfolio criteria.
	if identity != CriterionVerified {
		mark("investment_activity", CriterionUnknown)
		mark("portfolio_or_thesis", CriterionUnknown)
		if hr.RequireStageMatch || len(p.InvestmentStage) > 0 {
			mark("investment_stage", CriterionUnknown)
		}
		if hr.RequireSectorMatch || len(p.TargetIndustries) > 0 || len(p.ICPCriteria.Keywords) > 0 {
			mark("sector_fit", CriterionUnknown)
		}
		if hr.RequireIndiaInvestment || geographyRequestsIndia(p) {
			mark("india_investment", CriterionUnknown)
		}
		if hr.RequireRecentInvestment || hr.RecentInvestmentYears > 0 {
			mark("recent_investment", CriterionUnknown)
		}
		if hr.RequireGeoMatch || len(p.Geography.States) > 0 {
			mark("geography", CriterionUnknown)
		}
		return
	}

	activity := investmentActivityStatus(get, prov)
	mark("investment_activity", activity)

	if hr.RequirePortfolioEvidence || hr.RequireThesisEvidence || true {
		// Portfolio/thesis is always a hard investor criterion once identity is asserted.
		mark("portfolio_or_thesis", portfolioOrThesisStatus(get, prov, hr))
	}
	if hr.RequireStageMatch || len(p.InvestmentStage) > 0 {
		mark("investment_stage", stageMatchStatus(get, prov, p))
	}
	if hr.RequireSectorMatch || len(p.TargetIndustries) > 0 || len(p.ICPCriteria.Keywords) > 0 {
		mark("sector_fit", sectorFitStatus(get, prov, p))
	}
	if hr.RequireIndiaInvestment || geographyRequestsIndia(p) {
		mark("india_investment", indiaInvestmentStatus(get, prov, p))
	}
	if hr.RequireRecentInvestment || hr.RecentInvestmentYears > 0 {
		yrs := hr.RecentInvestmentYears
		if yrs <= 0 {
			yrs = 3
		}
		mark("recent_investment", recentInvestmentStatusWithWindow(get, prov, yrs))
	}
	if hr.RequireGeoMatch || len(p.Geography.States) > 0 {
		mark("geography", geographyStatus(get, prov, p))
	}
}

func evaluateCompetitorQualification(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile, mark func(string, CriterionStatus)) {
	mark("company_identity", companyIdentityStatus(get, prov))
	hr := p.HardRequirements
	if hr.RequireProductOverlap || len(p.ICPCriteria.Keywords) > 0 || len(p.TargetIndustries) > 0 {
		mark("product_overlap", productOverlapStatus(get, prov, p))
	}
	if hr.RequireTargetMarket || hr.RequireGeoMatch || len(p.Geography.Countries) > 0 || len(p.Geography.Cities) > 0 {
		mark("target_market", geographyStatus(get, prov, p))
	}
}

func evaluatePartnerQualification(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile, mark func(string, CriterionStatus)) {
	mark("organization_identity", companyIdentityStatus(get, prov))
	hr := p.HardRequirements
	if hr.RequirePartnerEvidence || true {
		mark("partner_capability", partnerEvidenceStatus(get, prov, p))
	}
	if hr.RequireIndustryFit || len(p.TargetIndustries) > 0 || len(p.ICPCriteria.Keywords) > 0 {
		mark("industry_fit", sectorFitStatus(get, prov, p))
	}
	if hr.RequireGeoMatch || len(p.Geography.States) > 0 {
		mark("geography", geographyStatus(get, prov, p))
	}
}

func evaluateGeneralQualification(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile, mark func(string, CriterionStatus)) {
	// General Company Search: only apply hard requirements the user explicitly extracted.
	hr := p.HardRequirements
	if hr.MinEmployees > 0 || hr.MaxEmployees > 0 {
		mark("employee_size", employeeSizeStatus(get, hr.MinEmployees, hr.MaxEmployees))
	}
	if hr.RequireActiveHiring {
		mark("active_hiring", activeHiringStatus(get))
	}
	if hr.RequireGeoMatch || len(p.Geography.States) > 0 {
		mark("geography", geographyStatus(get, prov, p))
	}
	// Do not invent ICP relevance for general search.
}

func employeeSizeStatus(get func(string) any, minEmp, maxEmp int) CriterionStatus {
	band, _ := get("company_size").(string)
	lo, hi, ok := ParseEmployeeBandBounds(band)
	if !ok {
		return CriterionUnknown
	}
	if (minEmp > 0 && hi > 0 && hi < minEmp) || (maxEmp > 0 && lo > maxEmp) {
		return CriterionContradicted
	}
	return CriterionVerified
}

func activeHiringStatus(get func(string) any) CriterionStatus {
	hs, _ := get("hiring_signals").(string)
	hsLow := strings.ToLower(strings.TrimSpace(hs))
	if hsLow != "" && hsLow != "null" && hsLow != "{}" {
		return CriterionVerified
	}
	return CriterionUnknown
}

func companyIdentityStatus(get func(string) any, prov map[string]any) CriterionStatus {
	if provBool(prov, "website_verified") {
		return CriterionVerified
	}
	company, _ := get("company").(string)
	if strings.TrimSpace(company) == "" {
		return CriterionUnknown
	}
	if leadweb.IsPlatformOrDirectoryName(company) {
		return CriterionContradicted
	}
	if provBool(prov, "directory_only") && isJobBoardOrAggregatorRecord(company, strField(get, "website"), strField(get, "source_url")) {
		return CriterionContradicted
	}
	return CriterionUnknown
}

func isJobBoardOrAggregatorRecord(company, website, sourceURL string) bool {
	c := strings.ToLower(strings.TrimSpace(company))
	for _, prefix := range []string{"jobs.", "careers.", "hiring.", "job.", "career."} {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	for _, raw := range []string{website, sourceURL} {
		dom := strings.ToLower(leadweb.ExtractHostDomain(raw))
		for _, prefix := range []string{"jobs.", "careers.", "hiring."} {
			if strings.HasPrefix(dom, prefix) {
				return true
			}
		}
	}
	return false
}

func investorIdentityStatus(get func(string) any, prov map[string]any) CriterionStatus {
	company, _ := get("company").(string)
	rawDesc, _ := get("description").(string)
	desc := attributedDescription(get)
	website, _ := get("website").(string)
	hay := strings.ToLower(company + " " + desc + " " + website + " " + matchedCriteriaText(prov))

	if isStartupNotInvestor(company, rawDesc, strings.ToLower(company+" "+rawDesc+" "+website)) {
		return CriterionContradicted
	}
	if isInvestorDirectoryOrListicle(company, rawDesc, website) {
		return CriterionContradicted
	}
	if isMediaPublicationOrFundingNews(company, rawDesc, website) {
		return CriterionContradicted
	}
	if hasInvestorIdentityEvidence(company, hay, prov) {
		return CriterionVerified
	}
	if provBool(prov, "website_verified") {
		// Verified website without investor cues stays unknown, never verified-as-investor.
		return CriterionUnknown
	}
	return CriterionUnknown
}

var (
	reNamedInvestorPhrase = regexp.MustCompile(`(?i)\b([A-Z][A-Za-z0-9&.\-]+(?:\s+[A-Z][A-Za-z0-9&.\-]+){0,2})\s+(?:Venture\s+Partners|Ventures|Capital\s+Partners|Capital)\b`)
	reYear4               = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	reOldInvestEvent      = regexp.MustCompile(`(?i)\b(?:invested|led\s+(?:a\s+)?(?:seed|series|round)|last\s+investment)\b[^.]{0,40}\b(19\d{2}|20\d{2})\b`)
)

// attributedDescription returns desc only when it is not a third-party snippet
// describing a different investor organization while omitting the target company's name.
func attributedDescription(get func(string) any) string {
	company := strField(get, "company")
	desc := strField(get, "description")
	if strings.TrimSpace(desc) == "" {
		return ""
	}
	tokens := leadweb.EntityTokens(company, nil)
	descLow := strings.ToLower(desc)
	mentionsSelf := false
	for _, tok := range tokens {
		if len(tok) >= 3 && leadweb.ContainsTokenBoundary(descLow, tok) {
			mentionsSelf = true
			break
		}
	}
	if mentionsSelf {
		return desc
	}
	for _, m := range reNamedInvestorPhrase.FindAllStringSubmatch(desc, -1) {
		if len(m) >= 2 {
			other := strings.ToLower(strings.TrimSpace(m[1]))
			if other != "" && !strings.Contains(strings.ToLower(company), other) {
				// Snippet names a different investor organization and never names the target investor.
				return ""
			}
		}
	}
	return desc
}

func investmentActivityStatus(get func(string) any, prov map[string]any) CriterionStatus {
	company, _ := get("company").(string)
	desc := attributedDescription(get)
	if desc == "" && strField(get, "description") != "" {
		return CriterionUnknown
	}
	hay := strings.ToLower(company + " " + desc + " " + matchedCriteriaText(prov))
	if hasVCAngelOrNetworkEvidence(hay) {
		return CriterionVerified
	}
	if isStartupNotInvestor(company, desc, hay) {
		return CriterionContradicted
	}
	return CriterionUnknown
}

func portfolioOrThesisStatus(get func(string) any, prov map[string]any, hr searchprofile.HardRequirements) CriterionStatus {
	desc := attributedDescription(get)
	if desc == "" && strField(get, "description") != "" {
		return CriterionUnknown
	}
	hay := strings.ToLower(desc + " " + matchedCriteriaText(prov) + " " + strField(get, "specialization"))
	hasPortfolio := containsAny(hay, "portfolio", "our portfolio", "invested in", "investments include", "backed companies")
	hasThesis := containsAny(hay, "thesis", "we invest", "investing in", "investment focus", "focus on early", "seed stage", "series a")
	if hasPortfolio || hasThesis {
		return CriterionVerified
	}
	_ = hr
	return CriterionUnknown
}

func stageMatchStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	if len(p.InvestmentStage) == 0 {
		return CriterionVerified
	}
	hay := strings.ToLower(strField(get, "description") + " " + matchedCriteriaText(prov) + " " + strField(get, "specialization"))

	// Explicit contradictions first — negated stage mentions must not count as matches.
	wantSeed := false
	wantSeriesA := false
	for _, st := range p.InvestmentStage {
		sl := strings.ToLower(st)
		if strings.Contains(sl, "seed") || strings.Contains(sl, "pre-seed") {
			wantSeed = true
		}
		if strings.Contains(sl, "series a") {
			wantSeriesA = true
		}
	}
	if wantSeed && containsAny(hay, "growth only", "late stage only", "no seed", "does not invest in seed", "doesn't invest in seed", "series d only", "growth-only") {
		return CriterionContradicted
	}
	if wantSeriesA && containsAny(hay, "no series a", "does not invest in series a", "seed only", "pre-seed only") {
		return CriterionContradicted
	}

	// Provenance stage: tokens are authoritative positive evidence.
	for _, c := range criteriaStrings(prov) {
		if !strings.HasPrefix(strings.ToLower(c), "stage:") {
			continue
		}
		got := strings.TrimSpace(strings.TrimPrefix(c, "stage:"))
		for _, st := range p.InvestmentStage {
			if strings.EqualFold(got, st) || strings.Contains(strings.ToLower(got), strings.ToLower(st)) ||
				strings.Contains(strings.ToLower(st), strings.ToLower(got)) {
				return CriterionVerified
			}
		}
	}

	matched := false
	for _, st := range p.InvestmentStage {
		s := strings.ToLower(strings.TrimSpace(st))
		if s == "" {
			continue
		}
		if positiveStageMention(hay, s) {
			matched = true
			break
		}
	}
	if matched {
		return CriterionVerified
	}
	return CriterionUnknown
}

func positiveStageMention(hay, stage string) bool {
	stage = strings.TrimSpace(strings.ToLower(stage))
	if stage == "" || !strings.Contains(hay, stage) {
		return false
	}
	// Reject negated contexts around the stage token.
	negations := []string{
		"no " + stage, "not " + stage, "does not invest in " + stage, "doesn't invest in " + stage,
		"do not invest in " + stage, "excluding " + stage, "except " + stage,
	}
	for _, n := range negations {
		if strings.Contains(hay, n) {
			return false
		}
	}
	positives := []string{
		stage + " stage", "invest in " + stage, "investing in " + stage, stage + " investments",
		stage + " fund", stage + " investor", "focus on " + stage, "backing " + stage,
	}
	for _, p := range positives {
		if strings.Contains(hay, p) {
			return true
		}
	}
	// Bare token only when not adjacent to negation words already checked.
	return leadweb.ContainsTokenBoundary(hay, stage)
}

func sectorFitStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	company := strings.ToLower(strField(get, "company"))
	hay := company + " " + strings.ToLower(strField(get, "description")+" "+strField(get, "specialization")+" "+matchedCriteriaText(prov))
	terms := append([]string{}, p.TargetIndustries...)
	terms = append(terms, buyerICPKeywords(p)...)
	if len(terms) == 0 {
		// No substantive ICP terms configured — identity/class gates still apply; do not
		// invent relevance from generic website chrome.
		return CriterionUnknown
	}
	hits := 0
	for _, t := range terms {
		t = strings.ToLower(strings.TrimSpace(t))
		if len(t) < 2 || searchprofile.IsWeakICPKeyword(t) {
			continue
		}
		if leadweb.ContainsTokenBoundary(hay, t) || strings.Contains(hay, t) {
			hits++
		}
	}
	// Independent segment evidence: buyer self-identity in the org name aligned with
	// configured industries / educational entity mode (not generic website chrome).
	if hits == 0 && buyerNameAlignsWithIndustries(company, p) {
		hits++
	}
	if hits > 0 {
		return CriterionVerified
	}
	return CriterionUnknown
}

func buyerNameAlignsWithIndustries(companyLow string, p *searchprofile.SearchProfile) bool {
	if companyLow == "" || p == nil {
		return false
	}
	inds := strings.ToLower(strings.Join(p.TargetIndustries, " "))
	eduName := containsAny(companyLow, "university", "college", "institute", "school", "polytechnic", "academy")
	eduInd := containsAny(inds, "education", "university", "college", "school", "academic", "higher ed", "higher education") ||
		p.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution
	if eduName && eduInd {
		return true
	}
	healthName := containsAny(companyLow, "hospital", "clinic", "medical center", "medical centre")
	healthInd := containsAny(inds, "health", "hospital", "medical", "clinic", "healthcare")
	if healthName && healthInd {
		return true
	}
	return false
}

func indiaInvestmentStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	hay := strings.ToLower(strField(get, "description") + " " + strField(get, "city") + " " + strField(get, "state") + " " + matchedCriteriaText(prov))
	website, _ := get("website").(string)
	dom := leadweb.ExtractHostDomain(website)
	if strings.HasSuffix(dom, ".in") || containsAny(hay, "india", "indian", "bangalore", "bengaluru", "mumbai", "delhi", "hyderabad", "pune", "chennai") {
		return CriterionVerified
	}
	// Explicit contradiction: requested India deployment, evidence says "US-only / no India".
	if containsAny(hay, "no india", "india excluded", "united states only", "us only", "europe only") {
		return CriterionContradicted
	}
	return CriterionUnknown
}

func recentInvestmentStatus(get func(string) any, prov map[string]any) CriterionStatus {
	return recentInvestmentStatusWithWindow(get, prov, 3)
}

func recentInvestmentStatusWithWindow(get func(string) any, prov map[string]any, years int) CriterionStatus {
	desc := attributedDescription(get)
	if desc == "" {
		return CriterionUnknown
	}
	nowYear := time.Now().Year()
	if years <= 0 {
		years = 3
	}
	cutoff := nowYear - years
	hay := desc + " " + strField(get, "investors") + " " + strField(get, "funding_stage")
	for _, m := range reYear4.FindAllString(hay, -1) {
		yr, err := strconv.Atoi(m)
		if err == nil && yr >= cutoff && yr <= nowYear+1 {
			// Ensure year appears in an investment/funding/activity context rather than a generic copyright footer.
			low := strings.ToLower(hay)
			if containsAny(low, "invest", "seed", "series", "round", "raised", "backed", "fund", "portfolio") {
				return CriterionVerified
			}
		}
	}
	if m := reOldInvestEvent.FindStringSubmatch(hay); len(m) == 2 {
		if yr, err := strconv.Atoi(m[1]); err == nil && yr < cutoff {
			return CriterionContradicted
		}
	}
	return CriterionUnknown
}

func productOverlapStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	hay := strings.ToLower(strField(get, "description") + " " + strField(get, "specialization") + " " + matchedCriteriaText(prov))
	terms := append([]string{}, p.ICPCriteria.Keywords...)
	terms = append(terms, p.TargetIndustries...)
	if len(terms) == 0 {
		if containsAny(hay, "competitor", "alternative", "similar to", "vs ", "versus", "crm", "product", "platform", "software") {
			return CriterionVerified
		}
		return CriterionUnknown
	}
	hits := 0
	for _, t := range terms {
		t = strings.ToLower(strings.TrimSpace(t))
		if len(t) >= 2 && (leadweb.ContainsTokenBoundary(hay, t) || strings.Contains(hay, t)) {
			hits++
		}
	}
	if hits > 0 {
		return CriterionVerified
	}
	return CriterionUnknown
}

func partnerEvidenceStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	hay := strings.ToLower(strField(get, "description") + " " + strField(get, "specialization") + " " + matchedCriteriaText(prov) + " " + strField(get, "company"))
	if containsAny(hay, "partner", "reseller", "integrator", "channel", "alliance", "implementation partner", "technology partner", "solutions partner") {
		return CriterionVerified
	}
	if p.HardRequirements.RequirePartnerEvidence {
		return CriterionUnknown
	}
	// Soft partner capability: consulting/systems evidence without explicit partner program.
	if containsAny(hay, "consulting", "consultancy", "systems integrator", "implementation", "solutions") {
		return CriterionVerified
	}
	return CriterionUnknown
}

func geographyStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	if p == nil {
		return CriterionVerified
	}
	if len(p.Geography.States) > 0 {
		return indianStateGeographyStatus(get, prov, p.Geography.States)
	}
	wantCities := p.Geography.Cities
	wantCountries := p.Geography.Countries
	wantRegion := strings.ToLower(strings.TrimSpace(p.Geography.Region))
	if len(wantCities) == 0 && len(wantCountries) == 0 && (wantRegion == "" || wantRegion == "global") {
		return CriterionVerified
	}
	hay := strings.ToLower(strField(get, "city") + " " + strField(get, "state") + " " + strField(get, "description") + " " + matchedCriteriaText(prov))
	website, _ := get("website").(string)
	dom := leadweb.ExtractHostDomain(website)

	matched := false
	for _, c := range wantCities {
		if c != "" && strings.Contains(hay, strings.ToLower(c)) {
			matched = true
			break
		}
	}
	for _, c := range wantCountries {
		cl := strings.ToLower(c)
		if cl == "" {
			continue
		}
		if strings.Contains(hay, cl) {
			matched = true
			break
		}
		if cl == "india" && strings.HasSuffix(dom, ".in") {
			matched = true
			break
		}
		if (cl == "united kingdom" || cl == "uk") && strings.HasSuffix(dom, ".uk") {
			matched = true
			break
		}
		if (cl == "germany" || cl == "netherlands" || cl == "france") && (strings.HasSuffix(dom, ".de") || strings.HasSuffix(dom, ".nl") || strings.HasSuffix(dom, ".fr") || strings.Contains(hay, "europe")) {
			matched = true
			break
		}
	}
	if !matched && wantRegion != "" && wantRegion != "global" {
		switch wantRegion {
		case "india":
			matched = strings.Contains(hay, "india") || strings.HasSuffix(dom, ".in")
		case "us", "na":
			matched = containsAny(hay, "united states", "usa", " america") || strings.HasSuffix(dom, ".us")
		case "eu", "uk":
			matched = containsAny(hay, "europe", "european", "united kingdom", "germany", "netherlands", "france") ||
				strings.HasSuffix(dom, ".uk") || strings.HasSuffix(dom, ".eu") || strings.HasSuffix(dom, ".de") || strings.HasSuffix(dom, ".nl") || strings.HasSuffix(dom, ".fr")
		case "apac":
			matched = containsAny(hay, "asia", "singapore", "australia", "india", "japan")
		case "mena":
			matched = containsAny(hay, "uae", "dubai", "middle east", "saudi")
		}
	}
	if matched {
		return CriterionVerified
	}
	// Contradicted only when evidence clearly points to a different geography under a strict requirement.
	if p.Geography.Strict || p.HardRequirements.RequireGeoMatch {
		if foreignGeoContradiction(hay, dom, wantCountries, wantRegion) {
			return CriterionContradicted
		}
	}
	return CriterionUnknown
}

func indianStateGeographyStatus(get func(string) any, prov map[string]any, targetStates []string) CriterionStatus {
	if gs, _ := prov["geo_status"].(string); gs != "" {
		switch gs {
		case "confirmed_in_state":
			return CriterionVerified
		case "confirmed_out_of_state":
			return CriterionContradicted
		case "unknown":
			return CriterionUnknown
		}
	}
	targetSet := map[string]bool{}
	for _, s := range targetStates {
		if c := searchprofile.CanonicalIndianState(s); c != "" {
			targetSet[c] = true
		}
	}
	if len(targetSet) == 0 {
		return CriterionVerified
	}
	stateVal := strField(get, "state")
	cityVal := strField(get, "city")
	if st := searchprofile.CanonicalIndianState(stateVal); st != "" && targetSet[st] {
		return CriterionVerified
	}
	if st := searchprofile.IndianStateForCity(cityVal); st != "" && targetSet[st] {
		return CriterionVerified
	}
	locText := strings.TrimSpace(strings.Join([]string{strField(get, "address"), cityVal, stateVal}, " "))
	for _, st := range searchprofile.FindIndianStatesInText(locText) {
		if targetSet[st] {
			return CriterionVerified
		}
	}
	bodyText := strings.TrimSpace(strings.Join([]string{strField(get, "company"), strField(get, "description"), strField(get, "notes")}, " "))
	for _, st := range searchprofile.FindIndianStatesInText(bodyText) {
		if targetSet[st] {
			return CriterionVerified
		}
	}
	if st := searchprofile.CanonicalIndianState(stateVal); st != "" && !targetSet[st] {
		return CriterionContradicted
	}
	if st := searchprofile.IndianStateForCity(cityVal); st != "" && !targetSet[st] {
		return CriterionContradicted
	}
	for _, st := range searchprofile.FindIndianStatesInText(locText) {
		if !targetSet[st] {
			return CriterionContradicted
		}
	}
	for _, st := range searchprofile.FindIndianStatesInText(bodyText) {
		if !targetSet[st] {
			return CriterionContradicted
		}
	}
	return CriterionUnknown
}

func icpRelevanceStatus(get func(string) any, prov map[string]any, p *searchprofile.SearchProfile) CriterionStatus {
	if provBool(prov, "directory_only") && !provBool(prov, "website_verified") &&
		!provBool(prov, "email_verified_on_site") && !provBool(prov, "phone_verified_on_site") {
		// Directory-only / job-board records without verified official company evidence
		// cannot receive verified ICP status solely from a listing snippet.
		if isJobBoardOrAggregatorRecord(strField(get, "company"), strField(get, "website"), strField(get, "source_url")) {
			return CriterionUnknown
		}
	}
	return sectorFitStatus(get, prov, p)
}

func foreignGeoContradiction(hay, dom string, wantCountries []string, wantRegion string) bool {
	if containsAny(hay, "india") || strings.HasSuffix(dom, ".in") {
		for _, c := range wantCountries {
			if strings.EqualFold(c, "United States") || strings.EqualFold(c, "USA") {
				return true
			}
		}
		if wantRegion == "us" || wantRegion == "na" {
			return true
		}
	}
	if containsAny(hay, "united states", "usa") && !containsAny(hay, "india") {
		for _, c := range wantCountries {
			if strings.EqualFold(c, "India") {
				return true
			}
		}
		if wantRegion == "india" {
			return true
		}
	}
	return false
}

func geographyRequestsIndia(p *searchprofile.SearchProfile) bool {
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

func isStartupNotInvestor(company, desc, hay string) bool {
	name := strings.ToLower(strings.TrimSpace(company))
	// Individual angel investors are supported even without "Ventures" in the name.
	if containsAny(name, "angel investor", "angel network") || containsAny(hay, "angel investor", "angel network", "syndicate of angels") {
		return false
	}
	if hasVCAngelOrNetworkEvidence(name) {
		return false
	}
	// Startups that raised funding are not investors.
	raised := containsAny(hay, "raised", "raising", "we raised", "our startup", "funded by", "backed by sequoia", "closed our seed", "closed series")
	startupCue := containsAny(name+" "+desc, "startup", "saas", "platform", "product company") ||
		(!containsAny(name, "ventures", "capital", "fund", "partners", "angel", "invest") && raised)
	investorCue := hasInvestorIdentityEvidence(company, hay, nil)
	if startupCue && raised && !investorCue {
		return true
	}
	if containsAny(hay, "we are raising", "looking for investors", "seeking funding") && !investorCue {
		return true
	}
	return false
}

var reInvestorListicleTitle = regexp.MustCompile(`(?i)\b\d+\s+(?:top\s+|best\s+)?(?:vc|venture\s+capital|seed|angel)\s+(?:firms|funds|investors)\b`)

func isInvestorDirectoryOrListicle(company, desc, website string) bool {
	hay := strings.ToLower(company + " " + desc)
	if containsAny(hay, "list of investors", "top vc", "vc firms in", "angel investors in", "best investors", "investor database", "investor directory", "vc database", "vc directory", "curated list", "dealroom", "funding database", "compare cheque size", "compare check size", "compare investors", "investor matching") ||
		reInvestorListicleTitle.MatchString(hay) {
		return true
	}
	if leadweb.IsPlatformOrDirectoryDomain(website) {
		return true
	}
	if leadweb.IsPlatformOrDirectoryName(company) {
		return true
	}
	return false
}

func isMediaPublicationOrFundingNews(company, desc, website string) bool {
	hay := strings.ToLower(company + " " + desc + " " + website)
	if containsAny(strings.ToLower(company), "techcrunch", "yourstory", "inc42", "entrackr", "vccircle", "forbes", "bloomberg", "reuters", "economic times", "media group") {
		return true
	}
	if containsAny(hay, "raises $", "raises seed", "secures funding", "funding round", "press release", "news article", "blog post") &&
		!containsAny(strings.ToLower(company), "ventures", "capital", "fund", "partners", "angel") {
		return true
	}
	dom := strings.ToLower(leadweb.ExtractHostDomain(website))
	if containsAny(dom, "techcrunch.com", "yourstory.com", "inc42.com", "entrackr.com", "vccircle.com", "forbes.com", "bloomberg.com") {
		return true
	}
	return false
}

func hasInvestorIdentityEvidence(company, hay string, prov map[string]any) bool {
	name := strings.ToLower(strings.TrimSpace(company))
	// Name-level investor identity (VC firm, fund, angel, syndicate).
	if containsAny(name, "ventures", "venture capital", " capital", "fund", "partners", "angel", "syndicate", "family office", "holdings", "invest") {
		return true
	}
	domHay := strings.ToLower(hay)
	// Domain cues only when the website itself looks like an investor property.
	if containsAny(domHay, ".vc", "ventures.", "capital.", "angel.") &&
		(provBool(prov, "website_verified") || strings.Contains(domHay, "http")) {
		if containsAny(domHay, "vc", "ventures", "capital", "fund", "angel") {
			// Require more than a generic article URL path.
			if !containsAny(domHay, "/news/", "/blog/", "/article/", "/funding/") {
				if hasVCAngelOrNetworkEvidence(name) || containsAny(name, "invest") {
					return true
				}
			}
		}
	}
	// Provenance may carry explicit investor_identity tags from website verification —
	// never treat free-form keyword: hits from article snippets as verified identity.
	for _, c := range criteriaStrings(prov) {
		cl := strings.ToLower(c)
		if strings.HasPrefix(cl, "investor_identity:") || cl == "website_verified_investor" {
			return true
		}
	}
	// Angel/network phrasing on the company name only (hay may include attributed desc).
	if containsAny(name, "angel investor", "angel network", "angel syndicate") {
		return true
	}
	return false
}

func hasVCAngelOrNetworkEvidence(hay string) bool {
	return containsAny(hay,
		"venture capital", "venture fund", "micro-vc", "micro vc", "angel network", "angel investor",
		"angel investors", "family office", "investment firm", "investment fund", "seed fund",
		"our portfolio", "we invest", "investing in", "general partner", "managing partner",
		"syndicate", "accelerator", "catalyst",
	)
}

func matchedCriteriaText(prov map[string]any) string {
	return strings.Join(criteriaStrings(prov), " ")
}

func criteriaStrings(prov map[string]any) []string {
	if prov == nil {
		return nil
	}
	raw, ok := prov["matched_criteria"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func criteriaHasPrefix(prov map[string]any, prefix string) bool {
	for _, c := range criteriaStrings(prov) {
		if strings.HasPrefix(strings.ToLower(c), strings.ToLower(prefix)) {
			return true
		}
	}
	return false
}

func strField(get func(string) any, key string) string {
	v := get(key)
	switch t := v.(type) {
	case string:
		return t
	default:
		return ""
	}
}

func containsAny(hay string, needles ...string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(hay, n) {
			return true
		}
	}
	return false
}

// StampQualificationProvenance merges qualification_state and criteria_status into a FieldProvenance JSON string.
func StampQualificationProvenance(existing string, qa QualificationAssessment) string {
	m := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		_ = json.Unmarshal([]byte(existing), &m)
	}
	m["qualification_state"] = string(qa.State)
	m["criteria_status"] = qa.CriteriaStatus
	if len(qa.Evidence) > 0 {
		m["criteria_evidence"] = qa.Evidence
	}
	if qa.Module != "" {
		m["qualification_module"] = qa.Module
	}
	b, err := json.Marshal(m)
	if err != nil {
		return existing
	}
	return string(b)
}

// StampOrgClassification merges Phase 3 org classification into field_provenance without
// overwriting historical scores or unrelated provenance keys.
func StampOrgClassification(existing string, oc searchprofile.OrgClassification) string {
	m := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		_ = json.Unmarshal([]byte(existing), &m)
	}
	m["org_class"] = oc.Class
	m["org_class_rationale"] = oc.Rationale
	if len(oc.Evidence) > 0 {
		m["org_class_evidence"] = oc.Evidence
	}
	if oc.SourceURL != "" {
		m["org_class_source_url"] = oc.SourceURL
	}
	b, err := json.Marshal(m)
	if err != nil {
		return existing
	}
	return string(b)
}

// StampIdentityAssessment merges identity resolution fields into field_provenance.
// Distinguishes listing/source domains from canonical official domains without migrations.
func StampIdentityAssessment(existing string, a leadweb.IdentityAssessment) string {
	m := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		_ = json.Unmarshal([]byte(existing), &m)
	}
	if a.SourceURL != "" {
		m["discovery_source_url"] = a.SourceURL
	}
	if a.SourceDomain != "" {
		m["source_domain"] = a.SourceDomain
	}
	if a.ListingDomain != "" {
		m["listing_domain"] = a.ListingDomain
	}
	if a.CanonicalDomain != "" {
		m["canonical_domain"] = a.CanonicalDomain
		m["official_domain"] = a.CanonicalDomain
	}
	m["website_verified"] = a.WebsiteVerified
	// directory_only means an actual listing/directory source — not every verify failure.
	m["directory_only"] = a.DirectoryOnly
	if a.Confidence != "" {
		m["identity_confidence"] = a.Confidence
	}
	if len(a.Evidence) > 0 {
		m["identity_evidence"] = a.Evidence
	}
	if a.Reason != "" {
		m["website_verify_reason"] = a.Reason
	}
	b, err := json.Marshal(m)
	if err != nil {
		return existing
	}
	return string(b)
}

// StampScoreBreakdown merges Phase 4 separate scores + confidence metadata into field_provenance.
func StampScoreBreakdown(existing string, bd ScoreBreakdown) string {
	m := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		_ = json.Unmarshal([]byte(existing), &m)
	}
	scores := map[string]any{
		"primary":      bd.Primary,
		"primary_kind": bd.PrimaryKind,
	}
	if bd.ICPFit != nil {
		scores["icp_fit"] = *bd.ICPFit
	}
	if bd.BuyingIntent != nil {
		scores["buying_intent"] = *bd.BuyingIntent
	}
	if bd.InvestorFit != nil {
		scores["investor_fit"] = *bd.InvestorFit
	}
	// Phase 4 fit dimensions: stamp only when assessed (nil/unknown stays absent).
	if bd.ProductFit != nil {
		scores["product_fit"] = *bd.ProductFit
	}
	if bd.ThesisAlignment != nil {
		scores["thesis_alignment"] = *bd.ThesisAlignment
	}
	if bd.StageAlignment != nil {
		scores["stage_alignment"] = *bd.StageAlignment
	}
	if bd.GeographyAlignment != nil {
		scores["geography_alignment"] = *bd.GeographyAlignment
	}
	m["scores"] = scores
	meta := map[string]any{
		"confidence":        bd.Confidence,
		"data_completeness": bd.Completeness,
	}
	if len(bd.Unknowns) > 0 {
		meta["unknown_factors"] = bd.Unknowns
	}
	if len(bd.Contradictions) > 0 {
		meta["contradictions"] = bd.Contradictions
	}
	m["score_meta"] = meta
	b, err := json.Marshal(m)
	if err != nil {
		return existing
	}
	return string(b)
}

// SkipsHiringQualification reports whether the active profile should skip the hiring_signals stage.
// Investor (and educational) discovery must not treat hiring as qualification evidence.
func SkipsHiringQualification(p *searchprofile.SearchProfile) bool {
	if p == nil || p.IsLegacyDefault {
		return false
	}
	role := searchprofile.EffectiveTargetRole(p)
	if role == searchprofile.TargetRoleInvestor {
		return true
	}
	return p.EffectiveEntityMode() == searchprofile.EntityEducationalInstitution
}
