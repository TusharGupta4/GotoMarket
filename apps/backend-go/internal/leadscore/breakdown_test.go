package leadscore

import (
	"encoding/json"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestIncompleteLeadNeverRejectedForLowScore(t *testing.T) {
	p := searchprofile.PresetB2BSaaSCustomers()
	p.IsLegacyDefault = false
	p.HardRequirements.MinEmployees = 50
	p.HardRequirements.RequireActiveHiring = true

	// Verified website but missing size/hiring → partial, even with low blended score.
	lead := MapLead{
		"company":          "Acme",
		"website":          "https://acme.example",
		"description":      "B2B SaaS",
		"field_provenance": `{"website_verified":true}`,
	}
	qa := EvaluateQualificationState(lead, p, 12)
	if qa.State == StateRejected {
		t.Fatalf("incomplete lead must not be rejected solely for low score, got %s status=%v", qa.State, qa.CriteriaStatus)
	}
	if qa.State != StatePartiallyQualified && qa.State != StateDiscovered {
		t.Fatalf("expected partial/discovered, got %s", qa.State)
	}

	bd := ComputeScoreBreakdown(lead, p, qa, 12)
	if bd.ICPFit == nil {
		t.Fatal("expected icp_fit")
	}
	if bd.BuyingIntent == nil || *bd.BuyingIntent != 0 {
		t.Fatalf("no signals → buying_intent 0, got %v", bd.BuyingIntent)
	}
	if bd.Confidence <= 0 || bd.Completeness <= 0 {
		t.Fatalf("confidence/completeness should be positive: conf=%v comp=%v", bd.Confidence, bd.Completeness)
	}
	if len(bd.Unknowns) == 0 {
		t.Fatal("expected unknown_factors for missing hard criteria")
	}
	if len(bd.Contradictions) != 0 {
		t.Fatalf("no contradictions expected: %v", bd.Contradictions)
	}
}

func TestContradictionStillRejected(t *testing.T) {
	p := searchprofile.PresetB2BSaaSCustomers()
	p.IsLegacyDefault = false
	p.HardRequirements.MinEmployees = 200
	lead := MapLead{
		"company":          "TinyCo",
		"website":          "https://tiny.example",
		"company_size":     "1-10",
		"field_provenance": `{"website_verified":true}`,
	}
	qa := EvaluateQualificationState(lead, p, 80)
	if qa.State != StateRejected {
		t.Fatalf("contradicted size must reject, got %s", qa.State)
	}
	bd := ComputeScoreBreakdown(lead, p, qa, 80)
	if len(bd.Contradictions) == 0 {
		t.Fatal("expected contradictions list")
	}
}

func TestInvestorFitPrimary(t *testing.T) {
	p := searchprofile.PresetStartupInvestors()
	p.IsLegacyDefault = false
	lead := MapLead{
		"company":          "Alpha Ventures",
		"website":          "https://alpha.vc",
		"description":      "seed stage venture capital AI SaaS",
		"contact_person":   "Jane Doe",
		"contact_title":    "General Partner",
		"field_provenance": `{"website_verified":true}`,
	}
	qa := EvaluateQualificationState(lead, p, 55)
	bd := ComputeScoreBreakdown(lead, p, qa, 55)
	if bd.InvestorFit == nil || bd.PrimaryKind != "investor_fit" {
		t.Fatalf("expected investor_fit primary, got %+v", bd)
	}
	if bd.ICPFit != nil {
		t.Fatal("investor track should not set icp_fit as primary path")
	}
}

func TestBuyingIntentFromHiringSignals(t *testing.T) {
	p := searchprofile.PresetB2BSaaSCustomers()
	p.IsLegacyDefault = false
	lead := MapLead{
		"company":          "HireCo",
		"website":          "https://hire.example",
		"hiring_signals":   `{"total_jobs":8,"roles":["AE"]}`,
		"field_provenance": `{"website_verified":true}`,
	}
	qa := EvaluateQualificationState(lead, p, 40)
	bd := ComputeScoreBreakdown(lead, p, qa, 40)
	if bd.BuyingIntent == nil || *bd.BuyingIntent <= 0 {
		t.Fatalf("hiring signals should raise buying intent, got %v", bd.BuyingIntent)
	}
}

func TestStampScoreBreakdownRoundTrip(t *testing.T) {
	fit, intent := 70, 22
	bd := ScoreBreakdown{
		ICPFit: &fit, BuyingIntent: &intent, Primary: 70, PrimaryKind: "icp_fit",
		Confidence: 0.66, Completeness: 0.5, Unknowns: []string{"active_hiring"},
	}
	raw := StampScoreBreakdown(`{"website_verified":true}`, bd)
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	scores, _ := m["scores"].(map[string]any)
	meta, _ := m["score_meta"].(map[string]any)
	if scores["icp_fit"].(float64) != 70 || scores["primary_kind"] != "icp_fit" {
		t.Fatalf("scores=%v", scores)
	}
	if meta["confidence"].(float64) != 0.66 {
		t.Fatalf("meta=%v", meta)
	}
	if _, ok := m["website_verified"]; !ok {
		t.Fatal("must preserve existing provenance keys")
	}
}

func TestLegacyLowScoreNotRejected(t *testing.T) {
	lead := MapLead{"company": "X", "website": "https://x.example", "score": 10}
	qa := EvaluateQualificationState(lead, nil, 10)
	if qa.State == StateRejected {
		t.Fatal("legacy low score must not reject without contradictions")
	}
	if qa.State != StatePartiallyQualified {
		t.Fatalf("got %s", qa.State)
	}
}

func TestDirectoryOnlyJobBoardRejectedWithoutRejectingGenuineIncomplete(t *testing.T) {
	p := searchprofile.PresetB2BSaaSCustomers()
	p.IsLegacyDefault = false
	p.ICPCriteria.Keywords = []string{"SaaS", "hiring"}

	jobBoard := MapLead{
		"company":          "Jobs.Example",
		"website":          "https://jobs.example",
		"source_url":       "https://jobs.example/careers",
		"description":      "we're hiring",
		"field_provenance": `{"directory_only":true,"website_verified":false,"website_verify_reason":"website_unfetched"}`,
	}
	qaJob := EvaluateQualificationState(jobBoard, p, 24)
	if qaJob.State != StateRejected {
		t.Fatalf("job-board directory-only record should be rejected, got %s status=%v", qaJob.State, qaJob.CriteriaStatus)
	}
	if qaJob.CriteriaStatus["icp_relevance"] == CriterionVerified {
		t.Fatalf("directory-only job-board record must not get verified icp_relevance: %v", qaJob.CriteriaStatus)
	}

	genuineUnfetched := MapLead{
		"company":          "Acme Solutions",
		"website":          "https://acmesolutions.io",
		"description":      "B2B SaaS analytics platform",
		"field_provenance": `{"directory_only":true,"website_verified":false,"website_verify_reason":"website_unfetched"}`,
	}
	qaGen := EvaluateQualificationState(genuineUnfetched, p, 25)
	if qaGen.State == StateRejected {
		t.Fatalf("genuine company with unfetched website must not be rejected, got %s status=%v", qaGen.State, qaGen.CriteriaStatus)
	}
}

func TestICPFitAndInvestorFitScoreScale(t *testing.T) {
	custProf := searchprofile.PresetB2BSaaSCustomers()
	custProf.IsLegacyDefault = false
	custProf.ICPCriteria.Keywords = []string{"AI", "SaaS", "enterprise"}
	custProf.Geography.Countries = []string{"India"}

	startup := MapLead{
		"company":          "Sarvam AI",
		"website":          "https://sarvam.ai",
		"description":      "Generative AI SaaS enterprise platform in Bangalore, India.",
		"email":            "hello@sarvam.ai",
		"email_confidence": "website_verified",
		"field_provenance": `{"website_verified":true,"email_verified_on_site":true,"phone_verified_on_site":true}`,
	}
	qaCust := EvaluateQualificationState(startup, custProf, 60)
	bdCust := ComputeScoreBreakdown(startup, custProf, qaCust, 60)
	if bdCust.ICPFit == nil || *bdCust.ICPFit < 50 {
		t.Fatalf("verified startup with strong ICP match should score >= 50, got %+v", bdCust.ICPFit)
	}

	invProf := searchprofile.PresetStartupInvestors()
	invProf.IsLegacyDefault = false
	invProf.TargetIndustries = []string{"AI", "EdTech"}
	invProf.ICPCriteria.Keywords = []string{"AI", "EdTech", "Seed", "Series A"}
	invProf.InvestmentStage = []string{"Seed", "Series A"}
	invProf.Geography.Cities = []string{"Bangalore", "San Francisco"}

	investor := MapLead{
		"company":          "Peak Horizon Ventures",
		"website":          "https://peakhorizon.vc",
		"description":      "VC fund in Bangalore & San Francisco investing in AI and EdTech founders at Seed and Series A.",
		"email":            "pitch@peakhorizon.vc",
		"email_confidence": "website_verified",
		"contact_person":   "Vikram Mehta",
		"contact_title":    "Managing Partner",
		"field_provenance": `{"website_verified":true,"email_verified_on_site":true}`,
	}
	qaInv := EvaluateQualificationState(investor, invProf, 75)
	bdInv := ComputeScoreBreakdown(investor, invProf, qaInv, 75)
	if bdInv.InvestorFit == nil || *bdInv.InvestorFit < 70 {
		t.Fatalf("verified investor matching thesis, stage, geo, and DM should score >= 70, got %+v", bdInv.InvestorFit)
	}
}
