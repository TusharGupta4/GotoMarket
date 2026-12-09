package wsprofiles

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestResolveCustomerEntityModeUniversityBuyer(t *testing.T) {
	mode := ResolveCustomerEntityMode(TargetData{
		TargetSegments: []string{"Universities", "Colleges", "Higher Education Institutions"},
		Sectors:        []string{"Higher Education", "Education Technology", "SaaS"},
		DecisionMakers: []string{"Registrar", "Vice Chancellor"},
	})
	if mode != searchprofile.EntityEducationalInstitution {
		t.Fatalf("mode=%q want educational_institution", mode)
	}
}

func TestResolveCustomerEntityModeExplicitOverride(t *testing.T) {
	mode := ResolveCustomerEntityMode(TargetData{
		EntityMode:     searchprofile.EntityGenericCompany,
		TargetSegments: []string{"Universities"},
	})
	if mode != searchprofile.EntityGenericCompany {
		t.Fatalf("explicit entity_mode must win, got %q", mode)
	}
}

func TestResolveCustomerEntityModeCommercialSaaSBuyer(t *testing.T) {
	mode := ResolveCustomerEntityMode(TargetData{
		TargetSegments: []string{"mid-market SaaS companies", "B2B software buyers"},
		Sectors:        []string{"Software", "SaaS"},
		Keywords:       []string{"CRM", "sales ops"},
	})
	if mode != searchprofile.EntityGenericCompany {
		t.Fatalf("commercial SaaS buyer must be generic_company, got %q", mode)
	}
}

func TestResolveCustomerEntityModeSellerIndustryAlone(t *testing.T) {
	// Seller operates in EdTech / sells education products — must NOT force educational mode
	// without buyer segments or institution cues.
	mode := ResolveCustomerEntityMode(TargetData{
		Sectors:  []string{"Education Technology", "EdTech", "SaaS"},
		Keywords: []string{"higher education ERP", "timetable scheduling", "campus ERP"},
		Notes:    "We sell campus ERP software to the education market.",
	})
	if mode != searchprofile.EntityGenericCompany {
		t.Fatalf("seller industry/product alone must not force educational mode, got %q", mode)
	}
}

func TestResolveCustomerEntityModeIncompleteFallback(t *testing.T) {
	mode := ResolveCustomerEntityMode(TargetData{
		Sectors:  []string{"Manufacturing"},
		Keywords: []string{"procurement"},
	})
	if mode != searchprofile.EntityGenericCompany {
		t.Fatalf("incomplete strategy must fall back to generic_company, got %q", mode)
	}
}

func TestResolveCustomerEntityModeAcademicsManagementApprovedStrategy(t *testing.T) {
	// Mirrors approved strategy 2096365b… (Academics Management) — no DB mutation.
	target := TargetData{
		Notes: "Targeting institutions looking to replace legacy or disparate systems with an integrated, AI-enabled academic management platform.",
		Sectors: []string{"Higher Education", "Education Technology", "SaaS"},
		Keywords: []string{
			"academic administration", "higher education ERP", "timetable scheduling",
			"curriculum management", "student attendance", "examination management",
			"faculty workload", "institutional dashboards",
		},
		DecisionMakers: []string{
			"Registrar", "Dean of Academics", "Chief Information Officer (CIO)",
			"Vice Chancellor", "Director", "IT Head",
		},
		TargetSegments: []string{
			"Universities", "Colleges", "Higher Education Institutions", "Degree-granting Educational Institutes",
		},
		SoftPreferences: map[string]any{
			"geography":       "India",
			"institution_type": "Private and Public Higher Education",
		},
		AIRationale: "The strategy focuses exclusively on higher education institutions in India that require comprehensive digital transformation for academic administration.",
	}
	mode := ResolveCustomerEntityMode(target)
	if mode != searchprofile.EntityEducationalInstitution {
		t.Fatalf("approved Academics Management strategy must resolve educational_institution, got %q", mode)
	}

	biz := BusinessData{Industries: []string{"Education Technology"}, Geography: []string{"India"}}
	plan, core := SynthesizeDiscoveryPlan(biz, target, KindCustomerICP, Product{Name: "Campus Suite"}, Module{Name: "Academics Management"}, 1, 100)
	lowCore := strings.ToLower(core)
	if !strings.Contains(lowCore, "universit") {
		t.Fatalf("core must prioritize university buyer segment, got %q", core)
	}
	for _, q := range plan.Queries {
		low := strings.ToLower(q)
		if strings.Contains(low, "erp") || strings.Contains(low, "timetable") ||
			strings.Contains(low, "companies india") {
			t.Fatalf("capability/company phrasing must not dominate university discovery: %q", q)
		}
	}
	for _, tmpl := range plan.QueryTemplates {
		low := strings.ToLower(tmpl)
		if strings.Contains(low, "erp") || strings.Contains(low, "timetable") ||
			strings.Contains(low, "{industry} companies") {
			t.Fatalf("capability template leaked: %q", tmpl)
		}
	}
	if plan.Geography == nil || len(plan.Geography) == 0 || plan.Geography[0] != "India" {
		t.Fatalf("soft geography string must resolve, got %v", plan.Geography)
	}

	p := &searchprofile.SearchProfile{}
	ApplySynthesizedPlanToProfileWithTarget(p, plan, KindCustomerICP, target)
	if p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution {
		t.Fatalf("profile EntityMode=%q", p.EffectiveEntityMode())
	}
	for _, cat := range []string{"b2b_marketplace", "saas_directory", "review"} {
		found := false
		for _, ex := range p.SourcePreferences.ExcludedCategories {
			if strings.EqualFold(ex, cat) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("ExcludedCategories missing %q: %v", cat, p.SourcePreferences.ExcludedCategories)
		}
	}
	if p.AllowsSource("tradeindia", "b2b_marketplace") {
		t.Fatal("educational autonomous profile must exclude b2b_marketplace (TradeIndia)")
	}
	if p.AllowsSource("ambitionbox", "review") {
		t.Fatal("educational autonomous profile must exclude review category (AmbitionBox)")
	}
	if p.AllowsSource("urbanpro", "directory") {
		t.Fatal("educational autonomous profile must exclude UrbanPro")
	}
}

func TestIsDiscoveryCapabilityKeyword(t *testing.T) {
	for _, kw := range []string{
		"higher education ERP", "timetable scheduling", "campus management software",
		"Assessment Design", "Bloom's Taxonomy", "CO-PO Mapping", "Question Bank Management",
		"Question Paper Generation", "Examination Automation",
	} {
		if !IsDiscoveryCapabilityKeyword(kw) {
			t.Fatalf("%q must be capability", kw)
		}
	}
	for _, kw := range []string{"Universities", "private colleges", "deemed universities"} {
		if IsDiscoveryCapabilityKeyword(kw) {
			t.Fatalf("%q must NOT be capability", kw)
		}
	}
}

func TestApplyCustomerEntityModeManufacturingKeepsB2B(t *testing.T) {
	p := &searchprofile.SearchProfile{Objective: searchprofile.ObjectiveCustomers}
	ApplyCustomerEntityModeToProfile(p, searchprofile.EntityGenericCompany)
	if !p.AllowsSource("tradeindia", "b2b_marketplace") {
		t.Fatal("manufacturing/generic must still allow b2b_marketplace")
	}
}
