package companyintel

import (
	"testing"
	"time"
)

func TestAssessProductFitUnknownWithoutOverlap(t *testing.T) {
	intel := CompanyIntelligenceResult{
		Website:     "https://uni.example",
		CompanyName: "Example University",
		Verified: IntelligenceFields{
			CompanyOverview: []SourcedFact{{
				Value: "Private university offering engineering degrees", SourceURL: "https://uni.example",
				ValidationStatus: StatusVerifiedGrounded,
			}},
		},
	}
	mod := ModuleFitInput{
		ProductID: "p1", ModuleID: "qbms", ModuleName: "QBMS",
		Capabilities: []string{"Automated question paper generation", "CO-PO mapping"},
		ProblemsSolved: []string{"Manual paper setting workload"},
	}
	out := AssessProductFit(intel, mod, FitPins{ProductID: "p1", ModuleID: "qbms"}, time.Now().UTC())
	if out.Score != nil {
		t.Fatalf("expected unknown (nil) product_fit without overlap, got %v", *out.Score)
	}
	if out.EvidenceStatus != EvidenceUnknown {
		t.Fatalf("status=%s", out.EvidenceStatus)
	}
}

func TestAssessProductFitVerifiedOverlap(t *testing.T) {
	intel := CompanyIntelligenceResult{
		Website:     "https://mitwpu.example",
		CompanyName: "MIT WPU",
		Verified: IntelligenceFields{
			Services: []SourcedFact{{
				Value: "Examination cell manages question bank and automated question paper generation for continuous assessment",
				SourceURL: "https://mitwpu.example/exam",
				Quote: "question bank and automated question paper generation",
				ValidationStatus: StatusVerifiedGrounded,
			}},
		},
	}
	mod := ModuleFitInput{
		ProductID: "p1", ModuleID: "qbms", ModuleName: "QBMS",
		Capabilities: []string{"Question bank management", "Automated question paper generation"},
		ProblemsSolved: []string{"Manual paper setting"},
	}
	out := AssessProductFit(intel, mod, FitPins{ProductID: "p1", ModuleID: "qbms", BusinessProfileVersion: 2}, time.Now().UTC())
	if out.Score == nil {
		t.Fatal("expected non-nil product_fit score with verified overlap")
	}
	if *out.Score < 15 || *out.Score > 100 {
		t.Fatalf("score out of range: %d", *out.Score)
	}
	if out.EvidenceStatus != EvidenceVerified {
		t.Fatalf("expected verified evidence, got %s", out.EvidenceStatus)
	}
	if len(out.Matches) == 0 {
		t.Fatal("expected matches")
	}
}

func TestAssessProductFitNoModuleIntelligence(t *testing.T) {
	out := AssessProductFit(CompanyIntelligenceResult{Website: "https://x.example"}, ModuleFitInput{}, FitPins{}, time.Now().UTC())
	if out.Score != nil {
		t.Fatal("nil module facts must yield unknown fit")
	}
}

func TestAssessThesisAlignmentPartial(t *testing.T) {
	inv := InvestorIntelligenceResult{
		Website:  "https://seed.vc",
		FundName: "Seed Ventures",
		Thesis: []SourcedFact{{
			Value: "We invest in early-stage edtech and higher education SaaS",
			SourceURL: "https://seed.vc/thesis",
			ValidationStatus: StatusVerifiedGrounded,
		}},
		Stages: []SourcedFact{{
			Value: "Seed and Series A",
			SourceURL: "https://seed.vc/thesis",
			ValidationStatus: StatusVerifiedGrounded,
		}},
		Geography: []SourcedFact{{
			Value: "India and Southeast Asia",
			SourceURL: "https://seed.vc",
			ValidationStatus: StatusVerifiedGrounded,
		}},
	}
	in := InvestorFitInput{
		BusinessSectors:  []string{"Higher Education", "EdTech"},
		InvestmentStages: []string{"Seed"},
		TargetGeography:  []string{"India"},
		ProductKeywords:  []string{"campus ERP"},
	}
	out := AssessThesisAlignment(inv, in, FitPins{TargetStrategyID: "ts1", TargetStrategyVersion: 1}, time.Now().UTC())
	if out.ThesisAlignment == nil {
		t.Fatal("expected thesis alignment score")
	}
	if out.StageAlignment == nil {
		t.Fatal("expected stage alignment score")
	}
	if out.GeographyAlignment == nil {
		t.Fatal("expected geography alignment score")
	}
}

func TestAssessThesisAlignmentUnknownWithoutEvidence(t *testing.T) {
	out := AssessThesisAlignment(InvestorIntelligenceResult{Website: "https://x.vc"}, InvestorFitInput{
		BusinessSectors: []string{"Fintech"},
	}, FitPins{}, time.Now().UTC())
	if out.ThesisAlignment != nil || out.StageAlignment != nil || out.GeographyAlignment != nil {
		t.Fatalf("expected all unknown, got %+v", out)
	}
}

func TestFitCacheKeyPinsVersions(t *testing.T) {
	a, ok := FitCacheKey(ProductFitCacheField, "https://uni.example", "Uni", FitPins{ProductID: "p1", ModuleID: "m1", BusinessProfileVersion: 1})
	if !ok || a == "" {
		t.Fatal("expected key")
	}
	b, _ := FitCacheKey(ProductFitCacheField, "https://uni.example", "Uni", FitPins{ProductID: "p1", ModuleID: "m1", BusinessProfileVersion: 2})
	if a == b {
		t.Fatal("business profile version must change cache key")
	}
}
