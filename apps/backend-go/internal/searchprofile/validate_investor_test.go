package searchprofile

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

func investorProfile() *SearchProfile {
	return &SearchProfile{
		Objective:        ObjectiveInvestors,
		TargetEntityKind: EntityInvestor,
		ICPCriteria:      ICPCriteria{EntityMode: EntityInvestor},
	}
}

func TestValidateEntity_RejectsMediaAndDirectories(t *testing.T) {
	p := investorProfile()
	cases := []struct {
		company, website, desc, wantReason string
	}{
		{"Top 10 VC Firms in India", "", "list of investors", "directory_or_article_title"},
		{"Inc42", "https://inc42.com/buzz", "startup raises Series A", "media_or_funding_news"},
		{"Startup Funding Database", "https://example.com", "investor directory", "investor_directory_not_investor"},
		{"Acme SaaS Pvt Ltd", "https://acmesaas.io", "we raised seed funding from Sequoia", "startup_not_investor"},
		{"Random Blog", "https://blog.example.com", "mentions venture capital funding", "not_investor_entity"},
	}
	for _, tc := range cases {
		ok, reason := ValidateEntity(tc.company, tc.website, tc.desc, p)
		if ok {
			t.Fatalf("%q should be rejected", tc.company)
		}
		if tc.wantReason != "" && reason != tc.wantReason {
			t.Fatalf("%q reason=%q want %q", tc.company, reason, tc.wantReason)
		}
	}
}

func TestValidateEntity_AcceptsRealInvestors(t *testing.T) {
	p := investorProfile()
	ok, reason := ValidateEntity("Peak XV Partners", "https://peakxv.com", "early stage venture capital", p)
	if !ok {
		t.Fatalf("Peak XV should pass, reason=%s", reason)
	}
	ok, reason = ValidateEntity("Rajan Anandan", "", "angel investor and syndicate lead", p)
	if !ok {
		t.Fatalf("angel individual should pass, reason=%s", reason)
	}
	ok, _ = ValidateEntity("Random Blog", "https://blog.example.com", "mentions venture capital and angel investors", p)
	if ok {
		t.Fatal("generic blog mentioning VCs must not qualify as investor")
	}
}

func TestVerifyWebsite_RejectsBodyOnlyVCKeywords(t *testing.T) {
	p := investorProfile()
	id := leadweb.PageIdentity{
		Title:       "AI Lounge — Community",
		Description: "A community that talks about venture capital and startups",
		PlainText:   "We host founders who want venture capital funding and angel investors.",
	}
	ok, _, reason, _ := VerifyWebsite("AI Lounge", "https://ailounge.example", id, p)
	if ok {
		t.Fatalf("body-only VC keywords must not verify, reason=%s", reason)
	}
}

func TestVerifyWebsite_AcceptsFundHomepage(t *testing.T) {
	p := investorProfile()
	id := leadweb.PageIdentity{
		Title:       "Blume Ventures",
		OrgName:     "Blume Ventures",
		Description: "Early stage venture capital fund",
		PlainText:   "We invest in seed and series A startups across India. Our portfolio includes...",
	}
	ok, can, reason, ev := VerifyWebsite("Blume Ventures", "https://blume.vc", id, p)
	if !ok {
		t.Fatalf("fund homepage should verify: %s", reason)
	}
	if can != "Blume Ventures" {
		t.Fatalf("canonical=%q", can)
	}
	found := false
	for _, e := range ev {
		if e == "website_verified_investor" || e == "investor_identity:page" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected investor identity evidence tags, got %v", ev)
	}
}
