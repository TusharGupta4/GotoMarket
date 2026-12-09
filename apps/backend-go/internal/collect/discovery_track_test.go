package collect

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect/scrapers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestMergeCollectionTrackIntoDetails(t *testing.T) {
	p := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
	}
	out := MergeCollectionTrackIntoDetails(`{"intent":"market_search"}`, postintel.TrackInvestor, p)
	var root map[string]any
	if err := json.Unmarshal([]byte(out), &root); err != nil {
		t.Fatal(err)
	}
	if root["collection_track"] != "investor" {
		t.Fatalf("collection_track=%v", root["collection_track"])
	}
	if postintel.TrackFromIntentDetails(out) != postintel.TrackInvestor {
		t.Fatal("TrackFromIntentDetails must read stamped track")
	}
}

type stubMapsDiscovery struct {
	cities []string
	places map[string][]scrapers.Place
}

func (s *stubMapsDiscovery) Maps(_ context.Context, _, city string, _ int) ([]scrapers.Place, error) {
	s.cities = append(s.cities, city)
	return s.places[city], nil
}

func (*stubMapsDiscovery) DecisionMakers(context.Context, string, int) ([]scrapers.Person, error) {
	return nil, nil
}

func TestIndiaMultiCityMapsAndExpandQuery(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	prof.DiscoveryMode = "autonomous"
	prof.IsLegacyDefault = false
	prof.Geography.Countries = []string{"India"}
	prof.Geography.Cities = nil
	prof.ConciseQuery = "Universities Higher Education India"

	// 1. Country-only India expands to Delhi, Bangalore, Mumbai, Pune and deduplicates across cities.
	disc := &stubMapsDiscovery{
		places: map[string][]scrapers.Place{
			"Delhi":     {{Company: "University of Delhi", Website: "https://du.ac.in", City: "Delhi", Source: "google_maps"}},
			"Bangalore": {{Company: "RV College of Engineering", Website: "https://rvce.edu.in", City: "Bangalore", Source: "google_maps"}},
			"Mumbai":    {{Company: "University of Delhi", Website: "https://du.ac.in", City: "Mumbai", Source: "google_maps"}}, // duplicate
			"Pune":      {{Company: "COEP Technological University", Website: "https://coep.ac.in", City: "Pune", Source: "google_maps"}},
		},
	}
	j := &job{
		query:   "Universities Higher Education India",
		profile: prof,
		r:       &Runner{Discovery: disc, Sources: allEnabledSources{}},
	}
	leads := j.searchMapsForTrack(context.Background(), prof)
	if !slices.Equal(disc.cities, []string{"Delhi", "Bangalore", "Mumbai", "Pune"}) {
		t.Fatalf("Maps cities = %v, want [Delhi Bangalore Mumbai Pune]", disc.cities)
	}
	if len(leads) != 3 {
		t.Fatalf("expected 3 deduplicated leads across 4 cities, got %d", len(leads))
	}

	// 2. Explicit city is respected (must NOT fan out to 4 cities).
	explicitProf := prof.Clone()
	explicitProf.Geography.Countries = []string{"India"}
	explicitProf.Geography.Cities = []string{"Hyderabad"}
	disc2 := &stubMapsDiscovery{places: map[string][]scrapers.Place{}}
	j2 := &job{query: "Universities Higher Education", profile: explicitProf, r: &Runner{Discovery: disc2, Sources: allEnabledSources{}}}
	_ = j2.searchMapsForTrack(context.Background(), explicitProf)
	if !slices.Equal(disc2.cities, []string{"Hyderabad"}) {
		t.Fatalf("explicit city must be respected, got %v", disc2.cities)
	}

	// 3. ExpandQueryForProfile: India-only educational expands bounded multi-city; explicit stays single; investor untouched.
	qs := ExpandQueryForProfile(prof.ConciseQuery, prof)
	joined := strings.Join(qs, "\n")
	for _, city := range []string{"Delhi", "Bangalore", "Mumbai", "Pune"} {
		if !strings.Contains(joined, city) {
			t.Fatalf("ExpandQueryForProfile missing %s: %v", city, qs)
		}
	}
	qsExp := ExpandQueryForProfile("Universities in Hyderabad", explicitProf)
	if strings.Contains(strings.Join(qsExp, " "), "Bangalore") {
		t.Fatalf("explicit city ExpandQueryForProfile must not expand to other cities: %v", qsExp)
	}
	invProf := searchprofile.PresetStartupInvestors()
	invProf.DiscoveryMode = "autonomous"
	invProf.IsLegacyDefault = false
	invProf.Geography.Countries = []string{"India"}
	invProf.Geography.Cities = nil
	invProf.ConciseQuery = "venture capital investors EdTech India"
	invQs := ExpandQueryForProfile(invProf.ConciseQuery, invProf)
	if strings.Contains(strings.Join(invQs, " "), "site:.ac.in") {
		t.Fatalf("investor ExpandQueryForProfile must remain untouched: %v", invQs)
	}
}

type allEnabledSources struct{}

func (allEnabledSources) Enabled(context.Context, string) bool        { return true }
func (allEnabledSources) HealthDisabled(context.Context) map[string]bool { return nil }
