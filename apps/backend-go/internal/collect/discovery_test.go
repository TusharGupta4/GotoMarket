package collect

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResolveDiscoveryTarget(t *testing.T) {
	tier, n := ResolveDiscoveryTarget(0, 0)
	if tier != DiscoveryTier1 || n != DiscoveryTier1Target {
		t.Fatalf("default: tier=%d n=%d", tier, n)
	}
	tier, n = ResolveDiscoveryTarget(DiscoveryTier2, 0)
	if tier != DiscoveryTier2 || n != DiscoveryTier2Target {
		t.Fatalf("tier2: tier=%d n=%d", tier, n)
	}
	tier, n = ResolveDiscoveryTarget(1, 250)
	if tier != DiscoveryTier2 || n != 250 {
		t.Fatalf("explicit target: tier=%d n=%d", tier, n)
	}
	tier, n = ResolveAutonomousDiscoveryTarget(DiscoveryTier2, 0)
	if !Tier2AutonomousEnabled && (tier != DiscoveryTier1 || n != DiscoveryTier1Target) {
		t.Fatalf("autonomous tier2 gate: tier=%d n=%d", tier, n)
	}
}

func TestParseAndMergeDiscoveryPlan(t *testing.T) {
	base := `{"intent":"market_search","query":"vc india"}`
	plan := ParseDiscoveryPlan(base)
	if plan.TargetCount != DiscoveryTier1Target {
		t.Fatalf("expected default target, got %d", plan.TargetCount)
	}
	plan.Tier = DiscoveryTier2
	plan.TargetCount = DiscoveryTier2Target
	plan.Resume.EmittedKeys = []string{"acme|https://acme.ai"}
	merged := MergeDiscoveryIntoDetails(base, plan)
	got := ParseDiscoveryPlan(merged)
	if got.Tier != DiscoveryTier2 || got.TargetCount != DiscoveryTier2Target {
		t.Fatalf("merged plan: %+v", got)
	}
	if len(got.Resume.EmittedKeys) != 1 {
		t.Fatalf("emitted keys lost: %+v", got.Resume)
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(merged), &root); err != nil {
		t.Fatal(err)
	}
	if root["intent"] != "market_search" {
		t.Fatalf("intent lost: %v", root["intent"])
	}
}

func TestResumeDedupZeroRegression(t *testing.T) {
	seen := map[string]struct{}{"acme ai|https://acme.ai": {}}
	l := NewLead(Lead{Company: "Acme AI", Website: "https://acme.ai", Source: "web"})
	key := LeadIdentityKey(l)
	if _, ok := seen[key]; !ok {
		t.Fatalf("expected identity key collision for resume dedup, key=%q", key)
	}
	StampSourceTier(l, SourceTierWeb)
	if !strings.Contains(l.FieldProvenance, "source_tier") {
		t.Fatalf("provenance missing source_tier: %s", l.FieldProvenance)
	}
}
