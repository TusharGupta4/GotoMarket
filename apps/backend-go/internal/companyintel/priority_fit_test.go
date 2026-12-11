package companyintel

import (
	"strings"
	"testing"
	"time"
)

func TestComputePriorityFitHighContactFirst(t *testing.T) {
	n := 12000
	fit := 70
	got := ComputePriorityFit(PriorityFitInput{
		StudentStrengthValue:  &n,
		StudentStrengthStatus: "verified",
		HasERPPublic:          true,
		MissingModules:        []string{"QPMS", "QBMS"},
		HasDecisionMaker:      true,
		HasPhoneOrEmail:       true,
		ActiveSignals:         []string{"hiring registrar"},
		FitScore:              &fit,
	}, FitPins{ProductID: "p1", ModuleID: "des"}, time.Unix(0, 0).UTC())
	if got.PriorityTier != PriorityHigh {
		t.Fatalf("tier=%s", got.PriorityTier)
	}
	if got.OutreachRecommendation != OutreachContactFirst {
		t.Fatalf("outreach=%s", got.OutreachRecommendation)
	}
	if !strings.Contains(got.FitExplanation, "student strength") || !strings.Contains(got.FitExplanation, "QPMS") {
		t.Fatalf("explanation=%s", got.FitExplanation)
	}
}

func TestComputePriorityFitUnknownNotZero(t *testing.T) {
	got := ComputePriorityFit(PriorityFitInput{
		StudentStrengthStatus: "unknown",
		FitScore:              nil, // unknown ≠ 0
	}, FitPins{ModuleID: "qbms"}, time.Unix(0, 0).UTC())
	if got.PriorityTier != PriorityLow {
		t.Fatalf("tier=%s", got.PriorityTier)
	}
	if got.OutreachRecommendation != OutreachEnrichFirst {
		t.Fatalf("outreach=%s", got.OutreachRecommendation)
	}
	if !strings.Contains(got.FitExplanation, "unknown") {
		t.Fatalf("explanation=%s", got.FitExplanation)
	}
}

func TestAssessAllModulesUnderProductIsolatesPins(t *testing.T) {
	intel := CompanyIntelligenceResult{CompanyName: "Uni", Website: "https://uni.ac.in"}
	modules := []ModuleFitInput{
		{ModuleID: "des", ModuleName: "DES", Capabilities: []string{"digital evaluation"}},
		{ModuleID: "qbms", ModuleName: "QBMS", Capabilities: []string{"question bank"}},
	}
	results := AssessAllModulesUnderProduct(intel, "prod-1", modules, FitPins{TargetStrategyID: "ts-1"}, PriorityFitInput{StudentStrengthStatus: "unknown"}, time.Unix(0, 0).UTC())
	if len(results) != 2 {
		t.Fatalf("len=%d", len(results))
	}
	if results[0].Fit.Pins.ModuleID != "des" || results[1].Fit.Pins.ModuleID != "qbms" {
		t.Fatalf("pins not isolated: %q / %q", results[0].Fit.Pins.ModuleID, results[1].Fit.Pins.ModuleID)
	}
	if results[0].Fit.Pins.ModuleID == results[1].Fit.Pins.ModuleID {
		t.Fatal("module pins must differ for FitCacheKey isolation")
	}
	keyA, okA := FitCacheKey(ProductFitCacheField, intel.Website, intel.CompanyName, results[0].Fit.Pins)
	keyB, okB := FitCacheKey(ProductFitCacheField, intel.Website, intel.CompanyName, results[1].Fit.Pins)
	if !okA || !okB || keyA == keyB {
		t.Fatalf("FitCacheKey collision: %q vs %q", keyA, keyB)
	}
}
