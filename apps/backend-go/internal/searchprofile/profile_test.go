package searchprofile

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

func TestAnalyzePromptMultiUseCase(t *testing.T) {
	ctx := context.Background()

	t.Run("legacy_short_query_stays_default", func(t *testing.T) {
		p := AnalyzePrompt(ctx, "staffing agencies pune", nil)
		if !p.IsLegacyDefault {
			t.Fatalf("expected IsLegacyDefault=true for short plain query, got false (%+v)", p)
		}
		if p.ConciseQuery != "staffing agencies pune" {
			t.Fatalf("ConciseQuery = %q, want original", p.ConciseQuery)
		}
	})

	t.Run("icloudems_higher_education_customers", func(t *testing.T) {
		prompt := "iCloudEMS higher education ERP looking for private universities, deemed universities, and engineering colleges in Pune as potential customers"
		p := AnalyzePrompt(ctx, prompt, nil)
		if p.IsLegacyDefault {
			t.Fatal("expected IsLegacyDefault=false")
		}
		if p.EffectiveEntityMode() != EntityEducationalInstitution {
			t.Fatalf("EntityMode = %q, want %q", p.EffectiveEntityMode(), EntityEducationalInstitution)
		}
		if p.TargetRoleLabel() != TargetRoleCustomer {
			t.Fatalf("TargetRoleLabel = %q, want customer", p.TargetRoleLabel())
		}
		if !slices.Contains(p.Geography.Cities, "Pune") {
			t.Fatalf("Cities = %v, want Pune", p.Geography.Cities)
		}
		if strings.Contains(strings.ToLower(p.PrimarySpecialization()), "looking for private universities") {
			t.Fatalf("PrimarySpecialization leaked raw prompt: %q", p.PrimarySpecialization())
		}
	})

	t.Run("ai_recruitment_platform_b2b_customers", func(t *testing.T) {
		prompt := "We built an AI recruitment platform that automates technical screening and interviews. Find mid-size technology companies hiring software engineers in Bangalore as potential customers."
		p := AnalyzePrompt(ctx, prompt, nil)
		if p.IsLegacyDefault {
			t.Fatal("expected IsLegacyDefault=false")
		}
		if p.Objective != ObjectiveCustomers {
			t.Fatalf("Objective = %q, want customers", p.Objective)
		}
		if p.EffectiveEntityMode() != EntityGenericCompany {
			t.Fatalf("EntityMode = %q, want generic_company", p.EffectiveEntityMode())
		}
		if !slices.Contains(p.Geography.Cities, "Bangalore") {
			t.Fatalf("Geography.Cities = %v, want Bangalore", p.Geography.Cities)
		}
		spec := p.PrimarySpecialization()
		if spec == "" || strings.Contains(strings.ToLower(spec), "we built") {
			t.Fatalf("PrimarySpecialization invalid/prompt-leaked: %q", spec)
		}
		if len(p.DecisionMakerTitles) == 0 {
			t.Fatal("expected populated DecisionMakerTitles")
		}
	})

	t.Run("edtech_startup_investors_not_confused_with_college_buyers", func(t *testing.T) {
		prompt := "We are an AI EdTech startup raising Seed and Series A funding. Find venture capital funds and angel investors investing in AI and education in Bangalore and San Francisco."
		p := AnalyzePrompt(ctx, prompt, nil)
		if p.IsLegacyDefault {
			t.Fatal("expected IsLegacyDefault=false")
		}
		if p.Objective != ObjectiveInvestors {
			t.Fatalf("Objective = %q, want investors", p.Objective)
		}
		if p.EffectiveEntityMode() != EntityInvestor {
			t.Fatalf("EntityMode = %q, want investor (must NOT trigger college buyer mode)", p.EffectiveEntityMode())
		}
		if !slices.Contains(p.InvestmentStage, "Seed") || !slices.Contains(p.InvestmentStage, "Series A") {
			t.Fatalf("InvestmentStage = %v, want Seed and Series A", p.InvestmentStage)
		}
		if !slices.Contains(p.Geography.Cities, "Bangalore") || !slices.Contains(p.Geography.Cities, "San Francisco") {
			t.Fatalf("Cities = %v, want Bangalore & San Francisco", p.Geography.Cities)
		}
		hasPartner := false
		for _, dm := range p.DecisionMakerTitles {
			if strings.Contains(strings.ToLower(dm), "partner") {
				hasPartner = true
				break
			}
		}
		if !hasPartner {
			t.Fatalf("DecisionMakerTitles = %v, expected investor partner titles", p.DecisionMakerTitles)
		}
	})

	t.Run("dual_both_customers_and_investors_tracks", func(t *testing.T) {
		prompt := "We built an AI EdTech assessment platform for engineering universities. Find both potential customers and Seed investors in Bangalore."
		p := AnalyzePrompt(ctx, prompt, nil)
		if p.Objective != ObjectiveBoth {
			t.Fatalf("Objective = %q, want both", p.Objective)
		}
		tracks := p.ExpandTracks()
		if len(tracks) != 2 {
			t.Fatalf("ExpandTracks count = %d, want 2", len(tracks))
		}
		roles := map[string]bool{}
		for _, tr := range tracks {
			roles[tr.TargetRoleLabel()] = true
		}
		if !roles[TargetRoleCustomer] || !roles[TargetRoleInvestor] {
			t.Fatalf("tracks roles = %v, want both customer and investor", roles)
		}
		if tracks[0].TargetRoleLabel() == TargetRoleCustomer && tracks[0].EffectiveEntityMode() != EntityEducationalInstitution {
			t.Fatalf("customer track mode = %q, want educational_institution", tracks[0].EffectiveEntityMode())
		}
		if tracks[1].TargetRoleLabel() == TargetRoleInvestor && tracks[1].EffectiveEntityMode() != EntityInvestor {
			t.Fatalf("investor track mode = %q, want investor", tracks[1].EffectiveEntityMode())
		}
	})
}

func TestResolveExplicitConfigAndSourceFiltering(t *testing.T) {
	explicit := &SearchProfile{
		ProfileID:           PresetIDInvestors,
		TargetIndustries:    []string{"AI", "Developer Tools"},
		InvestmentStage:     []string{"Seed"},
		DecisionMakerTitles: []string{"Managing Partner", "Principal"},
		Geography:           GeographyConfig{Cities: []string{"Pune", "Mumbai"}},
		ExclusionRules: ExclusionRules{
			ExcludedKeywords: []string{"crypto"},
			ExcludedDomains:  []string{"blockedvc.example"},
		},
	}
	resolved := Resolve(context.Background(), "Find AI seed funds", explicit, nil)
	if resolved.IsLegacyDefault {
		t.Fatal("explicit profile should set IsLegacyDefault=false")
	}
	if resolved.EffectiveEntityMode() != EntityInvestor {
		t.Fatalf("EffectiveEntityMode = %q, want investor", resolved.EffectiveEntityMode())
	}
	if !resolved.AllowsSource("crunchbase", "startup") {
		t.Fatal("expected investor preset to allow crunchbase")
	}
	if resolved.AllowsSource("indiamart", "b2b_marketplace") {
		t.Fatal("expected investor preset to exclude b2b_marketplace sources")
	}
}

func TestValidateEntityAndVerifyWebsiteAcrossProfiles(t *testing.T) {
	eduProf := PresetEducationICloudEMS()
	invProf := PresetStartupInvestors()
	invProf.ICPCriteria.Keywords = append(invProf.ICPCriteria.Keywords, "ai", "edtech", "seed")
	invProf.InvestmentStage = []string{"Seed", "Series A"}
	custProf := PresetB2BSaaSCustomers()
	custProf.ICPCriteria.Keywords = append(custProf.ICPCriteria.Keywords, "hiring", "engineering", "cloud")

	if ok, _ := ValidateEntity("COEP Technological University", "https://www.coep.ac.in", "", eduProf); !ok {
		t.Fatal("expected COEP Technological University to qualify under education profile")
	}
	if ok, reason := ValidateEntity("University Grants Commission (UGC)", "https://www.ugc.gov.in", "", eduProf); ok {
		t.Fatalf("expected UGC regulator to be rejected, got ok (%s)", reason)
	}
	if ok, reason := ValidateEntity("Government Aided Colleges in Pune", "https://example.org", "", eduProf); ok {
		t.Fatalf("expected generic category to be rejected, got ok (%s)", reason)
	}
	if ok, _ := ValidateEntity("Peak Horizon Ventures", "https://peakhorizon.vc", "Seed stage VC investing in AI and EdTech", invProf); !ok {
		t.Fatal("expected Peak Horizon Ventures to qualify under investor profile")
	}
	if ok, _ := ValidateEntity("Top 10 VC Firms in India", "https://example.com/blog", "", invProf); ok {
		t.Fatal("expected investor listicle to be rejected")
	}
	if ok, _ := ValidateEntity("Senior Recruiter Opening at Acme", "https://acme.com/jobs", "", custProf); ok {
		t.Fatal("expected job headline to be rejected under customer profile")
	}

	// Website verification + profile email preference
	invID := leadweb.PageIdentity{
		Title:       "Peak Horizon Ventures | Seed & Series A AI & EdTech Fund",
		OrgName:     "Peak Horizon Ventures",
		Description: "Early stage venture capital firm investing in AI and EdTech founders.",
	}
	okWeb, _, _, ev := VerifyWebsite("Peak Horizon Ventures", "https://peakhorizon.vc", invID, invProf)
	if !okWeb {
		t.Fatal("expected Peak Horizon Ventures website to verify")
	}
	if len(ev) == 0 {
		t.Fatal("expected positive evidence tokens from VerifyWebsite")
	}
	bestInvEmail := SelectBestEmailForProfile([]string{"noreply@peakhorizon.vc", "pitch@peakhorizon.vc", "info@peakhorizon.vc"}, "peakhorizon.vc", invProf)
	if bestInvEmail != "pitch@peakhorizon.vc" {
		t.Fatalf("SelectBestEmailForProfile investor = %q, want pitch@peakhorizon.vc", bestInvEmail)
	}
	if CleanEmailForProfile("covidhelpdesk@mitwpu.edu.in", "https://mitwpu.edu.in", true, eduProf) {
		t.Fatal("expected covidhelpdesk email to be rejected")
	}
}
