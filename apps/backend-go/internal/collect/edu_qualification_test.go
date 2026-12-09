package collect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestEduEntityQualificationAndExclusions(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	cases := []struct {
		company string
		website string
		wantOK  bool
	}{
		{"COEP Technological University", "https://www.coep.ac.in", true},
		{"MIT World Peace University", "https://mitwpu.edu.in", true},
		{"Symbiosis Institute of Management Studies", "https://www.sims.edu", true},
		{"University Grants Commission", "https://www.ugc.gov.in", false},
		{"AICTE Approved Colleges", "https://www.aicte-india.org", false},
		{"NBA Accreditation Portal", "https://www.nbaind.org", false},
		{"Association of Indian Universities", "https://www.aiu.ac.in", false},
		{"Study in India Portal", "https://studyinindia.gov.in", false},
		{"Government Aided Colleges in Pune", "https://dtemaharashtra.gov.in/colleges", false},
		{"Top 10 Engineering Colleges in Pune", "https://shiksha.com/b-tech/colleges-pune", false},
		{"Accurate Engineering Co Pvt Ltd", "https://www.accurateindia.com", false},
		{"Life at COEP Pune: Culture, Salary, Benefits", "https://www.ambitionbox.com/overview/coep", false},
		{"Pune International School", "https://puneinternationalschool.org", false},
	}
	for _, tc := range cases {
		ok, reason := searchprofile.ValidateEntity(tc.company, tc.website, "", prof)
		if ok != tc.wantOK {
			t.Errorf("ValidateEntity(%q, %q) = %v (%q), want %v", tc.company, tc.website, ok, reason, tc.wantOK)
		}
	}
}

func TestVerifyAndEnrichProfileWebsitesEdu(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	prof.Geography.Cities = []string{"Pune"}
	prof.RawPrompt = "iCloudEMS higher education ERP looking for colleges in Pune"

	w := &profMockWeb{
		pages: map[string]string{
			"https://mitwpu.edu.in": `<html><head><title>MIT World Peace University Pune | Official Website</title><meta name="description" content="Private engineering university in Pune offering B.Tech, MBA admissions."></head><body><h1>MIT World Peace University</h1><p>Admissions office: covidhelpdesk@mitwpu.edu.in and admissions@mitwpu.edu.in and hr@other.com</p></body></html>`,
			"https://www.coep.ac.in": `<html><head><title>COEP Technological University</title></head><body><h1>COEP Technological University</h1><p>Engineering university in Pune. Email registrar@coep.ac.in</p></body></html>`,
			"https://www.wrongsite.com": `<html><head><title>Acme Steel Manufacturers Pvt Ltd</title></head><body><p>Industrial valves and castings</p></body></html>`,
		},
	}
	j := &job{
		r:       &Runner{Web: w},
		query:   prof.RawPrompt,
		profile: prof,
	}

	mit := &Lead{
		Company:       "Life at MIT World Peace University",
		Website:       "https://mitwpu.edu.in",
		City:          "Pune",
		Email:         "covidhelpdesk@mitwpu.edu.in",
		Specialization: prof.RawPrompt,
		SearchProfile: prof,
	}
	coep := &Lead{
		Company:       "COEP Technological University",
		Website:       "https://www.coep.ac.in",
		City:          "Pune",
		Email:         "directory_leak@collegedunia.com",
		EmailConfidence: "unverified",
		SearchProfile: prof,
	}
	wrong := &Lead{
		Company:       "Symbiosis Institute of Technology",
		Website:       "https://www.wrongsite.com",
		City:          "Pune",
		SearchProfile: prof,
	}
	dirOnly := &Lead{
		Company:       "Pune Institute of Computer Technology",
		Website:       "",
		City:          "Pune",
		Email:         "shared@dirportal.org",
		SearchProfile: prof,
	}
	dirOnly2 := &Lead{
		Company:       "Vishwakarma Institute of Technology",
		Website:       "",
		City:          "Pune",
		Email:         "shared@dirportal.org",
		SearchProfile: prof,
	}

	verified := j.verifyAndEnrichProfileWebsites(context.Background(), []*Lead{mit, coep, wrong, dirOnly, dirOnly2})
	dedupRepeatedContacts(verified)

	var keptMIT, keptCOEP, keptWrong, keptDir1, keptDir2 *Lead
	for _, l := range verified {
		switch {
		case strings.Contains(l.Company, "MIT World Peace"):
			keptMIT = l
		case strings.Contains(l.Company, "COEP"):
			keptCOEP = l
		case strings.Contains(l.Company, "Symbiosis"):
			keptWrong = l
		case strings.Contains(l.Company, "Pune Institute"):
			keptDir1 = l
		case strings.Contains(l.Company, "Vishwakarma"):
			keptDir2 = l
		}
	}
	if keptWrong == nil {
		t.Fatal("expected Symbiosis record with website_mismatch metadata before quality gate")
	}
	if keptWrong.Website != "" {
		t.Fatalf("expected non-matching commercial website to be cleared on Symbiosis, got %q", keptWrong.Website)
	}
	var wrongProv map[string]any
	_ = json.Unmarshal([]byte(keptWrong.FieldProvenance), &wrongProv)
	if mm, _ := wrongProv["website_mismatch"].(bool); !mm {
		t.Fatalf("expected website_mismatch=true provenance on Symbiosis, got %v", wrongProv)
	}
	if s := leadscore.Score(keptWrong, nil); s != 0 {
		t.Fatalf("expected Symbiosis with website_mismatch score=0, got %d", s)
	}
	if keptMIT == nil || keptCOEP == nil {
		t.Fatalf("expected MIT and COEP to survive verification (mit=%v coep=%v)", keptMIT, keptCOEP)
	}
	if keptMIT.Email != "admissions@mitwpu.edu.in" {
		t.Fatalf("MIT email = %q, want admissions@mitwpu.edu.in (must reject covidhelpdesk)", keptMIT.Email)
	}
	if keptMIT.EmailConfidence != "website_verified" {
		t.Fatalf("MIT EmailConfidence = %q, want website_verified", keptMIT.EmailConfidence)
	}
	if keptCOEP.Email != "registrar@coep.ac.in" {
		t.Fatalf("COEP email = %q, want registrar@coep.ac.in", keptCOEP.Email)
	}
	sanitizeLeadAgainstPrompt(keptMIT, prof.RawPrompt, prof)
	if strings.Contains(strings.ToLower(keptMIT.Specialization), "looking for colleges") {
		t.Fatalf("Specialization still echoed raw prompt: %q", keptMIT.Specialization)
	}
	if keptDir1 == nil || keptDir2 == nil {
		t.Fatalf("expected directory-only colleges without verified site to be kept unverified, got %v %v", keptDir1, keptDir2)
	}
	if keptDir1.Email != "" || keptDir2.Email != "" {
		t.Fatalf("expected repeated shared unverified contact across distinct domains to be stripped, got %q / %q", keptDir1.Email, keptDir2.Email)
	}
	dirScore := leadscore.Score(keptDir1, nil)
	if dirScore > 45 {
		t.Fatalf("unverified directory-only college score = %d, want <= 45", dirScore)
	}
}

func TestApplyProfileCrossLinkedIsolation(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	l := &Lead{
		Company:       "COEP Technological University",
		Website:       "https://www.coep.ac.in",
		SearchProfile: prof,
	}
	studentOut := map[string]any{
		"contact_person": "Rohan Student",
		"contact_title":  "Undergraduate Student at COEP",
		"decision_makers": `[{"name":"Rohan Student","title":"Student at COEP"}]`,
	}
	if applyProfileCrossLinked(l, studentOut) {
		t.Fatal("expected Student profile from CrossLinked to be rejected for university buyer lead")
	}

	validOut := map[string]any{
		"contact_person": "Dr. Sunil Bhirud",
		"contact_title":  "Vice Chancellor at COEP Technological University",
		"decision_makers": `[{"name":"Dr. Sunil Bhirud","title":"Vice Chancellor at COEP Technological University"}]`,
	}
	if !applyProfileCrossLinked(l, validOut) {
		t.Fatal("expected valid Vice Chancellor profile from CrossLinked to apply")
	}
	if l.ContactPerson != "Dr. Sunil Bhirud" || !strings.Contains(l.ContactTitle, "Vice Chancellor") {
		t.Fatalf("CrossLinked DM = %q / %q", l.ContactPerson, l.ContactTitle)
	}
	if !strings.Contains(l.DecisionMakers, "Dr. Sunil Bhirud") {
		t.Fatalf("DecisionMakers missing Dr. Sunil Bhirud: %s", l.DecisionMakers)
	}
	_ = time.Second
}

func TestPreserveTimedOutWebCandidate_AcademicAndDirectoryRejection(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	prof.DiscoveryMode = "autonomous"
	prof.IsLegacyDefault = false

	// Academic domain hit on fetch timeout is preserved as unverified (never auto-qualified).
	cand := preserveTimedOutWebCandidate(
		leadweb.Hit{Title: "University of Delhi - Official Website", Href: "https://www.du.ac.in", Body: "Central university in Delhi"},
		"www.du.ac.in", "", prof, "Universities Higher Education India",
	)
	if cand == nil {
		t.Fatal("expected academic domain to be preserved on fetch timeout")
	}
	if cand.Website != "https://www.du.ac.in" {
		t.Fatalf("cand.Website = %q, want https://www.du.ac.in", cand.Website)
	}
	prov := parseFieldProvenance(cand.FieldProvenance)
	if v, _ := prov["website_verified"].(bool); v {
		t.Fatal("preserved timeout candidate must NEVER be marked website_verified=true")
	}
	if conf, _ := prov["identity_confidence"].(string); conf != string(leadweb.IdentityConfidenceLow) {
		t.Fatalf("identity_confidence = %q, want low", conf)
	}
	// Qualification must NOT mark unverified candidate StateQualified.
	qa := leadscore.EvaluateQualificationState(cand, prof, 50)
	if qa.State == leadscore.StateQualified {
		t.Fatalf("unverified preserved candidate must not become StateQualified, got %s", qa.State)
	}

	// Directory / aggregator domain hit on fetch timeout must still be rejected.
	if dirCand := preserveTimedOutWebCandidate(
		leadweb.Hit{Title: "Top Colleges in India | Shiksha", Href: "https://www.shiksha.com/colleges", Body: "College list"},
		"www.shiksha.com", "", prof, "Universities Higher Education India",
	); dirCand != nil {
		t.Fatalf("directory domain must be rejected on timeout, got %+v", dirCand)
	}
	// Non-institution regulator domain must still be rejected.
	if regCand := preserveTimedOutWebCandidate(
		leadweb.Hit{Title: "University Grants Commission", Href: "https://www.ugc.gov.in", Body: "UGC India"},
		"www.ugc.gov.in", "", prof, "Universities Higher Education India",
	); regCand != nil {
		t.Fatalf("regulator domain must be rejected on timeout, got %+v", regCand)
	}
}
