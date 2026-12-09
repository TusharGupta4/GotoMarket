package leadscore

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestClassUnknownNeverFullyQualified(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassUnknown, Rationale: "ambiguous"}
	prov := StampOrgClassification(`{"website_verified":true}`, oc)
	l := MapLead{
		"company":          "Horizon Group",
		"website":          "https://horizon.example",
		"description":      "Working across education and technology solutions platform software",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		DiscoveryMode:    "autonomous",
		IsLegacyDefault:  false,
		TargetIndustries: []string{"Higher Education"},
		ICPCriteria:      searchprofile.ICPCriteria{Keywords: []string{"solutions", "platform", "software", "company"}},
	}
	qa := EvaluateQualificationState(l, p, 70)
	if qa.State == StateRejected {
		t.Fatal("unknown must not reject")
	}
	if qa.State == StateQualified {
		t.Fatalf("ClassUnknown must never reach StateQualified; got %s criteria=%v", qa.State, qa.CriteriaStatus)
	}
}

func TestGenericKeywordsInsufficientForQualified(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassPotentialCustomer, Rationale: "buyer_self_identity", Evidence: []string{"buyer_name_self_identity"}}
	prov := StampOrgClassification(`{"website_verified":true}`, oc)
	l := MapLead{
		"company":          "Random College",
		"website":          "https://randomcollege.example",
		"description":      "Our company platform solutions software enterprise services careers team",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		DiscoveryMode:   "autonomous",
		IsLegacyDefault: false,
		// Only weak keywords — must not unlock full qualification via chrome words.
		ICPCriteria: searchprofile.ICPCriteria{Keywords: []string{"solutions", "platform", "software", "enterprise", "services", "careers", "team", "company"}},
	}
	qa := EvaluateQualificationState(l, p, 80)
	if qa.State == StateQualified {
		t.Fatalf("website_verified + generic keywords must not fully qualify; state=%s", qa.State)
	}
}

func TestPotentialCustomerDirectoryPreservedPartial(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassPotentialCustomer, Rationale: "buyer_self_identity"}
	prov := StampOrgClassification(`{"website_verified":false,"directory_only":true,"listing_domain":"educationdunia.com","identity_confidence":"low"}`, oc)
	l := MapLead{
		"company":          "Apex Institute",
		"website":          "",
		"source_url":       "https://educationdunia.com/college/apex",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		DiscoveryMode:    "autonomous",
		IsLegacyDefault:  false,
		TargetIndustries: []string{"Higher Education"},
	}
	qa := EvaluateQualificationState(l, p, 40)
	if qa.State != StatePartiallyQualified {
		t.Fatalf("directory-sourced institution must be partially qualified, got %s", qa.State)
	}
}

func TestPotentialCustomerWithIndustryFullyQualifies(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassPotentialCustomer, Rationale: "buyer_self_identity", Evidence: []string{"buyer_name_self_identity"}}
	prov := StampOrgClassification(`{"website_verified":true,"canonical_domain":"apexinstitute.example","identity_confidence":"high"}`, oc)
	l := MapLead{
		"company":          "Apex Institute of Technology",
		"website":          "https://apexinstitute.example",
		"description":      "Autonomous engineering college",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveCustomers,
		DiscoveryMode:    "autonomous",
		IsLegacyDefault:  false,
		TargetIndustries: []string{"Higher Education"},
	}
	qa := EvaluateQualificationState(l, p, 60)
	if qa.State != StateQualified {
		t.Fatalf("genuine institution with verified site + buyer class + industry alignment must qualify; got %s criteria=%v", qa.State, qa.CriteriaStatus)
	}
}

func TestExploratoryCustomerUnknownCanStillFullyQualify(t *testing.T) {
	// Exploratory must retain prior behaviour: ClassUnknown does not block StateQualified.
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassUnknown, Rationale: "ambiguous"}
	prov := StampOrgClassification(`{"website_verified":true}`, oc)
	l := MapLead{
		"company":          "MidCo Engineering",
		"website":          "https://midco.example",
		"company_size":     "201-500",
		"hiring_signals":   `{"total_jobs":5}`,
		"description":      "Software engineering company in India",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		DiscoveryMode:   "exploratory",
		IsLegacyDefault: false,
		HardRequirements: searchprofile.HardRequirements{
			MinEmployees: 200, MaxEmployees: 2000, RequireActiveHiring: true,
		},
		TargetIndustries: []string{"Software Engineering"},
	}
	qa := EvaluateQualificationState(l, p, 80)
	if qa.State != StateQualified {
		t.Fatalf("exploratory customer with verified hard criteria must still fully qualify; got %s criteria=%v", qa.State, qa.CriteriaStatus)
	}
}
