package leadweb

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	reDeemedToBeUniversity = regexp.MustCompile(`(?i)\bdeemed[- ]to[- ]be[- ]university\b`)
	reColonAcronymSuffix   = regexp.MustCompile(`(?i)\s*[:\-–—]\s*[A-Z]{2,8}\s*$`)
)

// institutionalRootSuffixes are official education/gov hosts where deep paths
// are usually department pages, not separate organisations.
var institutionalRootSuffixes = []string{
	".ac.in", ".edu.in", ".res.in", ".ernet.in", ".gov.in", ".edu", ".ac.uk",
}

// StripInstitutionalDescriptors removes phrasing that dilutes brand tokens
// during EntityTokens / DistinctiveEduTokens matching (e.g. Deemed-to-be-University).
func StripInstitutionalDescriptors(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	s = reDeemedToBeUniversity.ReplaceAllString(s, " university ")
	// "Dr. Homi Bhabha State University : HBSU" → drop trailing acronym annotation.
	s = reColonAcronymSuffix.ReplaceAllString(s, "")
	return cleanWhitespace(s)
}

// CanonicalInstitutionalRootURL resolves official educational/gov deep links to
// the institutional root homepage (scheme://host/) while reporting the original
// sub-page for provenance. Unrelated commercial domains are left unchanged.
func CanonicalInstitutionalRootURL(raw string) (root string, originalSubpage string, changed bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw, "", false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	if host == "" || IsPlatformOrDirectoryDomain(host) || IsNonInstitutionEduDomain(host) {
		return raw, "", false
	}
	if !isInstitutionalRootHost(host) {
		return raw, "", false
	}
	path := strings.TrimSpace(u.EscapedPath())
	if path == "" || path == "/" {
		return strings.TrimRight(u.Scheme+"://"+u.Host, "/") , "", false
	}
	// Keep query/fragment out of root; preserve full original for provenance.
	root = strings.ToLower(u.Scheme) + "://" + u.Host
	if u.Scheme == "" {
		root = "https://" + u.Host
	}
	return root, raw, true
}

func isInstitutionalRootHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, suf := range institutionalRootSuffixes {
		if strings.HasSuffix(host, suf) {
			return true
		}
	}
	return false
}

// IsOfficialInstitutionDomain reports academic TLDs plus multi-label university
// portals under .gov.in that are not regulator blocklist entries
// (e.g. aud.delhi.gov.in). Bare city/state portals stay non-institutional.
func IsOfficialInstitutionDomain(rawURLOrDomain string) bool {
	if IsAcademicDomain(rawURLOrDomain) {
		return true
	}
	dom := ExtractHostDomain(rawURLOrDomain)
	if dom == "" || IsNonInstitutionEduDomain(dom) || IsPlatformOrDirectoryDomain(dom) {
		return false
	}
	if strings.HasSuffix(dom, ".gov.in") {
		parts := strings.Split(dom, ".")
		// aud.delhi.gov.in → 4 labels; delhi.gov.in → 3 labels (too generic).
		return len(parts) >= 4
	}
	return false
}

// SoftAcronymDomainMatch reports minor acronym typos against academic domain
// labels (HSCU vs hsncu) — edit distance ≤ 1 for labels length ≥ 4.
func SoftAcronymDomainMatch(company, website string) bool {
	dom := ExtractHostDomain(website)
	if dom == "" || !IsOfficialInstitutionDomain(website) {
		return false
	}
	label := strings.ToLower(strings.Split(RegistrableDomain(dom), ".")[0])
	if len(label) < 4 {
		return false
	}
	cleaned := StripInstitutionalDescriptors(company)
	candidates := []string{}
	if brand := leadingBrandToken(cleaned); brand != "" {
		candidates = append(candidates, brand)
	}
	if ac := strings.ToLower(AcronymOf(cleaned)); ac != "" {
		candidates = append(candidates, ac)
	}
	for _, tok := range EntityTokens(cleaned, eduExtraStops) {
		if len(tok) >= 3 && len(tok) <= 8 {
			candidates = append(candidates, tok)
		}
	}
	for _, acronym := range candidates {
		if acronym == "" {
			continue
		}
		if label == acronym || strings.HasPrefix(label, acronym) || strings.HasPrefix(acronym, label) {
			return true
		}
		if editDistanceAtMost(label, acronym, 1) {
			return true
		}
	}
	return false
}

// leadingBrandToken returns the first compact brand/acronym token (HSCU, NMIMS, HBSU).
func leadingBrandToken(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		break
	}
	tok := strings.ToLower(b.String())
	if len(tok) < 3 || len(tok) > 10 {
		return ""
	}
	return tok
}

func editDistanceAtMost(a, b string, max int) bool {
	if a == b {
		return true
	}
	la, lb := len(a), len(b)
	if absInt(la-lb) > max {
		return false
	}
	// Restricted DP for short academic labels.
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= lb; j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			ins := cur[j-1] + 1
			del := prev[j] + 1
			sub := prev[j-1] + cost
			cur[j] = min3(ins, del, sub)
			if cur[j] < rowMin {
				rowMin = cur[j]
			}
		}
		if rowMin > max {
			return false
		}
		prev, cur = cur, prev
	}
	return prev[lb] <= max
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func min3(a, b, c int) int {
	if a <= b && a <= c {
		return a
	}
	if b <= c {
		return b
	}
	return c
}
