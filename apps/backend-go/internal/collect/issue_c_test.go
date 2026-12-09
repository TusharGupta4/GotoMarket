package collect

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestCanonicalInstitutionalRootURLMumbaiSubpage(t *testing.T) {
	root, sub, changed := leadweb.CanonicalInstitutionalRootURL(
		"https://mu.ac.in/university-of-mumbai-law-academyumla",
	)
	if !changed {
		t.Fatal("expected institutional root canonicalization")
	}
	if !strings.EqualFold(root, "https://mu.ac.in") && root != "https://mu.ac.in" {
		t.Fatalf("root=%q", root)
	}
	if !strings.Contains(sub, "university-of-mumbai-law-academyumla") {
		t.Fatalf("subpage not preserved: %q", sub)
	}
	// Unrelated commercial deep links must not be rewritten.
	if _, _, ch := leadweb.CanonicalInstitutionalRootURL("https://example.com/about/team"); ch {
		t.Fatal("commercial domain must not canonicalize")
	}
}

func TestStripDeemedToBeUniversityKeepsNMIMS(t *testing.T) {
	toks := leadweb.DistinctiveEduTokens("NMIMS Deemed-to-be-University")
	joined := strings.Join(toks, " ")
	if !strings.Contains(joined, "nmims") {
		t.Fatalf("NMIMS brand token missing after deemed strip: %v", toks)
	}
	for _, bad := range []string{"deemed", "to", "be"} {
		for _, tok := range toks {
			if tok == bad {
				t.Fatalf("descriptor token %q should be stripped, got %v", bad, toks)
			}
		}
	}
}

func TestSoftAcronymHSCUVsHSNCU(t *testing.T) {
	if !leadweb.SoftAcronymDomainMatch("HSCU University, Mumbai", "https://hsncu.edu.in") {
		t.Fatal("HSCU vs hsncu must soft-match on academic domain")
	}
	if leadweb.SoftAcronymDomainMatch("UrbanPro Coaching", "https://iiitp.ac.in") {
		t.Fatal("coaching listing must not soft-match IIIT domain")
	}
}

func TestOfficialInstitutionDomainGovUniversity(t *testing.T) {
	if !leadweb.IsOfficialInstitutionDomain("https://aud.delhi.gov.in") {
		t.Fatal("aud.delhi.gov.in must count as official institution domain")
	}
	if leadweb.IsOfficialInstitutionDomain("https://delhi.gov.in") {
		t.Fatal("bare delhi.gov.in must remain non-institutional")
	}
	if leadweb.IsOfficialInstitutionDomain("https://ugc.gov.in") {
		t.Fatal("UGC regulator must remain excluded")
	}
}

func TestIssueCRejectedCasesNeedsReviewOrVerify(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	cases := []struct {
		company string
		website string
		html    string
		wantOK  bool // VerifyWebsite succeeds
		review  bool // borderline → needs_review helper
	}{
		{
			company: "University of Mumbai",
			website: "https://mu.ac.in/university-of-mumbai-law-academyumla",
			html:    `<html><head><title>University of Mumbai | Official Portal</title></head><body><h1>University of Mumbai</h1><p>Examinations and academics in Mumbai.</p></body></html>`,
			wantOK:  true,
		},
		{
			company: "HSCU University, Mumbai",
			website: "https://hsncu.edu.in",
			html:    `<html><head><title>HSNC University Mumbai</title></head><body><h1>HSNC University</h1><p>Mumbai campus admissions.</p></body></html>`,
			wantOK:  true, // soft acronym
		},
		{
			company: "Dr. Homi Bhabha State University : HBSU",
			website: "https://hbsu.ac.in",
			html:    `<html><head><title>Dr Homi Bhabha State University</title></head><body><h1>HBSU Mumbai</h1><p>State university campus faculty.</p></body></html>`,
			wantOK:  true,
		},
		{
			company: "NMIMS Deemed-to-be-University",
			website: "https://www.nmims.edu",
			html:    `<html><head><title>NMIMS | Official Website</title></head><body><h1>NMIMS</h1><p>Deemed university schools of business and technology.</p></body></html>`,
			wantOK:  true,
		},
		{
			company: "Dr. B.R. Ambedkar University Delhi",
			website: "https://aud.delhi.gov.in",
			html:    `<html><head><title>Dr. B.R. Ambedkar University Delhi</title></head><body><h1>AUD Delhi</h1><p>University campus academics Delhi.</p></body></html>`,
			wantOK:  true,
		},
		{
			company: "University of Delhi",
			website: "https://www.du.ac.in",
			html:    `<html><head><title>University of Delhi</title></head><body><h1>University of Delhi</h1><p>Central university admissions.</p></body></html>`,
			wantOK:  true,
		},
		{
			company: "Jawaharlal Nehru University",
			website: "https://www.jnu.ac.in",
			html:    `<html><head><title>Jawaharlal Nehru University</title></head><body><h1>JNU</h1><p>University research campus Delhi.</p></body></html>`,
			wantOK:  true,
		},
	}

	for _, tc := range cases {
		root, _, changed := leadweb.CanonicalInstitutionalRootURL(tc.website)
		site := tc.website
		if changed {
			site = root
		}
		site = NormalizeURL(site)
		id := leadweb.ExtractPageIdentity(tc.html)
		ok, can, reason, _ := searchprofile.VerifyWebsite(tc.company, site, id, prof)
		if tc.wantOK && !ok {
			// Soft path: needs_review must still fire for official domains.
			l := &Lead{Company: tc.company, Website: site, City: "Mumbai"}
			if !shouldNeedsReviewWebsite(l, site, id, reason, prof) {
				t.Errorf("%q vs %q: VerifyWebsite failed (%s) and needs_review=false (canonical=%q)",
					tc.company, site, reason, can)
			}
			continue
		}
		if !tc.wantOK && ok {
			t.Errorf("%q unexpectedly verified", tc.company)
		}
		if ok && ListingCanonicalConflict(tc.company, can, site) {
			t.Errorf("%q listing conflict against own official site %q (canonical=%q)", tc.company, site, can)
		}
	}
}

func TestNeedsReviewQualityGateKeepsLead(t *testing.T) {
	l := &Lead{
		Company: "HSCU University, Mumbai",
		Website: "https://hsncu.edu.in",
		City:    "Mumbai",
		Score:   40,
	}
	stampNeedsReview(l, l.Website, "HSNC University", "website_name_mismatch", leadweb.PageIdentity{
		Title: "HSNC University Mumbai",
	})
	prov := parseFieldProvenance(l.FieldProvenance)
	if needs, _ := prov["needs_review"].(bool); !needs {
		t.Fatal("expected needs_review=true")
	}
	if st, _ := prov["qualification_state"].(string); st != string(leadscore.StateNeedsReview) {
		t.Fatalf("qualification_state=%v", st)
	}
	if l.Website == "" {
		t.Fatal("needs_review must retain official website")
	}
	raw, _ := json.Marshal(prov)
	if !strings.Contains(string(raw), "needs_review") {
		t.Fatalf("provenance missing needs_review: %s", raw)
	}
}

func TestListingConflictStillBlocksUrbanPro(t *testing.T) {
	if !ListingCanonicalConflict(
		"UrbanProTop 10 IIT JAM Coaching",
		"Indian Institute of Information Technology Pune",
		"https://iiitp.ac.in",
	) {
		t.Fatal("UrbanPro contamination must remain a listing conflict")
	}
}

func TestMumbaiHomePageAndDirtyTitleCleanup(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	mu := &Lead{Company: "University of Mumbai", Website: "https://mu.ac.in", City: "Mumbai"}
	muID := leadweb.PageIdentity{Title: "Home Page : University of Mumbai"}
	if !shouldNeedsReviewWebsite(mu, "https://mu.ac.in", muID, "identity_preserved_foreign_org_page", prof) {
		t.Fatal("expected mu.ac.in identity_preserved_foreign_org_page to route to needs_review")
	}
	coaching := &Lead{Company: "Rao IIT Academy", Website: "https://iiitp.ac.in", City: "Pune"}
	if shouldNeedsReviewWebsite(coaching, "https://iiitp.ac.in", leadweb.PageIdentity{Title: "IIIT Pune"}, "identity_preserved_foreign_org_page", prof) {
		t.Fatal("coaching listing must not route to needs_review on unrelated official site")
	}
	if got := CleanName("Shah &amp; Anchor Kutchhi Engineering College"); got != "Shah & Anchor Kutchhi Engineering College" {
		t.Fatalf("CleanName entity decode = %q", got)
	}
	if got := leadweb.CleanEduEntityTitle("Gallery : University Of Mumbai"); got != "University Of Mumbai" {
		t.Fatalf("CleanEduEntityTitle = %q, want University Of Mumbai", got)
	}
	for _, bad := range []string{"University", "Top Engineering College", "Rao IIT Academy", "Master Mind Junior College"} {
		if ok, _ := leadweb.EduEntityVerdict(bad, "", ""); ok {
			t.Errorf("EduEntityVerdict(%q) = true, want false", bad)
		}
	}
	if got := CleanName("Pillai University | Pillai University"); got != "Pillai University" {
		t.Fatalf("CleanName repeated pipe = %q, want Pillai University", got)
	}
	if got := CleanName("VIT | Vidyalankar Institute of Technology"); got != "VIT | Vidyalankar Institute of Technology" {
		t.Fatalf("CleanName distinct pipe modified = %q", got)
	}
	if ok, r := leadweb.EduEntityVerdict("Jai Hind Arts, Science & Junior College", "", ""); !ok {
		t.Fatalf("degree+junior college should stay eligible, got %s", r)
	}

	mumbaiProf := searchprofile.PresetEducationICloudEMS()
	mumbaiProf.IsLegacyDefault = false
	mumbaiProf.Geography.Cities = []string{"Mumbai"}
	mumbaiProf.Geography.Countries = []string{"India"}
	hyd := NewLead(Lead{Company: "St Peters Engineering College", Website: "https://www.spechyd.ac.in", City: "Hyderabad", State: "Telangana"})
	if v := judgeLeadGeography(hyd, "Universities Higher Education Mumbai India", mumbaiProf); v.keep {
		t.Fatalf("expected Hyderabad institution rejected in Mumbai-scoped job")
	}
	thane := NewLead(Lead{Company: "University of Mumbai Thane Sub-Campus", Website: "https://mu.ac.in", City: "Thane"})
	if v := judgeLeadGeography(thane, "Universities Higher Education Mumbai India", mumbaiProf); !v.keep {
		t.Fatalf("expected Mumbai metro Thane sub-campus kept, got %s", v.reason)
	}
	indiaProf := searchprofile.PresetEducationICloudEMS()
	indiaProf.IsLegacyDefault = false
	indiaProf.Geography.Cities = nil
	indiaProf.Geography.Countries = []string{"India"}
	if v := judgeLeadGeography(hyd, "Universities Higher Education India", indiaProf); !v.keep {
		t.Fatalf("expected Hyderabad kept in India-wide job, got %s", v.reason)
	}
}

func TestPhase0Named9InstitutionsRegression(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	prof.IsLegacyDefault = false
	cases := []struct {
		name    string
		company string
		website string
		city    string
		html    string
	}{
		{"1_University_of_Mumbai", "University of Mumbai", "https://mu.ac.in/university-of-mumbai-law-academyumla", "Mumbai", `<html><head><title>Home Page : University of Mumbai</title></head><body><h1>Welcome</h1><p>University of Mumbai examinations and academics in Mumbai.</p></body></html>`},
		{"2_NMIMS", "NMIMS Deemed-to-be-University", "https://www.nmims.edu", "Mumbai", `<html><head><title>NMIMS | Official Website</title></head><body><h1>NMIMS</h1><p>Deemed university schools of business and technology.</p></body></html>`},
		{"3_HSNC_HSCU", "HSCU University, Mumbai", "https://hsncu.edu.in", "Mumbai", `<html><head><title>HSNC University Mumbai</title></head><body><h1>HSNC University</h1><p>Mumbai campus admissions.</p></body></html>`},
		{"4_Ambedkar_Delhi", "Dr. B.R. Ambedkar University Delhi", "https://aud.delhi.gov.in", "Delhi", `<html><head><title>Dr. B.R. Ambedkar University Delhi</title></head><body><h1>AUD Delhi</h1><p>State university established by Government of NCT of Delhi.</p></body></html>`},
		{"5_Narula", "Narula Institute of Technology", "https://www.nit.ac.in", "Kolkata", `<html><head><title>Narula Institute of Technology</title></head><body><h1>NIT Kolkata</h1><p>Engineering college academics and admissions in Kolkata.</p></body></html>`},
		{"6_MPC_Auto", "MPC Auto. College", "https://www.mpccollege.ac.in", "Baripada", ``},
		{"7_Surana", "Surana College Autonomous", "https://www.suranacollege.edu.in", "Bangalore", ``},
		{"8_HBSU", "Dr. Homi Bhabha State University : HBSU", "https://hbsu.ac.in", "Mumbai", `<html><head><title>Dr Homi Bhabha State University</title></head><body><h1>HBSU Mumbai</h1><p>State university campus faculty.</p></body></html>`},
		{"9_SRM", "SRM University Kancheepuram", "https://www.srmist.edu.in", "Chennai", `<html><head><title>SRM Institute of Science and Technology</title></head><body><h1>SRMIST</h1><p>University academics and admissions.</p></body></html>`},
	}

	for _, tc := range cases {
		l := NewLead(Lead{Company: tc.company, Website: tc.website, City: tc.city, Source: "web_search"})
		site := NormalizeURL(tc.website)
		if root, sub, changed := leadweb.CanonicalInstitutionalRootURL(site); changed {
			setLeadFieldProvenance(l, map[string]any{"institutional_subpage_url": sub, "institutional_root_url": root})
			site = NormalizeURL(root)
		}
		id := leadweb.ExtractPageIdentity(tc.html)
		okVerify, canonical, verifyReason, _ := searchprofile.VerifyWebsite(l.Company, site, id, prof)
		outcome := "stored"
		reason := "verified"
		if !okVerify {
			if shouldNeedsReviewWebsite(l, site, id, verifyReason, prof) {
				stampNeedsReview(l, site, canonical, verifyReason, id)
				outcome = "needs_review"
				reason = verifyReason
			} else {
				l.Website = ""
				outcome = "rejected"
				reason = verifyReason
			}
		} else {
			applyCanonicalCompanyName(l, canonical, "website_verify")
			if ListingCanonicalConflict(l.Company, canonical, site) {
				if shouldNeedsReviewWebsite(l, site, id, "identity_preserved_foreign_org_page", prof) {
					stampNeedsReview(l, site, canonical, "identity_preserved_foreign_org_page", id)
					outcome = "needs_review"
					reason = "identity_preserved_foreign_org_page"
				} else {
					l.Website = ""
					outcome = "rejected"
					reason = "identity_preserved_foreign_org_page"
				}
			} else {
				l.Website = site
				setLeadFieldProvenance(l, map[string]any{"website_verified": true})
			}
		}
		oc := searchprofile.ClassifyOrganization(l.Company, l.Website, "", l.Website, prof)
		setLeadFieldProvenance(l, map[string]any{"org_class": oc.Class})
		qa := leadscore.EvaluateQualificationState(l, prof, 50)
		valOK, valReason := searchprofile.ValidateEntity(l.Company, l.Website, "", prof)
		if outcome == "stored" && (searchprofile.ClassBlocksQualification(oc.Class, "customer") || qa.State == leadscore.StateRejected || !valOK) {
			outcome = "rejected"
			reason = firstNonEmptyStr(valReason, string(qa.State), oc.Rationale)
		}
		t.Logf("%s | site=%q | okVerify=%v | valOK=%v | org_class=%s | qual=%s | outcome=%s | reason=%s",
			tc.name, site, okVerify, valOK, oc.Class, qa.State, outcome, reason)
	}
}
