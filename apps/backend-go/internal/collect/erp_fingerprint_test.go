package collect

import (
	"strings"
	"testing"
)

func TestFingerprintDetectsVendorAndPortal(t *testing.T) {
	html := `<html><body>Powered by iCloudEMS ERP
<a href="https://erp.example.ac.in/login">Student ERP</a>
<a href="https://exams.example.ac.in/">Exams</a>
</body></html>`
	links := []string{"https://erp.example.ac.in/login", "https://exams.example.ac.in/"}
	det, avail := FingerprintHigherEdTech(html, "https://example.ac.in", links)
	if det.Vendor != "iCloudEMS" {
		t.Fatalf("vendor=%q", det.Vendor)
	}
	if len(det.PortalURLs) == 0 {
		t.Fatal("expected portal urls")
	}
	if avail["ERP"].Status != ModuleAvailAvailable || avail["ERP"].EvidenceURL == "" {
		t.Fatalf("ERP=%+v", avail["ERP"])
	}
	if avail["DES"].Status != ModuleAvailAvailable {
		t.Fatalf("DES from exams portal=%+v", avail["DES"])
	}
	// QPMS/QBMS checked but no public evidence → not_found_publicly (not assumed absent internally)
	if avail["QPMS"].Status != ModuleAvailNotFoundPublic || avail["QBMS"].Status != ModuleAvailNotFoundPublic {
		t.Fatalf("QPMS/QBMS=%+v/%+v", avail["QPMS"], avail["QBMS"])
	}
}

func TestFingerprintEmptyHTMLUnknown(t *testing.T) {
	det, avail := FingerprintHigherEdTech("", "", nil)
	if det.Vendor != "" {
		t.Fatalf("unexpected det %+v", det)
	}
	for _, k := range []string{"DES", "QPMS", "QBMS", "ERP"} {
		if avail[k].Status != ModuleAvailUnknown {
			t.Fatalf("%s=%s want unknown", k, avail[k].Status)
		}
	}
}

func TestStampERPDetectionTechnologies(t *testing.T) {
	l := &Lead{Company: "X", Website: "https://x.ac.in"}
	det := ERPDetection{Vendor: "Moodle", PortalURLs: []string{"https://lms.x.ac.in"}, FacilitiesDetected: []string{"lms", "Moodle"}, EvidenceURLs: []string{"https://lms.x.ac.in"}}
	avail := ModuleAvailability{"ERP": {Status: ModuleAvailAvailable, EvidenceURL: "https://lms.x.ac.in"}, "DES": {Status: ModuleAvailNotFoundPublic}, "QPMS": {Status: ModuleAvailNotFoundPublic}, "QBMS": {Status: ModuleAvailNotFoundPublic}}
	StampERPDetection(l, det, avail)
	if !strings.Contains(l.Technologies, "Moodle") {
		t.Fatalf("technologies=%q", l.Technologies)
	}
	if !strings.Contains(l.FieldProvenance, "erp_detection") || !strings.Contains(l.FieldProvenance, "module_availability") {
		t.Fatalf("prov=%s", l.FieldProvenance)
	}
}
