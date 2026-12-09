package collect

import "testing"

func TestShouldAdoptCanonicalName_PersonNotReplacedByOrg(t *testing.T) {
	ok, reason := shouldAdoptCanonicalName("Piyush Jain", "Beyond Next Ventures")
	if ok {
		t.Fatalf("must not replace person with org, reason=%s", reason)
	}
	if reason != "person_not_replaced_by_org" {
		t.Fatalf("reason=%s", reason)
	}
}

func TestShouldAdoptCanonicalName_SharedToken(t *testing.T) {
	ok, _ := shouldAdoptCanonicalName("Acme Ventures", "Acme Ventures LLP")
	if !ok {
		t.Fatal("expected adopt on shared token / legal suffix")
	}
}

func TestShouldAdoptCanonicalName_UnrelatedOrg(t *testing.T) {
	ok, reason := shouldAdoptCanonicalName("AI Lounge", "First Cheque")
	if ok {
		t.Fatalf("unrelated orgs must not swap, reason=%s", reason)
	}
}

func TestApplyCanonicalCompanyName_PreservesPerson(t *testing.T) {
	l := &Lead{Company: "Piyush Jain"}
	applyCanonicalCompanyName(l, "Beyond Next Ventures", "website_verify")
	if l.Company != "Piyush Jain" {
		t.Fatalf("company=%q", l.Company)
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if preserved, _ := prov["identity_preserved"].(bool); !preserved {
		t.Fatal("expected identity_preserved")
	}
}
