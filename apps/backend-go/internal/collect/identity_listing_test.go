package collect

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestListingCanonicalConflictUrbanProVsIIIT(t *testing.T) {
	listing := "UrbanProTop 10 IIT JAM Coaching"
	if !ListingCanonicalConflict(listing, "Indian Institute of Information Technology Pune", "https://iiitp.ac.in") {
		t.Fatal("UrbanPro coaching listing must conflict with IIIT Pune website")
	}
	if ok, reason := leadweb.EduEntityVerdict(listing, "", ""); ok {
		t.Fatalf("coaching listing must fail EduEntityVerdict, reason=%s", reason)
	}
}

func TestListingCanonicalConflictGenuineUniversity(t *testing.T) {
	if ListingCanonicalConflict("Prist University", "PRIST University", "https://www.prist.ac.in") {
		t.Fatal("genuine university must not be treated as listing conflict")
	}
	if ListingCanonicalConflict("MIT World Peace University", "MIT World Peace University", "https://mitwpu.edu.in") {
		t.Fatal("identical MIT WPU name must not conflict with mitwpu domain")
	}
	if ListingCanonicalConflict("Life at MIT World Peace University", "MIT World Peace University", "https://mitwpu.edu.in") {
		t.Fatal("cleaned Life-at wrapper must not conflict with MIT WPU")
	}
	if ListingCanonicalConflict("RV College of Engineering", "RV College of Engineering", "https://rvce.edu.in") {
		t.Fatal("RVCE abbreviated domain must not conflict with college name")
	}
}

func TestShouldAdoptRejectsIITSubstringCollision(t *testing.T) {
	ok, reason := shouldAdoptCanonicalName("UrbanProTop 10 IIT JAM Coaching", "Indian Institute of Information Technology")
	if ok {
		t.Fatalf("must not adopt IIIT from IIT coaching token, reason=%s", reason)
	}
}

func TestVerifyInstitutionRejectsIITTokenOnIIITDomain(t *testing.T) {
	id := leadweb.PageIdentity{
		Title:       "IIIT Pune | Indian Institute of Information Technology",
		OrgName:     "Indian Institute of Information Technology Pune",
		Description: "Premier institute of information technology",
		PlainText:   "Admissions Campus Faculty Academics",
	}
	ok, _, reason := leadweb.VerifyInstitutionWebsite("UrbanProTop 10 IIT JAM Coaching", "https://www.iiitp.ac.in", id)
	if ok {
		t.Fatalf("coaching listing must not verify against IIIT Pune, reason=%s", reason)
	}
}

func TestApplyCanonicalPreservesListingName(t *testing.T) {
	l := &Lead{Company: "UrbanProTop 10 IIT JAM Coaching", SourceURL: "https://www.urbanpro.com/x"}
	applyCanonicalCompanyName(l, "Indian Institute of Information Technology Pune", "website_verify")
	if l.Company != "UrbanProTop 10 IIT JAM Coaching" {
		t.Fatalf("company mutated: %q", l.Company)
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if preserved, _ := prov["identity_preserved"].(bool); !preserved {
		t.Fatal("expected identity_preserved")
	}
}

func TestEducationalProfileExcludesUrbanPro(t *testing.T) {
	p := &searchprofile.SearchProfile{Objective: searchprofile.ObjectiveCustomers}
	wsprofilesApplyEdu := func() {
		// Mirror ApplyCustomerEntityModeToProfile exclusions without importing cycle issues —
		// educational exclusions are stamped on the profile in wsprofiles; assert AllowsSource here.
		p.ICPCriteria.EntityMode = searchprofile.EntityEducationalInstitution
		p.SourcePreferences.ExcludedCategories = []string{"b2b_marketplace", "saas_directory", "review"}
		p.SourcePreferences.ExcludedSources = []string{"urbanpro", "bark", "thumbtack"}
	}
	wsprofilesApplyEdu()
	if p.AllowsSource("urbanpro", "directory") {
		t.Fatal("urbanpro must be excluded for educational discovery")
	}
	if !p.AllowsSource("ugc", "government") {
		t.Fatal("government registry must remain allowed")
	}
}
