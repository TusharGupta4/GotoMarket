package collect

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestValidateLeadRetainsZeroContactGenuineInstitution(t *testing.T) {
	prof := &searchprofile.SearchProfile{IsLegacyDefault: false}
	l := &Lead{
		Company:       "REVA University",
		SourceURL:     "https://maps.google.com/?cid=123",
		SearchProfile: prof,
		FieldProvenance: `{"external_id":"U-0123","external_source":"aishe"}`,
	}
	ok, reason := ValidateLead(l)
	if !ok {
		t.Fatalf("expected retain, got reject %q", reason)
	}
	if !strings.Contains(l.FieldProvenance, `"institution_status"`) {
		t.Fatalf("expected institution_status stamp, got %s", l.FieldProvenance)
	}
}

func TestValidateLeadRejectsListicleWithoutIdentity(t *testing.T) {
	prof := &searchprofile.SearchProfile{IsLegacyDefault: false}
	l := &Lead{Company: "Top Open University", SearchProfile: prof}
	ok, reason := ValidateLead(l)
	if ok || reason != "listicle_title" {
		t.Fatalf("got ok=%v reason=%q", ok, reason)
	}
}

func TestValidateLeadRejectsForeignUSPhone(t *testing.T) {
	prof := &searchprofile.SearchProfile{IsLegacyDefault: false, TargetEntityKind: searchprofile.EntityEducationalInstitution}
	l := &Lead{
		Company: "Some College", Website: "https://somecollege.ac.in",
		Phone: "949-555-1234", SearchProfile: prof,
	}
	ok, _ := ValidateLead(l)
	if !ok {
		t.Fatal("lead with website should remain valid")
	}
	if l.Phone != "" {
		t.Fatalf("US NANP phone should be cleared, got %q", l.Phone)
	}
}

func TestValidateLeadKeepsIndianMobile(t *testing.T) {
	prof := &searchprofile.SearchProfile{IsLegacyDefault: false}
	l := &Lead{
		Company: "Local College", Website: "https://local.ac.in",
		Phone: "+91 98765 43210", SearchProfile: prof,
	}
	_, _ = ValidateLead(l)
	if l.Phone == "" {
		t.Fatal("Indian +91 mobile must be kept")
	}
}

func TestRetainGenuineInstitutionAtGate(t *testing.T) {
	l := &Lead{Company: "NMIMS", Website: "https://nmims.edu", City: "Mumbai", FieldProvenance: `{"org_class":"educational_institution"}`}
	if !retainGenuineInstitutionAtGate(l) {
		t.Fatal("genuine edu with website must retain")
	}
	foreign := &Lead{Company: "IE University India Office", FieldProvenance: `{"org_class":"foreign_rep_office"}`}
	if retainGenuineInstitutionAtGate(foreign) {
		t.Fatal("foreign class must not retain")
	}
	listicle := &Lead{Company: "Top Open University"}
	if retainGenuineInstitutionAtGate(listicle) {
		t.Fatal("listicle without identity must not retain")
	}
}

func TestDeriveInstitutionStatus(t *testing.T) {
	discovered := &Lead{Company: "X", SourceURL: "https://maps.example/1"}
	if DeriveInstitutionStatus(discovered) != InstitutionDiscovered {
		t.Fatalf("got %s", DeriveInstitutionStatus(discovered))
	}
	researched := &Lead{Company: "X", Website: "https://x.ac.in"}
	if DeriveInstitutionStatus(researched) != InstitutionResearched {
		t.Fatalf("got %s", DeriveInstitutionStatus(researched))
	}
	contactable := &Lead{Company: "X", Website: "https://x.ac.in", Email: "info@x.ac.in"}
	if DeriveInstitutionStatus(contactable) != InstitutionContactable {
		t.Fatalf("got %s", DeriveInstitutionStatus(contactable))
	}
}
