package searchprofile

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestAllIndianMajorCitiesCoversStatesAndUTs(t *testing.T) {
	cities := AllIndianMajorCities()
	if len(cities) < 100 {
		t.Fatalf("expected broad MajorCities coverage, got %d", len(cities))
	}
	if IndianStateCount() != 36 {
		t.Fatalf("expected 36 states+UTs, got %d", IndianStateCount())
	}
	joined := strings.ToLower(strings.Join(cities, ","))
	for _, want := range []string{"mumbai", "nashik", "jaipur", "tirupati", "port blair", "leh"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in AllIndianMajorCities", want)
		}
	}
}

func TestExtractIndianStatesAndVariations(t *testing.T) {
	// All 28 states + 8 UTs should resolve to canonical names.
	if len(indianStateSpecs) != 36 {
		t.Fatalf("expected 36 Indian states+UTs, got %d", len(indianStateSpecs))
	}
	for _, s := range indianStateSpecs {
		got := ExtractIndianStates("Universities in " + s.Canonical)
		if !slices.Contains(got, s.Canonical) {
			t.Fatalf("expected %q extracted, got %v", s.Canonical, got)
		}
	}

	// Common spelling/legacy variations.
	cases := map[string]string{
		"Colleges in Orissa":            "Odisha",
		"Institutes in Uttaranchal":     "Uttarakhand",
		"Medical colleges in Pondicherry": "Puducherry",
		"Engineering in Tamilnadu":      "Tamil Nadu",
		"Universities in Telengana":     "Telangana",
		"Private universities in WB":    "West Bengal",
		"Colleges in J&K":               "Jammu and Kashmir",
	}
	for q, want := range cases {
		got := ExtractIndianStates(q)
		if !slices.Contains(got, want) {
			t.Fatalf("query %q: want %q, got %v", q, want, got)
		}
	}
}

func TestResolvePreservesStateTargetForQueries(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"Private universities and deemed universities in West Bengal", "West Bengal"},
		{"Universities in Maharashtra", "Maharashtra"},
		{"Universities in Karnataka", "Karnataka"},
	} {
		p := Resolve(ctx, tc.query, nil, nil)
		if len(p.Geography.States) != 1 || p.Geography.States[0] != tc.want {
			t.Fatalf("query %q: expected state %q, got %v", tc.query, tc.want, p.Geography.States)
		}
		if !slices.Contains(p.Geography.Countries, "India") || p.Geography.Region != "india" {
			t.Fatalf("query %q: expected India region, got %+v", tc.query, p.Geography)
		}
	}

	indiaWide := Resolve(ctx, "Private universities in India", nil, nil)
	if len(indiaWide.Geography.States) != 0 {
		t.Fatalf("expected India-wide query to have no state filter, got %v", indiaWide.Geography.States)
	}
}
