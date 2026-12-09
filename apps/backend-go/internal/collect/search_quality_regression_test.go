package collect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect/scrapers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func newModernRunner(w Web, d Discovery, s Sources, e Enrichers) *Runner {
	knobs := DefaultKnobs()
	knobs.ModernProfiles = true
	return &Runner{
		Web:       w,
		Discovery: d,
		Sources:   s,
		Enrich:    e,
		Knobs:     knobs,
		NewLLM:    func() LLM { return profMockLLM{} },
		Sleep:     noSleep,
	}
}

func TestPipelineQualityRegressionAcrossSearchTypes(t *testing.T) {
	ctx := context.Background()

	t.Run("ai_saas_startups_india_rejects_portals_jobs_locations_keeps_real_startups", func(t *testing.T) {
		w := &profMockWeb{
			searches: func(q string) []leadweb.Hit {
				ql := strings.ToLower(q)
				switch {
				case strings.Contains(ql, "site:ambitionbox.com"):
					return []leadweb.Hit{
						{Title: "Life at Leena AI: Culture, Salary, Benefits", Href: "https://www.ambitionbox.com/overview/leena-ai-overview", Body: "AI SaaS HR automation startup in Gurgaon. 4.3/5 rating."},
						{Title: "Gushwork Reviews in Bangalore", Href: "https://www.ambitionbox.com/reviews/gushwork-reviews", Body: "AI SaaS workflow automation startup in Bangalore."},
					}
				case strings.Contains(ql, "site:naukri.com") || strings.Contains(ql, "foundit.in") || strings.Contains(ql, "indeed.com"):
					return []leadweb.Hit{
						{Title: "AI Jobs In India - Naukri.com", Href: "https://www.naukri.com/ai-jobs-in-india", Body: "3,000 Startup Job Vacancies in India."},
						{Title: "Ai Based Startup Jobs - Naukri.com", Href: "https://www.naukri.com/ai-based-startup-jobs", Body: "600 Saas Job Vacancies in India Remote."},
						{Title: "See 789 startup jobs in India | Index Ventures", Href: "https://indexventures.com/jobs", Body: "Top Companies Hiring press@indexventures.com"},
						{Title: "Senior AI Engineer at Neysa AI - Naukri.com", Href: "https://www.naukri.com/job-listings-senior-ai-engineer-neysa-ai", Body: "AI cloud SaaS startup hiring ML engineers in Mumbai."},
					}
				case strings.Contains(ql, "site:tofler.in"):
					return []leadweb.Hit{
						{Title: "Vaive Ai Financials", Href: "https://www.tofler.in/vaive-ai-financials", Body: "support@tofler.in financial report for Vaive Ai."},
						{Title: "Lentra Ai Financials", Href: "https://www.tofler.in/lentra-ai-financials", Body: "AI SaaS lending platform. Contact support@tofler.in"},
					}
				case strings.Contains(ql, "site:indiamart.com") || strings.Contains(ql, "site:exportersindia.com") || strings.Contains(ql, "site:sulekha.com"):
					return []leadweb.Hit{
						{Title: "Artificial Intelligence Software in Bengaluru, Karnataka", Href: "https://www.indiamart.com/proddetail/ai-software.html", Body: "customercare@indiamart.com +91-9696969696"},
						{Title: "SwitchOn in Bengaluru", Href: "https://www.exportersindia.com/switchon-bengaluru/", Body: "Industrial AI SaaS quality platform. Helpline: 9700-318-318"},
						{Title: "Flowace ai in Navi Mumbai Maharashtra", Href: "https://www.exportersindia.com/flowace-ai/", Body: "AI productivity SaaS startup. Call 9700-318-318"},
						{Title: "Bolingbrook, IL", Href: "https://us.sulekha.com/bolingbrook-il", Body: "events@sulekha.com local listings"},
					}
				case strings.Contains(ql, "sarvam ai") && strings.Contains(ql, "official website"):
					return []leadweb.Hit{{Title: "Sarvam AI | Official Website", Href: "https://sarvam.ai", Body: "Sovereign AI SaaS platform in India."}}
				case strings.Contains(ql, "leena ai") && strings.Contains(ql, "official website"):
					return []leadweb.Hit{{Title: "Leena AI | Enterprise AI SaaS", Href: "https://leena.ai", Body: "AI work assistant SaaS for enterprises."}}
				case strings.Contains(ql, "neysa ai") && strings.Contains(ql, "official website"):
					return []leadweb.Hit{{Title: "Neysa AI | AI Acceleration Cloud", Href: "https://neysa.ai", Body: "AI cloud SaaS startup in India."}}
				case strings.Contains(ql, "switchon") && strings.Contains(ql, "official website"):
					return []leadweb.Hit{{Title: "SwitchOn | AI Visual Inspection SaaS", Href: "https://switchon.io", Body: "Deep-tech AI SaaS startup in Bengaluru."}}
				case strings.Contains(ql, "gushwork") && strings.Contains(ql, "official website"):
					return []leadweb.Hit{{Title: "Gushwork | AI Agents for B2B", Href: "https://gushwork.ai", Body: "AI SaaS marketing agents."}}
				case strings.Contains(ql, "lentra ai") && strings.Contains(ql, "official website"):
					return []leadweb.Hit{{Title: "Lentra AI | Cloud Lending SaaS", Href: "https://lentra.ai", Body: "AI SaaS platform for banks in India."}}
				default:
					return []leadweb.Hit{
						{Title: "Seedtable - Top 100 AI Startups", Href: "https://seedtable.com/best-ai-startups", Body: "hello@seedtablesupport.com list of AI startups"},
						{Title: "Inc 42 - 33673 AI SaaS Concepts in India", Href: "https://inc42.com/startups/ai-saas", Body: "editor@inc42.com Indian startups listicle"},
						{Title: "Now | HDFC Bank", Href: "https://now.hdfcbank.com", Body: "Apply now"},
						{Title: "Sarvam AI | Sovereign AI SaaS in India", Href: "https://sarvam.ai", Body: "Sarvam AI builds enterprise generative AI SaaS in Bangalore."},
						{Title: "Leena AI | Conversational AI SaaS", Href: "https://leena.ai", Body: "Leena AI enterprise AI SaaS platform in India."},
					}
				}
			},
			pages: map[string]string{
				"https://sarvam.ai":   `<html><head><title>Sarvam AI - Enterprise Generative AI SaaS</title></head><body><h1>Sarvam AI</h1><p>Generative AI SaaS platform in India. Contact hello@sarvam.ai or +91 80 4111 2233. Also info@activecampaign.com</p></body></html>`,
				"https://leena.ai":    `<html><head><title>Leena AI - Enterprise AI Assistant SaaS</title></head><body><h1>Leena AI</h1><p>AI SaaS platform in Gurgaon, India. Contact sales@leena.ai | +91 124 400 9988</p></body></html>`,
				"https://neysa.ai":    `<html><head><title>Neysa AI - AI Cloud & SaaS Platform</title></head><body><h1>Neysa AI</h1><p>AI cloud SaaS startup in Mumbai, India. Reach us at contact@neysa.ai</p></body></html>`,
				"https://switchon.io": `<html><head><title>SwitchOn - Industrial AI SaaS</title></head><body><h1>SwitchOn</h1><p>AI SaaS startup in Bengaluru. Email hello@switchon.io</p></body></html>`,
				"https://gushwork.ai": `<html><head><title>Gushwork - AI SaaS Workflows</title></head><body><h1>Gushwork</h1><p>AI SaaS platform in Bangalore. Contact founders@gushwork.ai</p></body></html>`,
				"https://lentra.ai":   `<html><head><title>Lentra AI - Digital Lending AI SaaS</title></head><body><h1>Lentra AI</h1><p>AI SaaS fintech infrastructure in Pune, India. Email hello@lentra.ai</p></body></html>`,
			},
		}
		src := profMockSources{enabled: map[string]bool{
			"duckduckgo": true, "directories": true, "job_boards": true, "registry_sources": true,
			"ambitionbox": true, "naukri": true, "tofler": true,
			"indiamart": true, "exportersindia": true, "sulekha": true,
		}}
		r := newModernRunner(w, &profMockDiscovery{}, src, profMockEnrich{})
		led := newFakeLedger(0)
		st := &fakeStore{}
		em := &fakeEmitter{}

		if err := r.Process(ctx, Job{ID: "saas1", Query: "AI SaaS startups in India", WorkspaceID: "ws1", Ledger: led, Store: st, Emit: em}); err != nil {
			t.Fatalf("Process failed: %v", err)
		}
		if len(st.upserts) < 4 {
			var names []string
			for _, l := range st.upserts {
				names = append(names, l.Company+"("+l.Website+"|"+l.Source+"|"+l.Email+")")
			}
			t.Fatalf("expected >= 4 clean verified startups stored, got %d: %v | stages: %+v", len(st.upserts), names, led.stages)
		}

		badNames := []string{"seedtable", "inc 42", "bolingbrook", "ai jobs", "ai based startup", "789 startup", "now", "artificial intelligence software", "life at leena", "financials", "33673"}
		seenNames := map[string]bool{}
		for _, l := range st.upserts {
			low := strings.ToLower(l.Company)
			if seenNames[low] {
				t.Fatalf("duplicate company stored: %q", l.Company)
			}
			seenNames[low] = true
			for _, bad := range badNames {
				if strings.Contains(low, bad) {
					t.Fatalf("noise candidate %q leaked into stored results (source=%s website=%s)", l.Company, l.Source, l.Website)
				}
			}
			if leadweb.IsPlatformOrDirectoryDomain(l.Website) {
				t.Fatalf("directory/platform domain persisted as website on %q: %q", l.Company, l.Website)
			}
			if l.Email != "" && (leadweb.IsPlatformOrDirectoryDomain(emailDomain(l.Email)) || strings.Contains(l.Email, "activecampaign")) {
				t.Fatalf("third-party/directory email attributed to %q: %q", l.Company, l.Email)
			}
			if l.Phone == "9700-318-318" || l.Phone == "+91-9696969696" {
				t.Fatalf("shared directory helpline phone kept on %q: %q", l.Company, l.Phone)
			}
			if l.Score < 30 {
				t.Fatalf("stored lead %q has unqualified score %d", l.Company, l.Score)
			}
		}
		if !seenNames["leena ai"] {
			t.Fatalf("expected cleaned 'Leena AI' from review_sites/web to be retained and deduplicated; stored=%v", seenNames)
		}
	})

	t.Run("us_crm_and_europe_cybersecurity_respect_target_geography", func(t *testing.T) {
		for _, tc := range []struct {
			query      string
			wantComp   string
			wantDom    string
			foreignCo  string
			foreignDom string
			foreignCty string
		}{
			{
				query:      "CRM software companies in the USA",
				wantComp:   "Close CRM",
				wantDom:    "close.com",
				foreignCo:  "Desi CRM Systems",
				foreignDom: "desicrm.in",
				foreignCty: "Mumbai",
			},
			{
				query:      "Cybersecurity startups in Europe",
				wantComp:   "Northwave Cyber Security",
				wantDom:    "northwave.nl",
				foreignCo:  "Pune SecLabs",
				foreignDom: "puneseclabs.co.in",
				foreignCty: "India",
			},
		} {
			w := &profMockWeb{
				searches: func(q string) []leadweb.Hit {
					if strings.Contains(strings.ToLower(q), "naukri") || strings.Contains(strings.ToLower(q), "ambitionbox") {
						t.Errorf("non-India search %q queried India-only portal: %q", tc.query, q)
					}
					return []leadweb.Hit{
						{Title: tc.wantComp + " | Official Website", Href: "https://" + tc.wantDom, Body: tc.query + " official platform."},
						{Title: tc.foreignCo, Href: "https://" + tc.foreignDom, Body: tc.query + " vendor in " + tc.foreignCty},
					}
				},
				pages: map[string]string{
					"https://" + tc.wantDom:    `<html><head><title>` + tc.wantComp + `</title></head><body><h1>` + tc.wantComp + `</h1><p>` + tc.query + ` solution. Contact hello@` + tc.wantDom + `</p></body></html>`,
					"https://" + tc.foreignDom: `<html><head><title>` + tc.foreignCo + `</title></head><body><h1>` + tc.foreignCo + `</h1><p>Located in ` + tc.foreignCty + `</p></body></html>`,
				},
			}
			r := newModernRunner(w, &profMockDiscovery{}, profMockSources{enabled: map[string]bool{"duckduckgo": true}}, profMockEnrich{})
			st := &fakeStore{}
			if err := r.Process(ctx, Job{ID: "geo_" + tc.wantDom, Query: tc.query, WorkspaceID: "ws1", Ledger: newFakeLedger(0), Store: st, Emit: &fakeEmitter{}}); err != nil {
				t.Fatalf("%s failed: %v", tc.query, err)
			}
			if len(st.upserts) != 1 || st.upserts[0].Company != tc.wantComp {
				t.Fatalf("%s stored = %v, want only %q", tc.query, st.upserts, tc.wantComp)
			}
			if st.upserts[0].City == "India" {
				t.Fatalf("%s wrongly stamped City='India'", tc.query)
			}
		}
	})

	t.Run("logistics_india_healthtech_global_competitors_and_investors", func(t *testing.T) {
		queries := []struct {
			query   string
			company string
			domain  string
			email   string
			body    string
		}{
			{"Logistics companies in India", "Delhivery", "delhivery.com", "contact@delhivery.com", "Logistics and supply chain fulfillment network in India."},
			{"Healthcare technology companies", "Health Catalyst", "healthcatalyst.com", "info@healthcatalyst.com", "Healthcare technology and clinical analytics platform."},
			{"Competitors to Freshworks CRM", "Pipedrive", "pipedrive.com", "sales@pipedrive.com", "CRM software alternative to Freshworks for sales teams."},
			{"Seed investors for AI SaaS startups in India", "Peak Horizon Ventures", "peakhorizon.vc", "pitch@peakhorizon.vc", "Seed stage venture capital fund investing in AI SaaS startups in India."},
		}
		for _, tc := range queries {
			w := &profMockWeb{
				searches: func(q string) []leadweb.Hit {
					return []leadweb.Hit{
						{Title: tc.company + " | Official Website", Href: "https://" + tc.domain, Body: tc.body},
						{Title: "Top 10 " + tc.query, Href: "https://seedtable.com/list", Body: "hello@seedtable.com"},
					}
				},
				pages: map[string]string{
					"https://" + tc.domain: `<html><head><title>` + tc.company + `</title></head><body><h1>` + tc.company + `</h1><p>` + tc.body + ` Email: ` + tc.email + `</p></body></html>`,
				},
			}
			r := newModernRunner(w, &profMockDiscovery{
				placesByCity: map[string][]scrapers.Place{},
			}, profMockSources{enabled: map[string]bool{"duckduckgo": true}}, profMockEnrich{})
			st := &fakeStore{}
			if err := r.Process(ctx, Job{ID: "gen_" + tc.domain, Query: tc.query, WorkspaceID: "ws1", Ledger: newFakeLedger(0), Store: st, Emit: &fakeEmitter{}}); err != nil {
				t.Fatalf("%s failed: %v", tc.query, err)
			}
			var matched *Lead
			for _, u := range st.upserts {
				if u.Company == tc.company {
					matched = u
				}
				if strings.Contains(strings.ToLower(u.Company), "top 10 ") {
					t.Fatalf("%s leaked listicle %q into stored leads", tc.query, u.Company)
				}
			}
			if matched == nil {
				t.Fatalf("%s stored = %v, want company %q present", tc.query, st.upserts, tc.company)
			}
			var prov map[string]any
			if err := json.Unmarshal([]byte(matched.FieldProvenance), &prov); err != nil {
				t.Fatalf("%s missing valid FieldProvenance JSON: %v", tc.query, err)
			}
			if verified, _ := prov["website_verified"].(bool); !verified {
				t.Fatalf("%s expected website_verified=true, got %v", tc.query, prov)
			}
		}
	})
}

func TestSharedContactAndGeoHygieneUnit(t *testing.T) {
	// 1. Repeated unverified portal phone shared by even 2 distinct companies must be stripped.
	l1 := &Lead{Company: "SwitchOn", Phone: "9700-318-318", PhoneProvider: "directory_unverified"}
	l2 := &Lead{Company: "Flowace ai", Phone: "9700-318-318", PhoneProvider: "directory_unverified"}
	dedupRepeatedContacts([]*Lead{l1, l2})
	if l1.Phone != "" || l2.Phone != "" {
		t.Fatalf("expected shared helpline across 2 leads to be cleared, got %q / %q", l1.Phone, l2.Phone)
	}

	// 2. FindDecisionMakersForLead on non-India EU profile must NOT append "India".
	euProf := searchprofile.AnalyzePromptSmart(context.Background(), "Cybersecurity startups in Europe", nil)
	var queriesSeen []string
	w := &profMockWeb{
		searches: func(q string) []leadweb.Hit {
			queriesSeen = append(queriesSeen, q)
			return nil
		},
	}
	FindDecisionMakersForLead(context.Background(), w, noSleep, &Lead{Company: "Northwave Cyber Security", SearchProfile: euProf}, 2)
	for _, q := range queriesSeen {
		if strings.Contains(q, "India") {
			t.Fatalf("EU decision-maker query wrongly contained 'India': %q", q)
		}
	}

	// 3. EnrichEmails on profile lead rejects third-party off-domain snippet email.
	saasProf := searchprofile.AnalyzePromptSmart(context.Background(), "AI SaaS startups in India", nil)
	ew := &profMockWeb{
		searches: func(string) []leadweb.Hit {
			return []leadweb.Hit{{Title: "Partner Press", Href: "https://indexventures.com", Body: "press@indexventures.com"}}
		},
	}
	lead := &Lead{Company: "Sarvam AI", Website: "https://sarvam.ai", SearchProfile: saasProf}
	EnrichEmails(context.Background(), ew, profMockEnrich{}, lead)
	if strings.Contains(lead.Email, "indexventures.com") {
		t.Fatalf("off-domain third-party snippet email leaked into lead: %q", lead.Email)
	}
}
