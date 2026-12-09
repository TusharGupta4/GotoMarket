package leadscore

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestInvestorUnknownNeverFullyQualifies(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassUnknown, Rationale: "ambiguous"}
	prov := StampOrgClassification(`{"website_verified":true}`, oc)
	l := MapLead{
		"company":          "Mystery Capital Partners",
		"website":          "https://mystery.example",
		"description":      "Investment related organization",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		DiscoveryMode:    "autonomous",
		IsLegacyDefault:  false,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor, Keywords: []string{"fintech"}},
		InvestmentStage:  []string{"seed"},
	}
	qa := EvaluateQualificationState(l, p, 70)
	if qa.State == StateRejected {
		t.Fatal("unknown investor must not reject")
	}
	if qa.State == StateQualified {
		t.Fatalf("ClassUnknown must never fully qualify as investor; got %s", qa.State)
	}
}

func TestInvestorPortfolioCompanyNotQualified(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassPortfolioCompany, Rationale: "portfolio_crawl_emit"}
	prov := StampOrgClassification(`{"website_verified":true}`, oc)
	l := MapLead{
		"company":          "WidgetAI",
		"website":          "https://widgetai.example",
		"description":      "Portfolio company of Peak XV",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		IsLegacyDefault:  false,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
	}
	qa := EvaluateQualificationState(l, p, 60)
	if qa.State != StateRejected {
		t.Fatalf("portfolio company must reject investor qualification, got %s", qa.State)
	}
}

func TestInvestorGenuineVCFullyQualifies(t *testing.T) {
	oc := searchprofile.OrgClassification{Class: searchprofile.ClassGenuineVC, Rationale: "venture_fund_identity", Evidence: []string{"name_or_domain_investor"}}
	prov := StampOrgClassification(`{"website_verified":true,"identity_confidence":"high","matched_criteria":["website_verified_investor","stage:seed","keyword:fintech"]}`, oc)
	l := MapLead{
		"company":          "Blume Ventures",
		"website":          "https://blume.vc",
		"description":      "Blume Ventures is an early stage venture capital fund investing in seed fintech startups across India. Our portfolio includes category leaders.",
		"field_provenance": prov,
	}
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		DiscoveryMode:    "autonomous",
		IsLegacyDefault:  false,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor, Keywords: []string{"fintech"}},
		InvestmentStage:  []string{"seed"},
		Geography:        searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
	qa := EvaluateQualificationState(l, p, 70)
	if qa.State != StateQualified {
		t.Fatalf("genuine VC with verified identity must fully qualify; got %s criteria=%v", qa.State, qa.CriteriaStatus)
	}
}

func TestInvestorWeakKeywordsDoNotInflateFit(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria: searchprofile.ICPCriteria{
			EntityMode: searchprofile.EntityInvestor,
			Keywords:   []string{"solutions", "platform", "software", "company", "enterprise"},
		},
	}
	l := MapLead{
		"company":     "Generic Holdings",
		"description": "We provide software platform solutions for enterprise company teams",
		"website":     "https://genericholdings.example",
		"field_provenance": `{
			"website_verified": true,
			"org_class": "unknown",
			"matched_criteria": ["website_verified_investor","keyword:solutions","keyword:platform","keyword:software"]
		}`,
	}
	get := func(k string) any {
		if v, ok := l[k]; ok {
			return v
		}
		return nil
	}
	prov := map[string]any{
		"website_verified": true,
		"matched_criteria": []any{"website_verified_investor", "keyword:solutions", "keyword:platform", "keyword:software"},
	}
	pts, hits := scoreInvestorEvidenceWithHits(get, p, "we provide software platform solutions for enterprise company teams", prov)
	if hits > 0 || pts > 10 {
		t.Fatalf("weak keywords must not inflate investor evidence; pts=%d hits=%d", pts, hits)
	}
}
