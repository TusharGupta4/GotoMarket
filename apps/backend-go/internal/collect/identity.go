package collect

import (
	"strings"
	"unicode"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// applyCanonicalCompanyName adopts a verified website OrgName only when it is
// compatible with the original discovery identity. Never replaces a person with
// an organisation, and never swaps one organisation for an unrelated one.
func applyCanonicalCompanyName(l *Lead, canonical, source string) {
	if l == nil {
		return
	}
	can := strings.TrimSpace(canonical)
	orig := strings.TrimSpace(l.Company)
	if can == "" || strings.EqualFold(orig, can) {
		return
	}
	adopt, reason := shouldAdoptCanonicalName(orig, can)
	patch := map[string]any{
		"identity_source":            source,
		"canonical_name_candidate":   can,
		"original_entity_name":       orig,
		"identity_adopted_canonical": adopt,
		"identity_decision_reason":   reason,
	}
	if adopt {
		l.Company = can
		patch["identity_preserved"] = false
	} else {
		patch["identity_preserved"] = true
	}
	setLeadFieldProvenance(l, patch)
}

func shouldAdoptCanonicalName(original, canonical string) (bool, string) {
	orig := strings.TrimSpace(original)
	can := strings.TrimSpace(canonical)
	if can == "" {
		return false, "empty_canonical"
	}
	if orig == "" || strings.Contains(orig, "...") || strings.Contains(orig, "…") {
		return true, "expand_truncated_or_empty"
	}
	if strings.EqualFold(orig, can) {
		return false, "identical"
	}
	origPerson := looksLikePersonName(orig)
	canPerson := looksLikePersonName(can)
	if origPerson && !canPerson {
		return false, "person_not_replaced_by_org"
	}
	if !origPerson && canPerson {
		return false, "org_not_replaced_by_person"
	}
	if entityNamesShareDistinctiveToken(orig, can) {
		return true, "shared_entity_token"
	}
	// Legal suffix / punctuation only differences.
	if normalizeEntityKey(orig) == normalizeEntityKey(can) {
		return true, "normalized_equal"
	}
	return false, "unrelated_entity"
}

// entityNamesShareDistinctiveToken requires a shared brand token of length >= 4
// (or exact equality for length-3 tokens). Short colliding stems like "iit"/"iiit"
// must not justify adopting another institution's identity.
func entityNamesShareDistinctiveToken(a, b string) bool {
	ta := leadweb.EntityTokens(a, nil)
	tb := leadweb.EntityTokens(b, nil)
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	set := map[string]bool{}
	for _, t := range ta {
		if len(t) >= 4 {
			set[t] = true
		}
	}
	for _, t := range tb {
		if len(t) >= 4 && set[t] {
			return true
		}
	}
	// Exact length-3 token equality only (not substring).
	set3 := map[string]bool{}
	for _, t := range ta {
		if len(t) == 3 {
			set3[t] = true
		}
	}
	for _, t := range tb {
		if len(t) == 3 && set3[t] {
			return true
		}
	}
	return false
}

// ListingCanonicalConflict reports whether a discovery listing name and a candidate
// official website clearly identify different organisations.
func ListingCanonicalConflict(listingName, canonicalName, website string) bool {
	listingName = strings.TrimSpace(listingName)
	canonicalName = strings.TrimSpace(canonicalName)
	if listingName == "" || website == "" {
		return false
	}
	if leadweb.IsPlatformOrDirectoryDomain(website) {
		return false
	}
	cleanedListing := leadweb.CleanEduEntityTitle(leadweb.StripInstitutionalDescriptors(listingName))
	if cleanedListing == "" {
		cleanedListing = leadweb.StripInstitutionalDescriptors(listingName)
	}
	if cleanedListing == "" {
		cleanedListing = listingName
	}
	if leadweb.SoftAcronymDomainMatch(cleanedListing, website) || leadweb.SoftAcronymDomainMatch(listingName, website) {
		return false
	}
	// Coaching / marketplace listing titles must not adopt campus websites.
	if ok, _ := leadweb.EduEntityVerdict(cleanedListing, "", ""); !ok {
		if reason := coachingOrListingReason(listingName); reason != "" || coachingOrListingReason(cleanedListing) != "" {
			return true
		}
	}
	can := canonicalName
	if can == "" {
		can = cleanedListing
	}
	if strings.EqualFold(cleanedListing, can) || strings.EqualFold(listingName, can) {
		return false
	}
	adopt, reason := shouldAdoptCanonicalName(cleanedListing, can)
	if adopt || reason == "identical" {
		return false
	}
	if entityNamesShareDistinctiveToken(cleanedListing, can) {
		return false
	}
	// Distinctive tokens of listing vs domain label (allow short brand prefixes:
	// "mit"→"mitwpu", "rv"→"rvce"; never mid-string "iit" inside "iiitp").
	dom := leadweb.RegistrableDomain(leadweb.ExtractHostDomain(website))
	domLabel := strings.ToLower(strings.Split(dom, ".")[0])
	tokens := leadweb.EntityTokens(cleanedListing, nil)
	for _, tok := range tokens {
		if len(tok) < 2 {
			continue
		}
		if len(tok) <= 4 {
			if domLabel == tok || strings.HasPrefix(domLabel, tok) {
				return false
			}
			continue
		}
		if domLabel == tok || leadweb.ContainsTokenBoundary(domLabel, tok) || strings.Contains(domLabel, tok) {
			return false
		}
	}
	return true
}

// flipHTTPScheme toggles https↔http for thin official sites that only answer on one scheme.
func flipHTTPScheme(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(low, "https://"):
		return "http://" + raw[len("https://"):]
	case strings.HasPrefix(low, "http://"):
		return "https://" + raw[len("http://"):]
	default:
		return ""
	}
}

// shouldNeedsReviewWebsite routes borderline institution-domain mismatches to human review
// instead of silently discarding the lead at quality_gate. Never uses TLD alone as proof
// of legitimacy; requires supporting identity evidence and preserves foreign-entity guards.
func shouldNeedsReviewWebsite(l *Lead, site string, id leadweb.PageIdentity, reason string, tr *searchprofile.SearchProfile) bool {
	if l == nil || strings.TrimSpace(site) == "" {
		return false
	}
	dom := hostOf(site)
	if dom == "" || leadweb.IsPlatformOrDirectoryDomain(dom) {
		return false
	}
	if tr != nil && leadweb.MatchesDomainList(dom, tr.ExclusionRules.ExcludedDomains) {
		return false
	}
	// Preserve foreign-entity and India geography protections.
	if tr != nil && !tr.IsLegacyDefault {
		if scope, _ := ClassifyIndiaGeoEntityScope(l); scope == "foreign_rep_office" {
			return false
		}
		if v := judgeLeadGeography(l, "", tr); !v.keep {
			return false
		}
	}
	switch reason {
	case "website_name_mismatch", "website_body_only_mention", "website_listing_or_directory_page",
		"directory_or_platform_title", "website_unfetched", "identity_preserved_foreign_org_page",
		"website_not_educational":
		// continue — soft identity/content mismatches stay reviewable for genuine HEIs
	default:
		return false
	}

	company := strings.TrimSpace(l.Company)
	eduVerdictOK, _ := leadweb.EduEntityVerdict(company, site, "")
	if !eduVerdictOK {
		return false
	}

	officialTLD := leadweb.IsOfficialInstitutionDomain(site)
	head := strings.ToLower(id.Title + " " + id.OgTitle + " " + id.H1 + " " + id.OrgName + " " + id.SiteName)
	city := strings.ToLower(strings.TrimSpace(l.City))
	acronymHit := leadweb.SoftAcronymDomainMatch(company, site)
	brandHit := false
	for _, tok := range leadweb.DistinctiveEduTokens(company) {
		if len(tok) >= 4 && strings.Contains(head, tok) {
			brandHit = true
			break
		}
	}

	if officialTLD {
		if acronymHit || brandHit {
			return true
		}
		if city != "" && (strings.Contains(head, city) || strings.Contains(strings.ToLower(id.Description), city)) {
			return true
		}
		return false
	}

	// Non-academic TLDs (.com, .org, .in, .university, etc.) must have live page
	// identity evidence (never unfetched, never TLD/city alone).
	if reason == "website_unfetched" || (!acronymHit && !brandHit) {
		return false
	}
	pageText := strings.ToLower(head + " " + id.Description + " " + id.PlainText)
	return strings.Contains(pageText, "university") ||
		strings.Contains(pageText, "college") ||
		strings.Contains(pageText, "institute") ||
		strings.Contains(pageText, "admissions") ||
		strings.Contains(pageText, "academics")
}

func stampNeedsReview(l *Lead, site, canonical, reason string, id leadweb.PageIdentity) {
	if l == nil {
		return
	}
	// Keep the official domain for review; do not wipe identity or contacts.
	if site != "" {
		l.Website = site
	}
	if l.ScoreTier == "unqualified" || l.ScoreTier == "" {
		l.ScoreTier = "cold"
	}
	setLeadFieldProvenance(l, map[string]any{
		"needs_review":              true,
		"qualification_state":       string(leadscore.StateNeedsReview),
		"website_verified":          false,
		"website_mismatch":          false,
		"website_verify_reason":     reason,
		"needs_review_reason":       reason,
		"canonical_name_candidate":  canonical,
		"website_identity_evidence": strings.TrimSpace(id.Title + " | " + id.OrgName),
		"directory_only":            false,
		"identity_preserved":        false,
	})
}

func coachingOrListingReason(name string) string {
	low := strings.ToLower(name)
	for _, n := range []string{"coaching", "urbanpro", "tuition", "test prep", "tutor"} {
		if strings.Contains(low, n) {
			return "coaching_or_listing"
		}
	}
	if strings.Contains(low, "top ") && (strings.Contains(low, "coaching") || strings.Contains(low, "tutor")) {
		return "coaching_listicle"
	}
	return ""
}

func normalizeEntityKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	for _, suf := range []string{"privateLimited", "pvtLtd", "ltd", "llc", "inc", "llp", "plc"} {
		out = strings.TrimSuffix(out, strings.ToLower(suf))
	}
	return out
}

func looksLikePersonName(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	orgHints := []string{"ventures", "capital", "fund", "partners", "holdings", "investments",
		"technologies", "solutions", "systems", "labs", "studio", "group", "company", "corp",
		"llc", "ltd", "pvt", "inc", "university", "college", "institute", "network", "syndicate"}
	for _, h := range orgHints {
		if strings.Contains(low, h) {
			return false
		}
	}
	words := strings.Fields(s)
	if len(words) < 2 || len(words) > 4 {
		return false
	}
	for _, w := range words {
		clean := strings.Trim(w, ".,'")
		if clean == "" {
			return false
		}
		for _, r := range clean {
			if !unicode.IsLetter(r) && r != '-' {
				return false
			}
		}
	}
	return true
}
