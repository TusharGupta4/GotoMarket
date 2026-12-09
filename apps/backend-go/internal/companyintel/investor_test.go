package companyintel

import (
	"context"
	"testing"
	"time"
)

func TestInvestorCacheRoundTrip(t *testing.T) {
	store := NewMemoryStore()
	now := time.Now().UTC()
	res := InvestorIntelligenceResult{
		SchemaVersion: InvestorSchemaVersion,
		Status:        "complete",
		WorkspaceID:   "ws-a",
		Website:       NormalizeWebsiteIdentity("https://fund.example"),
		FundName:      "Example Ventures",
		ExtractedAt:   now.Format(time.RFC3339),
		Thesis:        []SourcedFact{{Value: "B2B SaaS thesis", SourceURL: "https://fund.example/about", Confidence: 0.9, ValidationStatus: StatusVerifiedGrounded}},
		Discovery:     DiscoveryMeta{PagesAnalyzed: []string{"https://fund.example/about"}},
	}
	key, err := store.SaveInvestorCached(context.Background(), "ws-a", res, time.Hour, now)
	if err != nil || key == "" {
		t.Fatalf("save: key=%q err=%v", key, err)
	}
	got, hit, err := store.LoadInvestorCached(context.Background(), "ws-a", "https://fund.example", "Example Ventures", now)
	if err != nil || !hit {
		t.Fatalf("load hit=%v err=%v", hit, err)
	}
	if !got.Cached || got.FundName != "Example Ventures" || len(got.Thesis) != 1 {
		t.Fatalf("unexpected cached payload: %+v", got)
	}
	// Workspace isolation
	if _, hit, _ := store.LoadInvestorCached(context.Background(), "ws-b", "https://fund.example", "Example Ventures", now); hit {
		t.Fatal("foreign workspace must miss")
	}
}

func TestFilterFacts(t *testing.T) {
	facts := []SourcedFact{
		{Value: "Seed and Series A", Details: "cheque size"},
		{Value: "Office in Bangalore", Category: "geography"},
		{Value: "Unrelated product launch"},
	}
	stages := filterFacts(facts, "stage", "seed", "cheque")
	if len(stages) != 1 {
		t.Fatalf("stages=%v", stages)
	}
	geo := filterFacts(facts, "geo", "region", "bangalore", "location")
	if len(geo) != 1 {
		t.Fatalf("geo=%v", geo)
	}
}

func TestIsRateLimited(t *testing.T) {
	if !isRateLimited(errString("provider 429")) {
		t.Fatal("expected rate limited")
	}
	if isRateLimited(errString("not found")) {
		t.Fatal("not rate limited")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
