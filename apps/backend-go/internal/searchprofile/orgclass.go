package searchprofile

import (
	"regexp"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

// Organization classification labels (Phase 3 quality). Ambiguous → ClassUnknown.
const (
	// Customer-track classes
	ClassPotentialCustomer = "potential_customer"
	ClassCompetitorVendor  = "competitor_vendor"
	ClassGovernmentBody    = "government_body"
	ClassDirectory         = "directory"
	ClassIrrelevant        = "irrelevant"
	ClassUnknown           = "unknown"

	// Investor-track classes
	ClassGenuineVC         = "genuine_vc"
	ClassAngelInvestor     = "angel_investor"
	ClassCorporateVC       = "corporate_vc"
	ClassAccelerator       = "accelerator"
	ClassInvestmentFirm    = "investment_firm"
	ClassInvestorDirectory = "investor_directory"
	ClassFundingTracker    = "funding_tracker"
	ClassPortfolioCompany  = "portfolio_company"
)

// OrgClassification is an evidence-backed organization class decision.
type OrgClassification struct {
	Class     string   `json:"class"`
	Rationale string   `json:"rationale"`
	Evidence  []string `json:"evidence,omitempty"`
	SourceURL string   `json:"source_url,omitempty"`
}

var (
	reSoftwareVendorCue = regexp.MustCompile(`(?i)\b((?:university|campus|college|school)\s+erp|erp\s+software|school\s+software|timetable\s+software|campus\s+(?:erp|management\s+software)|student\s+information\s+system\s+(?:software|vendor|product)|saas\s+for\s+(?:schools|colleges|universities)|academic\s+(?:management|scheduling)\s+software|software\s+(?:vendor|company|product)|we\s+(?:build|sell|provide)\s+(?:software|platform)|edtech\s+platform\s+for\s+institutions)\b`)
	reTimetableProduct  = regexp.MustCompile(`(?i)\b((?:school|class|academic)\s+time[\s-]?tables?\s+(?:generator|software|app|system|tool)|timetables?\s+(?:generator|software|app|system|tool)|automatic\s+timetables?)\b`)
	// Audience/selling cues aimed at institutional buyers or explicit product commerce.
	// Do NOT treat bare "for enterprises" + SaaS as vendor — that rejects legitimate SaaS buyers.
	reVendorPositioning = regexp.MustCompile(`(?i)\b(?:for\s+(?:schools|colleges|universities|institutions|hospitals|clinics)|pricing|book\s+a\s+(?:free\s+)?demo|request\s+a\s+demo|start\s+free\s+trial|free\s+trial|our\s+product|our\s+platform|our\s+solution|software\s+product|saas\s+product|get\s+a\s+quote|plans\s+&\s+pricing)\b`)
	reRailwayTimetable  = regexp.MustCompile(`(?i)\b(railway\s+timetable|train\s+timetable|irctc|rail\s+enquiry|pnr\s+status|train\s+schedule)\b`)
	reGovernmentBody    = regexp.MustCompile(`(?i)\b(ministry\s+of|government\s+of|dept\.?\s+of|department\s+of|municipal\s+corporation|public\s+sector\s+undertaking|\bpsu\b|nic\.in|gov\.in)\b`)
	reFundingTracker    = regexp.MustCompile(`(?i)\b(funding\s+tracker|startup\s+funding\s+news|deal\s+tracker|raises?\s+\$|funding\s+database|crunchbase|tracxn|pitchbook\s+list)\b`)
	reAmbitionNoise     = regexp.MustCompile(`(?i)\b(ambitionbox|glassdoor|comparably|levels\.fyi|culture,\s*salary|reviews?\s+in\s+|work\s+culture|interview\s+questions)\b`)
	reAcceleratorCue    = regexp.MustCompile(`(?i)\b(accelerator|incubator|y\s*combinator|\byc\b|techstars|startup\s+school)\b`)
	reCorporateVCCue    = regexp.MustCompile(`(?i)\b(corporate\s+venture|cvc\b|strategic\s+investment\s+arm|venture\s+arm)\b`)
	rePortfolioCompany  = regexp.MustCompile(`(?i)\b(our\s+portfolio|portfolio\s+company|we\s+raised|backed\s+by|series\s+[a-c]\s+startup|founders?\s+of\b)\b`)
	reInvestmentFirm    = regexp.MustCompile(`(?i)\b(investment\s+(?:firm|company|group)|asset\s+management|private\s+equity|\bpe\b\s+firm|family\s+office)\b`)
	// Self-identity institution tokens — must appear in the organization name itself.
	reBuyerSelfIdentity = regexp.MustCompile(`(?i)\b(university|universities|college|colleges|institute|institution|school|hospital|clinic|municipality|polytechnic|academy)\b`)
	// Internal-system language on buyer sites (not evidence of selling software).
	reInternalSystemMention = regexp.MustCompile(`(?i)\b(?:our|using|uses|used|implemented|implementing|through\s+(?:our|the)|via\s+(?:our|the)|access\s+(?:\w+\s+)?through\s+(?:our|the))\s+(?:erp|sis|timetable|campus\s+management)\b`)
)

// ClassifyOrganization assigns an evidence-backed class for the active discovery track.
// Single generic keywords alone never decide; ambiguous cases stay ClassUnknown.
//
// Listing/source URLs are provenance — they must not override a non-listing official
// website when deciding whether the organization itself is a directory.
func ClassifyOrganization(company, website, description, sourceURL string, p *SearchProfile) OrgClassification {
	c := leadweb.CleanTitleSegment(company)
	websiteDom := leadweb.ExtractHostDomain(website)
	sourceDom := leadweb.ExtractHostDomain(sourceURL)
	officialDom := websiteDom
	if officialDom == "" {
		// No official website yet — listing host may be all we have (directory-only).
		officialDom = sourceDom
	}

	listingDom := ""
	if leadweb.IsPlatformOrDirectoryDomain(sourceDom) {
		listingDom = sourceDom
	}
	if leadweb.IsPlatformOrDirectoryDomain(websiteDom) {
		listingDom = websiteDom
	}

	// Organization-focused hay: name + description + official domain only.
	// Do NOT fold listing sourceURL into org identity when an official site exists.
	orgHay := strings.ToLower(strings.TrimSpace(c + " " + description + " " + officialDom))
	if websiteDom == "" && sourceDom != "" {
		orgHay = strings.ToLower(strings.TrimSpace(c + " " + description + " " + sourceDom + " " + sourceURL))
	}

	src := strings.TrimSpace(sourceURL)
	if src == "" {
		src = strings.TrimSpace(website)
	}

	out := OrgClassification{Class: ClassUnknown, Rationale: "insufficient_identity_evidence", SourceURL: src}

	if len([]rune(c)) < 2 {
		out.Class = ClassIrrelevant
		out.Rationale = "empty_or_short_name"
		return out
	}
	if strings.Contains(c, "...") || strings.Contains(c, "…") {
		out.Class = ClassUnknown
		out.Rationale = "truncated_title_needs_research"
		return out
	}

	track := "customer"
	if p != nil && EffectiveTargetRole(p) == TargetRoleInvestor {
		track = "investor"
	}

	// Pure listing / no independent official website → directory.
	// Exception: named buyer institutions (e.g. "University of Delhi", "Narula Institute of Technology")
	// discovered via LinkedIn/Indeed/registries without a resolved website yet stay
	// eligible for buyer self-identity classification (partially_qualified, never directory-blocked).
	officialIsListing := officialDom != "" && leadweb.IsPlatformOrDirectoryDomain(officialDom)
	hasIndependentOfficial := websiteDom != "" && !leadweb.IsPlatformOrDirectoryDomain(websiteDom)
	if !hasIndependentOfficial {
		buyerSelf := track == "customer" && looksLikeBuyerSelfIdentity(c) &&
			!leadweb.IsPlatformOrDirectoryName(c) && !reGenericArticleOrListicle.MatchString(c) &&
			!reAmbitionNoise.MatchString(orgHay)
		if !buyerSelf && (officialIsListing || leadweb.IsPlatformOrDirectoryName(c) ||
			reGenericArticleOrListicle.MatchString(c) || reAmbitionNoise.MatchString(orgHay)) {
			out.Class = ClassDirectory
			if track == "investor" {
				out.Class = ClassInvestorDirectory
			}
			out.Rationale = "directory_or_review_aggregator"
			out.Evidence = append(out.Evidence, "domain_or_title_directory_cue")
			if listingDom != "" {
				out.Evidence = append(out.Evidence, "listing_domain:"+listingDom)
			}
			if reAmbitionNoise.MatchString(orgHay) {
				out.Evidence = append(out.Evidence, "ambitionbox_or_review_noise")
			}
			return out
		}
	}
	// Official non-listing website: ignore AmbitionBox/listing noise in sourceURL.
	// AmbitionBox culture text in description without official identity still handled above.

	if track == "investor" {
		return classifyInvestorOrg(c, officialDom, orgHay, description, out)
	}
	return classifyCustomerOrg(c, officialDom, orgHay, description, out)
}

func classifyCustomerOrg(company, dom, hay, description string, out OrgClassification) OrgClassification {
	if reRailwayTimetable.MatchString(hay) {
		out.Class = ClassIrrelevant
		out.Rationale = "railway_timetable_site"
		out.Evidence = []string{"railway_timetable_cue"}
		return out
	}
	// Indian state/central universities & govt colleges often use .gov.in/.gov domains or
	// mention "Government of ..." on their homepage; preserve them when the org name
	// itself is an institution (and not a ministry/department/commission).
	if (reGovernmentBody.MatchString(hay) || strings.HasSuffix(dom, ".gov.in") || strings.HasSuffix(dom, ".gov")) &&
		!(looksLikeBuyerSelfIdentity(company) && !reGovernmentBody.MatchString(strings.ToLower(company))) {
		out.Class = ClassGovernmentBody
		out.Rationale = "government_or_ministry_identity"
		out.Evidence = []string{"government_cue"}
		return out
	}
	// Software vendors / timetable products competing as "customers".
	// Require education/product-specific cues — generic SaaS companies are not auto-vendors.
	vendorHits := 0
	if reSoftwareVendorCue.MatchString(hay) {
		vendorHits++
		out.Evidence = append(out.Evidence, "software_vendor_cue")
	}
	if reTimetableProduct.MatchString(hay) {
		vendorHits++
		out.Evidence = append(out.Evidence, "timetable_product_cue")
	}
	if strings.Contains(hay, "erp") && (strings.Contains(hay, "software") || strings.Contains(hay, "vendor") ||
		strings.Contains(hay, "solutions")) &&
		(reSoftwareVendorCue.MatchString(hay) || strings.Contains(hay, "campus") ||
			strings.Contains(hay, "university") || strings.Contains(hay, "college") ||
			strings.Contains(hay, "school")) {
		vendorHits++
		out.Evidence = append(out.Evidence, "erp_vendor_cue")
	}
	if reVendorPositioning.MatchString(hay) && (reSoftwareVendorCue.MatchString(hay) || reTimetableProduct.MatchString(hay)) {
		vendorHits++
		out.Evidence = append(out.Evidence, "vendor_positioning_cue")
	}
	selfBuyer := looksLikeBuyerSelfIdentity(company)
	// Vendor product evidence outranks institution-like brand tokens
	// (e.g. "SchoolSoft" selling software is not a buyer).
	// Institutions that merely mention internal ERP/timetable systems are NOT vendors
	// unless strong product-selling evidence is present.
	if vendorHits >= 1 {
		if selfBuyer {
			if !strongVendorProductEvidence(hay) || reInternalSystemMention.MatchString(hay) && !reVendorPositioning.MatchString(hay) {
				out.Evidence = append(out.Evidence, "internal_system_mention_not_vendor")
			} else {
				out.Class = ClassCompetitorVendor
				out.Rationale = "vendor_brand_not_buyer_self_identity"
				out.Evidence = append(out.Evidence, "institution_token_in_vendor_brand")
				return out
			}
		} else {
			out.Class = ClassCompetitorVendor
			out.Rationale = "software_vendor_not_buyer"
			return out
		}
	}
	if reGenericCatPlural.MatchString(company) || reGenericJobHeadline.MatchString(company) ||
		reGenericArticleOrListicle.MatchString(company) {
		out.Class = ClassIrrelevant
		out.Rationale = "category_or_job_headline"
		return out
	}
	// Positive buyer cues require self-identity in the organization name itself.
	if selfBuyer {
		out.Class = ClassPotentialCustomer
		out.Rationale = "buyer_self_identity"
		out.Evidence = append(out.Evidence, "buyer_name_self_identity")
		return out
	}
	if dom != "" && !leadweb.IsPlatformOrDirectoryDomain(dom) {
		out.Class = ClassUnknown
		out.Rationale = "named_org_needs_research"
		out.Evidence = append(out.Evidence, "has_domain")
		return out
	}
	out.Class = ClassUnknown
	out.Rationale = "ambiguous_organization"
	return out
}

// strongVendorProductEvidence requires selling/product cues beyond bare system nouns.
// A university saying "through our ERP portal" is not a vendor.
func strongVendorProductEvidence(hay string) bool {
	if reInternalSystemMention.MatchString(hay) && !reVendorPositioning.MatchString(hay) {
		return false
	}
	selling := reVendorPositioning.MatchString(hay) ||
		strings.Contains(hay, "we build") || strings.Contains(hay, "we sell") ||
		strings.Contains(hay, "we provide") || strings.Contains(hay, "software vendor") ||
		strings.Contains(hay, "saas for")
	if !selling {
		// Product-noun cues alone are enough only for non-institution brands
		// (caller gates self-identity separately).
		return reSoftwareVendorCue.MatchString(hay) || reTimetableProduct.MatchString(hay)
	}
	return reSoftwareVendorCue.MatchString(hay) || reTimetableProduct.MatchString(hay) ||
		strings.Contains(hay, "software") || strings.Contains(hay, "saas") ||
		strings.Contains(hay, "erp") || strings.Contains(hay, "platform")
}

func classifyInvestorOrg(company, dom, hay, description string, out OrgClassification) OrgClassification {
	if isInvestorDirectoryLabel(company, description, dom) || reInvestorDirectoryCue.MatchString(hay) {
		out.Class = ClassInvestorDirectory
		out.Rationale = "investor_directory_or_listicle"
		out.Evidence = []string{"directory_cue"}
		return out
	}
	// EDGAR Form D issuers raise capital; they are not investor funds.
	if strings.Contains(hay, "edgar_issuer") || strings.Contains(hay, "form d issuer") ||
		(strings.Contains(hay, "sec.gov") && strings.Contains(hay, "form d")) {
		out.Class = ClassPortfolioCompany
		out.Rationale = "edgar_issuer_not_investor"
		out.Evidence = []string{"edgar_form_d_issuer"}
		return out
	}
	if reFundingTracker.MatchString(hay) || isMediaOrFundingNewsEntity(company, description, dom) {
		out.Class = ClassFundingTracker
		out.Rationale = "funding_tracker_or_news"
		out.Evidence = []string{"funding_tracker_or_media_cue"}
		return out
	}
	if reAmbitionNoise.MatchString(hay) {
		out.Class = ClassIrrelevant
		out.Rationale = "review_site_noise"
		out.Evidence = []string{"ambitionbox_or_review_noise"}
		return out
	}
	if isStartupRaisedFundingNotInvestor(company, description, hay) ||
		(rePortfolioCompany.MatchString(hay) && !nameOrDomainInvestorEvidence(company, dom)) {
		out.Class = ClassPortfolioCompany
		out.Rationale = "portfolio_or_startup_not_fund"
		out.Evidence = []string{"portfolio_or_raised_funding_cue"}
		return out
	}
	if reAcceleratorCue.MatchString(company) || (reAcceleratorCue.MatchString(hay) && nameOrDomainInvestorEvidence(company, dom)) {
		out.Class = ClassAccelerator
		out.Rationale = "accelerator_or_incubator_identity"
		out.Evidence = []string{"accelerator_cue"}
		return out
	}
	if reCorporateVCCue.MatchString(hay) && nameOrDomainInvestorEvidence(company, dom) {
		out.Class = ClassCorporateVC
		out.Rationale = "corporate_venture_identity"
		out.Evidence = []string{"corporate_vc_cue", "name_or_domain_investor"}
		return out
	}
	if reAngelIndividual.MatchString(company) || (personNamedInvestorLead(company) && reAngelIndividual.MatchString(description)) {
		out.Class = ClassAngelInvestor
		out.Rationale = "angel_investor_identity"
		out.Evidence = []string{"angel_cue"}
		return out
	}
	if isAmbiguousArticleTitleWithoutFundIdentity(company, description, dom) {
		out.Class = ClassUnknown
		out.Rationale = "ambiguous_article_organization"
		out.Evidence = []string{"article_title_without_fund_identity"}
		return out
	}
	if nameOrDomainInvestorEvidence(company, dom) || (strings.HasPrefix(strings.TrimSpace(description), "Curated venture investor") && dom != "") {
		if reInvestmentFirm.MatchString(hay) && !reInvestorStrong.MatchString(company) {
			out.Class = ClassInvestmentFirm
			out.Rationale = "investment_firm_identity"
			out.Evidence = []string{"investment_firm_cue", "name_or_domain_investor"}
			return out
		}
		out.Class = ClassGenuineVC
		out.Rationale = "venture_fund_identity"
		out.Evidence = []string{"name_or_domain_investor"}
		return out
	}
	// Generic VC keyword density in description alone is insufficient.
	if reInvestorStrong.MatchString(description) && !reInvestorStrong.MatchString(company) && !domainHasInvestorCue(dom) {
		out.Class = ClassUnknown
		out.Rationale = "generic_vc_keywords_only"
		out.Evidence = []string{"description_vc_keywords_insufficient"}
		return out
	}
	out.Class = ClassUnknown
	out.Rationale = "ambiguous_investor_organization"
	return out
}

// looksLikeBuyerSelfIdentity requires institution/buyer tokens in the organization name itself.
// Legal form alone ("Pvt Ltd", "Inc.") and industry nouns in description/audience copy are insufficient.
func looksLikeBuyerSelfIdentity(company string) bool {
	return reBuyerSelfIdentity.MatchString(strings.TrimSpace(company))
}

// ClassBlocksQualification reports whether an org class should prevent qualification
// for the given track (ambiguous/unknown never auto-rejects).
func ClassBlocksQualification(class, track string) bool {
	switch track {
	case "investor":
		switch class {
		case ClassInvestorDirectory, ClassFundingTracker, ClassPortfolioCompany, ClassDirectory, ClassIrrelevant:
			return true
		}
	default:
		switch class {
		case ClassCompetitorVendor, ClassGovernmentBody, ClassDirectory, ClassIrrelevant:
			return true
		}
	}
	return false
}

// IsInvestableClass reports investor classes that may proceed to qualification.
func IsInvestableClass(class string) bool {
	switch class {
	case ClassGenuineVC, ClassAngelInvestor, ClassCorporateVC, ClassAccelerator, ClassInvestmentFirm:
		return true
	}
	return false
}
