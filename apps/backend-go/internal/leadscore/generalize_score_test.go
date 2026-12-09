package leadscore

import (
	"context"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestScoreWordBoundaryAndUnverifiedGate(t *testing.T) {
	ctx := context.Background()
	prof := searchprofile.AnalyzePromptSmart(ctx, "AI SaaS startups in India", nil)

	// "ai" must NOT falsely match substrings inside "Retail", "Tailor", or "Email",
	// and an off-target unverified record must stay unqualified (< 30).
	offTarget := MapLead(map[string]any{
		"company":          "Acme Retail Tailors",
		"website":          "https://acmeretail.example",
		"description":      "Retail tailors sending email campaigns across India",
		"field_provenance": `{"directory_only":true}`,
		"search_profile":   prof,
	})
	if s := Score(offTarget, nil); s >= 30 {
		t.Fatalf("off-target unverified company with substring 'ai' scored %d (>= 30), want < 30", s)
	}

	// Directory-only entry with no valid website and only a directory portal email must stay unqualified (< 30).
	dirPoison := MapLead(map[string]any{
		"company":          "Vaive Ai",
		"website":          "https://www.tofler.in/vaive-ai",
		"email":            "support@tofler.in",
		"phone":            "+91-9696969696",
		"phone_provider":   "directory_unverified",
		"field_provenance": `{"directory_only":true}`,
		"search_profile":   prof,
	})
	if s := Score(dirPoison, nil); s >= 30 {
		t.Fatalf("directory-poisoned unverified lead scored %d (>= 30), want < 30", s)
	}

	// Non-company page title returns 0 immediately under profile scoring.
	junkTitle := MapLead(map[string]any{
		"company":        "33673 Ai Saas Concepts",
		"website":        "https://indiaai.gov.in",
		"email":          "support@indiaai.gov.in",
		"phone":          "0196078431",
		"search_profile": prof,
	})
	if s := Score(junkTitle, nil); s != 0 {
		t.Fatalf("non-company junk title scored %d, want 0", s)
	}

	// Verified real target AI SaaS startup scores high (>= 70 / hot).
	verifiedSaaS := MapLead(map[string]any{
		"company":          "Sarvam AI",
		"website":          "https://sarvam.ai",
		"email":            "hello@sarvam.ai",
		"email_confidence": "website_verified",
		"email_provider":   "official_website",
		"phone":            "+91 80 4123 4567",
		"phone_provider":   "official_website",
		"city":             "Bangalore",
		"contact_person":   "Vivek Raghavan",
		"contact_title":    "Co-Founder",
		"linkedin_url":     "https://linkedin.com/in/vivek-raghavan",
		"description":      "Full-stack generative AI SaaS platform built for Indian enterprises.",
		"field_provenance": `{"website_verified":true,"email_verified_on_site":true,"phone_verified_on_site":true,"matched_criteria":["website_verified","keyword:ai","keyword:saas"]}`,
		"search_profile":   prof,
	})
	if s := Score(verifiedSaaS, nil); s < 70 || Tier(s) != "hot" {
		t.Fatalf("verified AI SaaS startup scored %d (%s), want >= 70 (hot)", s, Tier(s))
	}

	// Competitor discovery profile scores verified competitors accurately.
	compProf := searchprofile.AnalyzePromptSmart(ctx, "Competitors to Freshworks CRM", nil)
	verifiedComp := MapLead(map[string]any{
		"company":          "Pipedrive",
		"website":          "https://www.pipedrive.com",
		"email":            "sales@pipedrive.com",
		"email_confidence": "website_verified",
		"email_provider":   "official_website",
		"contact_person":   "Dominic Allon",
		"contact_title":    "CEO",
		"description":      "Sales CRM and pipeline management software platform.",
		"field_provenance": `{"website_verified":true,"email_verified_on_site":true,"matched_criteria":["website_verified","keyword:crm"]}`,
		"search_profile":   compProf,
	})
	if s := Score(verifiedComp, nil); s < 65 {
		t.Fatalf("verified CRM competitor scored %d, want >= 65", s)
	}
}

func TestEvaluateQualificationStateSeparation(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Find companies in India with 200-2,000 employees actively hiring software engineers", nil)
	p.TargetIndustries = appendUniqueIndustry(p.TargetIndustries, "Software Engineering")

	// Verified website, but missing employee_size and hiring_signals -> partially_qualified (never qualified).
	partial := MapLead{
		"company":          "TechSaaS",
		"website":          "https://techsaas.cloud",
		"field_provenance": `{"website_verified":true}`,
	}
	qaPartial := EvaluateQualificationState(partial, p, 78)
	if qaPartial.State != StatePartiallyQualified {
		t.Fatalf("expected partially_qualified when hard criteria unknown, got %q (%+v)", qaPartial.State, qaPartial.CriteriaStatus)
	}
	if qaPartial.CriteriaStatus["employee_size"] != CriterionUnknown {
		t.Fatalf("expected employee_size=unknown, got %q", qaPartial.CriteriaStatus["employee_size"])
	}

	// Contradicted employee_size (11-50 vs 200-2000) -> rejected.
	small := MapLead{
		"company":          "TinyApp",
		"website":          "https://tinyapp.in",
		"company_size":     "11-50",
		"hiring_signals":   `{"total_jobs": 2}`,
		"field_provenance": `{"website_verified":true}`,
	}
	qaSmall := EvaluateQualificationState(small, p, 70)
	if qaSmall.State != StateRejected || qaSmall.CriteriaStatus["employee_size"] != CriterionContradicted {
		t.Fatalf("expected rejected/contradicted for 11-50, got %+v", qaSmall)
	}

	// All hard criteria verified -> qualified (requires positive buyer org_class).
	full := MapLead{
		"company":          "MidCo Engineering College",
		"website":          "https://midco.in",
		"company_size":     "201-500",
		"hiring_signals":   `{"total_jobs": 5}`,
		"city":             "Bangalore",
		"description":      "Software Engineering college in India hiring engineers",
		"field_provenance": `{"website_verified":true,"org_class":"potential_customer","matched_criteria":["website_verified","keyword:engineer","city:Bangalore"]}`,
	}
	qaFull := EvaluateQualificationState(full, p, 82)
	if qaFull.State != StateQualified {
		t.Fatalf("expected qualified when all hard criteria verified, got %+v", qaFull)
	}
}

func appendUniqueIndustry(in []string, add string) []string {
	for _, x := range in {
		if strings.EqualFold(x, add) {
			return in
		}
	}
	return append(in, add)
}

func TestInvestorEvidenceAttributionAndRecency(t *testing.T) {
	p := searchprofile.AnalyzePromptSmart(t.Context(), "Find active venture capital firms investing in Indian startups at Pre-seed and Seed in AI and SaaS with documented investments in the last 3 years.", nil)

	// 1. Third-party directory snippet discussing a different investor (Bessemer) must not verify Eximius.
	misattributed := MapLead{
		"company":          "Eximius Ventures",
		"website":          "https://eximiusvc.com",
		"source_url":       "https://eximiusvc.com",
		"description":      "For startups looking to raise pre-seed funding, Bessemer Venture Partners offers a prestigious platform and seed fund investors in India.",
		"field_provenance": `{"website_verified":true,"official_domain":"eximiusvc.com"}`,
	}
	qaMis := EvaluateQualificationState(misattributed, p, 68)
	if qaMis.State == StateQualified {
		t.Fatalf("expected misattributed third-party snippet not to mark Eximius Ventures as qualified, got %+v", qaMis)
	}
	if qaMis.CriteriaStatus["portfolio_or_thesis"] != CriterionUnknown {
		t.Fatalf("expected portfolio_or_thesis=unknown on misattributed snippet, got %q", qaMis.CriteriaStatus["portfolio_or_thesis"])
	}

	// 2. Undated thesis without investment year -> recent_investment=unknown -> partially_qualified.
	undated := MapLead{
		"company":          "Yali Capital",
		"website":          "https://yali.vc",
		"source_url":       "https://yali.vc",
		"description":      "Yali Capital backs founders working at the frontier of AI and deep tech in India at seed and pre-Series A with our active thesis.",
		"field_provenance": `{"website_verified":true,"official_domain":"yali.vc"}`,
	}
	qaUndated := EvaluateQualificationState(undated, p, 68)
	if qaUndated.State != StatePartiallyQualified || qaUndated.CriteriaStatus["recent_investment"] != CriterionUnknown {
		t.Fatalf("expected partially_qualified with recent_investment=unknown for undated thesis, got %+v", qaUndated)
	}

	// 3. Outdated investment event outside 3-year window -> rejected/contradicted.
	outdated := MapLead{
		"company":          "OldFund Ventures",
		"website":          "https://oldfund.in",
		"description":      "OldFund Ventures is an Indian seed VC fund in AI and SaaS. Last investment 2018.",
		"field_provenance": `{"website_verified":true,"official_domain":"oldfund.in"}`,
	}
	qaOld := EvaluateQualificationState(outdated, p, 68)
	if qaOld.CriteriaStatus["recent_investment"] != CriterionContradicted || qaOld.State != StateRejected {
		t.Fatalf("expected contradicted/rejected for 2018 last investment, got %+v", qaOld)
	}

	// 4. Valid recent investment evidence (without email) -> qualified with criteria_evidence.
	// Full investor qualify also requires positive investable org_class evidence.
	recentNoEmail := MapLead{
		"company":     "Speciale Invest",
		"website":     "https://www.specialeinvest.com",
		"source_url":  "https://entrepreneur.economictimes.indiatimes.com/news/funding/135876633",
		"description": "Speciale Invest is an early-stage venture capital fund that led pre-seed AI funding in India in 2025 with our deep tech and SaaS portfolio thesis.",
		"field_provenance": StampOrgClassification(
			`{"website_verified":true,"official_domain":"specialeinvest.com"}`,
			searchprofile.OrgClassification{Class: searchprofile.ClassGenuineVC, Rationale: "venture_fund_identity", Evidence: []string{"name_or_domain_investor"}},
		),
	}
	qaRecent := EvaluateQualificationState(recentNoEmail, p, 72)
	if qaRecent.State != StateQualified {
		t.Fatalf("expected qualified for valid recent investor without email, got %+v", qaRecent)
	}
	if ev, ok := qaRecent.Evidence["recent_investment"]; !ok || ev.InvestmentDate != "2025" || ev.SourceURL == "" {
		t.Fatalf("expected structured criteria_evidence with InvestmentDate=2025 and SourceURL, got %+v", qaRecent.Evidence)
	}
}
