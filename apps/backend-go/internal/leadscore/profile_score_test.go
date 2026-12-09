package leadscore

import (
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestProfileScoringAcrossCustomersAndInvestors(t *testing.T) {
	t.Run("b2b_ai_recruitment_customer_scoring_and_prompt_echo_guard", func(t *testing.T) {
		rawPrompt := "We built an AI recruitment platform that automates technical interviews for engineering hiring"
		custProf := searchprofile.PresetB2BSaaSCustomers()
		custProf.RawPrompt = rawPrompt
		custProf.Geography.Cities = []string{"Bangalore"}
		custProf.TargetIndustries = []string{"Technology", "Software Engineering", "HR Tech & Recruitment"}
		custProf.ICPCriteria.Keywords = []string{"software", "engineering", "hiring", "careers", "cloud", "platform"}
		custProf.DecisionMakerTitles = []string{"CTO", "VP Engineering", "Head of Talent Acquisition", "CHRO"}

		qualifiedCustomer := MapLead(map[string]any{
			"company":          "Acme Cloud Systems",
			"website":          "https://acmecloud.io",
			"email":            "talent@acmecloud.io",
			"email_confidence": "website_verified",
			"email_provider":   "official_website",
			"company_size":     "51-200",
			"city":             "Bangalore",
			"contact_person":   "Priya Nair",
			"contact_title":    "Head of Talent Acquisition",
			"linkedin_url":     "https://linkedin.com/in/priya-nair-talent",
			"hiring_signals":   `{"total_jobs": 14, "roles": ["Senior Go Engineer"]}`,
			"specialization":   "Customer · Software Engineering",
			"description":      "Enterprise cloud platform scaling software engineering hiring across Bangalore.",
			"field_provenance": `{"profile_id":"b2b_saas_customers","target_type":"customer","website_verified":true,"email_verified_on_site":true,"matched_criteria":["website_verified","keyword:software","keyword:engineering","keyword:hiring","city:Bangalore"]}`,
			"search_profile":   custProf,
		})

		promptEchoOnly := MapLead(map[string]any{
			"company":          "Random Logistics Co",
			"website":          "https://randomlogistics.com",
			"city":             "Delhi",
			"specialization":   rawPrompt,
			"description":      "Freight forwarding",
			"field_provenance": `{"profile_id":"b2b_saas_customers","target_type":"customer","directory_only":true}`,
			"search_profile":   custProf,
		})

		sQual := Score(qualifiedCustomer, nil)
		if sQual < 75 || Tier(sQual) != "hot" {
			t.Fatalf("qualified AI recruitment customer score = %d (%s), want >= 75 (hot)", sQual, Tier(sQual))
		}
		sEcho := Score(promptEchoOnly, nil)
		if sEcho > 45 {
			t.Fatalf("unverified prompt-echo company score = %d, want <= 45", sEcho)
		}
	})

	t.Run("ai_edtech_investor_scoring_vs_college_rejection", func(t *testing.T) {
		invProf := searchprofile.PresetStartupInvestors()
		invProf.TargetIndustries = []string{"Artificial Intelligence Investors", "EdTech Investors", "Venture Capital"}
		invProf.InvestmentStage = []string{"Seed", "Series A"}
		invProf.Geography.Cities = []string{"Bangalore", "San Francisco"}
		invProf.ICPCriteria.Keywords = append(invProf.ICPCriteria.Keywords, "ai", "edtech", "seed", "series a")

		qualifiedVC := MapLead(map[string]any{
			"company":          "Peak Horizon Ventures",
			"website":          "https://peakhorizon.vc",
			"email":            "pitch@peakhorizon.vc",
			"email_confidence": "website_verified",
			"email_provider":   "official_website",
			"city":             "Bangalore",
			"contact_person":   "Vikram Mehta",
			"contact_title":    "Managing Partner",
			"linkedin_url":     "https://linkedin.com/in/vikram-mehta-vc",
			"funding_stage":    "Seed, Series A",
			"specialization":   "Investor · Seed · Artificial Intelligence Investors",
			"description":      "Early-stage Seed and Series A venture capital firm backing AI and EdTech startups.",
			"field_provenance": `{"profile_id":"startup_investors","target_type":"investor","website_verified":true,"email_verified_on_site":true,"matched_criteria":["website_verified","keyword:ai","keyword:edtech","stage:Seed","city:Bangalore"]}`,
			"search_profile":   invProf,
		})

		unverifiedAngel := MapLead(map[string]any{
			"company":          "Bay Area Seed Ventures",
			"website":          "https://crunchbase.com/organization/bay-area-seed-ventures",
			"city":             "San Francisco",
			"specialization":   "Investor · Seed",
			"field_provenance": `{"profile_id":"startup_investors","target_type":"investor","directory_only":true}`,
			"search_profile":   invProf,
		})

		wrongCollege := MapLead(map[string]any{
			"company":        "Pune Engineering College",
			"website":        "https://puneengcollege.ac.in",
			"city":           "Pune",
			"search_profile": invProf,
		})

		sVC := Score(qualifiedVC, nil)
		if sVC < 75 {
			t.Fatalf("qualified investor score = %d, want >= 75", sVC)
		}
		sDirVC := Score(unverifiedAngel, nil)
		if sDirVC > 45 {
			t.Fatalf("unverified directory-only investor score = %d, want <= 45", sDirVC)
		}
		if sWrong := Score(wrongCollege, nil); sWrong != 0 {
			t.Fatalf("college candidate in investor search scored %d, want 0", sWrong)
		}

		// Reliability nudge cannot lift a directory-only lead above UnverifiedScoreCap (45).
		hiRel := 1.0
		if capped := Score(unverifiedAngel, &hiRel); capped > 45 {
			t.Fatalf("Score with reliability=1.0 exceeded unverified cap: %d", capped)
		}
	})
}
