package leadweb

import "testing"

func TestCategoryPageCap_PrioritisesOfferings(t *testing.T) {
	if got := categoryPageCap(CatOfferings, 3); got != 4 {
		t.Fatalf("offerings cap=%d want 4", got)
	}
	if got := categoryPageCap(CatAbout, 3); got != 4 {
		t.Fatalf("about cap=%d want 4", got)
	}
	if got := categoryPageCap(CatCustomers, 3); got != 4 {
		t.Fatalf("customers cap=%d want 4", got)
	}
	if got := categoryPageCap(CatCareersContact, 3); got != 2 {
		t.Fatalf("careers cap=%d want 2", got)
	}
	if got := categoryPageCap(CatOther, 3); got != 2 {
		t.Fatalf("other cap=%d want 2", got)
	}
}

func TestClassify_UseCasesAsOfferings(t *testing.T) {
	cat, _ := classifyBySignals("/use-cases/fintech", "Use Cases")
	if cat != CatOfferings {
		t.Fatalf("use-cases category=%s want offerings", cat)
	}
}
