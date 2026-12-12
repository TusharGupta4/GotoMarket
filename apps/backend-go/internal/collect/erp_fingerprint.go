package collect

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/signalscan"
)

// Higher-ed module availability states.
const (
	ModuleAvailAvailable      = "available"
	ModuleAvailNotFoundPublic = "not_found_publicly" // legacy; new stamps use unknown + public_check
	ModuleAvailUnknown        = "unknown"
	PublicCheckNoEvidence     = "checked_no_public_evidence"
)

const (
	vendorKindERP = "erp"
	vendorKindLMS = "lms"
)

// ERPDetection is stored under field_provenance["erp_detection"].
// Vendor mirrors ERPVendor only (never LMS) for backward-compatible consumers.
type ERPDetection struct {
	Vendor             string   `json:"vendor,omitempty"`
	ERPVendor          string   `json:"erp_vendor,omitempty"`
	LMSVendor          string   `json:"lms_vendor,omitempty"`
	DetectionMethod    string   `json:"detection_method,omitempty"` // cname | portal_html | homepage_html
	PortalURLs         []string `json:"portal_urls,omitempty"`
	FacilitiesDetected []string `json:"facilities_detected,omitempty"`
	EvidenceURLs       []string `json:"evidence_urls,omitempty"`
}

// ModuleAvailStatus is one DES/QPMS/QBMS/ERP public-status entry.
type ModuleAvailStatus struct {
	Status      string `json:"status"` // available | unknown (legacy: not_found_publicly)
	EvidenceURL string `json:"evidence_url,omitempty"`
	PublicCheck string `json:"public_check,omitempty"` // checked_no_public_evidence
}

// ModuleAvailability maps DES|QPMS|QBMS|ERP → public status.
type ModuleAvailability map[string]ModuleAvailStatus

// PageFetcher fetches a single page for deeper HEI fingerprinting (portal login
// pages, /about). Optional — nil keeps homepage-only behaviour.
type PageFetcher func(pageURL string) (html string, ok bool)

var higherEdVendors = []struct {
	Name    string
	Kind    string // erp | lms
	Needles []string
	Modules []string // which of DES/QPMS/QBMS/ERP this vendor evidences
}{
	{"iCloudEMS", vendorKindERP, []string{"cloudems", "icloudemes", "icloud ems"}, []string{"ERP"}},
	{"TCS iON", vendorKindERP, []string{"tcs ion", "tcsion", "ion.tcs", "powered by tcs"}, []string{"ERP", "DES"}},
	{"CollPoll", vendorKindERP, []string{"collpoll", "powered by collpoll"}, []string{"ERP"}},
	{"Camu", vendorKindERP, []string{"camu.in", "camudigital", " camu ", "powered by camu"}, []string{"ERP"}},
	{"MasterSoft", vendorKindERP, []string{"mastersoft", "mastersofterp", "powered by mastersoft"}, []string{"ERP"}},
	{"Serosoft", vendorKindERP, []string{"serosoft", "eduwan", "powered by serosoft"}, []string{"ERP"}},
	{"Academia", vendorKindERP, []string{"academia erp", "academiaerp"}, []string{"ERP"}},
	{"Fedena", vendorKindERP, []string{"fedena"}, []string{"ERP"}},
	{"Edumerge", vendorKindERP, []string{"edumerge"}, []string{"ERP"}},
	{"Juno Campus", vendorKindERP, []string{"juno campus", "junocampus"}, []string{"ERP"}},
	{"Linways", vendorKindERP, []string{"linways", "powered by linways"}, []string{"ERP"}},
	{"Entab", vendorKindERP, []string{"entab", "schoolpad", "powered by entab"}, []string{"ERP"}},
	{"Samarth", vendorKindERP, []string{"samarth.edu.in", "samarth.ac.in", "samarth egov", "samarth e-gov", "powered by samarth", "samarth portal"}, []string{"ERP"}},
	{"Moodle", vendorKindLMS, []string{"moodle"}, nil},
	{"Canvas", vendorKindLMS, []string{"instructure", "canvas lms", "canvas.instructure"}, nil},
	{"Google Classroom", vendorKindLMS, []string{"google classroom", "classroom.google"}, nil},
	{"Blackboard", vendorKindLMS, []string{"blackboard learn", "blackboard.com", "powered by blackboard"}, nil},
	{"Sakai", vendorKindLMS, []string{"sakai lms", "sakaiproject", "powered by sakai"}, nil},
	{"Koha", "", []string{"koha-community", "koha library", "koha-lms"}, nil},
}

// portalHostPrefixes match subdomain hosts only (erp.uni.ac.in). Path matching
// uses isPortalURL so /student-welfare PDFs are not treated as portals.
var portalHostPrefixes = []string{
	"erp.", "studentportal.", "students.", "student.", "lms.", "moodle.",
	"exams.", "onlineexam.", "exam.", "results.", "coe.", "examination.",
}

// heiAboutPathsPriority is the capped about/facts probe list (budget-safe).
// Full historical list remains for reference in comments / tests if needed.
var heiAboutPathsPriority = []string{
	"/about", "/about-us", "/at-a-glance", "/facts-and-figures",
	"/iqac", "/statistics", "/student-strength",
}

// heiAboutPathsMax bounds sequential about probing so NIRF/portal work keeps budget.
const heiAboutPathsMax = 5

// heiAboutBudget is the soft cap for about-page probing inside heiExtraBudget.
const heiAboutBudget = 8 * time.Second

// Deprecated alias kept for any external references; prefer heiAboutPathsPriority.
var heiAboutPaths = heiAboutPathsPriority

// portalPathReject substrings that look like "student" but are never login portals.
var portalPathReject = []string{
	"student-welfare", "student_welfare", "students-welfare",
	"student-club", "students-club", "student-outbound", "students-outbound",
	"student-code", "code-of-conduct", "student-handbook", "students-handbook",
	"student-life", "student-activity", "student-activities", "student-affairs",
	"student-grievance", "anti-ragging", "scholarship",
}

// portalPathAccept are path cues that indicate a real ERP/LMS/exam portal.
var portalPathAccept = []string{
	"/login", "/signin", "/sign-in", "/portal", "/erp", "/lms",
	"/student-portal", "/studentportal", "/students-portal",
	"/examination", "/exam-portal", "/exams/", "/onlineexam",
	"/results/", "/result/", "/coe/", "/samarth",
}

// classifyPortalURL returns a facility kind when the URL is a real portal/login host or path.
func classifyPortalURL(host, path, fullLower string) (kind string, ok bool) {
	host = strings.ToLower(strings.TrimSpace(host))
	path = strings.ToLower(strings.TrimSpace(path))
	fullLower = strings.ToLower(fullLower)

	// Never treat document downloads / welfare pages as portals.
	if strings.HasSuffix(path, ".pdf") || strings.Contains(fullLower, ".pdf") {
		return "", false
	}
	for _, bad := range portalPathReject {
		if strings.Contains(path, bad) || strings.Contains(fullLower, bad) {
			return "", false
		}
	}

	// Host subdomain prefixes are strong portal signals.
	for _, pref := range portalHostPrefixes {
		if strings.HasPrefix(host, pref) {
			return strings.TrimSuffix(pref, "."), true
		}
	}

	// Path match: require an explicit portal/login cue (not bare /student-*).
	for _, cue := range portalPathAccept {
		if strings.Contains(path, cue) || strings.Contains(fullLower, cue) {
			switch {
			case strings.Contains(cue, "exam") || strings.Contains(cue, "result") || strings.Contains(cue, "coe"):
				return "exam", true
			case strings.Contains(cue, "lms"):
				return "lms", true
			case strings.Contains(cue, "samarth") || strings.Contains(cue, "erp"):
				return "erp", true
			default:
				return "studentportal", true
			}
		}
	}
	return "", false
}

func portalURLScore(u string) int {
	low := strings.ToLower(u)
	host := ""
	path := ""
	if parsed, err := url.Parse(u); err == nil {
		host = strings.ToLower(parsed.Hostname())
		path = strings.ToLower(parsed.Path)
	}
	s := 0
	for _, pref := range portalHostPrefixes {
		if strings.HasPrefix(host, pref) {
			s += 10
			break
		}
	}
	for _, cue := range []string{"/login", "/portal", "/erp", "/lms", "/samarth", "student-portal"} {
		if strings.Contains(path, cue) || strings.Contains(low, cue) {
			s += 5
		}
	}
	if strings.Contains(host, "exam") || strings.Contains(host, "coe") || strings.Contains(host, "result") {
		s += 3
	}
	return s
}

func sortPortalURLs(urls []string) []string {
	if len(urls) < 2 {
		return urls
	}
	out := append([]string(nil), urls...)
	for i := 1; i < len(out); i++ {
		j := i
		for j > 0 && portalURLScore(out[j]) > portalURLScore(out[j-1]) {
			out[j], out[j-1] = out[j-1], out[j]
			j--
		}
	}
	return out
}

// FingerprintHigherEdTech detects public ERP/LMS/exam portals from HTML + hrefs.
// Empty HTML → all modules unknown. Checked page with no evidence → unknown +
// public_check=checked_no_public_evidence (never imply confirmed absence).
func FingerprintHigherEdTech(html, pageURL string, linkHrefs []string) (ERPDetection, ModuleAvailability) {
	avail := ModuleAvailability{
		"DES":  {Status: ModuleAvailUnknown},
		"QPMS": {Status: ModuleAvailUnknown},
		"QBMS": {Status: ModuleAvailUnknown},
		"ERP":  {Status: ModuleAvailUnknown},
	}
	html = strings.TrimSpace(html)
	if html == "" && len(linkHrefs) == 0 {
		return ERPDetection{}, avail
	}
	low := strings.ToLower(html)
	for _, h := range linkHrefs {
		low += " " + strings.ToLower(h)
	}
	det := ERPDetection{}
	checked := html != "" || len(linkHrefs) > 0

	// Portal subdomains / real portal paths from links (never student-welfare PDFs).
	for _, href := range linkHrefs {
		u := strings.TrimSpace(href)
		if u == "" {
			continue
		}
		host := ""
		path := ""
		if parsed, err := url.Parse(u); err == nil {
			host = strings.ToLower(parsed.Hostname())
			path = strings.ToLower(parsed.Path)
		}
		lu := strings.ToLower(u)
		kind, ok := classifyPortalURL(host, path, lu)
		if ok {
			det.PortalURLs = appendUniqueStr(det.PortalURLs, u)
			det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, u)
			det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, kind)
			switch {
			case kind == "exam" || kind == "exams" || kind == "result" || kind == "results" ||
				kind == "coe" || kind == "examination" || kind == "onlineexam":
				markModuleAvailable(avail, "DES", u)
			case kind == "erp" || kind == "student" || kind == "studentportal" || kind == "students":
				markModuleAvailable(avail, "ERP", u)
			case kind == "lms" || kind == "moodle":
				det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, "lms")
			}
		}
		// Heuristic path cues for question-bank / paper systems (public only).
		if strings.Contains(lu, "questionbank") || strings.Contains(lu, "question-bank") || strings.Contains(lu, "qbms") {
			markModuleAvailable(avail, "QBMS", u)
			det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, u)
		}
		if strings.Contains(lu, "questionpaper") || strings.Contains(lu, "qpms") || strings.Contains(lu, "paper-setter") {
			markModuleAvailable(avail, "QPMS", u)
			det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, u)
		}
	}
	det.PortalURLs = sortPortalURLs(det.PortalURLs)

	applyVendorNeedles(low, pageURL, &det, avail)

	if checked {
		for k, st := range avail {
			if st.Status == ModuleAvailUnknown && st.PublicCheck == "" {
				avail[k] = ModuleAvailStatus{
					Status:      ModuleAvailUnknown,
					PublicCheck: PublicCheckNoEvidence,
				}
			}
		}
	}
	return det, avail
}

func applyVendorNeedles(low, pageURL string, det *ERPDetection, avail ModuleAvailability) {
	if det == nil {
		return
	}
	for _, v := range higherEdVendors {
		hit := false
		for _, n := range v.Needles {
			if strings.Contains(low, n) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, v.Name)
		ev := pageURL
		if ev == "" && len(det.EvidenceURLs) > 0 {
			ev = det.EvidenceURLs[0]
		}
		if ev != "" {
			det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, ev)
		}
		method := DetectionMethodHomepageHTML
		switch v.Kind {
		case vendorKindERP:
			if det.ERPVendor == "" {
				det.ERPVendor = v.Name
				det.Vendor = v.Name
				if det.DetectionMethod == "" {
					det.DetectionMethod = method
				}
			}
			for _, mod := range v.Modules {
				markModuleAvailable(avail, mod, ev)
			}
		case vendorKindLMS:
			if det.LMSVendor == "" {
				det.LMSVendor = v.Name
				if det.DetectionMethod == "" {
					det.DetectionMethod = method
				}
			}
			// Never promote LMS into Vendor/ERPVendor.
		default:
			// Library / other tooling — facilities only.
		}
	}
}

func markModuleAvailable(avail ModuleAvailability, mod, evidenceURL string) {
	if avail == nil {
		return
	}
	st := avail[mod]
	st.Status = ModuleAvailAvailable
	st.PublicCheck = ""
	if evidenceURL != "" {
		st.EvidenceURL = evidenceURL
	}
	avail[mod] = st
}

func appendUniqueStr(xs []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return xs
	}
	low := strings.ToLower(v)
	for _, x := range xs {
		if strings.ToLower(x) == low {
			return xs
		}
	}
	return append(xs, v)
}

// StampERPDetection writes erp_detection + module_availability and merges Technologies.
func StampERPDetection(l *Lead, det ERPDetection, avail ModuleAvailability) {
	if l == nil {
		return
	}
	// Keep Vendor == ERPVendor only (auditor-safe).
	if det.ERPVendor != "" {
		det.Vendor = det.ERPVendor
	} else if isLMSVendorName(det.Vendor) {
		if det.LMSVendor == "" {
			det.LMSVendor = det.Vendor
		}
		det.Vendor = ""
	}
	patch := map[string]any{}
	if det.Vendor != "" || det.ERPVendor != "" || det.LMSVendor != "" ||
		len(det.PortalURLs) > 0 || len(det.FacilitiesDetected) > 0 {
		patch["erp_detection"] = det
	}
	if len(avail) > 0 {
		patch["module_availability"] = avail
	}
	if len(patch) > 0 {
		setLeadFieldProvenance(l, patch)
	}
	if det.ERPVendor != "" {
		l.Technologies = mergeTechCSV(l.Technologies, det.ERPVendor)
	}
	if det.LMSVendor != "" {
		l.Technologies = mergeTechCSV(l.Technologies, det.LMSVendor)
	}
	for _, f := range det.FacilitiesDetected {
		if strings.EqualFold(f, det.ERPVendor) || strings.EqualFold(f, det.LMSVendor) {
			continue
		}
		for _, v := range higherEdVendors {
			if strings.EqualFold(f, v.Name) {
				l.Technologies = mergeTechCSV(l.Technologies, v.Name)
			}
		}
	}
}

func isLMSVendorName(name string) bool {
	for _, v := range higherEdVendors {
		if v.Kind == vendorKindLMS && strings.EqualFold(v.Name, name) {
			return true
		}
	}
	return false
}

func mergeTechCSV(existing, add string) string {
	add = strings.TrimSpace(add)
	if add == "" {
		return existing
	}
	parts := strings.Split(existing, ",")
	out := make([]string, 0, len(parts)+1)
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		seen[strings.ToLower(p)] = true
		out = append(out, p)
	}
	if !seen[strings.ToLower(add)] {
		out = append(out, add)
	}
	return strings.Join(out, ", ")
}

// ApplyHigherEdFingerprintFromHTML runs fingerprint + student strength + opportunity
// classification on homepage HTML (compliant official-page signals only).
func ApplyHigherEdFingerprintFromHTML(l *Lead, html, pageURL string) {
	ApplyHigherEdFingerprint(l, html, pageURL, nil)
}

// ApplyHigherEdFingerprint is the full HEI fingerprint path: homepage + optional
// /about + NIRF/NAAC docs + portal CNAME/login fingerprinting.
// Extra work is capped by heiExtraBudget (20s). Order is intentional so CNAME +
// homepage NIRF/PDFs run before slow about-path probing can exhaust the budget.
func ApplyHigherEdFingerprint(l *Lead, html, pageURL string, fetch PageFetcher) {
	if l == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), heiExtraBudget)
	defer cancel()

	hrefs := leadweb.Links(html, pageURL)
	det, avail := FingerprintHigherEdTech(html, pageURL, hrefs)
	if det.ERPVendor != "" || det.LMSVendor != "" {
		if det.DetectionMethod == "" {
			det.DetectionMethod = DetectionMethodHomepageHTML
		}
	}
	strengthBlob := html

	if fetch != nil {
		// 1) Cheap CNAME on homepage-discovered portals (must run before about probing).
		FingerprintPortalCNAMEs(ctx, &det)

		// 2) Homepage NIRF/NAAC PDF/page hits while budget is still fresh.
		enrichStudentStrengthFromNIRF(ctx, l, html, pageURL, fetch)

		// 3) Bounded about/facts probing (max 5 paths / ~8s) — never eat the full 20s.
		aboutCtx, aboutCancel := context.WithTimeout(ctx, heiAboutBudget)
		base := strings.TrimRight(NormalizeURL(pageURL), "/")
		probed := 0
		for _, path := range heiAboutPathsPriority {
			if aboutCtx.Err() != nil || probed >= heiAboutPathsMax {
				break
			}
			aboutURL := base + path
			aboutHTML, ok := fetch(aboutURL)
			probed++
			if !ok || strings.TrimSpace(aboutHTML) == "" {
				continue
			}
			strengthBlob += "\n" + aboutHTML
			more := leadweb.Links(aboutHTML, aboutURL)
			hrefs = append(hrefs, more...)
		}
		aboutCancel()

		det2, avail2 := FingerprintHigherEdTech(html+"\n"+strengthBlob, pageURL, hrefs)
		det = mergeERPDetection(det, det2)
		avail = mergeModuleAvailability(avail, avail2)
		det.PortalURLs = sortPortalURLs(det.PortalURLs)

		// 4) CNAME again for any newly discovered portal hosts.
		if ctx.Err() == nil {
			FingerprintPortalCNAMEs(ctx, &det)
		}

		// 5) Portal login HTML / script / asset fingerprinting (top 2–3 real portals).
		for i, pu := range det.PortalURLs {
			if i >= 3 || ctx.Err() != nil {
				break
			}
			portalHTML, ok := fetch(pu)
			if !ok || strings.TrimSpace(portalHTML) == "" {
				continue
			}
			FingerprintPortalLoginHTML(portalHTML, pu, &det, avail)
		}

		// 6) Remaining-budget NIRF pass only if still unverified (about pages may add PDFs).
		if ctx.Err() == nil {
			if ss := readStudentStrength(l); ss.Status != StudentStrengthVerified {
				enrichStudentStrengthFromNIRF(ctx, l, html+"\n"+strengthBlob, pageURL, fetch)
			}
		}
	}

	StampERPDetection(l, det, avail)
	ApplyStudentStrengthFromText(l, strengthBlob, pageURL, "official_website", true)
	hits := signalscan.ClassifyOpportunityText(strengthBlob, pageURL, time.Now().UTC())
	if prov := signalscan.OpportunityHitsToActiveProvenance(hits); len(prov) > 0 {
		setLeadFieldProvenance(l, map[string]any{"active_opportunities": prov})
	}
}

func mergeERPDetection(a, b ERPDetection) ERPDetection {
	out := a
	if out.ERPVendor == "" {
		out.ERPVendor = b.ERPVendor
	}
	if out.LMSVendor == "" {
		out.LMSVendor = b.LMSVendor
	}
	if out.Vendor == "" {
		out.Vendor = b.Vendor
	}
	if out.DetectionMethod == "" {
		out.DetectionMethod = b.DetectionMethod
	}
	// Prefer ERP as Vendor when present.
	if out.ERPVendor != "" {
		out.Vendor = out.ERPVendor
	} else if isLMSVendorName(out.Vendor) {
		out.Vendor = ""
	}
	for _, u := range b.PortalURLs {
		out.PortalURLs = appendUniqueStr(out.PortalURLs, u)
	}
	for _, u := range b.EvidenceURLs {
		out.EvidenceURLs = appendUniqueStr(out.EvidenceURLs, u)
	}
	for _, f := range b.FacilitiesDetected {
		out.FacilitiesDetected = appendUniqueStr(out.FacilitiesDetected, f)
	}
	return out
}

func mergeModuleAvailability(a, b ModuleAvailability) ModuleAvailability {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	out := ModuleAvailability{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		cur := out[k]
		if cur.Status != ModuleAvailAvailable && v.Status == ModuleAvailAvailable {
			out[k] = v
			continue
		}
		if cur.Status == ModuleAvailUnknown && v.Status == ModuleAvailUnknown {
			// Preserve public_check metadata when either side recorded a check.
			if cur.PublicCheck == "" && v.PublicCheck != "" {
				out[k] = v
			}
		}
	}
	return out
}
