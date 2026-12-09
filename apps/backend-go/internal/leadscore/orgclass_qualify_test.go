package leadscore

import (
	"encoding/json"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestOrgClassBlocksCustomerVendor(t *testing.T) {
	oc := searchprofile.OrgClassification{
		Class:     searchprofile.ClassCompetitorVendor,
		Rationale: "software_vendor_not_buyer",
		Evidence:  []string{"erp_vendor_cue"},
	}
	prov := StampOrgClassification(`{}`, oc)
	l := MapLead{
		"company":          "EduERP",
		"website":          "https://eduerp.example",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		IsLegacyDefault: false,
		TargetIndustries: []string{"Higher Education"},
	}
	qa := EvaluateQualificationState(l, p, 50)
	if qa.State != StateRejected {
		t.Fatalf("state=%s want rejected; criteria=%v", qa.State, qa.CriteriaStatus)
	}
	if qa.CriteriaStatus["org_class"] != CriterionContradicted {
		t.Fatalf("org_class status=%v", qa.CriteriaStatus["org_class"])
	}
}

func TestOrgClassUnknownDoesNotReject(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassUnknown, Rationale: "ambiguous"}
	prov := StampOrgClassification(`{"website_verified":true}`, oc)
	l := MapLead{
		"company":          "Horizon Group",
		"website":          "https://horizon.example",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{Objective: searchprofile.ObjectiveCustomers, DiscoveryMode: "autonomous", IsLegacyDefault: false}
	qa := EvaluateQualificationState(l, p, 40)
	if qa.State == StateRejected {
		t.Fatal("unknown org class must not reject")
	}
	if qa.State == StateQualified {
		t.Fatal("unknown org class must not fully qualify")
	}
}

func TestProductFitUnsetWithoutAssessment(t *testing.T) {
	l := MapLead{"company": "Uni A", "website": "https://unia.example", "field_provenance": `{"website_verified":true}`}
	p := &searchprofile.SearchProfile{Objective: searchprofile.ObjectiveCustomers, IsLegacyDefault: false}
	qa := EvaluateQualificationState(l, p, 40)
	bd := ComputeScoreBreakdown(l, p, qa, 40)
	if bd.ProductFit != nil {
		t.Fatal("product_fit must remain nil without enrichment assessment")
	}
	stamped := StampScoreBreakdown(`{}`, bd)
	var m map[string]any
	if err := json.Unmarshal([]byte(stamped), &m); err != nil {
		t.Fatal(err)
	}
	scores, _ := m["scores"].(map[string]any)
	if _, ok := scores["product_fit"]; ok {
		t.Fatalf("product_fit must not be stamped without assessment: %v", scores)
	}
	// When Phase 4 assessment provides a score, it must round-trip.
	fit := 72
	ApplyFitScores(&bd, &fit, nil, nil, nil)
	stamped2 := StampScoreBreakdown(`{}`, bd)
	_ = json.Unmarshal([]byte(stamped2), &m)
	scores, _ = m["scores"].(map[string]any)
	if scores["product_fit"] != float64(72) {
		t.Fatalf("product_fit not stamped after assessment: %v", scores)
	}
}

func TestBuyingIntentNotFromWebsiteAlone(t *testing.T) {
	l := MapLead{
		"company":          "Uni A",
		"website":          "https://unia.example",
		"field_provenance": `{"website_verified":true}`,
	}
	get := func(k string) any { v, _ := l.Get(k); return v }
	prov := parseScoreProvenance(get("field_provenance"))
	if buyingIntentScore(get, prov) != 0 {
		t.Fatal("website presence must not invent buying intent")
	}
}
