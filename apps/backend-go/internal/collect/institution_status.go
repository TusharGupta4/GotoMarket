package collect

import (
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

// Institution lifecycle stamps in field_provenance["institution_status"].
const (
	InstitutionDiscovered  = "discovered"   // identity known, no contact yet
	InstitutionResearched  = "researched"   // website/profile fetched
	InstitutionContactable = "contactable"  // valid phone/email/DM
	InstitutionQualified   = "qualified"    // passed qualification
	InstitutionNeedsReview = "needs_review" // borderline / needs human review
)

// retainWithoutContact reports whether a profile-active Indian institution may be
// kept despite missing website/email/phone/LinkedIn (zero auto-rejection for genuine orgs).
func retainWithoutContact(l *Lead) bool {
	if l == nil {
		return false
	}
	present := func(s string) bool { return strings.TrimSpace(s) != "" && s != "N/A" }
	if present(l.SourceURL) {
		return true
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if id, _ := prov["external_id"].(string); strings.TrimSpace(id) != "" {
		return true
	}
	if src, _ := prov["external_source"].(string); IsStatutoryExternalSourceLabel(src) {
		return true
	}
	// Verified / preserved institutional identity without canonical domain yet.
	if v, _ := prov["identity_verified"].(bool); v {
		return true
	}
	if v, _ := prov["needs_review"].(bool); v && present(l.Company) {
		return true
	}
	if raw, _ := prov["raw_source_name"].(string); strings.TrimSpace(raw) != "" && present(l.Company) {
		return true
	}
	return false
}

// IsStatutoryExternalSourceLabel reports AISHE/UGC/AICTE/NIRF/NAAC-ish labels.
func IsStatutoryExternalSourceLabel(src string) bool {
	s := strings.ToLower(strings.TrimSpace(src))
	s = strings.TrimPrefix(s, "registry:")
	for _, k := range []string{"aishe", "ugc", "aicte", "nirf", "naac"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// hasOrgIdentity reports durable org identity (domain, statutory id, or source URL).
func hasOrgIdentity(l *Lead) bool {
	if l == nil {
		return false
	}
	present := func(s string) bool { return strings.TrimSpace(s) != "" && s != "N/A" }
	if present(l.Website) || present(l.SourceURL) {
		return true
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if id, _ := prov["external_id"].(string); strings.TrimSpace(id) != "" {
		return true
	}
	return false
}

// isListicleOrgTitle detects editorial/listicle headlines that are not real institutions.
func isListicleOrgTitle(company string) bool {
	name := strings.TrimSpace(company)
	if name == "" {
		return false
	}
	low := strings.ToLower(name)
	// e.g. "Top Open University", "Top 10 Colleges in India", "Best Colleges in India 2024", "List of Universities"
	if strings.HasPrefix(low, "list of ") || strings.HasPrefix(low, "top 10 ") || strings.HasPrefix(low, "top 20 ") ||
		strings.HasPrefix(low, "top 50 ") || strings.HasPrefix(low, "top 100 ") ||
		low == "top open university" || strings.HasPrefix(low, "top universities") ||
		strings.HasPrefix(low, "top colleges") || strings.HasPrefix(low, "best colleges") ||
		strings.HasPrefix(low, "best universities") {
		return true
	}
	for _, p := range articlePatterns {
		if p.Match(name) {
			return true
		}
	}
	return false
}

// DeriveInstitutionStatus picks the strongest applicable lifecycle stamp.
func DeriveInstitutionStatus(l *Lead) string {
	if l == nil {
		return InstitutionDiscovered
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if needs, _ := prov["needs_review"].(bool); needs {
		return InstitutionNeedsReview
	}
	if qs, _ := prov["qualification_state"].(string); qs == "qualified" {
		return InstitutionQualified
	}
	if l.ScoreTier == "hot" || l.ScoreTier == "warm" {
		if hasContactChannel(l) {
			return InstitutionQualified
		}
	}
	if hasContactChannel(l) {
		return InstitutionContactable
	}
	if strings.TrimSpace(l.Website) != "" || strings.TrimSpace(l.Description) != "" {
		return InstitutionResearched
	}
	return InstitutionDiscovered
}

func hasContactChannel(l *Lead) bool {
	if l == nil {
		return false
	}
	present := func(s string) bool { return strings.TrimSpace(s) != "" && s != "N/A" }
	if present(l.Email) || present(l.Phone) || present(l.LinkedinURL) {
		return true
	}
	if present(l.DecisionMakers) && l.DecisionMakers != "[]" && l.DecisionMakers != "null" {
		return true
	}
	return false
}

// StampInstitutionStatus writes field_provenance["institution_status"].
func StampInstitutionStatus(l *Lead) {
	if l == nil {
		return
	}
	setLeadFieldProvenance(l, map[string]any{"institution_status": DeriveInstitutionStatus(l)})
}

// hardEntityRejectReason is true for ValidateEntity failures that must never be retained
// (job boards, coaching, K-12, listicles, truncated junk titles). Soft reasons like
// website_not_educational / name mismatch stay eligible for needs_review retention.
func hardEntityRejectReason(reason string) bool {
	r := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case r == "":
		return false
	case strings.HasPrefix(r, "excluded_keyword:"):
		return true
	case strings.Contains(r, "job_or_course"), strings.Contains(r, "job_posting"),
		strings.Contains(r, "coaching"), strings.Contains(r, "edtech"),
		strings.Contains(r, "k12"), strings.Contains(r, "k-12"),
		strings.Contains(r, "directory_or_article"), strings.Contains(r, "directory_or_platform_title"),
		strings.Contains(r, "generic_category"), strings.Contains(r, "truncated_title"),
		strings.Contains(r, "empty_or_short"), strings.Contains(r, "regulatory_or_accreditation"),
		strings.Contains(r, "regulatory_or_govt"):
		return true
	default:
		return false
	}
}

// retainGenuineInstitutionAtGate keeps real Indian higher-ed / registry orgs at quality_gate
// when score/fit is low/unknown. Strict rejects (foreign, coaching, K-12, listicle) stay out.
func retainGenuineInstitutionAtGate(l *Lead) bool {
	if l == nil {
		return false
	}
	if coachingOrListingReason(l.Company) != "" {
		return false
	}
	if isListicleOrgTitle(l.Company) && !hasOrgIdentity(l) {
		return false
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if class, _ := prov["org_class"].(string); class != "" {
		low := strings.ToLower(class)
		for _, bad := range []string{"foreign", "k12", "k-12", "school", "coaching", "directory", "job_board", "vendor"} {
			if strings.Contains(low, bad) {
				return false
			}
		}
	}
	if scope, _ := ClassifyIndiaGeoEntityScope(l); scope == "foreign_rep_office" {
		return false
	}
	eduOK := leadwebEduNamed(l)
	// Soft qualification_state=rejected (e.g. class_blocked / product_fit unknown) must not
	// drop genuine HEIs that still have durable identity — keep as cold/needs_review.
	if qs, _ := prov["qualification_state"].(string); qs == "rejected" {
		if !eduOK && !hasStatutoryIdentity(l) {
			return false
		}
	}
	return hasOrgIdentity(l) || retainWithoutContact(l) || eduOK
}

// retainHEIAtSoftReject is used on early quality_gate soft failures (ValidateEntity /
// website_mismatch / ValidateLead). Requires HEI-name or statutory identity evidence so
// generic "has a website" job-board noise is not retained.
func retainHEIAtSoftReject(l *Lead) bool {
	if l == nil {
		return false
	}
	if coachingOrListingReason(l.Company) != "" || isListicleOrgTitle(l.Company) {
		return false
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if class, _ := prov["org_class"].(string); class != "" {
		low := strings.ToLower(class)
		for _, bad := range []string{"foreign", "k12", "k-12", "school", "coaching", "directory", "job_board", "vendor"} {
			if strings.Contains(low, bad) {
				return false
			}
		}
	}
	if scope, _ := ClassifyIndiaGeoEntityScope(l); scope == "foreign_rep_office" {
		return false
	}
	if leadwebEduNamed(l) {
		return true
	}
	return hasStatutoryIdentity(l)
}

func hasStatutoryIdentity(l *Lead) bool {
	if l == nil {
		return false
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if id, _ := prov["external_id"].(string); strings.TrimSpace(id) != "" {
		return true
	}
	if src, _ := prov["external_source"].(string); IsStatutoryExternalSourceLabel(src) {
		return true
	}
	return false
}

func leadwebEduNamed(l *Lead) bool {
	ok, _ := leadwebEduEntityOK(l)
	return ok
}

func leadwebEduEntityOK(l *Lead) (bool, string) {
	if l == nil {
		return false, ""
	}
	return leadweb.EduEntityVerdict(l.Company, l.Website, l.Description)
}
