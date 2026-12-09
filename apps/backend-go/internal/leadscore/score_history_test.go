package leadscore

import (
	"encoding/json"
	"testing"
	"time"
)

func TestStampDiscoveryScoreImmutable(t *testing.T) {
	bd := ScoreBreakdown{Primary: 55, PrimaryKind: "icp_fit", Confidence: 0.6, Completeness: 0.5}
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	raw := StampDiscoveryScore(`{"website_verified":true}`, bd, "42", "p1", "m1", 3, 1, now)
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["discovery_score"] != float64(55) {
		t.Fatalf("discovery_score=%v", m["discovery_score"])
	}
	bd2 := bd
	bd2.Primary = 90
	raw2 := StampDiscoveryScore(raw, bd2, "42", "p1", "m1", 3, 1, now.Add(time.Hour))
	_ = json.Unmarshal([]byte(raw2), &m)
	if m["discovery_score"] != float64(55) {
		t.Fatalf("discovery_score must be immutable, got %v", m["discovery_score"])
	}
}

func TestStampEnrichedScoreAppendsHistory(t *testing.T) {
	bd := ScoreBreakdown{Primary: 40, PrimaryKind: "icp_fit", Confidence: 0.4, Completeness: 0.4}
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	raw := StampDiscoveryScore(`{}`, bd, "7", "p1", "qbms", 2, 1, now)
	fit := 68
	ApplyFitScores(&bd, &fit, nil, nil, nil)
	bd.Primary = 62
	raw = StampScoreBreakdown(raw, bd)
	raw = StampEnrichedScore(raw, bd, "7", "p1", "qbms", 2, 1, now.Add(time.Minute), "post_collect_intel")
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["enriched_score"] != float64(62) {
		t.Fatalf("enriched_score=%v", m["enriched_score"])
	}
	if m["current_score"] != float64(62) {
		t.Fatalf("current_score=%v", m["current_score"])
	}
	hist := ScoreHistoryFromProvenance(raw)
	if len(hist) < 2 {
		t.Fatalf("expected discovery+enriched history, got %d", len(hist))
	}
	if hist[0].Stage != "enriched" {
		t.Fatalf("newest stage=%s", hist[0].Stage)
	}
	if hist[0].Dimensions["product_fit"] != float64(68) && hist[0].Dimensions["product_fit"] != 68 {
		// JSON numbers decode as float64
		if v, ok := hist[0].Dimensions["product_fit"].(float64); !ok || int(v) != 68 {
			t.Fatalf("product_fit missing in snapshot dims: %+v", hist[0].Dimensions)
		}
	}
}
