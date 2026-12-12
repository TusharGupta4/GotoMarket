package collect

import (
	"context"
	"strings"
	"testing"
)

func TestMatchCNAMEVendorERP(t *testing.T) {
	name, kind := MatchCNAMEVendor("foo.icloudems.com.")
	if name != "iCloudEMS" || kind != vendorKindERP {
		t.Fatalf("got %q %q", name, kind)
	}
	name, kind = MatchCNAMEVendor("tenant.collpoll.com")
	if name != "CollPoll" || kind != vendorKindERP {
		t.Fatalf("got %q %q", name, kind)
	}
}

func TestMatchCNAMEVendorLMS(t *testing.T) {
	name, kind := MatchCNAMEVendor("school.instructure.com")
	if name != "Canvas" || kind != vendorKindLMS {
		t.Fatalf("got %q %q", name, kind)
	}
	name, kind = MatchCNAMEVendor("x.moodlecloud.com")
	if name != "Moodle" || kind != vendorKindLMS {
		t.Fatalf("got %q %q", name, kind)
	}
}

func TestFingerprintPortalCNAMEsSetsERPVendor(t *testing.T) {
	orig := lookupCNAME
	defer func() { lookupCNAME = orig }()
	lookupCNAME = func(_ context.Context, host string) (string, error) {
		if host == "erp.example.ac.in" {
			return "tenant.icloudems.com.", nil
		}
		return "", nil
	}
	det := ERPDetection{PortalURLs: []string{"https://erp.example.ac.in/login"}}
	FingerprintPortalCNAMEs(context.Background(), &det)
	if det.ERPVendor != "iCloudEMS" || det.Vendor != "iCloudEMS" {
		t.Fatalf("det=%+v", det)
	}
	if det.DetectionMethod != DetectionMethodCNAME {
		t.Fatalf("method=%q", det.DetectionMethod)
	}
	if det.LMSVendor != "" {
		t.Fatalf("unexpected lms=%q", det.LMSVendor)
	}
}

func TestFingerprintPortalLoginHTMLERPAndLMS(t *testing.T) {
	htmlERP := `<html><head><title>TCS iON Portal</title>
<script src="https://cdn.tcsion.com/login.js"></script>
<link href="https://assets.collpoll.com/app.css" rel="stylesheet">
</head><body>Powered by CollPoll</body></html>`
	det := &ERPDetection{}
	avail := ModuleAvailability{"ERP": {Status: ModuleAvailUnknown}}
	FingerprintPortalLoginHTML(htmlERP, "https://erp.example.ac.in", det, avail)
	if det.ERPVendor == "" {
		t.Fatalf("expected ERP vendor, got %+v", det)
	}
	if det.DetectionMethod != DetectionMethodPortalHTML {
		t.Fatalf("method=%q", det.DetectionMethod)
	}
	// CollPoll or TCS iON both valid ERP hits from needles/domains.
	if det.ERPVendor != "CollPoll" && det.ERPVendor != "TCS iON" {
		t.Fatalf("erp=%q", det.ERPVendor)
	}

	htmlLMS := `<html><head><title>Moodle</title>
<script src="https://cdn.instructure.com/canvas.js"></script>
</head><body>Welcome to Moodle</body></html>`
	det2 := &ERPDetection{}
	FingerprintPortalLoginHTML(htmlLMS, "https://lms.example.ac.in", det2, nil)
	if det2.LMSVendor == "" {
		t.Fatalf("expected LMS vendor, got %+v", det2)
	}
	if det2.ERPVendor != "" || det2.Vendor != "" {
		t.Fatalf("LMS must not set erp_vendor: %+v", det2)
	}
	if !strings.Contains(strings.ToLower(det2.LMSVendor), "moodle") && det2.LMSVendor != "Canvas" {
		t.Fatalf("lms=%q", det2.LMSVendor)
	}
}

func TestIsPublicPortalHostRejectsPrivate(t *testing.T) {
	if isPublicPortalHost("127.0.0.1") || isPublicPortalHost("localhost") || isPublicPortalHost("10.0.0.5") {
		t.Fatal("private hosts must be rejected")
	}
	if !isPublicPortalHost("erp.example.ac.in") {
		t.Fatal("public host rejected")
	}
}
