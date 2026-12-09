package leadscore

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestModuleQualification_StartupVersusInvestor(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	if searchprofile.EffectiveTargetRole(p) != searchprofile.TargetRoleInvestor {
		t.Fatalf("expected investor role, got %q", searchprofile.EffectiveTargetRole(p))
	}
	if p.HardRequirements.RequireActiveHiring {
		t.Fatal("investor search must not set RequireActiveHiring")
	}
	if !leadscoreSkipsHiring(p) {
		t.Fatal("expected SkipsHiringQualification for investor profile")
	}

	startup := MapLead{
		"company":          "Neysa AI",
		"website":          "https://neysa.ai",
		"description":      "AI cloud SaaS startup. We raised Series A funding from top VCs.",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified","keyword:ai"]}`,
	}
	qa := EvaluateQualificationState(startup, p, 80)
	if qa.State != StateRejected || qa.CriteriaStatus["investor_identity"] != CriterionContradicted {
		t.Fatalf("startup that raised funding must be rejected as investor, got %+v", qa)
	}
}

func TestModuleQualification_IndividualAngelSupported(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Angel investors for AI startups in Bangalore", nil)
	angel := MapLead{
		"company":          "Priya Sharma Angel Investor",
		"website":          "https://priyasharma.angel",
		"description":      "Individual angel investor backing Seed AI startups in India. Portfolio includes 12 SaaS companies.",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified","keyword:angel","keyword:seed","stage:Seed","keyword:ai"]}`,
	}
	qa := EvaluateQualificationState(angel, p, 75)
	if qa.CriteriaStatus["investor_identity"] == CriterionContradicted {
		t.Fatalf("individual angel must remain supported, got %+v", qa)
	}
	if qa.State == StateRejected {
		t.Fatalf("angel investor should not be rejected, got %+v", qa)
	}
}

func TestModuleQualification_InvestmentStageMismatch(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	lateOnly := MapLead{
		"company":          "LateStage Capital Partners",
		"website":          "https://latestage.vc",
		"description":      "Growth only venture fund. Does not invest in seed. Series D only.",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified","keyword:venture"]}`,
	}
	qa := EvaluateQualificationState(lateOnly, p, 70)
	if qa.CriteriaStatus["investment_stage"] != CriterionContradicted && qa.State != StateRejected && qa.State != StatePartiallyQualified {
		// Stage contradicted should reject; if only unknown, partial is acceptable — never fully qualified.
		if qa.State == StateQualified {
			t.Fatalf("stage-mismatched investor must not be fully qualified, got %+v", qa)
		}
	}
	if qa.CriteriaStatus["investment_stage"] == CriterionVerified {
		t.Fatalf("expected investment_stage not verified for growth-only fund, got %+v", qa)
	}
}

func TestModuleQualification_MissingPortfolioEvidence(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	noPortfolio := MapLead{
		"company":          "Blank Capital Ventures",
		"website":          "https://blankcapital.vc",
		"description":      "Venture capital firm.",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified"]}`,
	}
	qa := EvaluateQualificationState(noPortfolio, p, 72)
	if qa.State == StateQualified {
		t.Fatalf("missing portfolio/thesis must not be fully qualified, got %+v", qa)
	}
	if qa.CriteriaStatus["portfolio_or_thesis"] != CriterionUnknown {
		t.Fatalf("expected portfolio_or_thesis=unknown, got %q", qa.CriteriaStatus["portfolio_or_thesis"])
	}
	if qa.State != StatePartiallyQualified && qa.State != StateRejected {
		t.Fatalf("expected partially_qualified or rejected, got %q", qa.State)
	}
}

func TestModuleQualification_InvestorSkipsHiringCriterion(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	qa := EvaluateQualificationState(MapLead{
		"company":          "Peak Horizon Ventures",
		"website":          "https://peakhorizon.vc",
		"description":      "Seed stage venture capital fund. Our portfolio includes AI SaaS startups in India. We invest in Seed.",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified","keyword:seed","keyword:ai","stage:Seed","keyword:portfolio"]}`,
	}, p, 85)
	if _, ok := qa.CriteriaStatus["active_hiring"]; ok {
		t.Fatalf("investor qualification must not include active_hiring criterion, got %+v", qa.CriteriaStatus)
	}
	if qa.Module != searchprofile.TargetRoleInvestor {
		t.Fatalf("module=%q, want investor", qa.Module)
	}
}

func TestModuleQualification_CustomerEmployeeSize(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Find companies in India with 200-2,000 employees actively hiring software engineers", nil)
	p.TargetIndustries = append(p.TargetIndustries, "Software Engineering")
	unknown := EvaluateQualificationState(MapLead{
		"company":          "MidCo",
		"website":          "https://midco.in",
		"field_provenance": `{"website_verified":true,"org_class":"potential_customer"}`,
	}, p, 80)
	if unknown.State != StatePartiallyQualified || unknown.CriteriaStatus["employee_size"] != CriterionUnknown {
		t.Fatalf("unknown employee size must be partially_qualified, got %+v", unknown)
	}

	contradicted := EvaluateQualificationState(MapLead{
		"company":          "Tiny",
		"website":          "https://tiny.in",
		"company_size":     "11-50",
		"hiring_signals":   `{"total_jobs":3}`,
		"field_provenance": `{"website_verified":true,"org_class":"potential_customer"}`,
	}, p, 70)
	if contradicted.State != StateRejected || contradicted.CriteriaStatus["employee_size"] != CriterionContradicted {
		t.Fatalf("contradicted employee size must reject, got %+v", contradicted)
	}

	ok := EvaluateQualificationState(MapLead{
		"company":          "RightSize Institute",
		"website":          "https://rightsize.in",
		"company_size":     "201-500",
		"hiring_signals":   `{"total_jobs":5}`,
		"description":      "Software Engineering institute in India",
		"field_provenance": `{"website_verified":true,"org_class":"potential_customer","matched_criteria":["website_verified","city:India"]}`,
	}, p, 82)
	if ok.State != StateQualified {
		t.Fatalf("verified hard criteria must qualify, got %+v", ok)
	}
	if ok.State == StateQualified && (ok.CriteriaStatus["employee_size"] != CriterionVerified || ok.CriteriaStatus["active_hiring"] != CriterionVerified) {
		t.Fatalf("qualified lead must have verified hard criteria, got %+v", ok)
	}
}

func TestModuleQualification_CompetitorProductOverlap(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Competitors to Freshworks CRM in India", nil)
	if searchprofile.EffectiveTargetRole(p) != searchprofile.TargetRoleCompetitor {
		t.Fatalf("expected competitor role, got %q", searchprofile.EffectiveTargetRole(p))
	}
	partial := EvaluateQualificationState(MapLead{
		"company":          "Acme Widgets",
		"website":          "https://acmewidgets.example",
		"description":      "Industrial widgets manufacturer",
		"field_provenance": `{"website_verified":true}`,
	}, p, 70)
	if partial.State == StateQualified {
		t.Fatalf("competitor without product overlap must not be fully qualified, got %+v", partial)
	}
	if partial.CriteriaStatus["product_overlap"] != CriterionUnknown {
		t.Fatalf("expected product_overlap=unknown, got %q", partial.CriteriaStatus["product_overlap"])
	}

	full := EvaluateQualificationState(MapLead{
		"company":          "Pipedrive",
		"website":          "https://pipedrive.com",
		"description":      "Sales CRM software platform competitor alternative",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified","keyword:crm"]}`,
	}, p, 80)
	if full.CriteriaStatus["product_overlap"] != CriterionVerified {
		t.Fatalf("expected verified product overlap, got %+v", full)
	}
}

func TestModuleQualification_PartnerProgramEvidence(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Channel partners and resellers for SaaS in India", nil)
	if searchprofile.EffectiveTargetRole(p) != searchprofile.TargetRolePartner {
		t.Fatalf("expected partner role, got %q", searchprofile.EffectiveTargetRole(p))
	}
	missing := EvaluateQualificationState(MapLead{
		"company":          "Random Bakery",
		"website":          "https://randombakery.example",
		"description":      "Artisan bakery",
		"field_provenance": `{"website_verified":true}`,
	}, p, 65)
	if missing.State == StateQualified {
		t.Fatalf("partner without capability evidence must not be fully qualified, got %+v", missing)
	}

	ok := EvaluateQualificationState(MapLead{
		"company":          "CloudBridge Integrators",
		"website":          "https://cloudbridge.io",
		"description":      "System integrator and SaaS reseller / technology partner in India",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified","keyword:reseller","keyword:saas"]}`,
	}, p, 78)
	if ok.CriteriaStatus["partner_capability"] != CriterionVerified {
		t.Fatalf("expected verified partner capability, got %+v", ok)
	}
}

func TestModuleQualification_UnknownVersusContradicted(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Find companies in India with 200-2,000 employees actively hiring software engineers", nil)
	unknown := EvaluateQualificationState(MapLead{
		"company":          "UnknownSize Co",
		"website":          "https://unknownsize.in",
		"field_provenance": `{"website_verified":true}`,
	}, p, 70)
	if unknown.CriteriaStatus["employee_size"] != CriterionUnknown || unknown.State != StatePartiallyQualified {
		t.Fatalf("unknown must stay unknown/partial, got %+v", unknown)
	}
	if unknown.CriteriaStatus["employee_size"] == CriterionVerified {
		t.Fatal("incomplete evidence must not be marked verified")
	}

	contra := EvaluateQualificationState(MapLead{
		"company":          "TooSmall",
		"website":          "https://toosmall.in",
		"company_size":     "1-10",
		"hiring_signals":   `{"total_jobs":1}`,
		"field_provenance": `{"website_verified":true}`,
	}, p, 70)
	if contra.CriteriaStatus["employee_size"] != CriterionContradicted || contra.State != StateRejected {
		t.Fatalf("contradicted hard requirement must reject, got %+v", contra)
	}
}

func TestModuleQualification_GeneralDoesNotInventCriteria(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Logistics companies in India", nil)
	qa := EvaluateQualificationState(MapLead{
		"company":          "Delhivery",
		"website":          "https://delhivery.com",
		"description":      "Logistics company in India",
		"field_provenance": `{"website_verified":true,"matched_criteria":["website_verified"]}`,
	}, p, 75)
	if _, ok := qa.CriteriaStatus["active_hiring"]; ok {
		t.Fatalf("general search must not invent active_hiring, got %+v", qa.CriteriaStatus)
	}
	if _, ok := qa.CriteriaStatus["employee_size"]; ok {
		t.Fatalf("general search must not invent employee_size, got %+v", qa.CriteriaStatus)
	}
}

func TestStampQualificationNeverMislabelsPartialAsQualified(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	qa := EvaluateQualificationState(MapLead{
		"company":          "Almost Ventures",
		"website":          "https://almost.vc",
		"description":      "Venture capital fund",
		"field_provenance": `{"website_verified":true}`,
	}, p, 80)
	if qa.State == StateQualified {
		t.Fatal("partial evidence must not become qualified")
	}
	stamped := StampQualificationProvenance(`{"website_verified":true}`, qa)
	if !strings.Contains(stamped, string(qa.State)) {
		t.Fatalf("stamp missing state in %s", stamped)
	}
	if qa.State == StatePartiallyQualified && strings.Contains(stamped, `"qualification_state":"qualified"`) {
		t.Fatal("must not stamp partial as qualified")
	}
}

func leadscoreSkipsHiring(p *searchprofile.SearchProfile) bool {
	return SkipsHiringQualification(p)
}
