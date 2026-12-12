package collect

import (
	"context"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestIndiaDiscoveryCitiesExpandedPool(t *testing.T) {
	track := &searchprofile.SearchProfile{
		IsLegacyDefault: false,
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}},
	}
	cities := indiaDiscoveryCities(track, "universities in India")
	if len(cities) < 150 {
		t.Fatalf("expected 150+ pan-India pool, got %d", len(cities))
	}
	joined := strings.ToLower(strings.Join(cities, ","))
	for _, want := range []string{"chennai", "hyderabad", "jaipur", "coimbatore", "lucknow", "nashik", "tirupati"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in pool", want)
		}
	}
}

func TestPanIndiaPoolPreservesFirst47AndExpands(t *testing.T) {
	pool := IndiaCityRotationPool()
	baseLen := IndiaCityRotationBaseLen()
	if baseLen != 47 {
		t.Fatalf("base len=%d want 47", baseLen)
	}
	if len(pool) < 150 {
		t.Fatalf("expanded pool=%d want >=150", len(pool))
	}
	wantPrefix := []string{
		"Delhi", "Bangalore", "Mumbai", "Pune", "Hyderabad", "Chennai", "Kolkata", "Ahmedabad",
		"Jaipur", "Lucknow", "Chandigarh", "Indore",
	}
	for i, want := range wantPrefix {
		if pool[i] != want {
			t.Fatalf("prefix[%d]=%q want %q (cursor determinism broken)", i, pool[i], want)
		}
	}
	// Cursor=16 still lands on the same city as before expansion.
	if pool[16] != "Vadodara" {
		t.Fatalf("pool[16]=%q want Vadodara (legacy cursor stability)", pool[16])
	}
	if searchprofile.IndianStateCount() != 36 {
		t.Fatalf("expected 28 states + 8 UTs, got %d", searchprofile.IndianStateCount())
	}
}

func TestCityLevelOverrideDoesNotUseRotation(t *testing.T) {
	track := &searchprofile.SearchProfile{
		IsLegacyDefault: false,
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}, States: []string{"Maharashtra"}},
	}
	scope := resolveIndiaDiscovery(track, "universities in Mumbai")
	if scope.Level != indiaGeoCity {
		t.Fatalf("level=%q want city", scope.Level)
	}
	if scope.UsesRotation() {
		t.Fatal("city override must not advance state/India cursors")
	}
	if len(scope.Cities) != 1 || !strings.EqualFold(scope.Cities[0], "Mumbai") {
		t.Fatalf("cities=%v", scope.Cities)
	}
}

func TestStateLevelMaharashtraExpansionAndDurableCursor(t *testing.T) {
	track := &searchprofile.SearchProfile{
		IsLegacyDefault: false,
		Geography:       searchprofile.GeographyConfig{Countries: []string{"India"}, States: []string{"Maharashtra"}},
	}
	scope := resolveIndiaDiscovery(track, "universities in Maharashtra")
	if scope.Level != indiaGeoState || scope.ResearchState != "Maharashtra" {
		t.Fatalf("scope=%+v", scope)
	}
	joined := strings.ToLower(strings.Join(scope.Cities, ","))
	for _, want := range []string{"mumbai", "pune", "nagpur", "nashik", "thane"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Maharashtra cities missing %s: %v", want, scope.Cities)
		}
	}
	if !scope.UsesRotation() {
		t.Fatal("Maharashtra MajorCities should rotate")
	}

	store := newMemCityRotation()
	strategyID := "edu-mh"
	// Seed pan-India cursor separately — state rotation must not touch it.
	_ = store.SaveCityRotation(context.Background(), strategyID, postintel.TrackCustomer, "", CityRotationState{
		CityCursor: 16, VisitedCities: []string{"Delhi"},
	})

	resume := DiscoveryResume{}
	st0, _ := store.LoadCityRotation(context.Background(), strategyID, postintel.TrackCustomer, "Maharashtra")
	ApplyCityRotationToResume(&resume, st0)
	got := rotateIndiaCities(scope.Cities, &resume, IndiaCityRotationMaxN())
	if len(got) == 0 {
		t.Fatal("expected rotated Maharashtra cities")
	}
	_ = store.SaveCityRotation(context.Background(), strategyID, postintel.TrackCustomer, "Maharashtra", CityRotationFromResume(resume))

	indiaSt, _ := store.LoadCityRotation(context.Background(), strategyID, postintel.TrackCustomer, "")
	if indiaSt.CityCursor != 16 {
		t.Fatalf("pan-India cursor changed to %d (want 16)", indiaSt.CityCursor)
	}
	mhKey := CityRotationSettingsKey(strategyID, postintel.TrackCustomer, "Maharashtra")
	if !strings.Contains(mhKey, ":maharashtra") {
		t.Fatalf("state key=%q", mhKey)
	}
	mhSt, _ := store.LoadCityRotation(context.Background(), strategyID, postintel.TrackCustomer, "Maharashtra")
	if mhSt.CityCursor == 0 && len(mhSt.VisitedCities) == 0 {
		t.Fatalf("state cursor not saved: %+v", mhSt)
	}
}

func TestResearchCityStampedSeparateFromLeadCity(t *testing.T) {
	l := &Lead{Company: "LPU", City: "Phagwara"}
	stampResearchGeo(l, "Chandigarh", "Chandigarh")
	if l.City != "Phagwara" {
		t.Fatalf("Lead.City mutated to %q", l.City)
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if prov["research_city"] != "Chandigarh" || prov["research_state"] != "Chandigarh" {
		t.Fatalf("provenance=%v", prov)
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
