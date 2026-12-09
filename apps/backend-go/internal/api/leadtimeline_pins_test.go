package api

import (
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadscore"
)

func TestFitPinsRoundTripMatchesPostintelCacheKey(t *testing.T) {
	now := time.Date(2026, 12, 6, 16, 0, 0, 0, time.UTC)
	pins := companyintel.FitPins{
		BusinessProfileVersion: 4,
		ProductID:              "prod-ems",
		ModuleID:               "mod-qbms",
		TargetStrategyID:       "strat-india-univ",
		TargetStrategyVersion:  7,
	}
	wantKey, ok := companyintel.FitCacheKey(companyintel.ProductFitCacheField, "https://nirmauni.ac.in", "Nirma University", pins)
	if !ok {
		t.Fatal("expected valid FitCacheKey")
	}

	bd := leadscore.ScoreBreakdown{Primary: 65, PrimaryKind: "icp_fit"}
	prov := leadscore.StampEnrichedScoreWithStrategy(
		"", bd, "579",
		pins.ProductID, pins.ModuleID, pins.TargetStrategyID,
		pins.BusinessProfileVersion, pins.TargetStrategyVersion,
		now, "product_fit:verified",
	)
	gotPins := fitPinsFromLeadProvenance(prov)
	gotKey, ok := companyintel.FitCacheKey(companyintel.ProductFitCacheField, "https://nirmauni.ac.in", "Nirma University", gotPins)
	if !ok {
		t.Fatal("expected valid reconstructed FitCacheKey")
	}
	if gotKey != wantKey {
		t.Fatalf("timeline FitCacheKey mismatch: got %q want %q (pins=%+v)", gotKey, wantKey, gotPins)
	}
}
