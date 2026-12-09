package postintel

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestPhase4ScoreIntegrityAndStrategyPins(t *testing.T) {
	now := time.Date(2026, 12, 6, 16, 0, 0, 0, time.UTC)

	// 1. Customer lead: discovery_score immutable, primary_kind stays icp_fit even if profile is nil.
	custProf := searchprofile.PresetEducationICloudEMS()
	custML := leadscore.MapLead{
		"company": "Nirma University",
		"website": "https://nirmauni.ac.in",
	}
	custQA := leadscore.EvaluateQualificationState(custML, custProf, 45)
	custBD := leadscore.ComputeScoreBreakdown(custML, custProf, custQA, 45)
	prov := leadscore.StampScoreBreakdown("", custBD)
	prov = leadscore.StampDiscoveryScore(prov, custBD, "Nirma University", "prod-1", "mod-qbms", 2, 3, now.Add(-time.Hour))

	loaded, ok := leadscore.LoadScoreBreakdownFromProvenance(prov)
	if !ok || loaded.PrimaryKind != "icp_fit" {
		t.Fatalf("expected LoadScoreBreakdownFromProvenance primary_kind=icp_fit, got ok=%v kind=%q", ok, loaded.PrimaryKind)
	}
	pfScore := 78
	leadscore.ApplyFitScores(&loaded, &pfScore, nil, nil, nil)
	prov = leadscore.StampScoreBreakdown(prov, loaded)
	prov = leadscore.StampEnrichedScoreWithStrategy(prov, loaded, "579", "prod-1", "mod-qbms", "strat-qbms", 2, 3, now, "product_fit:verified")

	var m map[string]any
	if err := json.Unmarshal([]byte(prov), &m); err != nil {
		t.Fatalf("unmarshal prov: %v", err)
	}
	if int(m["discovery_score"].(float64)) != custBD.Primary {
		t.Fatalf("discovery_score mutated: got %v want %d", m["discovery_score"], custBD.Primary)
	}
	scores := m["scores"].(map[string]any)
	if scores["primary_kind"] != "icp_fit" {
		t.Fatalf("customer primary_kind overwritten: got %v want icp_fit", scores["primary_kind"])
	}
	hist := leadscore.ScoreHistoryFromProvenance(prov)
	if len(hist) != 2 || hist[0].TargetStrategyID != "strat-qbms" {
		t.Fatalf("expected 2 history snapshots with target_strategy_id=strat-qbms, got %+v", hist)
	}

	// 2. Investor lead: investor_fit primary_kind preserved.
	invProf := &searchprofile.SearchProfile{
		Objective:   searchprofile.ObjectiveInvestors,
		TargetTypes: []string{searchprofile.TargetRoleInvestor},
	}
	invML := leadscore.MapLead{
		"company": "Blume Ventures",
		"website": "https://blume.vc",
	}
	invQA := leadscore.EvaluateQualificationState(invML, invProf, 76)
	invBD := leadscore.ComputeScoreBreakdown(invML, invProf, invQA, 76)
	invProv := leadscore.StampScoreBreakdown("", invBD)
	invLoaded, ok := leadscore.LoadScoreBreakdownFromProvenance(invProv)
	if !ok || invLoaded.PrimaryKind != "investor_fit" {
		t.Fatalf("expected investor primary_kind=investor_fit, got ok=%v kind=%q", ok, invLoaded.PrimaryKind)
	}

	// 3. Investor Thesis Alignment: missing evidence stays nil (unknown), verified strategy pins preserved.
	unknownInv := companyintel.AssessThesisAlignment(
		companyintel.InvestorIntelligenceResult{FundName: "Blume Ventures", Website: "https://blume.vc"},
		companyintel.InvestorFitInput{BusinessSectors: []string{"EdTech"}, InvestmentStages: []string{"Series A"}, TargetGeography: []string{"India"}},
		companyintel.FitPins{BusinessProfileVersion: 3, TargetStrategyID: "strat-inv", TargetStrategyVersion: 2},
		now,
	)
	if unknownInv.ThesisAlignment != nil || unknownInv.StageAlignment != nil || unknownInv.GeographyAlignment != nil {
		t.Fatalf("expected nil alignments when investor evidence is missing, got %+v", unknownInv)
	}
	leadscore.ApplyFitScores(&invLoaded, nil, unknownInv.ThesisAlignment, unknownInv.StageAlignment, unknownInv.GeographyAlignment)
	invProv = leadscore.StampScoreBreakdown(invProv, invLoaded)
	invProv = leadscore.StampEnrichedScoreWithStrategy(invProv, invLoaded, "588", "", "", "strat-inv", 3, 2, now, "thesis_alignment:unknown")
	invHist := leadscore.ScoreHistoryFromProvenance(invProv)
	if len(invHist) != 1 || invHist[0].TargetStrategyID != "strat-inv" || invHist[0].TargetStrategyVersion != 2 {
		t.Fatalf("expected investor strategy pins preserved, got %+v", invHist)
	}

	// 4. Even if ResolveSmart initially inferred customers from query text, track=investor must force investor_fit.
	mixedProf := searchprofile.ResolveSmart(t.Context(), "venture capital investors Higher Education Series A India", nil, nil)
	mixedProf.Objective = searchprofile.ObjectiveInvestors
	mixedProf.TargetTypes = []string{searchprofile.TargetRoleInvestor}
	mixedQA := leadscore.EvaluateQualificationState(invML, mixedProf, 76)
	mixedBD := leadscore.ComputeScoreBreakdown(invML, mixedProf, mixedQA, 76)
	if mixedBD.PrimaryKind != "investor_fit" {
		t.Fatalf("expected investor_fit after track=investor enforcement, got %q", mixedBD.PrimaryKind)
	}
}
