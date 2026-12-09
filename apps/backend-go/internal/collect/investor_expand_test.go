package collect

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestExpandQueryAutonomousInvestorUsesTemplatesAndStage(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:       searchprofile.ObjectiveInvestors,
		DiscoveryMode:   "autonomous",
		IsLegacyDefault: false,
		ConciseQuery:    "India seed SaaS investors",
		TargetTypes:     []string{searchprofile.TargetRoleInvestor},
		ICPCriteria:     searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
		InvestmentStage: []string{"Seed", "Series A"},
		TargetIndustries: []string{"SaaS", "Fintech"},
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}},
		SourcePreferences: searchprofile.SourcePreferences{
			QueryTemplates: []string{"Seed Series A SaaS venture capital India", "Fintech micro VC India"},
		},
	}
	qs := ExpandQueryForProfile("India seed SaaS investors", p)
	if len(qs) < 2 {
		t.Fatalf("expected expanded investor queries, got %#v", qs)
	}
	joined := strings.ToLower(strings.Join(qs, " | "))
	if strings.Contains(joined, "icloudems") || strings.Contains(joined, "academics management") {
		t.Fatalf("investor expand must not include customer product names: %v", qs)
	}
	if !strings.Contains(joined, "saas") && !strings.Contains(joined, "seed") && !strings.Contains(joined, "venture") {
		t.Fatalf("investor expand should retain thesis/stage/sector context: %v", qs)
	}
}

func TestExpandPromptAutonomousInvestorMentionsThesis(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		DiscoveryMode:    "autonomous",
		IsLegacyDefault:  false,
		ConciseQuery:     "India seed investors",
		BusinessIdea:     "B2B SaaS for education institutions",
		TargetTypes:      []string{searchprofile.TargetRoleInvestor},
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
		InvestmentStage:  []string{"Seed"},
		TargetIndustries: []string{"EdTech", "SaaS"},
		Geography:        searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
	prompt := expandPromptForProfile("India seed investors", p)
	low := strings.ToLower(prompt)
	if !strings.Contains(low, "investor") {
		t.Fatal("prompt must target investors")
	}
	if !strings.Contains(low, "ambitionbox") {
		t.Fatal("prompt should explicitly exclude AmbitionBox")
	}
	if !strings.Contains(low, "seed") {
		t.Fatal("prompt must include investment stage")
	}
	if strings.Contains(low, "buyer organizations") {
		t.Fatal("investor prompt must not reuse customer buyer phrasing")
	}
}
