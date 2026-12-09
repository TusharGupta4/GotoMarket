package wsprofiles

import (
	"fmt"
	"testing"
)

func TestBuildScopeKeyCustomerModulesIndependent(t *testing.T) {
	k1 := BuildScopeKey(KindCustomerICP, "prod-a", "mod-1")
	k2 := BuildScopeKey(KindCustomerICP, "prod-a", "mod-2")
	if k1 == k2 || k1 == "" || k2 == "" {
		t.Fatalf("expected independent module scopes, got %q %q", k1, k2)
	}
	// Simulate 31 module keys without hardcoding product-specific segments.
	seen := map[string]bool{}
	for i := 1; i <= 31; i++ {
		sk := BuildScopeKey(KindCustomerICP, "prod", fmt.Sprintf("module-%02d", i))
		if seen[sk] {
			t.Fatalf("duplicate scope for module index %d", i)
		}
		seen[sk] = true
	}
	if BuildScopeKey(KindInvestorTarget, "prod", "mod") != "" {
		t.Fatal("investor strategies must remain company-level")
	}
}

func TestNormalizeScopeFieldsRejectsModuleWithoutProduct(t *testing.T) {
	_, _, _, err := NormalizeScopeFields(KindCustomerICP, "", "", "mod-1")
	if err == nil {
		t.Fatal("expected error")
	}
}
