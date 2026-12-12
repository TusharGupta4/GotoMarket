package collect

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// memCityRotation is an in-memory CityRotationStore + minimal Ledger for job tests.
type memCityRotation struct {
	mu   sync.Mutex
	data map[string]CityRotationState
}

func newMemCityRotation() *memCityRotation {
	return &memCityRotation{data: map[string]CityRotationState{}}
}

func (m *memCityRotation) LoadCityRotation(_ context.Context, strategyID, track, stateScope string) (CityRotationState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[CityRotationSettingsKey(strategyID, track, stateScope)], nil
}

func (m *memCityRotation) SaveCityRotation(_ context.Context, strategyID, track, stateScope string, st CityRotationState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[CityRotationSettingsKey(strategyID, track, stateScope)] = st
	return nil
}

func (m *memCityRotation) MarkRunning(context.Context, string) error             { return nil }
func (m *memCityRotation) MarkFailed(context.Context, string, string) error      { return nil }
func (m *memCityRotation) CreateStage(context.Context, string, string) (int64, error) {
	return 0, nil
}
func (m *memCityRotation) CompleteStage(context.Context, int64, StageResult) error { return nil }
func (m *memCityRotation) CompleteJob(context.Context, string, int) error          { return nil }
func (m *memCityRotation) FailJob(context.Context, string, string) error           { return nil }
func (m *memCityRotation) Status(context.Context, string) (string, error)          { return "running", nil }

func indiaProfile() *searchprofile.SearchProfile {
	return &searchprofile.SearchProfile{
		IsLegacyDefault: false,
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
}

func TestCrossJobCityRotationAdvancesCursor(t *testing.T) {
	pool := IndiaCityRotationPool()
	store := newMemCityRotation()
	strategyID := "strat-edu"
	track := postintel.TrackCustomer

	resume1 := DiscoveryResume{}
	st0, _ := store.LoadCityRotation(context.Background(), strategyID, track, "")
	ApplyCityRotationToResume(&resume1, st0)
	before1 := resume1.CityCursor
	got1 := rotateIndiaCities(pool, &resume1, IndiaCityRotationMaxN())
	_ = store.SaveCityRotation(context.Background(), strategyID, track, "", CityRotationFromResume(resume1))

	want1 := []string{"Delhi", "Bangalore", "Mumbai", "Pune"}
	if strings.Join(got1, ",") != strings.Join(want1, ",") {
		t.Fatalf("run1 cities=%v want %v", got1, want1)
	}
	if before1 != 0 || resume1.CityCursor != 4 {
		t.Fatalf("run1 cursor %d→%d want 0→4", before1, resume1.CityCursor)
	}

	resume2 := DiscoveryResume{}
	st1, _ := store.LoadCityRotation(context.Background(), strategyID, track, "")
	ApplyCityRotationToResume(&resume2, st1)
	before2 := resume2.CityCursor
	got2 := rotateIndiaCities(pool, &resume2, IndiaCityRotationMaxN())
	_ = store.SaveCityRotation(context.Background(), strategyID, track, "", CityRotationFromResume(resume2))

	want2 := []string{"Hyderabad", "Chennai", "Kolkata", "Ahmedabad"}
	if strings.Join(got2, ",") != strings.Join(want2, ",") {
		t.Fatalf("run2 cities=%v want %v", got2, want2)
	}
	if before2 != 4 || resume2.CityCursor != 8 {
		t.Fatalf("run2 cursor %d→%d want 4→8", before2, resume2.CityCursor)
	}
}

func TestCityRotationFullCycleWraps(t *testing.T) {
	pool := []string{"A", "B", "C", "D"}
	resume := &DiscoveryResume{VisitedCities: []string{"A", "B", "C", "D"}, CityCursor: 0, CycleNumber: 0}
	got := rotateIndiaCities(pool, resume, 2)
	if len(got) != 2 {
		t.Fatalf("expected wrap window, got %v", got)
	}
	if resume.CycleNumber != 1 {
		t.Fatalf("cycle_number=%d want 1 after full visit reset", resume.CycleNumber)
	}

	store := newMemCityRotation()
	_ = store.SaveCityRotation(context.Background(), "s", postintel.TrackCustomer, "", CityRotationFromResume(*resume))
	for i := 0; i < 10; i++ {
		st, _ := store.LoadCityRotation(context.Background(), "s", postintel.TrackCustomer, "")
		r := DiscoveryResume{}
		ApplyCityRotationToResume(&r, st)
		_ = rotateIndiaCities(pool, &r, 2)
		_ = store.SaveCityRotation(context.Background(), "s", postintel.TrackCustomer, "", CityRotationFromResume(r))
	}
	final, _ := store.LoadCityRotation(context.Background(), "s", postintel.TrackCustomer, "")
	if final.CycleNumber < 1 {
		t.Fatalf("expected cycle wrap progress, got %+v", final)
	}
}

func TestSingleCityOverrideDoesNotAdvanceDurableCursor(t *testing.T) {
	store := newMemCityRotation()
	strategyID := "strat-edu"
	track := postintel.TrackCustomer
	seed := CityRotationState{CityCursor: 4, VisitedCities: []string{"Delhi", "Bangalore", "Mumbai", "Pune"}}
	_ = store.SaveCityRotation(context.Background(), strategyID, track, "", seed)

	prof := indiaProfile()
	query := "Colleges in Mumbai"
	if IsPanIndiaCityRotation(prof, query) {
		t.Fatal("Mumbai-scoped query must not use pan-India rotation")
	}
	cities := indiaDiscoveryCities(prof, query)
	if len(cities) != 1 || !strings.EqualFold(cities[0], "Mumbai") {
		t.Fatalf("expected single Mumbai city, got %v", cities)
	}
	st, _ := store.LoadCityRotation(context.Background(), strategyID, track, "")
	if st.CityCursor != 4 || len(st.VisitedCities) != 4 {
		t.Fatalf("durable cursor corrupted without save: %+v", st)
	}
	// Also must not touch a state-scoped cursor.
	_ = store.SaveCityRotation(context.Background(), strategyID, track, "Maharashtra", CityRotationState{CityCursor: 2})
	stMH, _ := store.LoadCityRotation(context.Background(), strategyID, track, "Maharashtra")
	if stMH.CityCursor != 2 {
		t.Fatalf("state cursor corrupted: %+v", stMH)
	}
}

func TestCityRotationKeysIsolatedByStrategyTrack(t *testing.T) {
	store := newMemCityRotation()
	_ = store.SaveCityRotation(context.Background(), "strat-A", postintel.TrackCustomer, "", CityRotationState{CityCursor: 4})
	_ = store.SaveCityRotation(context.Background(), "strat-B", postintel.TrackCustomer, "", CityRotationState{CityCursor: 12})
	_ = store.SaveCityRotation(context.Background(), "strat-A", postintel.TrackInvestor, "", CityRotationState{CityCursor: 8})

	aCust, _ := store.LoadCityRotation(context.Background(), "strat-A", postintel.TrackCustomer, "")
	bCust, _ := store.LoadCityRotation(context.Background(), "strat-B", postintel.TrackCustomer, "")
	aInv, _ := store.LoadCityRotation(context.Background(), "strat-A", postintel.TrackInvestor, "")
	if aCust.CityCursor != 4 || bCust.CityCursor != 12 || aInv.CityCursor != 8 {
		t.Fatalf("isolation failed: A/cust=%d B/cust=%d A/inv=%d", aCust.CityCursor, bCust.CityCursor, aInv.CityCursor)
	}
	k1 := CityRotationSettingsKey("strat-A", postintel.TrackCustomer)
	k2 := CityRotationSettingsKey("strat-B", postintel.TrackCustomer)
	k3 := CityRotationSettingsKey("strat-A", postintel.TrackInvestor)
	if k1 == k2 || k1 == k3 || k2 == k3 {
		t.Fatalf("keys collided: %q %q %q", k1, k2, k3)
	}
	if !strings.HasPrefix(k1, cityRotationSettingsPrefix) {
		t.Fatalf("unexpected key prefix %q", k1)
	}
}

func TestJobLoadSaveCityRotationViaStore(t *testing.T) {
	store := newMemCityRotation()
	_ = store.SaveCityRotation(context.Background(), "edu-1", postintel.TrackCustomer, "", CityRotationState{
		CityCursor: 4, VisitedCities: []string{"Delhi", "Bangalore", "Mumbai", "Pune"},
	})

	j := &job{
		ledger:        store,
		profile:       indiaProfile(),
		intentDetails: `{"target_strategy_id":"edu-1","collection_track":"customer"}`,
		plan:          DiscoveryPlan{Resume: DiscoveryResume{}},
	}
	j.loadIndiaCityRotation(context.Background(), "")
	if j.plan.Resume.CityCursor != 4 {
		t.Fatalf("load cursor=%d want 4", j.plan.Resume.CityCursor)
	}
	got := rotateIndiaCities(IndiaCityRotationPool(), &j.plan.Resume, IndiaCityRotationMaxN())
	want := []string{"Hyderabad", "Chennai", "Kolkata", "Ahmedabad"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
	j.saveIndiaCityRotation(context.Background(), "")
	st, _ := store.LoadCityRotation(context.Background(), "edu-1", postintel.TrackCustomer, "")
	if st.CityCursor != 8 {
		t.Fatalf("saved cursor=%d want 8", st.CityCursor)
	}
}

func TestIndiaCityPoolCoversMajorStates(t *testing.T) {
	pool := strings.ToLower(strings.Join(IndiaCityRotationPool(), ","))
	for _, want := range []string{
		"delhi", "mumbai", "bangalore", "chennai", "kolkata", "hyderabad",
		"jaipur", "lucknow", "patna", "bhubaneswar", "guwahati", "ranchi",
		"kochi", "goa", "shimla", "imphal", "puducherry", "port blair",
	} {
		if !strings.Contains(pool, want) {
			t.Fatalf("pool missing %q coverage", want)
		}
	}
	if len(IndiaCityRotationPool()) < 32 {
		t.Fatalf("pool shrank below prior 32 cities: %d", len(IndiaCityRotationPool()))
	}
}

func TestCityRotationCoverageTelemetryShape(t *testing.T) {
	resume := DiscoveryResume{CityCursor: 8, VisitedCities: make([]string, 8), CycleNumber: 0}
	before := CursorSnapshot{CityCursor: 4}
	cov := cityRotationCoverage([]string{"Hyderabad", "Chennai", "Kolkata", "Ahmedabad"}, before, resume, 40)
	for _, key := range []string{"cities_selected", "city_cursor_before", "city_cursor_after", "visited_cities_count", "total_city_pool", "cycle_number"} {
		if _, ok := cov[key]; !ok {
			t.Fatalf("missing telemetry key %q", key)
		}
	}
	if cov["city_cursor_before"] != 4 || cov["city_cursor_after"] != 8 {
		t.Fatalf("cursor telemetry %+v", cov)
	}
}
