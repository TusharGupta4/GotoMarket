package wsprofiles

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestRecommendTargetStrategyHeuristicNoAutoApprove(t *testing.T) {
	svc := &Service{}
	biz := BusinessData{
		CompanyName:      "iCloudEMS",
		ValueProposition: "Higher education ERP",
		Industries:       []string{"EdTech"},
		Products: []Product{{
			ID:   "p1",
			Name: "iCloudEMS Suite",
			Modules: []Module{{
				ID:             "academics",
				Name:           "Academics Management",
				Capabilities:   []Fact{{Text: "Timetable scheduling"}},
				ProblemsSolved: []Fact{{Text: "Manual attendance"}},
				Personas:       []Fact{{Text: "Registrar"}},
			}},
		}},
	}
	got := svc.recommendTargetData(context.Background(), KindCustomerICP, biz, biz.Products[0], biz.Products[0].Modules[0])
	if got.Mode != ModeAIRecommended {
		t.Fatalf("mode=%q", got.Mode)
	}
	if got.AIRationale == "" || len(got.InferredAssumptions) == 0 {
		t.Fatalf("expected rationale/assumptions: %+v", got)
	}
	if len(got.DecisionMakers) == 0 {
		t.Fatal("expected decision makers from personas")
	}
	raw, _ := json.Marshal(got)
	var round TargetData
	if err := json.Unmarshal(raw, &round); err != nil {
		t.Fatal(err)
	}
}

func TestApplyToSearchProfilePreservesChequeNotesSegments(t *testing.T) {
	p := &searchprofile.SearchProfile{IsLegacyDefault: true}
	biz := BusinessData{OneLiner: "ERP", Geography: []string{"India"}}
	target := TargetData{
		ChequeSize:        "$250k-$1M",
		RecencyWindow:     "18 months",
		Notes:             "Prefer thesis-aligned funds",
		TargetSegments:    []string{"Private Universities"},
		ProblemHypotheses: []string{"Need attendance automation"},
		Keywords:          []string{"higher education"},
		SoftPreferences:   map[string]any{"capability_focus": "timetable"},
	}
	ApplyToSearchProfile(p, biz, target, KindInvestorTarget)
	if p.ICPCriteria.Description == "" || len(p.ICPCriteria.Keywords) == 0 {
		t.Fatalf("expected mapped fields: %+v", p)
	}
	if len(p.HardRequirements.SoftPreferences) == 0 {
		t.Fatalf("soft preferences not applied: %+v", p.HardRequirements.SoftPreferences)
	}
}

func TestFindProductModuleValidation(t *testing.T) {
	biz := BusinessData{
		CompanyName: "Acme",
		Products: []Product{
			{
				ID:   "p1",
				Name: "Suite A",
				Modules: []Module{
					{ID: "m1", Name: "Academics"},
				},
			},
			{
				ID:   "p2",
				Name: "Suite B",
				Modules: []Module{
					{ID: "m2", Name: "Billing"},
				},
			},
		},
	}

	if p, m, err := findProductModule(biz, "p1", ""); err != nil || p.ID != "p1" || m.ID != "" {
		t.Fatalf("valid product only: p=%+v m=%+v err=%v", p, m, err)
	}
	if p, m, err := findProductModule(biz, "p1", "m1"); err != nil || p.ID != "p1" || m.ID != "m1" {
		t.Fatalf("valid product+module: p=%+v m=%+v err=%v", p, m, err)
	}
	if p, m, err := findProductModule(biz, "", ""); err != nil || p.ID != "p1" || m.ID != "" {
		t.Fatalf("company-level empty scope: p=%+v m=%+v err=%v", p, m, err)
	}
	if _, _, err := findProductModule(biz, "unknown-prod", ""); !errors.Is(err, ErrInvalidTargetScope) {
		t.Fatalf("unknown product_id: got %v, want ErrInvalidTargetScope", err)
	}
	if _, _, err := findProductModule(biz, "p1", "unknown-mod"); !errors.Is(err, ErrInvalidTargetScope) {
		t.Fatalf("unknown module_id: got %v, want ErrInvalidTargetScope", err)
	}
	if _, _, err := findProductModule(biz, "p1", "m2"); !errors.Is(err, ErrInvalidTargetScope) || !strings.Contains(err.Error(), "different product") {
		t.Fatalf("cross-product module_id: got %v, want ErrInvalidTargetScope (different product)", err)
	}
}
