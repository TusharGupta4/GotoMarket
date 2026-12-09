package wsprofiles

import (
	"encoding/json"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestApplyToSearchProfileDoesNotOverwriteQueryFields(t *testing.T) {
	p := &searchprofile.SearchProfile{
		BusinessIdea:     "Query idea",
		ValueProposition: "Query VP",
		TargetIndustries: []string{"FromQuery"},
		IsLegacyDefault:  false,
		Objective:        searchprofile.ObjectiveCustomers,
	}
	biz := BusinessData{
		OneLiner:         "Biz idea",
		ValueProposition: "Biz VP",
		Industries:       []string{"FromBiz"},
	}
	target := TargetData{Sectors: []string{"ShouldNotWin"}, Keywords: []string{"kw1"}}
	ApplyToSearchProfile(p, biz, target, KindCustomerICP)
	if p.BusinessIdea != "Query idea" || p.ValueProposition != "Query VP" {
		t.Fatalf("query fields overwritten: %+v", p)
	}
	if p.TargetIndustries[0] != "FromQuery" {
		t.Fatalf("industries overwritten: %v", p.TargetIndustries)
	}
	if len(p.ICPCriteria.Keywords) != 1 || p.ICPCriteria.Keywords[0] != "kw1" {
		t.Fatalf("expected keywords filled from target, got %v", p.ICPCriteria.Keywords)
	}
}

func TestApplyToSearchProfileSeedsEmptyProfile(t *testing.T) {
	p := &searchprofile.SearchProfile{IsLegacyDefault: true}
	biz := BusinessData{OneLiner: "Acme AI", ValueProposition: "AI for ops", Industries: []string{"AI"}, Geography: []string{"India"}}
	target := TargetData{
		HardRequirements: map[string]any{"min_employees": 50, "require_active_hiring": true},
		InvestmentStage:  []string{"Seed"},
	}
	ApplyToSearchProfile(p, biz, target, KindInvestorTarget)
	if p.BusinessIdea != "Acme AI" || p.ValueProposition != "AI for ops" {
		t.Fatalf("expected business seed, got idea=%q vp=%q", p.BusinessIdea, p.ValueProposition)
	}
	if p.Objective != searchprofile.ObjectiveInvestors {
		t.Fatalf("objective=%q", p.Objective)
	}
	if p.HardRequirements.MinEmployees != 50 || !p.HardRequirements.RequireActiveHiring {
		t.Fatalf("hard requirements not applied: %+v", p.HardRequirements)
	}
	if p.IsLegacyDefault {
		t.Fatal("expected legacy flag cleared")
	}
}

func TestBusinessDataICPBlock(t *testing.T) {
	d := BusinessData{ValueProposition: "VP", CompanyName: "Acme", Industries: []string{"SaaS", "AI"}}
	block := d.ICPBlock()
	if block == "" || !containsAll(block, "VP", "Acme", "SaaS") {
		t.Fatalf("unexpected block: %q", block)
	}
}

func TestSuggestBusinessHeuristicWithoutLLM(t *testing.T) {
	svc := &Service{}
	d, err := svc.SuggestBusiness(t.Context(), SuggestRequest{
		Website:        "https://acme.example",
		ProductSummary: "We help mid-market teams automate screening.",
		CompanyName:    "Acme",
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.ValueProposition == "" || d.FieldProvenance["website"].Source != "user_entered" {
		t.Fatalf("unexpected suggestion: %+v", d)
	}
	raw, err := MarshalData(d)
	if err != nil || !json.Valid(raw) {
		t.Fatalf("marshal: %v %s", err, raw)
	}
}

func containsAll(hay string, needles ...string) bool {
	for _, n := range needles {
		if !containsStr(hay, n) {
			return false
		}
	}
	return true
}

func containsStr(hay, needle string) bool {
	return len(hay) >= len(needle) && (hay == needle || len(needle) == 0 ||
		func() bool {
			for i := 0; i+len(needle) <= len(hay); i++ {
				if hay[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		}())
}
