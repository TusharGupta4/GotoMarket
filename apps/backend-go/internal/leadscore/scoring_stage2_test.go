package leadscore

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestICPFitIgnoresGenericMatchedCriteria(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveCustomers,
		IsLegacyDefault: false,
		ICPCriteria: searchprofile.ICPCriteria{
			Keywords: []string{"solutions", "platform", "software", "enterprise", "services", "careers", "team", "company"},
		},
		TargetIndustries: []string{"Higher Education"},
	}
	l := MapLead{
		"company":     "Chrome Co",
		"website":     "https://chromeco.example",
		"description": "Our company platform solutions software enterprise services careers team",
		"field_provenance": `{
			"website_verified":true,
			"matched_criteria":["website_verified","keyword:solutions","keyword:platform","keyword:software","keyword:company"]
		}`,
	}
	qa := EvaluateQualificationState(l, p, 50)
	bd := ComputeScoreBreakdown(l, p, qa, 50)
	if bd.ICPFit != nil && *bd.ICPFit >= 50 {
		t.Fatalf("generic chrome must not produce strong ICP fit; icp_fit=%v", *bd.ICPFit)
	}
	if bd.ProductFit != nil {
		t.Fatal("product_fit must remain unset")
	}
}

func TestSkipSoftwareVendorDirectoriesHelper(t *testing.T) {
	// Behavior covered in collect; ensure weak keyword filter stays exported for scoring.
	if !searchprofile.IsWeakICPKeyword("solutions") || !searchprofile.IsWeakICPKeyword("careers") {
		t.Fatal("expected weak ICP keywords")
	}
}
