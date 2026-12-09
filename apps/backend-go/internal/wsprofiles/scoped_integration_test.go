//go:build integration

package wsprofiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/testpg"
)

func TestScopedCustomerStrategiesIndependentAndInvestorCompanyLevel(t *testing.T) {
	pool := testpg.NewAppPool(t, 4)
	store := &Store{Pool: pool}
	ws := "ws-scope-" + t.Name()

	bizRaw, _ := json.Marshal(BusinessData{CompanyName: "Acme", Products: []Product{{ID: "p1", Name: "Suite"}}})
	bizDraft, err := store.UpsertDraft(t.Context(), ws, UpsertDraftRequest{Kind: KindBusiness, Name: "Business", Data: bizRaw})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApproveDraft(t.Context(), ws, bizDraft.ID); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 3; i++ {
		mod := fmt.Sprintf("module-%02d", i)
		raw, _ := json.Marshal(TargetData{Notes: "strategy " + mod, TargetSegments: []string{mod}})
		d, err := store.UpsertDraft(t.Context(), ws, UpsertDraftRequest{
			Kind: KindCustomerICP, Name: mod, Data: raw, ProductID: "p1", ModuleID: mod,
		})
		if err != nil {
			t.Fatalf("upsert %s: %v", mod, err)
		}
		if d.ScopeKey != BuildScopeKey(KindCustomerICP, "p1", mod) {
			t.Fatalf("scope=%q", d.ScopeKey)
		}
		if _, err := store.ApproveDraft(t.Context(), ws, d.ID); err != nil {
			t.Fatal(err)
		}
	}

	a, err := store.CurrentApprovedScoped(t.Context(), ws, KindCustomerICP, BuildScopeKey(KindCustomerICP, "p1", "module-01"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.CurrentApprovedScoped(t.Context(), ws, KindCustomerICP, BuildScopeKey(KindCustomerICP, "p1", "module-02"))
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatal("module strategies must be independent rows")
	}

	invRaw, _ := json.Marshal(TargetData{InvestmentStage: []string{"Seed"}, ChequeSize: "$1M"})
	inv, err := store.UpsertDraft(t.Context(), ws, UpsertDraftRequest{
		Kind: KindInvestorTarget, Name: "Investor", Data: invRaw, ProductID: "p1", ModuleID: "module-01",
	})
	if err != nil {
		t.Fatal(err)
	}
	if inv.ScopeKey != "" || inv.ProductID != "" || inv.ModuleID != "" {
		t.Fatalf("investor must be company-level, got %+v", inv)
	}
	if _, err := store.ApproveDraft(t.Context(), ws, inv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RequireUsableTargetStrategy(t.Context(), ws, KindInvestorTarget, ""); err != nil {
		t.Fatal(err)
	}

	// Cross-workspace isolation: empty other workspace.
	wsB := ws + "-b"
	if _, err := store.CurrentApprovedScoped(t.Context(), wsB, KindInvestorTarget, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected isolation miss, got %v", err)
	}
}
