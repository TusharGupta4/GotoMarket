package leadweb

import "testing"

func TestLookalikeInstitutionDomainUnipune(t *testing.T) {
	ok, suggested, reason := LookalikeInstitutionDomain("https://unipuneac.in/about")
	if !ok {
		t.Fatal("expected unipuneac.in to be flagged as lookalike")
	}
	if suggested != "unipune.ac.in" {
		t.Fatalf("suggested=%q want unipune.ac.in", suggested)
	}
	if reason != "lookalike_institution_domain" {
		t.Fatalf("reason=%q", reason)
	}
}

func TestLookalikeInstitutionDomainEduConcat(t *testing.T) {
	ok, suggested, _ := LookalikeInstitutionDomain("pristedu.in")
	if !ok || suggested != "prist.edu.in" {
		t.Fatalf("got ok=%v suggested=%q", ok, suggested)
	}
}

func TestLookalikeDoesNotFlagLegitimateAcademic(t *testing.T) {
	for _, u := range []string{
		"https://unipune.ac.in",
		"https://mu.ac.in/admissions",
		"https://www.du.ac.in",
		"https://hsncu.edu.in",
		"https://nirmauni.ac.in",
		"https://aud.delhi.gov.in",
	} {
		if ok, suggested, _ := LookalikeInstitutionDomain(u); ok {
			t.Fatalf("%q flagged lookalike (suggested=%q) — legitimate domain must pass", u, suggested)
		}
	}
}

func TestLookalikeDoesNotFlagSubstringOnly(t *testing.T) {
	// Contains "ac.in" as substring of a commercial host label — not the concat pattern.
	for _, u := range []string{
		"https://fac.in",          // brand too short ("f")
		"https://mac.in",          // brand too short ("m")
		"https://example.com",     // unrelated
		"https://acindia.com",     // not *.in concat pattern
		"https://education.in",    // does not end with ac|edu|res|gov before .in as concat of brand+kind
	} {
		if ok, _, _ := LookalikeInstitutionDomain(u); ok {
			t.Fatalf("%q should not be lookalike", u)
		}
	}
}

func TestLookalikeHyphenatedForm(t *testing.T) {
	ok, suggested, _ := LookalikeInstitutionDomain("unipune-ac.in")
	if !ok || suggested != "unipune.ac.in" {
		t.Fatalf("got ok=%v suggested=%q", ok, suggested)
	}
}

func TestVerifyWebsiteIdentityRejectsLookalike(t *testing.T) {
	id := PageIdentity{Title: "Savitribai Phule Pune University", H1: "SPPU", OrgName: "SPPU"}
	ok, reason := VerifyWebsiteIdentity("Savitribai Phule Pune University", "https://unipuneac.in", id, nil, nil)
	if ok {
		t.Fatal("lookalike domain must not verify as official")
	}
	if reason != "lookalike_institution_domain" {
		t.Fatalf("reason=%q", reason)
	}
}
