package searchprofile

import "testing"

func TestClassifyArticleSegmentTitlesIrrelevant(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers}
	for _, name := range []string{
		"5 Key Consumer Segments",
		"Car Segments in India",
		"Top 10 Colleges in India",
		"List of Universities",
	} {
		oc := ClassifyOrganization(name, "https://example.com/article", "Market research article", "", p)
		if oc.Class != ClassIrrelevant && oc.Class != ClassDirectory {
			t.Fatalf("%q must be irrelevant/directory noise, got %s (%s)", name, oc.Class, oc.Rationale)
		}
	}
}

func TestValidateEntityRejectsArticleTitles(t *testing.T) {
	p := &SearchProfile{Objective: ObjectiveCustomers, IsLegacyDefault: false}
	ok, reason := ValidateEntity("5 Key Consumer Segments", "https://example.com", "", p)
	if ok {
		t.Fatalf("article title must fail ValidateEntity, reason=%s", reason)
	}
}
