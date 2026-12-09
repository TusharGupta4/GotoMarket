package searchprofile

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

func TestAnalyzePromptSmartMultiSearch(t *testing.T) {
	ctx := context.Background()

	// Ensure legacy AnalyzePrompt contract remains intact while AnalyzePromptSmart covers live queries.
	if leg := AnalyzePrompt(ctx, "staffing agencies pune", nil); !leg.IsLegacyDefault {
		t.Fatalf("AnalyzePrompt short query IsLegacyDefault = false, want true")
	}

	cases := []struct {
		name            string
		query           string
		wantRole        string
		wantRegion      string
		wantCountries   []string
		wantCities      []string
		wantKeyword     string
		wantExcludeCats []string
	}{
		{
			name:            "ai_saas_india",
			query:           "AI SaaS startups in India",
			wantRole:        TargetRoleCustomer,
			wantRegion:      "india",
			wantCountries:   []string{"India"},
			wantKeyword:     "saas",
			wantExcludeCats: []string{"b2b_marketplace", "ecommerce", "freelance"},
		},
		{
			name:            "crm_software_usa",
			query:           "CRM software companies in the USA",
			wantRole:        TargetRoleCustomer,
			wantRegion:      "us",
			wantCountries:   []string{"United States"},
			wantKeyword:     "crm",
			wantExcludeCats: []string{"b2b_marketplace"},
		},
		{
			name:            "cybersecurity_europe",
			query:           "Cybersecurity startups in Europe",
			wantRole:        TargetRoleCustomer,
			wantRegion:      "eu",
			wantKeyword:     "cybersecurity",
			wantExcludeCats: []string{"b2b_marketplace"},
		},
		{
			name:          "logistics_india",
			query:         "Logistics companies in India",
			wantRole:      TargetRoleCustomer,
			wantRegion:    "india",
			wantCountries: []string{"India"},
			wantKeyword:   "logistics",
		},
		{
			name:        "healthtech_global",
			query:       "Healthcare technology companies",
			wantRole:    TargetRoleCustomer,
			wantRegion:  "global",
			wantKeyword: "healthtech",
		},
		{
			name:          "icp_customer_austin",
			query:         "We built an AI recruitment platform automating screening. Find SaaS companies hiring engineers in Austin as customers.",
			wantRole:      TargetRoleCustomer,
			wantRegion:    "us",
			wantCountries: []string{"United States"},
			wantCities:    []string{"Austin"},
			wantKeyword:   "saas",
		},
		{
			name:            "competitor_discovery",
			query:           "Competitors to Freshworks CRM in India",
			wantRole:        TargetRoleCompetitor,
			wantRegion:      "india",
			wantCountries:   []string{"India"},
			wantKeyword:     "crm",
			wantExcludeCats: []string{"b2b_marketplace"},
		},
		{
			name:        "investor_discovery",
			query:       "Seed and Series A investors for AI SaaS startups in Europe",
			wantRole:    TargetRoleInvestor,
			wantRegion:  "eu",
			wantKeyword: "seed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := AnalyzePromptSmart(ctx, tc.query, nil)
			if p.IsLegacyDefault {
				t.Fatalf("AnalyzePromptSmart(%q) unexpectedly fell back to IsLegacyDefault", tc.query)
			}
			if gotRole := EffectiveTargetRole(p); gotRole != tc.wantRole {
				t.Fatalf("role = %q, want %q", gotRole, tc.wantRole)
			}
			if p.Geography.Region != tc.wantRegion {
				t.Fatalf("region = %q, want %q", p.Geography.Region, tc.wantRegion)
			}
			for _, c := range tc.wantCountries {
				if !slices.Contains(p.Geography.Countries, c) {
					t.Fatalf("countries = %v, missing %q", p.Geography.Countries, c)
				}
			}
			for _, c := range tc.wantCities {
				if !slices.Contains(p.Geography.Cities, c) {
					t.Fatalf("cities = %v, missing %q", p.Geography.Cities, c)
				}
			}
			if tc.wantRegion == "eu" || tc.wantRegion == "global" || tc.wantRegion == "us" {
				if slices.Contains(p.Geography.Countries, "India") {
					t.Fatalf("unexpected India country stamped for %q: %v", tc.query, p.Geography.Countries)
				}
			}
			hasKW := false
			for _, k := range p.ICPCriteria.Keywords {
				if strings.EqualFold(k, tc.wantKeyword) {
					hasKW = true
					break
				}
			}
			if !hasKW {
				t.Fatalf("keywords = %v, want %q", p.ICPCriteria.Keywords, tc.wantKeyword)
			}
			for _, cat := range tc.wantExcludeCats {
				if !slices.Contains(p.SourcePreferences.ExcludedCategories, cat) {
					t.Fatalf("ExcludedCategories = %v, missing %q", p.SourcePreferences.ExcludedCategories, cat)
				}
			}
		})
	}
}

func TestCleanEntityCandidate(t *testing.T) {
	cases := []struct {
		raw, src, url, wantName, wantCity string
	}{
		{"Life at Leena AI: Culture, Salary,", "review_site", "https://ambitionbox.com/overview/leena-ai-overview", "Leena AI", ""},
		{"Vaive Ai Financials", "registry:tofler", "https://www.tofler.in/vaive-ai", "Vaive Ai", ""},
		{"GIBots-Roots Innovation Labs Pvt Ltd in Pune, Maharashtra", "registry:exportersindia", "https://exportersindia.com/x", "GIBots-Roots Innovation Labs Pvt Ltd", "Pune"},
		{"(Hyd) SphinxHire.AI Private Limited", "linkedin", "", "SphinxHire.AI Private Limited", "Hyderabad"},
		{"Ardra Cloud Private Limited, Meerut", "registry:indiamart", "https://indiamart.com/x", "Ardra Cloud Private Limited", "Meerut"},
		{"Acme Cloud Solutions, Inc.", "directory", "", "Acme Cloud Solutions, Inc.", ""},
		{"Company Profile & FundingPrist University", "registry:tofler", "https://tofler.in/prist", "Prist University", ""},
		{"Company Profile and Funding NMIMS", "web_search", "", "NMIMS", ""},
	}
	for _, tc := range cases {
		gotName, gotCity := CleanEntityCandidate(tc.raw, tc.url, tc.src)
		if gotName != tc.wantName || gotCity != tc.wantCity {
			t.Errorf("CleanEntityCandidate(%q, %q) = (%q, %q), want (%q, %q)", tc.raw, tc.src, gotName, gotCity, tc.wantName, tc.wantCity)
		}
	}
}

func TestValidateEntityCandidateAcrossCases(t *testing.T) {
	prof := AnalyzePromptSmart(context.Background(), "AI SaaS startups in India", nil)

	reject := []struct {
		company, website string
	}{
		{"Bolingbrook, IL", ""},
		{"789 Startup", ""},
		{"33673 Ai Saas Concepts", ""},
		{"600 Saas Job Vacancies in India Remote", ""},
		{"Now", ""},
		{"Top Companies", ""},
		{"Job Posting Website", ""},
		{"Seedtable", "https://seedtable.com"},
		{"Upforge", "https://upforge.org"},
		{"Inc 42", "https://inc42.com"},
		{"mapi.shine.com", "https://mapi.shine.com"},
		{"Artificial Intelligence Software", ""},
		{"Big Data Services, Big Data Services Providers in India", ""},
		{"Recruitment Consultants in Hyderabad", ""},
		{"Indian ...", ""},
		{"Download Justdial App on Android and iOS", ""},
		{"IndiaAI Portal", "https://indiaai.gov.in"},
	}
	for _, tc := range reject {
		if ok, reason := ValidateEntityCandidate(tc.company, tc.website, "", prof); ok {
			t.Errorf("ValidateEntityCandidate(%q, %q) accepted (want rejection)", tc.company, tc.website)
		} else if reason == "" {
			t.Errorf("ValidateEntityCandidate(%q) rejected with empty reason", tc.company)
		}
	}

	accept := []struct {
		company, website string
	}{
		{"Leena AI", "https://leena.ai"},
		{"Sarvam AI", "https://sarvam.ai"},
		{"Saas Labs Software", "https://justcall.io"},
		{"HubSpot", "https://www.hubspot.com"},
		{"Palo Alto Networks", "https://www.paloaltonetworks.com"},
		{"Northwave Cyber Security", "https://www.northwave.nl"},
		{"Tata Consultancy Services", "https://www.tcs.com"},
	}
	for _, tc := range accept {
		if ok, reason := ValidateEntityCandidate(tc.company, tc.website, "", prof); !ok {
			t.Errorf("ValidateEntityCandidate(%q, %q) rejected as %q", tc.company, tc.website, reason)
		}
	}

	// Ensure listicle/job portal page titles fail VerifyWebsite even on non-blocklisted domains.
	listicleID := leadweb.PageIdentity{
		Title: "Top 100 AI SaaS Startups in India 2026 | Best Tools",
		H1:    "100 Best AI SaaS Companies",
	}
	if ok, _, reason, _ := VerifyWebsite("AI Startups", "https://someblog.example/ai", listicleID, prof); ok {
		t.Fatalf("expected listicle blog page to fail VerifyWebsite, got ok")
	} else if reason == "" {
		t.Fatal("expected non-empty reason for rejected editorial listicle page")
	}
}

func TestHardRequirementsAndAuditEntityRejections(t *testing.T) {
	prompt := "Find mid-market and enterprise companies in India with 200-2,000 employees that are actively hiring software engineers. Exclude: Recruitment agencies, Staffing firms, Job boards, Directories."
	p := AnalyzePromptSmart(t.Context(), prompt, nil)
	if p.HardRequirements.MinEmployees != 200 || p.HardRequirements.MaxEmployees != 2000 {
		t.Fatalf("expected 200..2000 employee bounds, got %+v", p.HardRequirements)
	}
	if !p.HardRequirements.RequireActiveHiring || !p.HardRequirements.ExcludeStaffing || !p.HardRequirements.ExcludeJobBoards {
		t.Fatalf("expected hiring and exclusion flags set, got %+v", p.HardRequirements)
	}
	for _, kw := range p.ICPCriteria.Keywords {
		if kw == "that" || kw == "are" || kw == "mid" || kw == "market" || kw == "employees" {
			t.Fatalf("generic stop word leaked into ICPCriteria.Keywords: %q", kw)
		}
	}

	if clean, _ := CleanEntityCandidate("Careers · Saaya", "https://saaya.ai", "web_search"); clean != "Saaya" {
		t.Fatalf("expected Careers · Saaya -> Saaya, got %q", clean)
	}
	if clean, _ := CleanEntityCandidate("NetApp, .", "https://netapp.com", "job_board"); clean != "NetApp" {
		t.Fatalf("expected NetApp, . -> NetApp, got %q", clean)
	}

	rejectCases := []struct {
		name, site, desc string
	}{
		{"Software Development Services", "https://andersenlab.com", "Scriptlet Solutions"},
		{"Web Design and Development Companies", "https://mamits.com", "Wolhm IT Solutions"},
		{"Software Engineering Services", "https://sessolutions.com", "Chenoa Information Services"},
		{"Careers & Engineering Roles", "https://lordist.in", "Join a high-performance firm"},
		{"October hiring trends in", "https://roberthalf.com", "The hiring tracker"},
		{"Hirastra", "https://hirastra.com", "Every open IT job and internship Hirastra has verified"},
		{"P2P Overseas Consultants", "https://p2poverseas.com", "Overseas consultants"},
	}
	for _, tc := range rejectCases {
		if ok, reason := ValidateEntityCandidate(tc.name, tc.site, tc.desc, p); ok {
			t.Fatalf("expected %q to be rejected, but passed", tc.name)
		} else if reason == "" {
			t.Fatalf("expected non-empty rejection reason for %q", tc.name)
		}
	}
}

func TestAudit39FalsePositiveRejections(t *testing.T) {
	p := AnalyzePromptSmart(t.Context(), "Find mid-market and enterprise companies in India with 200-2,000 employees actively hiring software engineers. Exclude job boards and staffing.", nil)
	fps := []string{
		"Popular Corporate Companies For Computer Software",
		"Companies Database India",
		"Companies Incorpated in India having status of: Active",
		"Companies Incorpated in India incorporated at RoC-Kolkata",
		"HR Head List, HR of Indian Companies, HR Contact Details",
		"Enterprise Application Development",
		"The future is yours to build",
		"H1B Jobs",
		"StocksMantra Blog",
		"Infostretch Corporation Jobs and",
		"YASH Technologies Jobs and",
	}
	for _, name := range fps {
		if ok, _ := ValidateEntityCandidate(name, "", "", p); ok {
			t.Fatalf("expected false positive %q to be rejected", name)
		}
	}
}

func TestSafeCommaCityExtraction(t *testing.T) {
	// Co-investor after comma must never populate City.
	name1, city1 := CleanEntityCandidate("Speciale Invest, Ideaspring Capital", "https://economictimes.indiatimes.com/x", "registry:economic_times")
	if name1 != "Speciale Invest" {
		t.Fatalf("expected Speciale Invest, got %q", name1)
	}
	if city1 != "" {
		t.Fatalf("expected empty city for co-investor comma, got %q", city1)
	}

	// Explicit city after comma should still extract City cleanly.
	name2, city2 := CleanEntityCandidate("Kae Capital, Mumbai", "https://tofler.in/x", "registry:tofler")
	if name2 != "Kae Capital" || city2 != "Mumbai" {
		t.Fatalf("expected (Kae Capital, Mumbai), got (%q, %q)", name2, city2)
	}

	// Legal suffix after comma must be preserved.
	name3, city3 := CleanEntityCandidate("Acme Ventures, Inc.", "https://example.com", "directory")
	if name3 != "Acme Ventures, Inc." || city3 != "" {
		t.Fatalf("expected (Acme Ventures, Inc., ''), got (%q, %q)", name3, city3)
	}
}

func TestStripPromotionalSuffix(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"REVA University offers 100+ programmes", "REVA University"},
		{"ABC Institute of Technology - Admissions Open 2026", "ABC Institute of Technology"},
		{"XYZ College | Top University in Pune", "XYZ College"},
		{"University of Delhi", "University of Delhi"},
		{"RV College of Engineering", "RV College of Engineering"},
	}
	for _, tc := range cases {
		got, _ := CleanEntityCandidate(tc.raw, "", "google_maps")
		if got != tc.want {
			t.Fatalf("CleanEntityCandidate(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
