package leadweb

import (
	"net/url"
	"regexp"
	"strings"
)

// Identity confidence levels for official-website resolution.
const (
	IdentityConfidenceHigh   = "high"
	IdentityConfidenceMedium = "medium"
	IdentityConfidenceLow    = "low"
	IdentityConfidenceNone   = "none"
)

// IdentityAssessment captures organization website resolution outcomes without
// conflating discovery source / listing pages with a canonical official domain.
type IdentityAssessment struct {
	OK               bool
	Reason           string
	Confidence       string
	Evidence         []string
	SourceURL        string
	SourceDomain     string
	ListingDomain    string
	CanonicalDomain  string
	WebsiteVerified  bool
	DirectoryOnly    bool
}

var (
	reListingPath = regexp.MustCompile(`(?i)/(?:directory|directories|listing|listings|catalogue|catalog|compare|comparison|rankings?|search|results|colleges?|universities|institutes?|schools?|companies|vendors|agencies|firms)(/|$|\?)`)
	reListingTitle = regexp.MustCompile(`(?i)\b(?:list\s+of|directory\s+of|top\s+\d+|best\s+\d+|\d+\s+best|compare|ranking|admission[s]?\s+(?:20\d{2}|in)|colleges?\s+in|universities\s+in|institutes?\s+in|companies\s+in|find\s+(?:colleges?|universities|companies))\b`)
	reAboutContactCue = regexp.MustCompile(`(?i)(?:^|\n)\s*(?:about(?:\s+us)?|contact(?:\s+us)?|who\s+we\s+are|our\s+story|get\s+in\s+touch)\b`)
)

// LooksLikeListingPage reports whether a fetched page is a directory, aggregator,
// multi-entity listing, or comparison surface rather than an organization's own site.
// Combines known host blocklists with generic path/title heuristics — not region-specific brands.
func LooksLikeListingPage(rawURL string, id PageIdentity) bool {
	if IsPlatformOrDirectoryDomain(rawURL) {
		return true
	}
	if IsPlatformOrDirectoryName(strings.TrimSpace(id.SiteName)) || IsPlatformOrDirectoryName(strings.TrimSpace(id.OrgName)) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	path := ""
	if err == nil && u != nil {
		path = u.Path
	}
	if reListingPath.MatchString(path) {
		title := strings.ToLower(strings.TrimSpace(id.Title + " " + id.OgTitle + " " + id.H1))
		// Path alone is weak on real org sites that use /contact/search; require listing chrome.
		if reListingTitle.MatchString(title) || reEditorialOrListingPage.MatchString(title) ||
			strings.Contains(title, "admission") && (strings.Contains(title, "college") || strings.Contains(title, "university")) {
			return true
		}
	}
	titleOnly := strings.ToLower(strings.TrimSpace(id.Title))
	if reListingTitle.MatchString(titleOnly) || reEditorialOrListingPage.MatchString(titleOnly) {
		// Listing titles on non-org hosts (no OrgName) are treated as aggregators.
		if strings.TrimSpace(id.OrgName) == "" {
			return true
		}
	}
	return false
}

// aboutContactFocus returns a narrow text window around About/Contact cues so
// body-wide directory mentions cannot establish official identity alone.
// When no About/Contact heading exists, returns empty — never treats leading body
// text as strong identity (that previously allowed listing pages to verify).
func aboutContactFocus(plain string) string {
	low := strings.ToLower(plain)
	if low == "" {
		return ""
	}
	idx := reAboutContactCue.FindStringIndex(low)
	if idx == nil {
		return ""
	}
	start := idx[0]
	end := start + 800
	runes := []rune(plain)
	if start > len(runes) {
		return ""
	}
	if end > len(runes) {
		end = len(runes)
	}
	return string(runes[start:end])
}

// AssessWebsiteIdentity evaluates whether website is the organization's canonical
// official domain. Body-only token hits never establish official identity.
func AssessWebsiteIdentity(company, website string, id PageIdentity, excludedDomains []string, extraStops map[string]bool) IdentityAssessment {
	out := IdentityAssessment{
		Confidence: IdentityConfidenceNone,
		SourceURL:  strings.TrimSpace(website),
	}
	dom := ExtractHostDomain(website)
	out.SourceDomain = RegistrableDomain(dom)
	if dom == "" {
		out.Reason = "missing_website"
		// Missing website is a verification failure — not a directory listing.
		out.DirectoryOnly = false
		return out
	}
	if MatchesDomainList(dom, excludedDomains) {
		out.Reason = "excluded_domain"
		out.ListingDomain = out.SourceDomain
		// directory_only only when the excluded host is an actual listing/directory surface.
		out.DirectoryOnly = IsPlatformOrDirectoryDomain(dom)
		return out
	}
	if IsPlatformOrDirectoryDomain(dom) || LooksLikeListingPage(website, id) {
		out.Reason = "website_listing_or_directory_page"
		out.ListingDomain = out.SourceDomain
		out.DirectoryOnly = true
		out.Confidence = IdentityConfidenceLow
		out.Evidence = []string{"listing_or_directory_surface"}
		return out
	}

	ok, reason := VerifyWebsiteIdentity(company, website, id, excludedDomains, extraStops)
	out.Reason = reason
	if !ok {
		// Only real listing/directory/article surfaces set directory_only.
		// Body-only mentions and name mismatches are verification failures, not listings.
		if reason == "website_listing_or_directory_page" || reason == "website_directory_or_article_page" {
			out.ListingDomain = out.SourceDomain
			out.DirectoryOnly = true
			out.Confidence = IdentityConfidenceLow
			out.Evidence = []string{reason}
		}
		return out
	}

	out.OK = true
	out.WebsiteVerified = true
	out.CanonicalDomain = RegistrableDomain(dom)
	out.DirectoryOnly = false

	headLower := strings.ToLower(id.Title + " " + id.OgTitle + " " + id.SiteName + " " + id.H1 + " " + id.OrgName)
	domLabel := strings.ToLower(strings.Split(out.CanonicalDomain, ".")[0])
	tokens := EntityTokens(company, extraStops)
	domainHit, headHit := false, false
	for _, tok := range tokens {
		if len(tok) < 3 {
			continue
		}
		if strings.Contains(domLabel, tok) {
			domainHit = true
		}
		if strings.Contains(headLower, tok) || (id.OrgName != "" && strings.Contains(strings.ToLower(id.OrgName), tok)) {
			headHit = true
		}
	}
	acronym := AcronymOf(company)
	if acronym != "" && (strings.Contains(domLabel, acronym) || strings.Contains(headLower, acronym)) {
		headHit = true
		out.Evidence = append(out.Evidence, "acronym_match")
	}
	switch {
	case domainHit && headHit:
		out.Confidence = IdentityConfidenceHigh
		out.Evidence = append(out.Evidence, "domain_and_head_identity")
	case domainHit || headHit || id.OrgName != "":
		out.Confidence = IdentityConfidenceMedium
		if domainHit {
			out.Evidence = append(out.Evidence, "domain_identity")
		}
		if headHit {
			out.Evidence = append(out.Evidence, "head_identity")
		}
		if id.OrgName != "" {
			out.Evidence = append(out.Evidence, "structured_org_name")
		}
	default:
		out.Confidence = IdentityConfidenceMedium
		out.Evidence = append(out.Evidence, "identity_focus_match")
	}
	if IsGovOrAcademicDomain(website) {
		out.Evidence = append(out.Evidence, "academic_or_gov_tld_supporting")
	}
	return out
}

// IsListingIdentityFailure reports whether a verify reason means "found via listing"
// rather than "not an organization".
func IsListingIdentityFailure(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "website_listing_or_directory_page",
		"directory_or_platform_domain",
		"website_directory_or_article_page",
		"website_body_only_mention":
		return true
	default:
		return false
	}
}
