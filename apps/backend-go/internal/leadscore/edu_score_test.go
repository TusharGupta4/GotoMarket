package leadscore

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestEducationProfileQualificationScoring(t *testing.T) {
	eduProf := searchprofile.PresetEducationICloudEMS()
	eduProf.Geography.Cities = []string{"Pune"}
	eduProf.RawPrompt = "iCloudEMS higher education ERP looking for colleges in Pune"

	verifiedCollege := MapLead(map[string]any{
		"company":          "COEP Technological University",
		"website":          "https://www.coep.ac.in",
		"email":            "registrar@coep.ac.in",
		"email_confidence": "website_verified",
		"email_provider":   "official_website",
		"phone":            "+91 20 2550 7000",
		"phone_provider":   "official_website",
		"city":             "Pune",
		"contact_person":   "Dr. Sunil Bhirud",
		"contact_title":    "Vice Chancellor",
		"linkedin_url":     "https://linkedin.com/in/sunil-bhirud",
		"specialization":   "Customer · Higher Education",
		"description":      "Autonomous engineering university in Pune with NAAC accreditation and B.Tech/M.Tech admissions.",
		"field_provenance": `{"profile_id":"education_icloudems","target_type":"customer","website_verified":true,"email_verified_on_site":true,"phone_verified_on_site":true,"matched_criteria":["website_verified","academic_domain","keyword:university","keyword:engineering","keyword:naac","city:Pune"]}`,
		"search_profile":   eduProf,
	})

	unverifiedDirCollege := MapLead(map[string]any{
		"company":          "Pune Institute of Computer Technology",
		"website":          "https://collegedunia.com/college/pict-pune",
		"email":            "info@collegedunia.com",
		"email_confidence": "unverified",
		"email_provider":   "directory_snippet",
		"city":             "Pune",
		"specialization":   "Customer · Higher Education",
		"field_provenance": `{"profile_id":"education_icloudems","target_type":"customer","directory_only":true}`,
		"search_profile":   eduProf,
	})

	regulator := MapLead(map[string]any{
		"company":          "University Grants Commission (UGC)",
		"website":          "https://www.ugc.gov.in",
		"email":            "webmaster@ugc.gov.in",
		"city":             "Delhi",
		"search_profile":   eduProf,
	})

	genericCat := MapLead(map[string]any{
		"company":        "Government Aided Colleges in Pune",
		"website":        "https://dtemaharashtra.gov.in",
		"city":           "Pune",
		"search_profile": eduProf,
	})

	mismatchedSite := MapLead(map[string]any{
		"company":          "Symbiosis Institute of Technology",
		"website":          "https://www.wrongindustrial.com",
		"email":            "covidhelpdesk@mit.org",
		"field_provenance": `{"profile_id":"education_icloudems","target_type":"customer","website_mismatch":true}`,
		"search_profile":   eduProf,
	})

	sVerified := Score(verifiedCollege, nil)
	if sVerified < 75 || Tier(sVerified) != "hot" {
		t.Fatalf("verified COEP score = %d (%s), want >= 75 (hot)", sVerified, Tier(sVerified))
	}

	sDir := Score(unverifiedDirCollege, nil)
	if sDir > 45 {
		t.Fatalf("unverified directory-only college score = %d, want <= 45", sDir)
	}

	if sReg := Score(regulator, nil); sReg != 0 {
		t.Fatalf("UGC regulator score = %d, want 0", sReg)
	}
	if sCat := Score(genericCat, nil); sCat != 0 {
		t.Fatalf("generic category score = %d, want 0", sCat)
	}
	if sMis := Score(mismatchedSite, nil); sMis != 0 {
		t.Fatalf("mismatched website score = %d, want 0", sMis)
	}
}
