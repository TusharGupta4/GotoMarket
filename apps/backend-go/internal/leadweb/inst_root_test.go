package leadweb

import (
	"strings"
	"testing"
)

func TestCanonicalInstitutionalRootURL(t *testing.T) {
	root, sub, ok := CanonicalInstitutionalRootURL("https://mu.ac.in/university-of-mumbai-law-academyumla")
	if !ok || root != "https://mu.ac.in" {
		t.Fatalf("root=%q ok=%v", root, ok)
	}
	if sub == "" {
		t.Fatal("expected subpage provenance")
	}
	if _, _, ok := CanonicalInstitutionalRootURL("https://tradeindia.com/sellers/foo"); ok {
		t.Fatal("non-institutional host must not rewrite")
	}
}

func TestStripInstitutionalDescriptors(t *testing.T) {
	got := StripInstitutionalDescriptors("NMIMS Deemed-to-be-University")
	if !strings.Contains(strings.ToLower(got), "nmims") {
		t.Fatalf("got %q", got)
	}
	got = StripInstitutionalDescriptors("Dr. Homi Bhabha State University : HBSU")
	if strings.HasSuffix(strings.TrimSpace(got), "HBSU") {
		t.Fatalf("trailing acronym should be stripped: %q", got)
	}
}
