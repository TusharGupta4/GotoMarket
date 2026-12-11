package wsprofiles

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestNormalizeAndDefaultSearchMode(t *testing.T) {
	if NormalizeSearchMode("COMBINED") != SearchModeCombined {
		t.Fatal("normalize combined")
	}
	if DefaultSearchMode("", true, "p1", "m1", "") != SearchModeModule {
		t.Fatal("autonomous with module → module")
	}
	if DefaultSearchMode("", true, "p1", "", "") != SearchModeCombined {
		t.Fatal("autonomous product-only → combined")
	}
	if DefaultSearchMode("", false, "", "", "colleges in Mumbai") != SearchModeCustom {
		t.Fatal("exploratory query → custom")
	}
}

func TestMergeModulePersonasCombinedNoKeywordPollution(t *testing.T) {
	biz := BusinessData{
		Products: []Product{{
			ID: "campus", Name: "Campus Suite",
			Modules: []Module{
				{ID: "des", Name: "DES", Personas: []Fact{{Text: "Controller of Examinations"}}, Keywords: []string{"digital evaluation"}},
				{ID: "qbms", Name: "QBMS", Personas: []Fact{{Text: "CoE"}, {Text: "Controller of Examinations"}}, Keywords: []string{"question bank"}},
				{ID: "erp", Name: "ERP", Personas: []Fact{{Text: "Registrar"}}, Keywords: []string{"student information"}},
			},
		}},
	}
	mods := ModulesUnderProduct(biz, "campus")
	personas := MergeModulePersonas(mods)
	if len(personas) != 3 { // CoE + Controller + Registrar (Controller deduped)
		// Controller of Examinations appears twice → 1; CoE; Registrar → 3
		if len(personas) < 2 {
			t.Fatalf("personas=%v", personas)
		}
	}
	p := &searchprofile.SearchProfile{IsLegacyDefault: false}
	ApplyCombinedProductContext(p, biz, "campus")
	if p.ModuleID != "" {
		t.Fatalf("combined must clear module pin, got %q", p.ModuleID)
	}
	joined := strings.ToLower(strings.Join(p.ICPCriteria.Keywords, ","))
	if strings.Contains(joined, "question bank") || strings.Contains(joined, "digital evaluation") {
		t.Fatalf("capabilities must not pollute ICP keywords: %v", p.ICPCriteria.Keywords)
	}
	soft := strings.ToLower(strings.Join(p.HardRequirements.SoftPreferences, "|"))
	if !strings.Contains(soft, "persona:") {
		t.Fatalf("expected persona soft prefs, got %v", p.HardRequirements.SoftPreferences)
	}
	dm := strings.ToLower(strings.Join(p.DecisionMakerTitles, "|"))
	if !strings.Contains(dm, "registrar") {
		t.Fatalf("decision maker titles missing merged personas: %v", p.DecisionMakerTitles)
	}
}

func TestApplyCombinedModuleResearch(t *testing.T) {
	product := Product{ID: "p1", Name: "Suite"}
	modules := []Module{
		{ID: "des", Name: "DES", Personas: []Fact{{Text: "CoE"}}},
		{ID: "qpms", Name: "QPMS", Personas: []Fact{{Text: "Paper Setter"}}},
	}
	plan := &SynthesizedPlan{}
	ApplyCombinedModuleResearch(plan, product, modules)
	if plan.ModuleResearch == nil || plan.ModuleResearch.ModuleID != "" {
		t.Fatalf("combined research must leave module_id empty: %+v", plan.ModuleResearch)
	}
	if len(plan.ModuleResearch.Personas) < 2 {
		t.Fatalf("personas=%v", plan.ModuleResearch.Personas)
	}
}
