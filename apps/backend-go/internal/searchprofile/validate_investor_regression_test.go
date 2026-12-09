package searchprofile

import "testing"

func TestPhase3InvestorDirectoryAndArticleRegression(t *testing.T) {
	invProf := &SearchProfile{Objective: ObjectiveInvestors, TargetTypes: []string{TargetRoleInvestor}}
	custProf := &SearchProfile{Objective: ObjectiveCustomers, TargetTypes: []string{TargetRoleCustomer}}

	// 1. Curated investor seeds must pass investor validation and classify as investable.
	seeds := []struct {
		name string
		url  string
	}{
		{"Sequoia Capital India / Peak XV", "https://www.peakxv.com"},
		{"Accel India", "https://www.accel.com"},
		{"Blume Ventures", "https://blume.vc"},
		{"Chiratae Ventures", "https://www.chiratae.com"},
	}
	for _, s := range seeds {
		desc := "Curated venture investor (india)"
		if ok, reason := ValidateEntity(s.name, s.url, desc, invProf); !ok {
			t.Fatalf("seed %q unexpectedly rejected by ValidateEntity: %s", s.name, reason)
		}
		oc := ClassifyOrganization(s.name, s.url, desc, s.url, invProf)
		if !IsInvestableClass(oc.Class) {
			t.Fatalf("seed %q classified as %q (%s), expected investable", s.name, oc.Class, oc.Rationale)
		}
	}

	// 2. series.fund comparison aggregator must be rejected as investor_directory_not_investor.
	seriesDesc := "10 venture capital firms backing Edtech, including Blume Ventures and Chiratae Ventures. Compare cheque size, sectors and portfolio on series.fund."
	if ok, reason := ValidateEntity("series.fund", "https://series.fund", seriesDesc, invProf); ok || reason != "investor_directory_not_investor" {
		t.Fatalf("expected series.fund to be rejected as investor_directory_not_investor, got ok=%v reason=%q", ok, reason)
	}
	if oc := ClassifyOrganization("series.fund", "https://series.fund", seriesDesc, "https://series.fund", invProf); oc.Class != ClassInvestorDirectory {
		t.Fatalf("expected series.fund class=%q, got %q", ClassInvestorDirectory, oc.Class)
	}

	// 3. Avan Partners question-article title without fund identity must NOT become genuine_vc.
	avanTitle := "Which funds lead Indian D2C seed rounds? Avan Partners"
	avanDesc := "Seven funds led more than one of the 54 Indian D2C rounds in our file where a lead was named."
	if oc := ClassifyOrganization(avanTitle, "https://avanpartners.com", avanDesc, "https://avanpartners.com", invProf); oc.Class == ClassGenuineVC {
		t.Fatalf("expected Avan Partners article not to classify as genuine_vc, got %q (%s)", oc.Class, oc.Rationale)
	}

	// 4. Legitimate VC website publishing a question/thesis page must NOT be blocked as an article.
	if oc := ClassifyOrganization("Which sectors does Blume Ventures invest in?", "https://blume.vc", "Our portfolio and thesis across India.", "https://blume.vc/faq", invProf); oc.Class != ClassGenuineVC {
		t.Fatalf("expected Blume Ventures thesis page to stay genuine_vc, got %q (%s)", oc.Class, oc.Rationale)
	}

	// 5. Customer/Investor track isolation: customer discovery must not accept investor directories.
	if oc := ClassifyOrganization("series.fund", "https://series.fund", seriesDesc, "https://series.fund", custProf); oc.Class == ClassPotentialCustomer {
		t.Fatalf("customer track must not classify investor directory as potential_customer")
	}
}
