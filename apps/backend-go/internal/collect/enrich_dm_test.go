package collect

import (
	"context"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestSearchDecisionMaker_RequiresOrgAssociation(t *testing.T) {
	w := searchOnlyWeb{hits: []leadweb.Hit{
		{Title: "Jane Doe - Partner at Other Fund | LinkedIn", Href: "https://www.linkedin.com/in/jane-doe", Body: "Partner at Other Fund"},
		{Title: "Alex Partner - Managing Partner at Peak XV Partners | LinkedIn", Href: "https://www.linkedin.com/in/alex-partner", Body: "Peak XV Partners"},
	}}
	got := searchDecisionMakerOpts(context.Background(), w, "Peak XV Partners", "Managing Partner", "India", true, true)
	if got == nil {
		t.Fatal("expected matched DM")
	}
	if got.Name != "Alex Partner" {
		t.Fatalf("name=%q", got.Name)
	}
	if got.Linkedin == "" {
		t.Fatal("linkedin URL must be preserved")
	}
	if classifyInvestorTeamRole("Managing Partner") != "gp" {
		t.Fatal("managing partner role")
	}
	if got.Role != "gp" {
		t.Fatalf("role=%q want gp", got.Role)
	}
}

func TestFindDecisionMakers_DoesNotFabricate(t *testing.T) {
	l := &Lead{
		Company: "Ghost Ventures",
		SearchProfile: &searchprofile.SearchProfile{
			Objective:           searchprofile.ObjectiveInvestors,
			TargetEntityKind:    searchprofile.EntityInvestor,
			ICPCriteria:         searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
			DecisionMakerTitles: []string{"General Partner"},
		},
	}
	FindDecisionMakersForLead(context.Background(), searchOnlyWeb{}, noSleep, l, 2)
	if l.DecisionMakers != "" || l.ContactPerson != "" {
		t.Fatalf("must not fabricate people, got dm=%q person=%q", l.DecisionMakers, l.ContactPerson)
	}
}

func TestSplitNameAndPersonalPatternsStripHonorifics(t *testing.T) {
	first, last := splitName("Dr. Tapan Kumar Panda")
	if first != "tapan" || last != "panda" {
		t.Fatalf("splitName = (%q, %q), want (tapan, panda)", first, last)
	}
	patterns := PersonalPatterns(first, last, "kiit.ac.in")
	if len(patterns) == 0 || patterns[0] != "tapan.panda@kiit.ac.in" {
		t.Fatalf("PersonalPatterns[0] = %v, want tapan.panda@kiit.ac.in", patterns)
	}
	for _, p := range patterns {
		if strings.Contains(p, "..") {
			t.Fatalf("pattern %q contains double dot", p)
		}
	}
}

func TestSearchDecisionMaker_RejectsAlumniDiplomaSnippets(t *testing.T) {
	w := searchOnlyWeb{hits: []leadweb.Hit{
		{
			Title: "Aniket Kumar - G D Goenka University | LinkedIn",
			Href:  "https://www.linkedin.com/in/aniket-kumar",
			Body:  "I had completed my Diploma degree from G.D Goenka University",
		},
	}}
	if got := searchDecisionMakerOpts(context.Background(), w, "G D Goenka University", "Registrar", "India", true, false); got != nil {
		t.Fatalf("expected alumni/diploma snippet to be rejected, got %+v", got)
	}
}
