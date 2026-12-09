package postintel

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestNormalizeTrack(t *testing.T) {
	if NormalizeTrack("investor") != TrackInvestor {
		t.Fatal("investor")
	}
	if NormalizeTrack("INVESTORS") != TrackInvestor {
		t.Fatal("investors")
	}
	if NormalizeTrack("market_search") != TrackCustomer {
		t.Fatal("market_search must stay customer")
	}
	if NormalizeTrack("find_investors") != TrackCustomer {
		t.Fatal("generic intent string must not become investor")
	}
}

func TestTrackFromProfile(t *testing.T) {
	inv := &searchprofile.SearchProfile{
		Objective:        searchprofile.ObjectiveInvestors,
		TargetEntityKind: searchprofile.EntityInvestor,
		ICPCriteria:      searchprofile.ICPCriteria{EntityMode: searchprofile.EntityInvestor},
	}
	if TrackFromProfile(inv) != TrackInvestor {
		t.Fatal("expected investor track from profile")
	}
	cust := &searchprofile.SearchProfile{Objective: searchprofile.ObjectiveCustomers}
	if TrackFromProfile(cust) != TrackCustomer {
		t.Fatal("expected customer")
	}
	if TrackFromProfile(nil) != TrackCustomer {
		t.Fatal("nil profile → customer")
	}
	// market_search-style legacy default must not become investor
	legacy := &searchprofile.SearchProfile{IsLegacyDefault: true, Objective: "find_investors"}
	if TrackFromProfile(legacy) != TrackCustomer {
		t.Fatal("legacy default must not infer investor")
	}
}

func TestTrackFromIntentDetails(t *testing.T) {
	if TrackFromIntentDetails(`{"collection_track":"investor","intent":"market_search"}`) != TrackInvestor {
		t.Fatal("stamped collection_track must win over market_search")
	}
	if TrackFromIntentDetails(`{"intent":"market_search"}`) != "" {
		t.Fatal("bare market_search must not imply a track")
	}
	if TrackFromIntentDetails(`{"target_type":"investor"}`) != TrackInvestor {
		t.Fatal("target_type investor")
	}
	if TrackFromIntentDetails(`{"collection_track":"customer"}`) != TrackCustomer {
		t.Fatal("explicit customer")
	}
}

func TestDetectTrackRemoved(t *testing.T) {
	// Regression: EnqueueAfterCollect must take an explicit track argument.
	// market_search must never map to investor via intent sniffing.
	if NormalizeTrack("market_search") == TrackInvestor {
		t.Fatal("regression: market_search became investor")
	}
}
