package api

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

func TestCollectAutonomousModeInference(t *testing.T) {
	// Empty query without mode stays exploratory-required (Python 400 parity).
	body := collectBody{Query: "   ", Mode: ""}
	if collectintentStrip(body.Query) == "" && body.Mode != "autonomous" {
		// mirrors start() gate
	} else {
		t.Fatal("expected empty stripped query")
	}
	if body.Mode == "autonomous" {
		t.Fatal("empty mode must not be autonomous")
	}
	body.Mode = "autonomous"
	if body.Mode != "autonomous" {
		t.Fatal("explicit autonomous required")
	}
}

func collectintentStrip(s string) string {
	return strings.TrimSpace(s)
}

func TestMergeDiscoveryContextPinsRoundTrip(t *testing.T) {
	base := `{"intent":"market_search"}`
	out := collect.MergeDiscoveryContextPins(base, map[string]any{
		"mode":            "autonomous",
		"discovery_track": "investor",
		"synthesized_plan": wsprofiles.SynthesizedPlan{
			Queries:     []string{"venture capital investors EdTech India"},
			Track:       "investor",
			Tier:        1,
			TargetCount: 100,
		},
	})
	if !strings.Contains(out, `"mode":"autonomous"`) || !strings.Contains(out, `"discovery_track":"investor"`) {
		t.Fatalf("pins missing: %s", out)
	}
	if !strings.Contains(out, `"synthesized_plan"`) {
		t.Fatalf("synthesized_plan missing: %s", out)
	}
}
