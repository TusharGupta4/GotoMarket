package collect

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestIndiaDiscoveryCitiesExpandedPool(t *testing.T) {
	track := &searchprofile.SearchProfile{
		IsLegacyDefault: false,
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
	cities := indiaDiscoveryCities(track, "universities in India")
	if len(cities) < 20 {
		t.Fatalf("expected expanded Tier-1/2/3 pool, got %d: %v", len(cities), cities)
	}
	joined := strings.ToLower(strings.Join(cities, ","))
	for _, want := range []string{"chennai", "hyderabad", "jaipur", "coimbatore", "lucknow"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in pool", want)
		}
	}
}

func TestRotateIndiaCitiesSkipsVisited(t *testing.T) {
	pool := []string{"Delhi", "Bangalore", "Mumbai", "Pune", "Chennai", "Hyderabad", "Kolkata", "Ahmedabad"}
	resume := &DiscoveryResume{VisitedCities: []string{"Delhi", "Bangalore", "Mumbai", "Pune"}, CityCursor: 4}
	got := rotateIndiaCities(pool, resume, 4)
	if len(got) != 4 {
		t.Fatalf("got %v", got)
	}
	for _, c := range got {
		low := strings.ToLower(c)
		if low == "delhi" || low == "bangalore" || low == "mumbai" || low == "pune" {
			t.Fatalf("rotated into visited city %q: %v", c, got)
		}
	}
	if resume.CityCursor == 4 && len(resume.VisitedCities) <= 4 {
		t.Fatalf("cursor/visited not advanced: %+v", resume)
	}
}

func TestRotateIndiaCitiesResetsAfterFullCycle(t *testing.T) {
	pool := []string{"A", "B", "C", "D"}
	resume := &DiscoveryResume{VisitedCities: []string{"A", "B", "C", "D"}, CityCursor: 0}
	got := rotateIndiaCities(pool, resume, 2)
	if len(got) != 2 {
		t.Fatalf("expected reset window, got %v", got)
	}
	if resume.CycleNumber != 1 {
		t.Fatalf("cycle_number=%d want 1", resume.CycleNumber)
	}
}
