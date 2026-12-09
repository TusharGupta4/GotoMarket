package leadscore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const maxScoreHistory = 10

// ScoreSnapshot is one immutable scoring observation (fast layer + audit payload).
type ScoreSnapshot struct {
	SnapshotID             string         `json:"snapshot_id"`
	Stage                  string         `json:"stage"` // discovery | enriched | manual
	Score                  int            `json:"score"`
	Dimensions             map[string]any `json:"dimensions,omitempty"`
	Confidence             float64        `json:"confidence,omitempty"`
	Completeness           float64        `json:"completeness,omitempty"`
	ProductID              string         `json:"product_id,omitempty"`
	ModuleID               string         `json:"module_id,omitempty"`
	TargetStrategyID       string         `json:"target_strategy_id,omitempty"`
	BusinessProfileVersion int            `json:"business_profile_version,omitempty"`
	TargetStrategyVersion  int            `json:"target_strategy_version,omitempty"`
	Timestamp              string         `json:"timestamp"`
	Reason                 string         `json:"reason,omitempty"`
}

// ApplyFitScores merges Phase 4 Product Fit / Thesis Alignment into a breakdown.
// Nil inputs leave dimensions unset (unknown).
func ApplyFitScores(bd *ScoreBreakdown, productFit, thesis, stage, geo *int) {
	if bd == nil {
		return
	}
	if productFit != nil {
		v := *productFit
		bd.ProductFit = &v
	}
	if thesis != nil {
		v := *thesis
		bd.ThesisAlignment = &v
	}
	if stage != nil {
		v := *stage
		bd.StageAlignment = &v
	}
	if geo != nil {
		v := *geo
		bd.GeographyAlignment = &v
	}
}

// StampDiscoveryScore records the immutable discovery_score once and seeds score_history.
func StampDiscoveryScore(existing string, bd ScoreBreakdown, leadID string, productID, moduleID string, bizVer, stratVer int, now time.Time) string {
	m := parseProvMap(existing)
	if _, exists := m["discovery_score"]; exists {
		// Immutable after first stamp.
		return ensureCurrentScore(existing, bd.Primary)
	}
	m["discovery_score"] = bd.Primary
	m["current_score"] = bd.Primary
	snap := makeSnapshot("discovery", bd, leadID, productID, moduleID, "", bizVer, stratVer, now, "collect_qualification")
	m["score_history"] = prependHistory(nil, snap)
	return marshalProv(m, existing)
}

// StampEnrichedScore writes enriched_score, updates current_score, appends history.
func StampEnrichedScore(existing string, bd ScoreBreakdown, leadID string, productID, moduleID string, bizVer, stratVer int, now time.Time, reason string) string {
	return StampEnrichedScoreWithStrategy(existing, bd, leadID, productID, moduleID, "", bizVer, stratVer, now, reason)
}

// StampEnrichedScoreWithStrategy writes enriched_score, updates current_score, and appends history
// including target_strategy_id pinning for exact FitCacheKey reconstruction.
func StampEnrichedScoreWithStrategy(existing string, bd ScoreBreakdown, leadID string, productID, moduleID, targetStrategyID string, bizVer, stratVer int, now time.Time, reason string) string {
	m := parseProvMap(existing)
	m["enriched_score"] = bd.Primary
	m["current_score"] = bd.Primary
	if _, ok := m["discovery_score"]; !ok {
		m["discovery_score"] = bd.Primary
	}
	if reason == "" {
		reason = "post_collect_intel"
	}
	snap := makeSnapshot("enriched", bd, leadID, productID, moduleID, targetStrategyID, bizVer, stratVer, now, reason)
	var hist []ScoreSnapshot
	if raw, ok := m["score_history"]; ok {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &hist)
	}
	m["score_history"] = prependHistory(hist, snap)
	return marshalProv(m, existing)
}

// ScoreHistoryFromProvenance extracts bounded score_history for audit transfer.
func ScoreHistoryFromProvenance(existing string) []ScoreSnapshot {
	m := parseProvMap(existing)
	raw, ok := m["score_history"]
	if !ok {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var hist []ScoreSnapshot
	_ = json.Unmarshal(b, &hist)
	return hist
}

func makeSnapshot(stage string, bd ScoreBreakdown, leadID, productID, moduleID, targetStrategyID string, bizVer, stratVer int, now time.Time, reason string) ScoreSnapshot {
	ts := now.UTC().Format(time.RFC3339Nano)
	dims := map[string]any{
		"primary_kind": bd.PrimaryKind,
	}
	if bd.ICPFit != nil {
		dims["icp_fit"] = *bd.ICPFit
	}
	if bd.BuyingIntent != nil {
		dims["buying_intent"] = *bd.BuyingIntent
	}
	if bd.InvestorFit != nil {
		dims["investor_fit"] = *bd.InvestorFit
	}
	if bd.ProductFit != nil {
		dims["product_fit"] = *bd.ProductFit
	}
	if bd.ThesisAlignment != nil {
		dims["thesis_alignment"] = *bd.ThesisAlignment
	}
	if bd.StageAlignment != nil {
		dims["stage_alignment"] = *bd.StageAlignment
	}
	if bd.GeographyAlignment != nil {
		dims["geography_alignment"] = *bd.GeographyAlignment
	}
	idSeed := fmt.Sprintf("%s|%s|%s|%d", leadID, stage, ts, bd.Primary)
	sum := sha256.Sum256([]byte(idSeed))
	return ScoreSnapshot{
		SnapshotID:             hex.EncodeToString(sum[:12]),
		Stage:                  stage,
		Score:                  bd.Primary,
		Dimensions:             dims,
		Confidence:             bd.Confidence,
		Completeness:           bd.Completeness,
		ProductID:              productID,
		ModuleID:               moduleID,
		TargetStrategyID:       targetStrategyID,
		BusinessProfileVersion: bizVer,
		TargetStrategyVersion:  stratVer,
		Timestamp:              ts,
		Reason:                 reason,
	}
}

func prependHistory(hist []ScoreSnapshot, snap ScoreSnapshot) []ScoreSnapshot {
	for _, h := range hist {
		if h.SnapshotID == snap.SnapshotID {
			return hist
		}
	}
	out := make([]ScoreSnapshot, 0, len(hist)+1)
	out = append(out, snap)
	out = append(out, hist...)
	if len(out) > maxScoreHistory {
		out = out[:maxScoreHistory]
	}
	return out
}

func parseProvMap(existing string) map[string]any {
	m := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		_ = json.Unmarshal([]byte(existing), &m)
	}
	return m
}

func marshalProv(m map[string]any, fallback string) string {
	b, err := json.Marshal(m)
	if err != nil {
		return fallback
	}
	return string(b)
}

func ensureCurrentScore(existing string, primary int) string {
	m := parseProvMap(existing)
	m["current_score"] = primary
	return marshalProv(m, existing)
}
