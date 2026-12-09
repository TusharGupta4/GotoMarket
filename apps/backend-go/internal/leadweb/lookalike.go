package leadweb

import (
	"regexp"
	"strings"
)

// Concatenated academic/gov labels on bare .in (e.g. unipuneac.in ≈ unipune.ac.in).
// Brand must be ≥3 chars so short accidents like "mac.in" are ignored.
var reLookalikeAcademicIN = regexp.MustCompile(`(?i)^([a-z0-9][a-z0-9-]{2,}?)[-_]?(ac|edu|res|gov)\.in$`)

// properInstitutionalINSuffixes are real multi-label Indian institutional TLDs.
// A host that already uses these is never a lookalike — even if "ac.in" appears
// as a substring of the hostname string in other contexts.
var properInstitutionalINSuffixes = []string{
	".ac.in", ".edu.in", ".res.in", ".gov.in", ".ernet.in",
}

// LookalikeInstitutionDomain detects malformed institutional domains such as
// unipuneac.in (missing the dot before ac/edu/res/gov). It never rewrites the
// URL; callers may surface suggestedOfficial as a review hint only.
func LookalikeInstitutionDomain(rawURLOrDomain string) (suspicious bool, suggestedOfficial string, reason string) {
	host := ExtractHostDomain(rawURLOrDomain)
	if host == "" {
		return false, "", ""
	}
	for _, suf := range properInstitutionalINSuffixes {
		if strings.HasSuffix(host, suf) {
			return false, "", ""
		}
	}
	// Subdomains of a lookalike still count (www already stripped by ExtractHostDomain).
	m := reLookalikeAcademicIN.FindStringSubmatch(host)
	if m == nil {
		return false, "", ""
	}
	brand := strings.ToLower(strings.Trim(m[1], "-_"))
	kind := strings.ToLower(m[2])
	if len(brand) < 3 {
		return false, "", ""
	}
	// Reject if brand itself ends with the kind token already (avoid double-suggest noise).
	if strings.HasSuffix(brand, kind) && len(brand) > len(kind)+2 {
		// still suspicious; suggestion uses brand as-is
	}
	suggested := brand + "." + kind + ".in"
	if suggested == host {
		return false, "", ""
	}
	return true, suggested, "lookalike_institution_domain"
}

// IsLookalikeInstitutionDomain is a boolean convenience wrapper.
func IsLookalikeInstitutionDomain(rawURLOrDomain string) bool {
	ok, _, _ := LookalikeInstitutionDomain(rawURLOrDomain)
	return ok
}
