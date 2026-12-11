package collect

import (
	"net/url"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/signalscan"
)

// Higher-ed module availability states (exactly three).
const (
	ModuleAvailAvailable       = "available"
	ModuleAvailNotFoundPublic  = "not_found_publicly"
	ModuleAvailUnknown         = "unknown"
)

// ERPDetection is stored under field_provenance["erp_detection"].
type ERPDetection struct {
	Vendor             string   `json:"vendor,omitempty"`
	PortalURLs         []string `json:"portal_urls,omitempty"`
	FacilitiesDetected []string `json:"facilities_detected,omitempty"`
	EvidenceURLs       []string `json:"evidence_urls,omitempty"`
}

// ModuleAvailStatus is one DES/QPMS/QBMS/ERP public-status entry.
type ModuleAvailStatus struct {
	Status      string `json:"status"` // available | not_found_publicly | unknown
	EvidenceURL string `json:"evidence_url,omitempty"`
}

// ModuleAvailability maps DES|QPMS|QBMS|ERP → public status.
type ModuleAvailability map[string]ModuleAvailStatus

var higherEdVendors = []struct {
	Name    string
	Needles []string
	Modules []string // which of DES/QPMS/QBMS/ERP this vendor evidences
}{
	{"iCloudEMS", []string{"cloudems", "icloudemes", "icloud ems"}, []string{"ERP"}},
	{"TCS iON", []string{"tcs ion", "tcsion", "ion.tcs"}, []string{"ERP", "DES"}},
	{"CollPoll", []string{"collpoll"}, []string{"ERP"}},
	{"Camu", []string{"camu.in", "camudigital", " camu "}, []string{"ERP"}},
	{"MasterSoft", []string{"mastersoft", "mastersofterp"}, []string{"ERP"}},
	{"Serosoft", []string{"serosoft", "eduwan"}, []string{"ERP"}},
	{"Academia", []string{"academia erp", "academiaerp"}, []string{"ERP"}},
	{"Fedena", []string{"fedena"}, []string{"ERP"}},
	{"Edumerge", []string{"edumerge"}, []string{"ERP"}},
	{"Juno Campus", []string{"juno campus", "junocampus"}, []string{"ERP"}},
	{"Moodle", []string{"moodle"}, []string{"ERP"}},
	{"Canvas", []string{"instructure", "canvas lms", "canvas.instructure"}, []string{"ERP"}},
	{"Koha", []string{"koha-community", "koha library", "koha-lms"}, []string{}},
}

var portalHostPrefixes = []string{
	"erp.", "studentportal.", "student.", "lms.", "moodle.",
	"exams.", "onlineexam.", "exam.", "results.", "coe.", "examination.",
}

// FingerprintHigherEdTech detects public ERP/LMS/exam portals from HTML + hrefs.
// Empty HTML → all modules unknown. Checked page with no evidence → not_found_publicly.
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
					markModuleAvailable(avail, "ERP", u)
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
		if det.Vendor == "" {
			det.Vendor = v.Name
		}
		det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, v.Name)
		ev := pageURL
		if ev == "" && len(det.EvidenceURLs) > 0 {
			ev = det.EvidenceURLs[0]
		}
		if ev != "" {
			det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, ev)
		}
		for _, mod := range v.Modules {
			markModuleAvailable(avail, mod, ev)
		}
	}

	if checked {
		for k, st := range avail {
			if st.Status == ModuleAvailUnknown {
				// Website/portals were inspected; no public evidence for this module.
				avail[k] = ModuleAvailStatus{Status: ModuleAvailNotFoundPublic}
			}
		}
	}
	return det, avail
}

func markModuleAvailable(avail ModuleAvailability, mod, evidenceURL string) {
	if avail == nil {
		return
	}
	st := avail[mod]
	st.Status = ModuleAvailAvailable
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
	patch := map[string]any{}
	if det.Vendor != "" || len(det.PortalURLs) > 0 || len(det.FacilitiesDetected) > 0 {
		patch["erp_detection"] = det
	}
	if len(avail) > 0 {
		patch["module_availability"] = avail
	}
	if len(patch) > 0 {
		setLeadFieldProvenance(l, patch)
	}
	if det.Vendor != "" {
		l.Technologies = mergeTechCSV(l.Technologies, det.Vendor)
	}
	for _, f := range det.FacilitiesDetected {
		if strings.EqualFold(f, det.Vendor) {
			continue
		}
		// Keep facility tags terse in Technologies only for known product names.
		for _, v := range higherEdVendors {
			if strings.EqualFold(f, v.Name) {
				l.Technologies = mergeTechCSV(l.Technologies, v.Name)
			}
		}
	}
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
	if l == nil {
		return
	}
	hrefs := leadweb.Links(html, pageURL)
	det, avail := FingerprintHigherEdTech(html, pageURL, hrefs)
	StampERPDetection(l, det, avail)
	ApplyStudentStrengthFromText(l, html, pageURL, "official_website", true)
	hits := signalscan.ClassifyOpportunityText(html, pageURL, time.Now().UTC())
	if prov := signalscan.OpportunityHitsToActiveProvenance(hits); len(prov) > 0 {
		setLeadFieldProvenance(l, map[string]any{"active_opportunities": prov})
	}
}
