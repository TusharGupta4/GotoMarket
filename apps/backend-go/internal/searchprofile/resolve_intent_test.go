package searchprofile

import (
	"context"
	"strings"
	"testing"
)

func TestResolveExplicitObjectiveUsesQueryAnalysisNotSaaSPreset(t *testing.T) {
	ctx := context.Background()

	t.Run("A_higher_education_customers", func(t *testing.T) {
		explicit := &SearchProfile{Objective: ObjectiveCustomers}
		got := Resolve(ctx, "Higher education institutions in India", explicit, nil)
		if got.IsLegacyDefault {
			t.Fatal("expected non-legacy resolved profile")
		}
		if got.EffectiveEntityMode() != EntityEducationalInstitution {
			t.Fatalf("EntityMode = %q, want %q", got.EffectiveEntityMode(), EntityEducationalInstitution)
		}
		joined := strings.ToLower(strings.Join(got.TargetIndustries, " "))
		if !strings.Contains(joined, "education") && !strings.Contains(joined, "higher") {
			t.Fatalf("TargetIndustries = %v, want Higher Education / Education", got.TargetIndustries)
		}
		cq := strings.ToLower(got.ConciseQuery)
		if cq == "" || strings.Contains(cq, "technology") && strings.Contains(cq, "software") {
			t.Fatalf("ConciseQuery = %q, want education-related (not Technology Software companies)", got.ConciseQuery)
		}
		if looksLikeSaaSTechnologySoftwareFallback(got) {
			t.Fatalf("resolved to SaaS Technology/Software fallback: industries=%v concise=%q", got.TargetIndustries, got.ConciseQuery)
		}
		if !strings.Contains(cq, "educat") && !strings.Contains(cq, "universit") && !strings.Contains(cq, "college") && !strings.Contains(cq, "institut") {
			t.Fatalf("ConciseQuery = %q, want education-related institutions wording", got.ConciseQuery)
		}
	})

	t.Run("B_saas_hiring_customers", func(t *testing.T) {
		explicit := &SearchProfile{Objective: ObjectiveCustomers}
		got := Resolve(ctx, "SaaS companies hiring software engineers in India", explicit, nil)
		if got.EffectiveEntityMode() == EntityEducationalInstitution {
			t.Fatalf("EntityMode = %q, want generic company / tech", got.EffectiveEntityMode())
		}
		mode := got.EffectiveEntityMode()
		if mode != "" && mode != EntityGenericCompany {
			t.Fatalf("EntityMode = %q, want generic_company (or empty legacy)", mode)
		}
		joined := strings.ToLower(strings.Join(got.TargetIndustries, " ") + " " + got.ConciseQuery + " " + strings.Join(got.ICPCriteria.Keywords, " "))
		if !strings.Contains(joined, "saas") && !strings.Contains(joined, "software") && !strings.Contains(joined, "technolog") && !strings.Contains(joined, "hiring") {
			t.Fatalf("expected tech/SaaS hiring profile signals, got industries=%v concise=%q keywords=%v",
				got.TargetIndustries, got.ConciseQuery, got.ICPCriteria.Keywords)
		}
	})

	t.Run("C_explicit_decision_makers_survive", func(t *testing.T) {
		explicit := &SearchProfile{
			Objective:           ObjectiveCustomers,
			DecisionMakerTitles: []string{"Registrar", "Dean", "Vice Chancellor"},
		}
		got := Resolve(ctx, "Higher education institutions in India", explicit, nil)
		if !containsAllStrings(got.DecisionMakerTitles, "Registrar", "Dean", "Vice Chancellor") {
			t.Fatalf("DecisionMakerTitles = %v, want explicit titles preserved", got.DecisionMakerTitles)
		}
		if got.EffectiveEntityMode() != EntityEducationalInstitution {
			t.Fatalf("EntityMode = %q after DM merge, want educational_institution", got.EffectiveEntityMode())
		}
	})

	t.Run("D_explicit_profile_id_unchanged", func(t *testing.T) {
		explicit := &SearchProfile{
			ProfileID:           PresetIDInvestors,
			TargetIndustries:    []string{"AI", "Developer Tools"},
			InvestmentStage:     []string{"Seed"},
			DecisionMakerTitles: []string{"Managing Partner", "Principal"},
		}
		got := Resolve(ctx, "Higher education institutions in India", explicit, nil)
		if got.EffectiveEntityMode() != EntityInvestor {
			t.Fatalf("with profile_id investors, EntityMode = %q, want investor (preset wins)", got.EffectiveEntityMode())
		}
		if !containsAllStrings(got.DecisionMakerTitles, "Managing Partner", "Principal") {
			t.Fatalf("DecisionMakerTitles = %v", got.DecisionMakerTitles)
		}
		if !containsAllStrings(got.InvestmentStage, "Seed") {
			t.Fatalf("InvestmentStage = %v", got.InvestmentStage)
		}
	})
}

func looksLikeSaaSTechnologySoftwareFallback(p *SearchProfile) bool {
	if p == nil {
		return false
	}
	inds := strings.ToLower(strings.Join(p.TargetIndustries, " "))
	return strings.Contains(inds, "technology") && strings.Contains(inds, "software") &&
		!strings.Contains(inds, "education")
}

func containsAllStrings(have []string, want ...string) bool {
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}
