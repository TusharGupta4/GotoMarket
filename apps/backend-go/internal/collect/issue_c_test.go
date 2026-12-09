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
