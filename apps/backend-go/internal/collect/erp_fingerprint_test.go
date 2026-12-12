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
	if det.ERPVendor != "iCloudEMS" || det.Vendor != "iCloudEMS" {
		t.Fatalf("erp vendor=%q vendor=%q", det.ERPVendor, det.Vendor)
	}
	if det.LMSVendor != "" {
		t.Fatalf("unexpected lms_vendor=%q", det.LMSVendor)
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
	// QPMS/QBMS checked but no public evidence → unknown + public_check (not confirmed absence)
	if avail["QPMS"].Status != ModuleAvailUnknown || avail["QPMS"].PublicCheck != PublicCheckNoEvidence {
		t.Fatalf("QPMS=%+v", avail["QPMS"])
	}
	if avail["QBMS"].Status != ModuleAvailUnknown || avail["QBMS"].PublicCheck != PublicCheckNoEvidence {
		t.Fatalf("QBMS=%+v", avail["QBMS"])
	}
}

func TestFingerprintMoodleIsLMSNotERP(t *testing.T) {
	html := `<html><body>Learning portal powered by Moodle
<a href="https://lms.example.ac.in/">LMS</a>
</body></html>`
	links := []string{"https://lms.example.ac.in/", "https://moodle.example.ac.in/"}
	det, avail := FingerprintHigherEdTech(html, "https://example.ac.in", links)
	if det.LMSVendor != "Moodle" {
		t.Fatalf("lms_vendor=%q want Moodle", det.LMSVendor)
	}
	if det.ERPVendor != "" || det.Vendor != "" {
		t.Fatalf("Moodle must not be erp_vendor/vendor: erp=%q vendor=%q", det.ERPVendor, det.Vendor)
	}
	if avail["ERP"].Status == ModuleAvailAvailable {
		t.Fatalf("LMS portal must not mark ERP available: %+v", avail["ERP"])
	}
	if avail["ERP"].Status != ModuleAvailUnknown || avail["ERP"].PublicCheck != PublicCheckNoEvidence {
		t.Fatalf("ERP=%+v want unknown+public_check", avail["ERP"])
	}
}

func TestFingerprintCanvasIsLMSNotERP(t *testing.T) {
	html := `Canvas LMS by Instructure`
	det, _ := FingerprintHigherEdTech(html, "https://example.ac.in", nil)
	if det.LMSVendor != "Canvas" {
		t.Fatalf("lms=%q", det.LMSVendor)
	}
	if det.ERPVendor != "" || det.Vendor != "" {
		t.Fatalf("Canvas must not be ERP: %+v", det)
	}
}

func TestFingerprintEmptyHTMLUnknown(t *testing.T) {
	det, avail := FingerprintHigherEdTech("", "", nil)
	if det.Vendor != "" || det.ERPVendor != "" || det.LMSVendor != "" {
		t.Fatalf("unexpected det %+v", det)
	}
	for _, k := range []string{"DES", "QPMS", "QBMS", "ERP"} {
		if avail[k].Status != ModuleAvailUnknown {
			t.Fatalf("%s=%s want unknown", k, avail[k].Status)
		}
		if avail[k].PublicCheck != "" {
			t.Fatalf("%s public_check should be empty when unchecked", k)
		}
	}
}

func TestStampERPDetectionTechnologies(t *testing.T) {
	l := &Lead{Company: "X", Website: "https://x.ac.in"}
	det := ERPDetection{
		LMSVendor:          "Moodle",
		PortalURLs:         []string{"https://lms.x.ac.in"},
		FacilitiesDetected: []string{"lms", "Moodle"},
		EvidenceURLs:       []string{"https://lms.x.ac.in"},
	}
	avail := ModuleAvailability{
		"ERP":  {Status: ModuleAvailUnknown, PublicCheck: PublicCheckNoEvidence},
		"DES":  {Status: ModuleAvailUnknown, PublicCheck: PublicCheckNoEvidence},
		"QPMS": {Status: ModuleAvailUnknown, PublicCheck: PublicCheckNoEvidence},
		"QBMS": {Status: ModuleAvailUnknown, PublicCheck: PublicCheckNoEvidence},
	}
	StampERPDetection(l, det, avail)
	if !strings.Contains(l.Technologies, "Moodle") {
		t.Fatalf("technologies=%q", l.Technologies)
	}
	if !strings.Contains(l.FieldProvenance, `"lms_vendor":"Moodle"`) {
		t.Fatalf("expected lms_vendor in prov=%s", l.FieldProvenance)
	}
	if strings.Contains(l.FieldProvenance, `"vendor":"Moodle"`) || strings.Contains(l.FieldProvenance, `"erp_vendor":"Moodle"`) {
		t.Fatalf("Moodle must not be erp/vendor: %s", l.FieldProvenance)
	}
}
