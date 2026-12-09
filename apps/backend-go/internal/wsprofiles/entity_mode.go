package wsprofiles

import (
	"regexp"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Optional explicit entity mode keys accepted on TargetData / SoftPreferences /
// HardRequirements JSON (no schema migration — workspace_profiles.data is JSONB).
const (
	targetEntityModeKey = "entity_mode"
)

var (
	// Buyer-segment cues for educational institutions (not seller/product language).
	reEduBuyerSegment = regexp.MustCompile(`(?i)\b(universit(?:y|ies)|colleges?|higher\s+education\s+institutions?|degree[\s-]?granting|deemed\s+universit|polytechnics?|institutes?\s+of\s+(?:technology|management|engineering)|engineering\s+colleges?)\b`)
	reHigherEducationPhrase = regexp.MustCompile(`(?i)\bhigher\s+education\b`)
	// Buyer-segment cues for healthcare institutions.
	reHealthBuyerSegment = regexp.MustCompile(`(?i)\b(hospitals?|clinics?|healthcare\s+institutions?|medical\s+colleges?|nursing\s+homes?|health\s+systems?)\b`)
	// Decision-maker titles that indicate institutional buyers (education).
	reEduDecisionMaker = regexp.MustCompile(`(?i)\b(registrar|vice[\s-]?chancellor|dean\b|provost|principal\b|controller\s+of\s+examinations)\b`)
	// Capability / product-problem language that must NOT drive EntityMode or primary SERP templates.
	reCapabilityKeyword = regexp.MustCompile(`(?i)\b(erp|timetable|time[\s-]?table|scheduling\s+software|campus\s+management\s+software|education\s+management\s+software|academic\s+(?:administration|management)|student\s+information|sis\b|saas\b|software|platform|module|workflow|dashboard|analytics|automation|implementation|digital\s+transformation|curriculum\s+management|faculty\s+workload|institutional\s+dashboards?|examination\s+(?:management|automation)|student\s+attendance|question\s+bank|question[\s-]?paper|assessment\s+design|bloom'?s?\s+taxonomy|co[\s/-]?po\s+mapping|on[\s-]?screen\s+evaluation|outcome[\s-]?based\s+education|\bobe\b)\b`)
)

// ResolveCustomerEntityMode chooses EntityMode for autonomous Customer discovery.
// It reflects the intended buyer organization — never the seller's industry or product.
//
// Precedence:
//  1. Explicit entity_mode on TargetData / soft_preferences / hard_requirements
//  2. Clear buyer-segment / institution-type / decision-maker evidence
//  3. Safe fallback: generic_company
func ResolveCustomerEntityMode(target TargetData) string {
	if mode := explicitEntityMode(target); mode != "" {
		return mode
	}
	if looksLikeEducationalBuyer(target) {
		return searchprofile.EntityEducationalInstitution
	}
	// Healthcare institution inference is reserved for clear buyer segments only.
	// No dedicated EntityMode constant exists yet — fall through to generic_company
	// so hospital websites are not accidentally treated as academic TLDs.
	_ = reHealthBuyerSegment
	return searchprofile.EntityGenericCompany
}

func explicitEntityMode(target TargetData) string {
	if mode := normalizeEntityMode(target.EntityMode); mode != "" {
		return mode
	}
	if target.SoftPreferences != nil {
		if mode := normalizeEntityMode(asString(target.SoftPreferences[targetEntityModeKey])); mode != "" {
			return mode
		}
	}
	if target.HardRequirements != nil {
		if mode := normalizeEntityMode(asString(target.HardRequirements[targetEntityModeKey])); mode != "" {
			return mode
		}
	}
	return ""
}

func normalizeEntityMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case searchprofile.EntityEducationalInstitution, "college", "university", "educational", "education_institution":
		return searchprofile.EntityEducationalInstitution
	case searchprofile.EntityGenericCompany, "company", "commercial", "generic":
		return searchprofile.EntityGenericCompany
	case searchprofile.EntityInvestor, "vc", "fund":
		// Customer track must never inherit investor mode from mistyped strategy JSON.
		return ""
	case searchprofile.EntityPartner:
		return searchprofile.EntityPartner
	default:
		return ""
	}
}

func looksLikeEducationalBuyer(target TargetData) bool {
	// Prefer buyer segments and institution_type — never seller sectors alone
	// (EdTech/SaaS sectors describe the vendor, not the buyer).
	for _, seg := range target.TargetSegments {
		if reEduBuyerSegment.MatchString(seg) {
			return true
		}
	}
	if target.SoftPreferences != nil {
		instType := asString(target.SoftPreferences["institution_type"])
		if reEduBuyerSegment.MatchString(instType) || reHigherEducationPhrase.MatchString(instType) {
			return true
		}
	}
	eduDM := 0
	for _, dm := range target.DecisionMakers {
		if reEduDecisionMaker.MatchString(dm) {
			eduDM++
		}
	}
	// Require either multiple institutional titles or one title plus institutional prose.
	notes := strings.TrimSpace(target.Notes + " " + target.AIRationale)
	notesHit := reEduBuyerSegment.MatchString(notes)
	if eduDM >= 2 && notesHit {
		return true
	}
	if eduDM >= 1 && notesHit && len(target.TargetSegments) == 0 {
		// Incomplete strategies with clear institutional DMs + prose, no segments yet.
		return true
	}
	return false
}

// IsDiscoveryCapabilityKeyword reports product/capability language that must not
// become a primary buyer-discovery SERP template.
func IsDiscoveryCapabilityKeyword(kw string) bool {
	low := strings.ToLower(strings.TrimSpace(kw))
	if low == "" {
		return true
	}
	if looksLikeCustomerModuleTemplate(low) {
		return true
	}
	// Pure institutional buyer phrases are NOT capabilities.
	if reEduBuyerSegment.MatchString(low) && !reCapabilityKeyword.MatchString(low) {
		return false
	}
	return reCapabilityKeyword.MatchString(low)
}

// buyerIndustryForDiscovery picks an industry label suitable for buyer SERP queries.
// Skips seller-side sectors (SaaS, Education Technology) when educational buyers are targeted.
func buyerIndustryForDiscovery(biz BusinessData, target TargetData, entityMode string) string {
	if entityMode == searchprofile.EntityEducationalInstitution {
		for _, s := range target.Sectors {
			low := strings.ToLower(strings.TrimSpace(s))
			if low == "" {
				continue
			}
			if strings.Contains(low, "saas") || strings.Contains(low, "software") ||
				strings.Contains(low, "edtech") || strings.Contains(low, "education technology") {
				continue
			}
			if strings.Contains(low, "higher education") || strings.Contains(low, "education") {
				return sanitizeQueryFragment(s)
			}
		}
		return "Higher Education"
	}
	return firstOr(target.Sectors, firstOr(biz.Industries, ""))
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	default:
		return ""
	}
}

// ApplyCustomerEntityModeToProfile stamps EntityMode / TargetEntityKind and
// entity-aware source exclusions onto an autonomous customer SearchProfile.
func ApplyCustomerEntityModeToProfile(p *searchprofile.SearchProfile, mode string) {
	if p == nil {
		return
	}
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = searchprofile.EntityGenericCompany
	}
	p.ICPCriteria.EntityMode = mode
	switch mode {
	case searchprofile.EntityEducationalInstitution:
		p.TargetEntityKind = searchprofile.EntityEducationalInstitution
		// Category-based exclusions — not provider-name hardcoding.
		p.SourcePreferences.ExcludedCategories = appendUnique(
			p.SourcePreferences.ExcludedCategories,
			"b2b_marketplace",
			"saas_directory",
			"review",
		)
		// Coaching / generic listing directories that contaminate HEI identity.
		// Category "directory" alone is too broad (may include useful institutional dirs);
		// exclude known coaching-marketplace providers by name metadata.
		p.SourcePreferences.ExcludedSources = appendUnique(
			p.SourcePreferences.ExcludedSources,
			"urbanpro", "bark", "thumbtack",
		)
	default:
		if p.TargetEntityKind == "" || p.TargetEntityKind == searchprofile.EntityInvestor {
			p.TargetEntityKind = "company"
		}
	}
}
