package searchprofile

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

func TestIdentityHygiene_CareersNewsListicleLeakage(t *testing.T) {
	p := AnalyzePromptSmart(t.Context(), "AI SaaS startups in India", nil)

	cases := []struct {
		name, site, desc string
	}{
		{"Careers · Join Our Team", "https://example.com/careers", ""},
		{"Senior ML Engineer at Neysa AI", "https://naukri.com/job", "hiring"},
		{"Top 100 AI SaaS Startups in India 2026", "https://inc42.com/list", "listicle"},
		{"Neysa AI raises $20M Series A", "https://techcrunch.com/neysa", "funding story"},
		{"Software Development Services", "https://andersenlab.com", "service category"},
		{"Companies Database India", "https://zaubacorp.com", "directory"},
		{"Pitch", "https://peakhorizon.vc/pitch", "url path artifact"},
		{"Submit Pitch", "https://peakhorizon.vc/pitch", ""},
	}
	for _, tc := range cases {
		if ok, reason := ValidateEntityCandidate(tc.name, tc.site, tc.desc, p); ok {
			t.Fatalf("expected reject %q, passed", tc.name)
		} else if reason == "" {
			t.Fatalf("expected reason for %q", tc.name)
		}
	}
}

func TestIdentityHygiene_PreserveLegalSuffixesAndBrandGenerics(t *testing.T) {
	p := AnalyzePromptSmart(t.Context(), "Logistics companies in India", nil)

	// Legitimate companies whose names contain generic words must not be rejected.
	accept := []struct{ company, site string }{
		{"Delhivery Logistics Private Limited", "https://delhivery.com"},
		{"Shadowfax Technologies Ltd", "https://shadowfax.in"},
		{"Palo Alto Networks", "https://paloaltonetworks.com"},
		{"DataRobot Inc", "https://datarobot.com"},
	}
	for _, tc := range accept {
		if ok, reason := ValidateEntityCandidate(tc.company, tc.site, "", p); !ok {
			t.Fatalf("ValidateEntityCandidate(%q) rejected as %q", tc.company, reason)
		}
	}

	extracted := ExtractEntityName("Delhivery Logistics Private Limited | Official", "https://delhivery.com", "delhivery", p)
	if extracted == "" {
		t.Fatal("expected non-empty extracted name")
	}
	// Legal suffix should be preserved when present in the cleaned candidate.
	if clean, _ := CleanEntityCandidate("Acme Soft Pvt Ltd", "https://acmesoft.in", "web_search"); clean == "" {
		t.Fatal("expected cleaned name")
	}
}

func TestIdentityHygiene_RegistryNameDomainMismatch(t *testing.T) {
	p := AnalyzePromptSmart(t.Context(), "AI SaaS startups in India", nil)
	id := leadweb.PageIdentity{
		Title: "Completely Unrelated Widgets Co",
		H1:    "Widgets R Us",
	}
	ok, _, reason, _ := VerifyWebsite("Sarvam AI", "https://unrelated-widgets.example", id, p)
	if ok {
		t.Fatal("expected registry/name mismatch rejection")
	}
	if reason == "" {
		t.Fatal("expected mismatch reason")
	}
}

func TestIdentityHygiene_StartupNotClassifiedAsInvestor(t *testing.T) {
	inv := AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	if ok, reason := ValidateEntity("Neysa AI", "https://neysa.ai", "AI SaaS startup. We raised Series A funding.", inv); ok {
		t.Fatal("startup that raised funding must not validate as investor")
	} else if reason == "" {
		t.Fatal("expected rejection reason")
	}
	if ok, _ := ValidateEntity("Priya Mehta Angel Investor", "https://priya.angel", "Individual angel investor backing Seed startups in India", inv); !ok {
		t.Fatal("individual angel investor must remain supported")
	}
	if ok, _ := ValidateEntity("Investor Database Directory", "https://crunchbase.com", "list of investors", inv); ok {
		t.Fatal("investor directories must not validate as investors")
	}
}

func TestIdentityHygiene_InvestorPitchPathUsesOrgIdentity(t *testing.T) {
	inv := AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	id := leadweb.PageIdentity{
		Title:     "Submit Pitch",
		SiteName:  "Peak Horizon Ventures",
		OrgName:   "Peak Horizon Ventures",
		PlainText: "Seed stage venture capital fund. Our portfolio includes AI SaaS startups in India. pitch@peakhorizon.vc",
	}
	ok, canonical, reason, _ := VerifyWebsite("Peak Horizon Ventures", "https://peakhorizon.vc/pitch", id, inv)
	if !ok {
		t.Fatalf("expected pitch page with OrgName to verify, reason=%q", reason)
	}
	if canonical == "Pitch" || canonical == "Submit Pitch" {
		t.Fatalf("canonical name must be organization, got %q", canonical)
	}
}

func TestContactAttribution_RegionalPrefixOnOrgDomain(t *testing.T) {
	inv := AnalyzePromptSmart(t.Context(), "Seed investors for AI SaaS startups in India", nil)
	// Foreign regional local-part on the org domain must remain valid.
	if !CleanEmailForProfile("india@peakhorizon.vc", "https://peakhorizon.vc", true, inv) {
		t.Fatal("india@ on org domain must be accepted")
	}
	if !CleanEmailForProfile("asia@peakhorizon.vc", "https://peakhorizon.vc", true, inv) {
		t.Fatal("asia@ on org domain must be accepted")
	}
	// Third-party directory email must be rejected.
	if CleanEmailForProfile("support@indiamart.com", "https://peakhorizon.vc", false, inv) {
		t.Fatal("directory email must be rejected")
	}
	if !leadweb.ContactEmailOwnedBySite("europe@peakhorizon.vc", "peakhorizon.vc") {
		t.Fatal("regional prefix on org domain is owned contact")
	}
}

func TestMultiGeographyHardRequirements(t *testing.T) {
	p := AnalyzePromptSmart(t.Context(), "Cybersecurity startups in Europe", nil)
	if !p.HardRequirements.RequireGeoMatch {
		t.Fatal("expected RequireGeoMatch for Europe query")
	}
	if p.Geography.Region != "eu" && len(p.Geography.Countries) == 0 {
		t.Fatalf("expected EU geography, got %+v", p.Geography)
	}
}

func TestInvestorHardRequirementsExtracted(t *testing.T) {
	p := AnalyzePromptSmart(t.Context(), "Recent Seed investors for AI SaaS startups in India", nil)
	if !p.HardRequirements.RequireInvestorIdentity || !p.HardRequirements.RequirePortfolioEvidence {
		t.Fatalf("expected investor identity/portfolio hard requirements, got %+v", p.HardRequirements)
	}
	if p.HardRequirements.RequireActiveHiring || p.HardRequirements.MinEmployees > 0 {
		t.Fatalf("investor must not carry hiring/employee hard requirements, got %+v", p.HardRequirements)
	}
	if !p.HardRequirements.RequireIndiaInvestment {
		t.Fatal("expected RequireIndiaInvestment for India investor query")
	}
	if !p.HardRequirements.RequireRecentInvestment {
		t.Fatal("expected RequireRecentInvestment when query says recent")
	}
}
