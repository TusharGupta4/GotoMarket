package postintel

import (
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
)

func TestExtractJobStrategyPins(t *testing.T) {
	id, ver := extractJobStrategyPins(`{"target_strategy_id":"ts-1","target_strategy_version":4,"product_id":"p1"}`)
	if id != "ts-1" || ver != 4 {
		t.Fatalf("got id=%q ver=%d", id, ver)
	}
}

func TestExtractStrategyStageGeo(t *testing.T) {
	stages, geo := extractStrategyStageGeo(`{
		"investment_stage":["Seed","Series A"],
		"synthesized_plan":{"geography":["India","Singapore"]}
	}`)
	if len(stages) != 2 || stages[0] != "Seed" {
		t.Fatalf("stages=%v", stages)
	}
	if len(geo) != 2 || geo[0] != "India" {
		t.Fatalf("geo=%v", geo)
	}
}

func TestAssessProductFitPreservesUnknownForHEI(t *testing.T) {
	// Broad discovery safety: verified HEI without QBMS public evidence stays unknown fit.
	intel := companyintel.CompanyIntelligenceResult{
		Website: "https://college.example", CompanyName: "State College",
		Verified: companyintel.IntelligenceFields{
			CompanyOverview: []companyintel.SourcedFact{{
				Value: "Autonomous engineering college", SourceURL: "https://college.example",
				ValidationStatus: companyintel.StatusVerifiedGrounded,
			}},
		},
	}
	mod := companyintel.ModuleFitInput{
		ModuleName: "QBMS",
		Capabilities: []string{"Bloom's Taxonomy tagging", "CO-PO mapping"},
	}
	out := companyintel.AssessProductFit(intel, mod, companyintel.FitPins{ModuleID: "qbms"}, time.Now().UTC())
	if out.Score != nil {
		t.Fatalf("HEI without module evidence must keep product_fit unknown, got %d", *out.Score)
	}
}
