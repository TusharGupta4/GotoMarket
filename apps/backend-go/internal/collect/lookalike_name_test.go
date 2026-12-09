package collect

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestLookalikeDomainFlaggedNotRewritten(t *testing.T) {
	l := &Lead{
		Company: "Savitribai Phule Pune University",
		Website: "https://unipuneac.in",
		City:    "Pune",
	}
	j := &job{profile: searchprofile.PresetEducationICloudEMS()}
	j.verifySingleProfileWebsite(t.Context(), l)

	if l.Website != "" {
		t.Fatalf("lookalike must not remain as verified Website, got %q", l.Website)
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if prov == nil {
		t.Fatal("expected field_provenance")
	}
	if needs, _ := prov["needs_review"].(bool); !needs {
		t.Fatal("expected needs_review for lookalike domain")
	}
	if lookalike, _ := prov["lookalike_institution_domain"].(bool); !lookalike {
		t.Fatal("expected lookalike_institution_domain flag")
	}
	if sug, _ := prov["lookalike_suggested_official"].(string); sug != "unipune.ac.in" {
		t.Fatalf("suggested hint=%q want unipune.ac.in (hint only, not applied)", sug)
	}
	if l.Website == "https://unipune.ac.in" || strings.Contains(l.Website, "unipune.ac.in") {
		t.Fatal("must not auto-rewrite Website to guessed official URL")
	}
}

func TestLegitimateAcInNotLookalike(t *testing.T) {
	if leadweb.IsLookalikeInstitutionDomain("https://unipune.ac.in") {
		t.Fatal("unipune.ac.in must not be lookalike")
	}
	if leadweb.IsLookalikeInstitutionDomain("https://mu.ac.in/faculty") {
		t.Fatal("mu.ac.in subpage must not be lookalike")
	}
}

func TestCompanyProfileFundingPrefixCleanAndProvenance(t *testing.T) {
	raw := "Company Profile & FundingPrist University"
	clean, _ := searchprofile.CleanEntityCandidate(raw, "https://tofler.in/x", "registry:tofler")
	if clean != "Prist University" {
		t.Fatalf("CleanEntityCandidate=%q want Prist University", clean)
	}
	if CleanName(raw) != "Prist University" {
		t.Fatalf("CleanName=%q want Prist University", CleanName(raw))
	}

	l := &Lead{Company: raw, Source: "registry:tofler"}
	ok, reason := validateProfileEntityAndContacts(l, searchprofile.PresetEducationICloudEMS(), false)
	if !ok {
		t.Fatalf("validate rejected cleaned entity: %s", reason)
	}
	if l.Company != "Prist University" {
		t.Fatalf("Company=%q after validate", l.Company)
	}
	prov := parseFieldProvenance(l.FieldProvenance)
	if prov == nil || prov["raw_source_name"] != raw {
		rawJSON, _ := json.Marshal(prov)
		t.Fatalf("expected raw_source_name preserved, prov=%s", rawJSON)
	}
}

func TestCompanyProfileFundingDoesNotBreakNormalNames(t *testing.T) {
	for _, name := range []string{
		"REVA University",
		"NMIMS Deemed-to-be-University",
		"Prist University",
		"Karpagam Academy of Higher Education Company Profile",
	} {
		clean, _ := searchprofile.CleanEntityCandidate(name, "", "web_search")
		if clean == "" {
			t.Fatalf("unexpected empty clean for %q", name)
		}
		if strings.Contains(strings.ToLower(clean), "company profile & funding") {
			t.Fatalf("chrome leaked into %q → %q", name, clean)
		}
	}
}
