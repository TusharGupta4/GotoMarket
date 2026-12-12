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
	{"Moodle", vendorKindLMS, []string{"moodle"}, nil},
	{"Canvas", vendorKindLMS, []string{"instructure", "canvas lms", "canvas.instructure"}, nil},
	{"Google Classroom", vendorKindLMS, []string{"google classroom", "classroom.google"}, nil},
	{"Blackboard", vendorKindLMS, []string{"blackboard learn", "blackboard.com", "powered by blackboard"}, nil},
	{"Sakai", vendorKindLMS, []string{"sakai lms", "sakaiproject", "powered by sakai"}, nil},
	{"Koha", "", []string{"koha-community", "koha library", "koha-lms"}, nil},
}

var portalHostPrefixes = []string{
	"erp.", "studentportal.", "students.", "student.", "lms.", "moodle.",
	"exams.", "onlineexam.", "exam.", "results.", "coe.", "examination.",
}

var heiAboutPaths = []string{
	"/about", "/about-us", "/aboutus", "/at-a-glance", "/about-university",
	"/university-at-a-glance", "/facts-and-figures", "/facts", "/overview",
	"/iqac", "/nirf", "/naac", "/mandatory-disclosure", "/disclosures",
	"/statistics", "/student-strength",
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

	// Portal subdomains / paths from links.
	for _, href := range linkHrefs {
		u := strings.TrimSpace(href)
		if u == "" {
			continue
		}
		host := ""
		if parsed, err := url.Parse(u); err == nil {
			host = strings.ToLower(parsed.Hostname())
		}
		lu := strings.ToLower(u)
		for _, pref := range portalHostPrefixes {
			if strings.HasPrefix(host, pref) || strings.Contains(lu, "/"+strings.TrimSuffix(pref, ".")) {
				det.PortalURLs = appendUniqueStr(det.PortalURLs, u)
				det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, u)
				fac := strings.TrimSuffix(pref, ".")
				det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, fac)
				switch {
				case strings.Contains(pref, "exam") || strings.Contains(pref, "result") || strings.Contains(pref, "coe"):
					markModuleAvailable(avail, "DES", u)
				case strings.Contains(pref, "erp") || strings.Contains(pref, "student"):
					markModuleAvailable(avail, "ERP", u)
				case strings.Contains(pref, "lms") || strings.Contains(pref, "moodle"):
					// LMS portal ≠ ERP module evidence.
					det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, "lms")
				}
				break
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
// Extra NIRF + portal work is capped by heiExtraBudget (20s) per lead.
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
		base := strings.TrimRight(NormalizeURL(pageURL), "/")
		for _, path := range heiAboutPaths {
			if ctx.Err() != nil {
				break
			}
			aboutURL := base + path
			aboutHTML, ok := fetch(aboutURL)
			if !ok || strings.TrimSpace(aboutHTML) == "" {
				continue
			}
			strengthBlob += "\n" + aboutHTML
			more := leadweb.Links(aboutHTML, aboutURL)
			hrefs = append(hrefs, more...)
		}
		det2, avail2 := FingerprintHigherEdTech(html, pageURL, hrefs)
		det = mergeERPDetection(det, det2)
		avail = mergeModuleAvailability(avail, avail2)

		// B2: DNS CNAME fingerprinting on portal hosts (fast, 2s each, skipped if private).
		FingerprintPortalCNAMEs(ctx, &det)

		// B2: portal login HTML / script / asset fingerprinting (top 2–3 portals).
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

		// B1: NIRF / NAAC PDF & page student strength (within remaining budget).
		enrichStudentStrengthFromNIRF(ctx, l, html+"\n"+strengthBlob, pageURL, fetch)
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
