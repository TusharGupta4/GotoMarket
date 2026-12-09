package wsprofiles

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestSynthesizeCustomerUsesSegmentsNotProductModule(t *testing.T) {
	biz := BusinessData{
		OneLiner:       "Campus ops platform",
		Industries:     []string{"Higher Education"},
		Geography:      []string{"India"},
		ProductSummary: "Student information system ERP",
	}
	target := TargetData{
		TargetSegments: []string{"private universities"},
		Sectors:        []string{"Higher Education"},
		Keywords:       []string{"deemed universities"},
		Exclusions:     map[string]any{"excluded_keywords": []any{"jobs", "careers"}},
	}
	product := Product{ID: "p1", Name: "Campus Suite ERP"}
	module := Module{ID: "m1", Name: "Academics Management"}
	plan, core := SynthesizeDiscoveryPlan(biz, target, KindCustomerICP, product, module, 1, 100)
	if strings.Contains(strings.ToLower(core), "academics management") {
		t.Fatalf("core must not use module name as SERP query: %q", core)
	}
	if strings.Contains(strings.ToLower(core), "campus suite") {
		t.Fatalf("core must not use product name as SERP query: %q", core)
	}
	if !strings.Contains(strings.ToLower(core), "private universities") {
		t.Fatalf("core=%q want target segment", core)
	}
	if plan.Track != "customer" {
		t.Fatalf("track=%s", plan.Track)
	}
	for _, q := range plan.Queries {
		low := strings.ToLower(q)
		if strings.Contains(low, "academics management") || strings.Contains(low, "campus suite erp") {
			t.Fatalf("query leaked product/module: %q", q)
		}
	}
}

func TestSynthesizeInvestorIndependentOfProductSummary(t *testing.T) {
	biz := BusinessData{
		OneLiner:       "EdTech SaaS",
		ProductSummary: "Academics Management Module for universities",
		Geography:      []string{"India"},
		Industries:     []string{"Higher Education"},
	}
	target := TargetData{
		InvestmentStage:   []string{"Seed"},
		Sectors:           []string{"EdTech"},
		ProblemHypotheses: []string{"early-stage SaaS"},
		Keywords:          []string{"Academics Management timetable software"}, // customer-module noise
	}
	plan, core := SynthesizeDiscoveryPlan(biz, target, KindInvestorTarget, Product{Name: "Campus Suite"}, Module{Name: "Academics Management"}, 1, 100)
	if plan.Track != "investor" {
		t.Fatalf("track=%s", plan.Track)
	}
	low := strings.ToLower(core)
	if strings.Contains(low, "product summary") || strings.Contains(low, "academics management") {
		t.Fatalf("investor core must not use product/module: %q", core)
	}
	if !strings.Contains(low, "investor") {
		t.Fatalf("core=%q", core)
	}
	if !strings.Contains(low, "edtech") || !strings.Contains(low, "seed") {
		t.Fatalf("core missing sector/stage: %q", core)
	}
	for _, tmpl := range plan.QueryTemplates {
		if looksLikeCustomerModuleTemplate(tmpl) {
			t.Fatalf("customer-module template leaked into investor plan: %q", tmpl)
		}
	}
	p := &searchprofile.SearchProfile{
		ICPCriteria: searchprofile.ICPCriteria{Keywords: []string{"private universities", "registrar"}},
	}
	ApplySynthesizedPlanToProfile(p, plan, KindInvestorTarget)
	for _, kw := range p.ICPCriteria.Keywords {
		if strings.Contains(strings.ToLower(kw), "universit") || strings.Contains(strings.ToLower(kw), "registrar") {
			t.Fatalf("customer keywords polluted investor profile: %v", p.ICPCriteria.Keywords)
		}
	}
	if p.Objective != searchprofile.ObjectiveInvestors || p.EffectiveEntityMode() != searchprofile.EntityInvestor {
		t.Fatalf("profile not investor: %+v", p)
	}
	if p.IsLegacyDefault || p.ProfileID != "" {
		t.Fatal("autonomous profile must not retain legacy preset id")
	}
}

func TestFinalizeAutonomousProfileSkipsLegacy(t *testing.T) {
	p := FinalizeAutonomousProfile(&searchprofile.SearchProfile{
		ProfileID:       "education_icloudems",
		IsLegacyDefault: true,
		DiscoveryMode:   "",
	}, "private universities Higher Education India")
	if p.IsLegacyDefault || p.ProfileID != "" || p.DiscoveryMode != "autonomous" {
		t.Fatalf("finalize failed: %+v", p)
	}
	if p.ConciseQuery != "private universities Higher Education India" {
		t.Fatalf("concise=%q", p.ConciseQuery)
	}
}

func TestApplyProductModuleContextDoesNotPolluteKeywords(t *testing.T) {
	p := &searchprofile.SearchProfile{}
	biz := BusinessData{Products: []Product{{
		ID: "p1", Name: "Campus Suite",
		Modules: []Module{{ID: "m1", Name: "Academics Management", Capabilities: []Fact{{Text: "timetable scheduling"}}}},
	}}}
	ApplyProductModuleContext(p, biz, "p1", "m1")
	for _, kw := range p.ICPCriteria.Keywords {
		if strings.Contains(strings.ToLower(kw), "academics") || strings.Contains(strings.ToLower(kw), "campus") {
			t.Fatalf("product/module must not enter ICP keywords: %v", p.ICPCriteria.Keywords)
		}
	}
	if !strings.Contains(p.ICPCriteria.Description, "fit context") {
		t.Fatalf("description=%q", p.ICPCriteria.Description)
	}
}

func TestSynthesizeCustomerFiltersCapabilityKeywords(t *testing.T) {
	biz := BusinessData{Industries: []string{"Education Technology"}, Geography: []string{"India"}}
	target := TargetData{
		TargetSegments: []string{"Universities", "Engineering and Technical Institutes"},
		Sectors:        []string{"Higher Education", "SaaS"},
		Keywords: []string{
			"higher education ERP", "timetable scheduling", "Assessment Design",
			"Bloom's Taxonomy", "CO-PO Mapping", "Question Bank Management",
		},
	}
	plan, _ := SynthesizeDiscoveryPlan(biz, target, KindCustomerICP,
		Product{ID: "p1", Name: "X"}, Module{ID: "m1", Name: "QBMS", Capabilities: []Fact{{Text: "Paper generation"}}}, 1, 50)
	for _, tmpl := range plan.QueryTemplates {
		low := strings.ToLower(tmpl)
		for _, bad := range []string{"erp", "timetable", "bloom", "assessment design", "co-po", "question bank"} {
			if strings.Contains(low, bad) {
				t.Fatalf("capability keyword became template: %q", tmpl)
			}
		}
	}
	foundSeg := false
	for _, tmpl := range plan.QueryTemplates {
		if strings.Contains(strings.ToLower(tmpl), "engineering") || strings.Contains(strings.ToLower(tmpl), "universit") {
			foundSeg = true
		}
	}
	if !foundSeg {
		t.Fatalf("buyer segments should remain templates: %v", plan.QueryTemplates)
	}
	if len(plan.ResearchHints) == 0 {
		t.Fatal("capability keywords must remain available as research hints")
	}
	if plan.ModuleResearch == nil || plan.ModuleResearch.ModuleName == "" {
		t.Fatal("module research context must be attached")
	}
}

func TestSynthesizeManufacturingRetainsCommercialTemplates(t *testing.T) {
	biz := BusinessData{Industries: []string{"Manufacturing"}, Geography: []string{"India"}}
	target := TargetData{
		TargetSegments: []string{"auto parts manufacturers"},
		Sectors:        []string{"Manufacturing"},
		Keywords:       []string{"OEM suppliers"},
	}
	plan, core := SynthesizeDiscoveryPlan(biz, target, KindCustomerICP, Product{}, Module{}, 1, 50)
	joined := strings.ToLower(strings.Join(plan.QueryTemplates, " ") + " " + core)
	if !strings.Contains(joined, "companies") && !strings.Contains(joined, "manufacturer") {
		t.Fatalf("manufacturing discovery should keep commercial phrasing: templates=%v core=%q", plan.QueryTemplates, core)
	}
	p := &searchprofile.SearchProfile{}
	ApplySynthesizedPlanToProfileWithTarget(p, plan, KindCustomerICP, target)
	if p.EffectiveEntityMode() != searchprofile.EntityGenericCompany {
		t.Fatalf("mode=%q", p.EffectiveEntityMode())
	}
	if !p.AllowsSource("tradeindia", "b2b_marketplace") {
		t.Fatal("manufacturing must allow b2b_marketplace")
	}
}
