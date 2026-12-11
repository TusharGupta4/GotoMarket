package signalscan

import (
	"strings"
	"testing"
	"time"
)

func TestClassifyOpportunityERPRfpVeryHigh(t *testing.T) {
	hits := ClassifyOpportunityText(
		"University invites Expression of Interest (EOI) for implementation of University ERP system across campuses.",
		"https://uni.ac.in/notices/eoi-erp",
		time.Unix(0, 0).UTC(),
	)
	if len(hits) == 0 {
		t.Fatal("expected hits")
	}
	found := false
	for _, h := range hits {
		if h.SignalType == OppExplicitERPRFPEOI {
			found = true
			if h.Strength != StrengthVeryHigh || h.Weight != 10 {
				t.Fatalf("strength/weight %+v", h)
			}
			if h.SourceURL == "" || h.EvidenceExcerpt == "" {
				t.Fatalf("missing attribution %+v", h)
			}
		}
	}
	if !found {
		t.Fatalf("missing explicit_erp_rfp_eoi in %+v", hits)
	}
}

func TestClassifyOpportunityAutonomousNotBuyingIntent(t *testing.T) {
	hits := ClassifyOpportunityText(
		"UGC has granted autonomous status to the college effective AY 2024-25.",
		"https://uni.ac.in/news/autonomous",
		time.Unix(0, 0).UTC(),
	)
	var hit *OpportunityHit
	for i := range hits {
		if hits[i].SignalType == OppNewlyAutonomousStatus {
			hit = &hits[i]
		}
	}
	if hit == nil {
		t.Fatal("expected newly_autonomous_status")
	}
	if hit.Strength != StrengthMediumHigh {
		t.Fatalf("strength=%s", hit.Strength)
	}
	if !strings.Contains(strings.ToLower(hit.Summary), "not confirmed buying intent") {
		t.Fatalf("must clarify not buying intent: %s", hit.Summary)
	}
}

func TestClassifyOpportunityDigitalEvalAndHiring(t *testing.T) {
	text := `Notice: Digitization of answer scripts — digital evaluation / on-screen marking software required.
Careers: Hiring ERP Coordinator for campus IT ERP rollout.`
	hits := ClassifyOpportunityText(text, "https://uni.ac.in/notices", time.Unix(0, 0).UTC())
	types := map[string]string{}
	for _, h := range hits {
		types[h.SignalType] = h.Strength
	}
	if types[OppDigitalEvalRequirement] != StrengthVeryHigh {
		t.Fatalf("digital eval: %v", types)
	}
	if types[OppERPExamHiring] != StrengthMedium {
		t.Fatalf("hiring: %v", types)
	}
}

func TestClassifyOpportunityEmpty(t *testing.T) {
	if hits := ClassifyOpportunityText("", "", time.Now()); hits != nil {
		t.Fatalf("got %v", hits)
	}
}

func TestIsOpportunitySignalType(t *testing.T) {
	if !IsOpportunitySignalType(OppExamAutomationNotice) || IsOpportunitySignalType("hiring") {
		t.Fatal("type filter failed")
	}
}
