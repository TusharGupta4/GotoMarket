package collect

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestHardEntityRejectReason(t *testing.T) {
	if !hardEntityRejectReason("job_or_course_title") {
		t.Fatal("job boards must stay hard-rejected")
	}
	if !hardEntityRejectReason("coaching_or_edtech") {
		t.Fatal("coaching must stay hard-rejected")
	}
	if hardEntityRejectReason("website_not_educational") {
		t.Fatal("website_not_educational is soft — retainable")
	}
}

func TestRetainGenuineDespiteQualificationRejected(t *testing.T) {
	l := &Lead{
		Company:         "Malla Reddy Deemed University",
		Website:         "https://mrdu.edu.in",
		FieldProvenance: `{"qualification_state":"rejected","org_class":"educational_institution"}`,
	}
	if !retainGenuineInstitutionAtGate(l) {
		t.Fatal("genuine deemed university must retain even when qualification_state=rejected")
	}
}

func TestRetainGenuineWebsiteMismatchDirectoryOnly(t *testing.T) {
	l := &Lead{
		Company:         "Alliance University Bangalore",
		SourceURL:       "https://www.justdial.com/Bangalore/Alliance-University",
		Website:         "",
		FieldProvenance: `{"website_mismatch":true,"website_verify_reason":"excluded_or_platform_domain"}`,
	}
	if !retainHEIAtSoftReject(l) {
		t.Fatal("directory-sourced university with HEI name must retain at soft reject")
	}
	jobNoise := &Lead{
		Company:   "Jobs.Example",
		Website:   "https://jobs.example",
		SourceURL: "https://jobs.example/careers",
	}
	if retainHEIAtSoftReject(jobNoise) {
		t.Fatal("job-board noise must not soft-retain merely because it has a website")
	}
}

func TestSanitizeSecondaryEmailsDropsPackageVersions(t *testing.T) {
	l := &Lead{
		SecondaryEmails: "admissions@bennett.edu.in, jquery-validation@1.22, bootstrap-icons@1.11, info@bennett.edu.in",
	}
	sanitizeSecondaryEmails(l)
	if strings.Contains(l.SecondaryEmails, "jquery") || strings.Contains(l.SecondaryEmails, "bootstrap") {
		t.Fatalf("package versions must be stripped, got %q", l.SecondaryEmails)
	}
	if !strings.Contains(l.SecondaryEmails, "admissions@bennett.edu.in") {
		t.Fatalf("real emails must remain, got %q", l.SecondaryEmails)
	}
}

func TestSanitizeContactPersonName(t *testing.T) {
	l := &Lead{ContactPerson: "Prof. Debasis Das Email"}
	sanitizeContactPersonName(l)
	if strings.Contains(strings.ToLower(l.ContactPerson), "email") {
		t.Fatalf("trailing Email label must be stripped, got %q", l.ContactPerson)
	}
	if !strings.Contains(l.ContactPerson, "Debasis") {
		t.Fatalf("person name must remain, got %q", l.ContactPerson)
	}

	tw := &Lead{ContactPerson: "Campus Office (@MAHE_Manipal)"}
	sanitizeContactPersonName(tw)
	if strings.Contains(tw.ContactPerson, "@") || strings.Contains(tw.ContactPerson, "MAHE_Manipal") {
		t.Fatalf("twitter handle must be stripped, got %q", tw.ContactPerson)
	}
}

func TestCleanEmailForProfileRejectsNumericTLD(t *testing.T) {
	p := &searchprofile.SearchProfile{IsLegacyDefault: false}
	if searchprofile.CleanEmailForProfile("jquery-validation@1.22", "https://bennett.edu.in", true, p) {
		t.Fatal("npm version string must be rejected even when officialVerified")
	}
	if !searchprofile.CleanEmailForProfile("admissions@bennett.edu.in", "https://bennett.edu.in", true, p) {
		t.Fatal("institutional email must pass")
	}
}

func TestShouldNeedsReviewWebsiteNotEducational(t *testing.T) {
	prof := &searchprofile.SearchProfile{
		IsLegacyDefault:  false,
		TargetEntityKind: searchprofile.EntityEducationalInstitution,
	}
	l := &Lead{Company: "Aliah University", City: "Kolkata", Website: "https://www.aliah.ac.in"}
	id := leadweb.PageIdentity{
		Title:       "Aliah University",
		Description: "Aliah University Kolkata admissions",
		H1:          "Aliah University",
	}
	if !shouldNeedsReviewWebsite(l, l.Website, id, "website_not_educational", prof) {
		t.Fatal("website_not_educational on official .ac.in HEI must route to needs_review")
	}
}

func TestApplyHigherEdFingerprintFromHTMLStampsFields(t *testing.T) {
	html := `<html><body>
		<h1>Sample State University</h1>
		<p>Student strength of 12500 students enrolled for academic year 2024-25.</p>
		<p>Expression of Interest (EOI) for University ERP implementation.</p>
		<a href="/icloudems-login">iCloudEMS Portal</a>
	</body></html>`
	l := &Lead{Company: "Sample State University", Website: "https://sample.ac.in"}
	ApplyHigherEdFingerprintFromHTML(l, html, l.Website)
	if !strings.Contains(l.FieldProvenance, "student_strength") &&
		!strings.Contains(l.FieldProvenance, "erp_detection") &&
		!strings.Contains(l.FieldProvenance, "active_opportunities") {
		t.Fatalf("expected HEI fingerprint stamps, got %s", l.FieldProvenance)
	}
}

func TestForeignUSEduLeakBlocked(t *testing.T) {
	us := &Lead{Company: "Northwestern Health Sciences University", Website: "https://nwhealth.edu", Phone: "9528884777"}
	if !isForeignUSEduLeak(us) || retainHEIAtSoftReject(us) {
		t.Fatal("US .edu without India evidence must be blocked")
	}
	lj := &Lead{Company: "La' James International College", Website: "https://ljic.edu"}
	if retainHEIAtSoftReject(lj) {
		t.Fatal("ljic.edu must not soft-retain")
	}
	nmims := &Lead{Company: "NMIMS Deemed University", Website: "https://www.nmims.edu", City: "Mumbai"}
	if isForeignUSEduLeak(nmims) || !retainHEIAtSoftReject(nmims) {
		t.Fatal("Indian HEI on .edu with Mumbai city must retain")
	}
}

func TestRolePhoneAndNamedOfficerExtraction(t *testing.T) {
	html := `<html><body>
		<p>Registrar: Dr. Anita Sharma</p>
		<p>Controller of Examinations: 0755-2491052</p>
		<p>Prof. Ramesh Kumar, Vice Chancellor</p>
		<p>exam@sample.ac.in</p>
	</body></html>`
	contacts := ExtractInstitutionalContacts(html, "https://sample.ac.in/administration")
	hasRegistrar := false
	hasCOEPhone := false
	hasVC := false
	for _, c := range contacts {
		if strings.Contains(strings.ToLower(c.Title), "registrar") && strings.Contains(c.Name, "Anita") {
			hasRegistrar = true
		}
		if strings.Contains(strings.ToLower(c.Title), "controller") && c.Phone != "" {
			hasCOEPhone = true
		}
		if strings.Contains(strings.ToLower(c.Title), "vice") && strings.Contains(c.Name, "Ramesh") {
			hasVC = true
		}
	}
	if !hasRegistrar || !hasCOEPhone || !hasVC {
		t.Fatalf("expected registrar/COE phone/VC, got %+v", contacts)
	}
	l := &Lead{Company: "Sample University", Website: "https://sample.ac.in"}
	ApplyInstitutionalContacts(l, contacts)
	if l.Phone == "" || isTruncatedPhoneFragment(l.Phone) {
		t.Fatalf("role phone not applied, phone=%q", l.Phone)
	}
	if l.ContactPerson == "" {
		t.Fatal("named officer not stamped")
	}
}

func TestSanitizeSecondaryPhonesDropsTruncated(t *testing.T) {
	l := &Lead{
		Phone:           "0755-4246498",
		SecondaryPhones: "001036888, 010700500, +91-9876543210, 0755-4246498",
	}
	sanitizeSecondaryPhones(l)
	if strings.Contains(l.SecondaryPhones, "001036888") || strings.Contains(l.SecondaryPhones, "010700500") {
		t.Fatalf("truncated fragments must drop, got %q", l.SecondaryPhones)
	}
	if !strings.Contains(l.SecondaryPhones, "9876543210") {
		t.Fatalf("valid mobile must remain, got %q", l.SecondaryPhones)
	}
	if strings.Contains(onlyDigits(l.SecondaryPhones), onlyDigits(l.Phone)) {
		t.Fatalf("primary must not duplicate in secondary, got %q", l.SecondaryPhones)
	}
}

func TestForeignUSEduHardRejectedMidwestern(t *testing.T) {
	us := &Lead{Company: "Midwestern Career College", Website: "https://mccollege.edu"}
	if !isForeignUSEduLeak(us) {
		t.Fatal("Midwestern Career College .edu must be foreign leak")
	}
}

func TestPortalVendorCrawlFromFetch(t *testing.T) {
	home := `<html><body><a href="https://erp.sample.ac.in/login">ERP Portal</a></body></html>`
	portal := `<html><body>Powered by MasterSoft ERP</body></html>`
	about := `<html><body>Total number of students: 18,500 Academic Year 2024-25</body></html>`
	l := &Lead{Company: "Sample University", Website: "https://sample.ac.in", Email: "info@sample.ac.in"}
	fetch := PageFetcher(func(u string) (string, bool) {
		switch {
		case strings.Contains(u, "erp.sample"):
			return portal, true
		case strings.Contains(u, "/about"):
			return about, true
		default:
			return "", false
		}
	})
	ApplyHigherEdFingerprint(l, home, l.Website, fetch)
	if !strings.Contains(l.FieldProvenance, "MasterSoft") {
		t.Fatalf("expected MasterSoft vendor from portal crawl, got %s", l.FieldProvenance)
	}
	if !strings.Contains(l.FieldProvenance, "student_strength") {
		t.Fatalf("expected student_strength from /about, got %s", l.FieldProvenance)
	}
	StampInstitutionStatus(l)
	if !strings.Contains(l.FieldProvenance, `"priority_fit"`) {
		t.Fatalf("expected collect priority_fit stamp, got %s", l.FieldProvenance)
	}
}

func TestJobBoardNoiseNeverSoftRetained(t *testing.T) {
	cases := []*Lead{
		{Company: "Deemed University Jobs", Website: "https://deemedjobs.in"},
		{Company: "College Teaching Jobs", Website: "https://teachingjobs.in"},
		{Company: "Vels University Jobs", Website: "https://velsuniv.ac.in/careers"},
		{Company: "M.S. University Faculty of Commerce · Vadodara · on Kaam.com", Website: "https://kaam.com/msu"},
	}
	for _, c := range cases {
		if retainHEIAtSoftReject(c) || retainGenuineInstitutionAtGate(c) {
			t.Fatalf("job-board noise %q must not be retained", c.Company)
		}
	}
	if !hardEntityRejectReason("excluded_or_platform_domain") {
		t.Fatal("excluded_or_platform_domain must be a hard reject reason")
	}
}

func TestBogusDMAndPunctuationAndAcademicYearHygiene(t *testing.T) {
	l := &Lead{
		Company:       "::: PATLIPUTRA UNIVERSITY, PATNA",
		ContactPerson: "political polarities",
	}
	sanitizeContactPersonName(l)
	sanitizeInstitutionNamePunctuation(l)
	if l.ContactPerson != "" {
		t.Fatalf("expected bogus DM cleared, got %q", l.ContactPerson)
	}
	if l.Company != "PATLIPUTRA UNIVERSITY, PATNA" {
		t.Fatalf("expected cleaned company, got %q", l.Company)
	}

	l2 := &Lead{Company: "Aryabhatta Knowledge University, Patna:."}
	sanitizeInstitutionNamePunctuation(l2)
	if l2.Company != "Aryabhatta Knowledge University, Patna" {
		t.Fatalf("expected trailing :. stripped, got %q", l2.Company)
	}

	if got := normalizeAcademicYear("2026-08"); got != "" {
		t.Fatalf("date 2026-08 must not parse as academic year, got %q", got)
	}
	if got := normalizeAcademicYear("2000-01"); got != "" {
		t.Fatalf("old year 2000-01 must not parse as academic year, got %q", got)
	}
	if got := normalizeAcademicYear("2027-28"); got != "" {
		t.Fatalf("future year 2027-28 must not parse as academic year, got %q", got)
	}
	if got := extractAcademicYear("Report dated 2026-08-12 for 2024-25 intake", ""); got != "2024-25" {
		t.Fatalf("expected 2024-25 after skipping 2026-08, got %q", got)
	}
}
