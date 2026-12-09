package leadscore

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestInvestorFit_UnverifiedIdentityCapped(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria: searchprofile.ICPCriteria{
			EntityMode: searchprofile.EntityInvestor,
			Keywords:   []string{"fintech", "seed"},
		},
		InvestmentStage: []string{"seed"},
	}
	l := MapLead{
		"company":     "AI Lounge",
		"description": "Community post about venture capital seed fintech funding round angel investors",
		"website":     "https://example.com/blog/funding",
	}
	qa := EvaluateQualificationState(l, p, 50)
	if qa.CriteriaStatus["investor_identity"] == CriterionVerified {
		t.Fatal("article snippet must not verify investor identity")
	}
	bd := ComputeScoreBreakdown(l, p, qa, 50)
	if bd.InvestorFit == nil {
		t.Fatal("expected investor_fit")
	}
	if *bd.InvestorFit > 22 {
		t.Fatalf("unverified identity fit=%d, want <=22", *bd.InvestorFit)
	}
}

func TestInvestorFit_GenuineFundNotArtificiallyLowered(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria: searchprofile.ICPCriteria{
			EntityMode: searchprofile.EntityInvestor,
			Keywords:   []string{"fintech"},
		},
		InvestmentStage: []string{"seed"},
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
	l := MapLead{
		"company":     "Blume Ventures",
		"description": "Blume Ventures is an early stage venture capital fund investing in seed fintech startups across India. Our portfolio includes...",
		"website":     "https://blume.vc",
		"field_provenance": `{
			"website_verified": true,
			"matched_criteria": ["website_verified_investor","investor_identity:page","stage:seed","keyword:fintech"]
		}`,
	}
	qa := EvaluateQualificationState(l, p, 70)
	if qa.CriteriaStatus["investor_identity"] != CriterionVerified {
		t.Fatalf("identity=%s", qa.CriteriaStatus["investor_identity"])
	}
	bd := ComputeScoreBreakdown(l, p, qa, 70)
	if bd.InvestorFit == nil || *bd.InvestorFit < 40 {
		t.Fatalf("genuine fund should keep a meaningful fit, got %v", bd.InvestorFit)
	}
}

func TestInvestorIdentity_MediaContradicted(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
		TargetEntityKind: searchprofile.EntityInvestor,
	}
	l := MapLead{
		"company":     "Startup raises $10M",
		"description": "Funding round announced on YourStory",
		"website":     "https://yourstory.com/2024/funding",
	}
	qa := EvaluateQualificationState(l, p, 40)
	if qa.CriteriaStatus["investor_identity"] != CriterionContradicted {
		t.Fatalf("media/funding news should be contradicted, got %s", qa.CriteriaStatus["investor_identity"])
	}
	bd := ComputeScoreBreakdown(l, p, qa, 40)
	if bd.InvestorFit == nil || *bd.InvestorFit != 0 {
		t.Fatalf("contradicted identity fit must be 0, got %v", bd.InvestorFit)
	}
}
