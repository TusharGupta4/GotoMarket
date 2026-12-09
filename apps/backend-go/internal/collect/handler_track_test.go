package collect

import (
	"encoding/json"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Regression: investor collect jobs must enqueue post_collect_intel with track=investor,
// never falling back to market_search → customer (V4.1 Phase 3 / handler.go).
func TestResolvePostCollectTrackInvestorRegression(t *testing.T) {
	investorProfile := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
		IsLegacyDefault:  false,
		DiscoveryMode:    "autonomous",
	}
	details := MergeCollectionTrackIntoDetails(
		`{"intent":"market_search","mode":"autonomous","discovery_track":"investor"}`,
		postintel.TrackInvestor,
		investorProfile,
	)
	got := resolvePostCollectTrack(investorProfile, details)
	if got != postintel.TrackInvestor {
		t.Fatalf("resolvePostCollectTrack=%q want investor (market_search must not win)", got)
	}
	if postintel.NormalizeTrack("market_search") == postintel.TrackInvestor {
		t.Fatal("NormalizeTrack(market_search) must not become investor")
	}

	// Explicit intent_details stamp wins even if profile is customer-ish.
	stamped := `{"intent":"market_search","collection_track":"investor","discovery_track":"investor"}`
	if resolvePostCollectTrack(&searchprofile.SearchProfile{Objective: searchprofile.ObjectiveCustomers}, stamped) != postintel.TrackInvestor {
		t.Fatal("stamped collection_track must win over customer profile")
	}

	var root map[string]any
	if err := json.Unmarshal([]byte(details), &root); err != nil {
		t.Fatal(err)
	}
	if root["collection_track"] != "investor" || root["track"] != "investor" {
		t.Fatalf("details missing investor stamps: %v", root)
	}
}

func TestResolveAutonomousDiscoveryTargetGatesTier2(t *testing.T) {
	tier, n := ResolveAutonomousDiscoveryTarget(DiscoveryTier2, 0)
	if Tier2AutonomousEnabled {
		if tier != DiscoveryTier2 || n != DiscoveryTier2Target {
			t.Fatalf("enabled gate: got %d/%d", tier, n)
		}
		return
	}
	if tier != DiscoveryTier1 || n != DiscoveryTier1Target {
		t.Fatalf("Tier2 autonomous must collapse to tier1 while gated: got %d/%d", tier, n)
	}
	tier, n = ResolveAutonomousDiscoveryTarget(1, 500)
	if tier != DiscoveryTier1 || n != DiscoveryTier1Target {
		t.Fatalf("explicit 500 must collapse while gated: got %d/%d", tier, n)
	}
}
