package entities

import (
	"testing"
)

type mapLead map[string]any

func (m mapLead) Get(key string) (any, bool) {
	v, ok := m[key]
	return v, ok
}

func TestNormalizeExternalSource(t *testing.T) {
	cases := map[string]string{
		"aishe":           "aishe",
		"registry:aishe":  "aishe",
		"AISHE_list":      "aishe",
		"ugc_list":        "ugc",
		"registry:ugc":    "ugc",
		"aicte":           "aicte",
		"NIRF":            "nirf",
		"naac_list":       "naac",
	}
	for in, want := range cases {
		if got := NormalizeExternalSource(in); got != want {
			t.Fatalf("NormalizeExternalSource(%q)=%q want %q", in, got, want)
		}
	}
	if !IsStatutoryExternalSource("registry:aishe") || IsStatutoryExternalSource("google_maps") {
		t.Fatal("statutory source classification failed")
	}
}

func TestStatutoryExternalFromLeadProvenance(t *testing.T) {
	lead := mapLead{
		"company": "University of Mumbai",
		"website": "https://mu.ac.in",
		"field_provenance": `{"external_id":"U-0123","external_source":"aishe","raw_source_name":"University of Mumbai"}`,
	}
	src, id := StatutoryExternalFromLead(lead)
	if src != "aishe" || id != "U-0123" {
		t.Fatalf("got %s/%s", src, id)
	}
}

func TestStatutoryExternalFromLeadTopLevel(t *testing.T) {
	lead := mapLead{"external_source": "ugc", "external_id": "UGC-9"}
	src, id := StatutoryExternalFromLead(lead)
	if src != "ugc" || id != "UGC-9" {
		t.Fatalf("got %s/%s", src, id)
	}
}

func TestSkipAffiliateParentMatch(t *testing.T) {
	if !SkipAffiliateParentMatch("ABC Affiliated College", "University of Mumbai", "University of Mumbai") {
		t.Fatal("affiliate must not merge into named parent")
	}
	if SkipAffiliateParentMatch("University of Mumbai", "University of Mumbai", "University of Mumbai") {
		t.Fatal("entity matching itself as parent is allowed (same org)")
	}
	if SkipAffiliateParentMatch("REVA University", "University of Mumbai", "") {
		t.Fatal("empty parent must not skip")
	}
	// Distinct campuses / different orgs with no parent link keep normal matching.
	if SkipAffiliateParentMatch("NMIMS Mumbai", "NMIMS Navi Mumbai", "") {
		t.Fatal("unrelated names without parent_university must not be skipped by this guard")
	}
}

func TestCrossSourceExternalKeysRemainDistinct(t *testing.T) {
	// Document the intended cross-source model: same company_entities row can hold
	// multiple (source, external_id) pairs; keys themselves stay distinct.
	aishe := [2]string{"aishe", "U-0123"}
	ugc := [2]string{"ugc", "UGC-778"}
	if aishe[0] == ugc[0] && aishe[1] == ugc[1] {
		t.Fatal("cross-source identities must not collapse into one key")
	}
	if NormalizeExternalSource(aishe[0]) == NormalizeExternalSource(ugc[0]) {
		t.Fatal("aishe and ugc sources must remain distinct registry namespaces")
	}
}
