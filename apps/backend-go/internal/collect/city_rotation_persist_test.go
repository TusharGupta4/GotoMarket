package collect

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

type memCityRotation struct {
	mu   sync.Mutex
	data map[string]CityRotationState
}

func newMemCityRotation() *memCityRotation {
	return &memCityRotation{data: map[string]CityRotationState{}}
}

func (m *memCityRotation) LoadCityRotation(_ context.Context, strategyID, track string) (CityRotationState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[CityRotationSettingsKey(strategyID, track)], nil
}

func (m *memCityRotation) SaveCityRotation(_ context.Context, strategyID, track string, st CityRotationState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[CityRotationSettingsKey(strategyID, track)] = st
	return nil
}

func indiaProfile() *searchprofile.SearchProfile {
	return &searchprofile.SearchProfile{
		IsLegacyDefault: false,
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
}

func TestCrossJobCityRotationAdvancesCursor(t *testing.T) {
	pool := IndiaCityRotationPool()
	store := newMemCityRotation()
	sid, track := "strat-edu", postintel.TrackCustomer

	r1 := DiscoveryResume{}
	st0, _ := store.LoadCityRotation(context.Background(), sid, track)
	ApplyCityRotationToResume(&r1, st0)
	got1 := rotateIndiaCities(pool, &r1, IndiaCityRotationMaxN())
	_ = store.SaveCityRotation(context.Background(), sid, track, CityRotationFromResume(r1))
	if strings.Join(got1, ",") != "Delhi,Bangalore,Mumbai,Pune" || r1.CityCursor != 4 {
		t.Fatalf("run1 got=%v cursor=%d", got1, r1.CityCursor)
	}

	r2 := DiscoveryResume{}
	st1, _ := store.LoadCityRotation(context.Background(), sid, track)
	ApplyCityRotationToResume(&r2, st1)
	got2 := rotateIndiaCities(pool, &r2, IndiaCityRotationMaxN())
	_ = store.SaveCityRotation(context.Background(), sid, track, CityRotationFromResume(r2))
	if strings.Join(got2, ",") != "Hyderabad,Chennai,Kolkata,Ahmedabad" || r2.CityCursor != 8 {
		t.Fatalf("run2 got=%v cursor=%d", got2, r2.CityCursor)
	}
}

func TestCityRotationFullCycleWraps(t *testing.T) {
	pool := []string{"A", "B", "C", "D"}
	resume := &DiscoveryResume{VisitedCities: []string{"A", "B", "C", "D"}, CityCursor: 0}
	got := rotateIndiaCities(pool, resume, 2)
	if len(got) != 2 || resume.CycleNumber != 1 {
		t.Fatalf("wrap got=%v cycle=%d", got, resume.CycleNumber)
	}
}

func TestSingleCityOverrideDoesNotAdvanceDurableCursor(t *testing.T) {
	store := newMemCityRotation()
	_ = store.SaveCityRotation(context.Background(), "strat-edu", postintel.TrackCustomer, CityRotationState{
		CityCursor: 4, VisitedCities: []string{"Delhi", "Bangalore", "Mumbai", "Pune"},
	})
	prof := indiaProfile()
	if IsPanIndiaCityRotation(prof, "Colleges in Mumbai") {
		t.Fatal("single-city must not pan-India rotate")
	}
	cities := indiaDiscoveryCities(prof, "Colleges in Mumbai")
	if len(cities) != 1 || !strings.EqualFold(cities[0], "Mumbai") {
		t.Fatalf("got %v", cities)
	}
	st, _ := store.LoadCityRotation(context.Background(), "strat-edu", postintel.TrackCustomer)
	if st.CityCursor != 4 {
		t.Fatalf("cursor moved to %d", st.CityCursor)
	}
}

func TestCityRotationKeysIsolatedByStrategyTrack(t *testing.T) {
	store := newMemCityRotation()
	_ = store.SaveCityRotation(context.Background(), "strat-A", postintel.TrackCustomer, CityRotationState{CityCursor: 4})
	_ = store.SaveCityRotation(context.Background(), "strat-B", postintel.TrackCustomer, CityRotationState{CityCursor: 12})
	_ = store.SaveCityRotation(context.Background(), "strat-A", postintel.TrackInvestor, CityRotationState{CityCursor: 8})
	a, _ := store.LoadCityRotation(context.Background(), "strat-A", postintel.TrackCustomer)
	b, _ := store.LoadCityRotation(context.Background(), "strat-B", postintel.TrackCustomer)
	c, _ := store.LoadCityRotation(context.Background(), "strat-A", postintel.TrackInvestor)
	if a.CityCursor != 4 || b.CityCursor != 12 || c.CityCursor != 8 {
		t.Fatalf("isolation failed %d %d %d", a.CityCursor, b.CityCursor, c.CityCursor)
	}
	if CityRotationSettingsKey("strat-A", "customer") == CityRotationSettingsKey("strat-B", "customer") {
		t.Fatal("keys collided")
	}
}

func TestIndiaCityPoolCoversMajorStates(t *testing.T) {
	pool := strings.ToLower(strings.Join(IndiaCityRotationPool(), ","))
	for _, want := range []string{"delhi", "kochi", "goa", "shimla", "imphal", "puducherry", "port blair"} {
		if !strings.Contains(pool, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if len(IndiaCityRotationPool()) < 32 {
		t.Fatalf("pool too small: %d", len(IndiaCityRotationPool()))
	}
}

func TestCityRotationCoverageTelemetryShape(t *testing.T) {
	cov := cityRotationCoverage([]string{"Hyderabad"}, CursorSnapshot{CityCursor: 4}, DiscoveryResume{CityCursor: 8, VisitedCities: make([]string, 8)}, 40)
	for _, k := range []string{"cities_selected", "city_cursor_before", "city_cursor_after", "visited_cities_count", "total_city_pool", "cycle_number"} {
		if _, ok := cov[k]; !ok {
			t.Fatalf("missing %q", k)
		}
	}
}
