package collect

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestClassifyPortalURLRejectsWelfareAndPDFs(t *testing.T) {
	rejects := []string{
		"https://uni.ac.in/student-welfare/",
		"https://uni.ac.in/students-clubs/",
		"https://uni.ac.in/student-outbound-programs/",
		"https://uni.ac.in/Student-Code-of-Conduct.pdf",
		"https://uni.ac.in/handbook/student-handbook.pdf",
	}
	for _, raw := range rejects {
		u, _ := url.Parse(raw)
		if _, ok := classifyPortalURL(u.Hostname(), u.Path, strings.ToLower(raw)); ok {
			t.Fatalf("should reject %s", raw)
		}
	}
}

func TestClassifyPortalURLAcceptsRealPortals(t *testing.T) {
	accepts := []string{
		"https://erp.uni.ac.in/login",
		"https://exams.andhrauniversity.edu.in/student-portal/login.php",
		"https://utkaluniversity.ac.in/lms/lms/",
		"https://coe.kiit.ac.in/",
		"https://ppup.ac.in/examination-registration-portal",
		"https://uni.ac.in/samarth/login",
	}
	for _, raw := range accepts {
		u, _ := url.Parse(raw)
		kind, ok := classifyPortalURL(u.Hostname(), u.Path, strings.ToLower(raw))
		if !ok {
			t.Fatalf("should accept %s (kind=%q)", raw, kind)
		}
	}
}

func TestSortPortalURLsPrefersLoginOverWelfareNoise(t *testing.T) {
	links := []string{
		"https://uni.ac.in/student-welfare/",
		"https://exams.uni.ac.in/student-portal/login.php",
		"https://uni.ac.in/about",
		"https://erp.uni.ac.in/login",
	}
	var portals []string
	for _, raw := range links {
		u, _ := url.Parse(raw)
		if _, ok := classifyPortalURL(u.Hostname(), u.Path, strings.ToLower(raw)); ok {
			portals = append(portals, raw)
		}
	}
	got := sortPortalURLs(portals)
	if len(got) < 2 {
		t.Fatalf("expected real portals, got %v", got)
	}
	if !strings.Contains(got[0], "erp.") && !strings.Contains(got[0], "login") {
		t.Fatalf("expected high-signal portal first, got %v", got)
	}
	for _, g := range got {
		if strings.Contains(g, "welfare") {
			t.Fatalf("welfare must not be in portals: %v", got)
		}
	}
}

func TestSamarthVendorNeedleAndCNAME(t *testing.T) {
	html := `<html><body>Powered by Samarth eGov portal
<script src="https://cdn.samarth.edu.in/app.js"></script></body></html>`
	det, avail := FingerprintHigherEdTech(html, "https://uni.ac.in", nil)
	if det.ERPVendor != "Samarth" {
		t.Fatalf("erp=%q want Samarth; det=%+v", det.ERPVendor, det)
	}
	if avail["ERP"].Status != ModuleAvailAvailable {
		t.Fatalf("ERP avail=%+v", avail["ERP"])
	}
	name, kind := MatchCNAMEVendor("tenant.samarth.edu.in.")
	if name != "Samarth" || kind != vendorKindERP {
		t.Fatalf("cname %q %q", name, kind)
	}
}

func TestWebSoftDeadlineExceeded(t *testing.T) {
	// 30s remaining <= 40s margin → soft-stop.
	short, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !webSoftDeadlineExceeded(short) {
		t.Fatal("expected soft deadline with only 30s remaining")
	}
	// 120s remaining > 40s margin → keep going.
	long, cancel2 := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel2()
	if webSoftDeadlineExceeded(long) {
		t.Fatal("120s remaining should not soft-stop")
	}
	done, cancel3 := context.WithCancel(context.Background())
	cancel3()
	if !webSoftDeadlineExceeded(done) {
		t.Fatal("cancelled ctx should soft-stop")
	}
}

func TestFingerprintDropsWelfareFromPortalURLs(t *testing.T) {
	links := []string{
		"https://uni.ac.in/student-welfare/office",
		"https://erp.uni.ac.in/login",
		"https://uni.ac.in/students-clubs/dance",
		"https://exams.uni.ac.in/",
	}
	det, _ := FingerprintHigherEdTech("", "https://uni.ac.in", links)
	for _, u := range det.PortalURLs {
		low := strings.ToLower(u)
		if strings.Contains(low, "welfare") || strings.Contains(low, "clubs") {
			t.Fatalf("noise portal kept: %v", det.PortalURLs)
		}
	}
	if len(det.PortalURLs) < 2 {
		t.Fatalf("expected erp+exams portals, got %v", det.PortalURLs)
	}
	if !strings.Contains(det.PortalURLs[0], "erp.") && !strings.Contains(det.PortalURLs[0], "exams.") {
		t.Fatalf("expected sorted real portal first: %v", det.PortalURLs)
	}
}
