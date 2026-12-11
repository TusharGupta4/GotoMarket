package collect

import (
	"encoding/json"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/postintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

// Discovery tiers (blueprint Phase 2): Tier 1 = 100 candidates, Tier 2 = 500.
const (
	DiscoveryTier1       = 1
	DiscoveryTier2       = 2
	DiscoveryTier1Target = 100
	DiscoveryTier2Target = 500
)

// Tier2AutonomousEnabled gates Tier 2 (500) autonomous scaling until PO-reviewed
// baseline thresholds pass (V4.1 §9). Exploratory can still request Tier 2 when
// an explicit target_count is supplied, but autonomous discovery is capped at Tier 1.
const Tier2AutonomousEnabled = false

// Source-tier provenance labels stamped onto every candidate.
const (
	SourceTierWeb       = "web"
	SourceTierMaps      = "maps"
	SourceTierRegistry  = "registry"
	SourceTierSeed      = "seed"
	SourceTierImport    = "import"
	SourceTierEDGAR     = "edgar"
	SourceTierPortfolio = "portfolio"
	SourceTierDirectory = "directory"
	SourceTierLinkedIn  = "linkedin"
	SourceTierJobs      = "job_boards"
	SourceTierReviews   = "review_sites"
)

// DiscoveryPlan is persisted under collection_jobs.intent_details["discovery"].
type DiscoveryPlan struct {
	Tier        int             `json:"tier"`
	TargetCount int             `json:"target_count"`
	Resume      DiscoveryResume `json:"resume"`
}

// DiscoveryResume tracks durable pagination/batch progress for job resume.
type DiscoveryResume struct {
	// StrategyPages maps strategy name → last completed SERP page (0-based next page to fetch).
	StrategyPages map[string]int `json:"strategy_pages,omitempty"`
	// EmittedKeys are identity keys already produced (company|website lowercase) for 0-dup resume.
	EmittedKeys []string `json:"emitted_keys,omitempty"`
	// StoredCount is how many leads have been upserted so far.
	StoredCount int `json:"stored_count,omitempty"`
	// CompletedStrategies lists strategies finished for this target budget.
	CompletedStrategies []string `json:"completed_strategies,omitempty"`
	// CityCursor is the next index into the India discovery city rotation (P1.1).
	CityCursor int `json:"city_cursor,omitempty"`
	// VisitedCities records cities already queried across resumed / consecutive runs.
	VisitedCities []string `json:"visited_cities,omitempty"`
	// CycleNumber increments each time the India city pool wraps after a full visit set.
	CycleNumber int `json:"cycle_number,omitempty"`
}

// ResolveDiscoveryTarget maps tier / explicit target_count to a hard stop budget.
// Unknown/zero tier defaults to Tier 1 (100). Explicit target_count wins when > 0.
func ResolveDiscoveryTarget(tier, targetCount int) (resolvedTier, resolvedTarget int) {
	if targetCount > 0 {
		resolvedTarget = targetCount
		switch {
		case targetCount <= DiscoveryTier1Target:
			resolvedTier = DiscoveryTier1
		default:
			resolvedTier = DiscoveryTier2
		}
		return resolvedTier, resolvedTarget
	}
	switch tier {
	case DiscoveryTier2:
		return DiscoveryTier2, DiscoveryTier2Target
	default:
		return DiscoveryTier1, DiscoveryTier1Target
	}
}

// ResolveAutonomousDiscoveryTarget applies the Tier 2 autonomous gate.
// When Tier2AutonomousEnabled is false, Tier 2 / budgets above Tier 1 collapse to Tier 1.
func ResolveAutonomousDiscoveryTarget(tier, targetCount int) (resolvedTier, resolvedTarget int) {
	resolvedTier, resolvedTarget = ResolveDiscoveryTarget(tier, targetCount)
	if Tier2AutonomousEnabled {
		return resolvedTier, resolvedTarget
	}
	if resolvedTier >= DiscoveryTier2 || resolvedTarget > DiscoveryTier1Target {
		return DiscoveryTier1, DiscoveryTier1Target
	}
	return resolvedTier, resolvedTarget
}

// ParseDiscoveryPlan extracts discovery plan from intent_details JSON (best-effort).
func ParseDiscoveryPlan(intentDetails string) DiscoveryPlan {
	plan := DiscoveryPlan{Tier: DiscoveryTier1, TargetCount: DiscoveryTier1Target}
	if strings.TrimSpace(intentDetails) == "" {
		return plan
	}
	var root map[string]any
	if json.Unmarshal([]byte(intentDetails), &root) != nil {
		return plan
	}
	raw, ok := root["discovery"]
	if !ok || raw == nil {
		// Also accept top-level discovery_tier / target_count for API convenience.
		tier := asInt(root["discovery_tier"])
		target := asInt(root["target_count"])
		plan.Tier, plan.TargetCount = ResolveDiscoveryTarget(tier, target)
		return plan
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return plan
	}
	var d DiscoveryPlan
	if json.Unmarshal(b, &d) != nil {
		return plan
	}
	d.Tier, d.TargetCount = ResolveDiscoveryTarget(d.Tier, d.TargetCount)
	if d.Resume.StrategyPages == nil {
		d.Resume.StrategyPages = map[string]int{}
	}
	return d
}

// MergeCollectionTrackIntoDetails stamps the explicit post-collect track so
// investor jobs never fall back to market_search → customer.
func MergeCollectionTrackIntoDetails(intentDetails, track string, p *searchprofile.SearchProfile) string {
	var root map[string]any
	if strings.TrimSpace(intentDetails) == "" || json.Unmarshal([]byte(intentDetails), &root) != nil || root == nil {
		root = map[string]any{}
	}
	track = postintel.NormalizeTrack(track)
	root["collection_track"] = track
	root["track"] = track
	if p != nil && !p.IsLegacyDefault {
		if role := searchprofile.EffectiveTargetRole(p); role != "" {
			root["target_type"] = role
			root["target_role"] = role
		}
		if obj := strings.TrimSpace(p.Objective); obj != "" {
			root["objective"] = obj
		}
	}
	b, err := json.Marshal(root)
	if err != nil {
		return intentDetails
	}
	return string(b)
}

// MergeDiscoveryIntoDetails writes/updates the discovery object inside intent_details JSON.
func MergeDiscoveryIntoDetails(intentDetails string, plan DiscoveryPlan) string {
	var root map[string]any
	if strings.TrimSpace(intentDetails) == "" || json.Unmarshal([]byte(intentDetails), &root) != nil || root == nil {
		root = map[string]any{}
	}
	plan.Tier, plan.TargetCount = ResolveDiscoveryTarget(plan.Tier, plan.TargetCount)
	if plan.Resume.StrategyPages == nil {
		plan.Resume.StrategyPages = map[string]int{}
	}
	root["discovery"] = plan
	root["discovery_tier"] = plan.Tier
	root["target_count"] = plan.TargetCount
	b, err := json.Marshal(root)
	if err != nil {
		return intentDetails
	}
	return string(b)
}

// MergeDiscoveryContextPins writes V4.1 immutable discovery context pins into intent_details.
func MergeDiscoveryContextPins(intentDetails string, pins map[string]any) string {
	if len(pins) == 0 {
		return intentDetails
	}
	var root map[string]any
	if strings.TrimSpace(intentDetails) == "" || json.Unmarshal([]byte(intentDetails), &root) != nil || root == nil {
		root = map[string]any{}
	}
	for k, v := range pins {
		if v == nil {
			continue
		}
		root[k] = v
	}
	b, err := json.Marshal(root)
	if err != nil {
		return intentDetails
	}
	return string(b)
}

func asInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	case string:
		var n int
		if json.Unmarshal([]byte(t), &n) != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}

// LeadIdentityKey builds a stable resume/dedup key for a candidate.
func LeadIdentityKey(l *Lead) string {
	if l == nil {
		return ""
	}
	company := strings.ToLower(strings.TrimSpace(l.Company))
	website := strings.ToLower(strings.TrimSpace(l.Website))
	if company == "" && website == "" {
		return ""
	}
	return company + "|" + website
}

// StampSourceTier sets source_tier in field_provenance without wiping existing keys.
func StampSourceTier(l *Lead, tier string) {
	if l == nil || tier == "" {
		return
	}
	setLeadFieldProvenance(l, map[string]any{"source_tier": tier})
}
