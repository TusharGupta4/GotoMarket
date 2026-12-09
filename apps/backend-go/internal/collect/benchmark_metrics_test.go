package collect

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect/scrapers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

type benchTruth struct {
	name            string
	query           string
	groundTruth     map[string]string // lowercased canonical company -> expected official domain
	wrongForeignCo  map[string]bool   // lowercased company names from wrong geography
	mockSearches    func(q string) []leadweb.Hit
	mockPages       map[string]string
}

type benchMetrics struct {
	stored              int
	relevant            int
	nonCompanyFP        int
	duplicates          int
	websitesNonEmpty    int
	officialWebsites    int
	contactsPresent     int
	cleanContacts       int
	duration            time.Duration
}

func TestRepresentativeSearchBenchmarkMetrics(t *testing.T) {
	ctx := context.Background()

	cases := []benchTruth{
		{
			name:  "ai_saas_india",
			query: "AI SaaS startups in India",
			groundTruth: map[string]string{
				"sarvam ai": "sarvam.ai",
				"leena ai":  "leena.ai",
				"neysa ai":  "neysa.ai",
				"gushwork":  "gushwork.ai",
			},
			wrongForeignCo: map[string]bool{"bolingbrook, il": true},
			mockSearches: func(q string) []leadweb.Hit {
				ql := strings.ToLower(q)
				switch {
				case strings.Contains(ql, "site:naukri.com") || strings.Contains(ql, "foundit.in") || strings.Contains(ql, "indeed.com"):
					return []leadweb.Hit{
						{Title: "AI Jobs In India - Naukri.com", Href: "https://www.naukri.com/ai-jobs-in-india", Body: "3,000 Startup Job Vacancies in India"},
						{Title: "See 789 startup jobs in India | Index Ventures", Href: "https://indexventures.com/jobs", Body: "press@indexventures.com"},
						{Title: "Senior ML Engineer at Neysa AI - Naukri.com", Href: "https://www.naukri.com/job-listings-senior-ml-engineer-neysa-ai", Body: "AI SaaS cloud startup in Mumbai"},
					}
				case strings.Contains(ql, "site:ambitionbox.com"):
					return []leadweb.Hit{
						{Title: "Life at Leena AI: Culture, Salary,", Href: "https://www.ambitionbox.com/overview/leena-ai-overview", Body: "Enterprise AI SaaS assistant in Gurgaon."},
						{Title: "Gushwork Reviews", Href: "https://www.ambitionbox.com/reviews/gushwork-reviews", Body: "AI SaaS workflow startup in Bangalore."},
					}
				case strings.Contains(ql, "site:indiamart.com") || strings.Contains(ql, "site:exportersindia.com") || strings.Contains(ql, "site:sulekha.com"):
					return []leadweb.Hit{
						{Title: "Artificial Intelligence Software in Bengaluru", Href: "https://www.indiamart.com/ai-software", Body: "customercare@indiamart.com +91-9696969696"},
						{Title: "Bolingbrook, IL", Href: "https://us.sulekha.com/bolingbrook-il", Body: "events@sulekha.com"},
					}
				case strings.Contains(ql, "leena ai") && strings.Contains(ql, "official"):
					return []leadweb.Hit{{Title: "Leena AI | Official", Href: "https://leena.ai", Body: "AI SaaS platform"}}
				case strings.Contains(ql, "neysa ai") && strings.Contains(ql, "official"):
					return []leadweb.Hit{{Title: "Neysa AI | Official", Href: "https://neysa.ai", Body: "AI cloud SaaS in Mumbai"}}
				case strings.Contains(ql, "gushwork") && strings.Contains(ql, "official"):
					return []leadweb.Hit{{Title: "Gushwork | Official", Href: "https://gushwork.ai", Body: "AI SaaS platform in Bangalore"}}
				default:
					return []leadweb.Hit{
						{Title: "Seedtable", Href: "https://seedtable.com/ai-startups", Body: "hello@seedtablesupport.com Top startups directory"},
						{Title: "Inc 42 - 33673 AI SaaS Concepts", Href: "https://inc42.com/ai-saas", Body: "editor@inc42.com"},
						{Title: "Sarvam AI | Sovereign AI SaaS", Href: "https://sarvam.ai", Body: "Generative AI SaaS platform in Bangalore, India."},
						{Title: "Leena AI | Enterprise AI SaaS", Href: "https://leena.ai", Body: "Conversational AI SaaS in Gurgaon, India."},
					}
				}
			},
			mockPages: map[string]string{
				"https://sarvam.ai":   `<html><head><title>Sarvam AI - Enterprise AI SaaS</title></head><body><h1>Sarvam AI</h1><p>Generative AI SaaS in Bangalore, India. hello@sarvam.ai +91 80 4111 2233</p></body></html>`,
				"https://leena.ai":    `<html><head><title>Leena AI - Enterprise AI SaaS</title></head><body><h1>Leena AI</h1><p>Enterprise AI SaaS in India. sales@leena.ai +91 124 400 9988</p></body></html>`,
				"https://neysa.ai":    `<html><head><title>Neysa AI - AI Cloud SaaS</title></head><body><h1>Neysa AI</h1><p>AI SaaS platform in Mumbai, India. contact@neysa.ai +91 22 4000 1111</p></body></html>`,
				"https://gushwork.ai": `<html><head><title>Gushwork - AI SaaS Workflows</title></head><body><h1>Gushwork</h1><p>AI SaaS workflows in Bangalore. founders@gushwork.ai +91 80 4999 0000</p></body></html>`,
			},
		},
		{
			name:  "crm_software_usa",
			query: "CRM software companies in the USA",
			groundTruth: map[string]string{
				"hubspot":     "hubspot.com",
				"hubspot crm": "hubspot.com",
				"close crm":   "close.com",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "HubSpot | CRM Software Platform", Href: "https://www.hubspot.com", Body: "CRM software company headquartered in Cambridge, United States."},
					{Title: "Close CRM | Sales CRM for Startups", Href: "https://close.com", Body: "CRM software in USA."},
					{Title: "Desi CRM India", Href: "https://desicrm.in", Body: "CRM provider in Mumbai, India."},
					{Title: "Top 10 CRM Software Companies in USA", Href: "https://capterra.com/crm-software", Body: "support@capterra.com"},
				}
			},
			mockPages: map[string]string{
				"https://www.hubspot.com": `<html><head><title>HubSpot CRM</title></head><body><h1>HubSpot</h1><p>CRM software in the United States. sales@hubspot.com</p></body></html>`,
				"https://close.com":       `<html><head><title>Close CRM</title></head><body><h1>Close CRM</h1><p>Sales CRM software in USA. hello@close.com</p></body></html>`,
				"https://desicrm.in":      `<html><head><title>Desi CRM India</title></head><body><h1>Desi CRM</h1><p>Mumbai CRM provider info@desicrm.in</p></body></html>`,
			},
		},
		{
			name:  "cybersecurity_europe",
			query: "Cybersecurity startups in Europe",
			groundTruth: map[string]string{
				"northwave cyber security": "northwave.nl",
				"secura":                   "secura.com",
				"secura cybersecurity":     "secura.com",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Northwave Cyber Security", Href: "https://northwave.nl", Body: "European cybersecurity startup in Netherlands."},
					{Title: "Secura | European Cybersecurity", Href: "https://secura.com", Body: "Cybersecurity startup across Europe."},
					{Title: "Mumbai Cyber Defense", Href: "https://mumbaicyber.in", Body: "Indian security provider"},
					{Title: "Cybersecurity Assessments", Href: "https://example.org/security-audit", Body: "Security testing solutions"},
				}
			},
			mockPages: map[string]string{
				"https://northwave.nl":   `<html><head><title>Northwave Cyber Security</title></head><body><h1>Northwave Cyber Security</h1><p>Cybersecurity company in Europe. info@northwave.nl</p></body></html>`,
				"https://secura.com":     `<html><head><title>Secura Cybersecurity</title></head><body><h1>Secura</h1><p>Cybersecurity assessments in Europe. contact@secura.com</p></body></html>`,
				"https://mumbaicyber.in": `<html><head><title>Mumbai Cyber Defense</title></head><body><h1>Mumbai Cyber</h1><p>India info@mumbaicyber.in</p></body></html>`,
			},
		},
		{
			name:  "logistics_india",
			query: "Logistics companies in India",
			groundTruth: map[string]string{
				"delhivery":           "delhivery.com",
				"delhivery logistics": "delhivery.com",
				"shadowfax":           "shadowfax.in",
				"shadowfax logistics": "shadowfax.in",
			},
			mockSearches: func(q string) []leadweb.Hit {
				ql := strings.ToLower(q)
				if strings.Contains(ql, "shadowfax") && strings.Contains(ql, "official") {
					return []leadweb.Hit{{Title: "Shadowfax Logistics | Official Website", Href: "https://shadowfax.in", Body: "Logistics delivery network in India."}}
				}
				return []leadweb.Hit{
					{Title: "Delhivery | Logistics India", Href: "https://www.delhivery.com", Body: "Integrated logistics and supply chain company in India."},
					{Title: "Shadowfax Logistics in Bengaluru", Href: "https://www.indiamart.com/shadowfax", Body: "customercare@indiamart.com +91-9696969696"},
					{Title: "Logistics Companies in India", Href: "https://justdial.com/logistics", Body: "justdial directory"},
				}
			},
			mockPages: map[string]string{
				"https://www.delhivery.com": `<html><head><title>Delhivery Logistics</title></head><body><h1>Delhivery</h1><p>Logistics and freight delivery across India. support@delhivery.com</p></body></html>`,
				"https://shadowfax.in":      `<html><head><title>Shadowfax Logistics</title></head><body><h1>Shadowfax</h1><p>Hyperlocal logistics company in India. hello@shadowfax.in</p></body></html>`,
			},
		},
		{
			name:  "healthtech_global",
			query: "Healthcare technology companies",
			groundTruth: map[string]string{
				"health catalyst": "healthcatalyst.com",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Health Catalyst | Healthcare Technology", Href: "https://healthcatalyst.com", Body: "Clinical data and healthcare technology platform."},
					{Title: "Job Posting Website", Href: "https://apnajob.in/healthcare", Body: "query@apnajob.in"},
				}
			},
			mockPages: map[string]string{
				"https://healthcatalyst.com": `<html><head><title>Health Catalyst</title></head><body><h1>Health Catalyst</h1><p>Healthcare technology and analytics software. info@healthcatalyst.com</p></body></html>`,
			},
		},
		{
			name:  "icp_customer_profile",
			query: "We built an AI recruitment platform automating screening. Find SaaS companies hiring engineers in Austin as customers.",
			groundTruth: map[string]string{
				"acme cloud": "acmecloud.io",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Acme Cloud | Engineering SaaS in Austin", Href: "https://acmecloud.io", Body: "SaaS platform hiring software engineers in Austin."},
					{Title: "Top 10 SaaS Companies in Austin", Href: "https://builtinaustin.com/saas", Body: "editorial list"},
				}
			},
			mockPages: map[string]string{
				"https://acmecloud.io": `<html><head><title>Acme Cloud</title></head><body><h1>Acme Cloud</h1><p>Austin SaaS platform hiring software engineers. careers@acmecloud.io</p></body></html>`,
			},
		},
		{
			name:  "competitor_discovery",
			query: "Competitors to Freshworks CRM",
			groundTruth: map[string]string{
				"pipedrive":     "pipedrive.com",
				"pipedrive crm": "pipedrive.com",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Pipedrive | Sales CRM Software", Href: "https://www.pipedrive.com", Body: "Sales CRM competitor to Freshworks CRM."},
					{Title: "G2 - Compare Freshworks CRM Alternatives", Href: "https://www.g2.com/products/freshsales/competitors", Body: "reviews"},
				}
			},
			mockPages: map[string]string{
				"https://www.pipedrive.com": `<html><head><title>Pipedrive CRM</title></head><body><h1>Pipedrive</h1><p>CRM sales software platform. sales@pipedrive.com</p></body></html>`,
			},
		},
		{
			name:  "investor_discovery",
			query: "Seed investors for AI SaaS startups in India",
			groundTruth: map[string]string{
				"peak horizon ventures": "peakhorizon.vc",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Peak Horizon Ventures | Seed VC", Href: "https://peakhorizon.vc", Body: "Seed stage venture capital fund investing in AI SaaS in India."},
					{Title: "Startup India Portal", Href: "https://startupindia.gov.in", Body: "government portal"},
				}
			},
			mockPages: map[string]string{
				"https://peakhorizon.vc": `<html><head><title>Peak Horizon Ventures</title></head><body><h1>Peak Horizon Ventures</h1><p>Venture capital fund backing Seed AI and SaaS founders in India. pitch@peakhorizon.vc</p></body></html>`,
			},
		},
	}

	evalMode := func(modern bool) benchMetrics {
		var tot benchMetrics
		start := time.Now()
		for _, tc := range cases {
			w := &profMockWeb{searches: tc.mockSearches, pages: tc.mockPages}
			knobs := DefaultKnobs()
			knobs.ModernProfiles = modern
			r := &Runner{
				Web: w, Discovery: &profMockDiscovery{placesByCity: map[string][]scrapers.Place{}},
				Sources: profMockSources{enabled: map[string]bool{
					"duckduckgo": true, "directories": true, "job_boards": true, "registry_sources": true,
					"naukri": true, "ambitionbox": true, "indiamart": true, "exportersindia": true, "sulekha": true,
				}},
				Enrich: profMockEnrich{},
				Knobs:  knobs,
				NewLLM: func() LLM { return profMockLLM{} },
				Sleep:  noSleep,
			}
			st := &fakeStore{}
			if err := r.Process(ctx, Job{ID: "bench_" + tc.name, Query: tc.query, WorkspaceID: "ws1", Ledger: newFakeLedger(0), Store: st, Emit: &fakeEmitter{}}); err != nil {
				t.Fatalf("bench %s (modern=%v) failed: %v", tc.name, modern, err)
			}
			seen := map[string]bool{}
			for _, l := range st.upserts {
				tot.stored++
				low := strings.ToLower(l.Company)
				if seen[low] {
					tot.duplicates++
				}
				seen[low] = true
				wantDom, isRel := tc.groundTruth[low]
				if isRel || (tc.name == "investor_discovery" && l.Source == "investor_seed") {
					tot.relevant++
				} else {
					tot.nonCompanyFP++
					if modern {
						t.Logf("MODERN UNEXPECTED [%s]: company=%q site=%q email=%q phone=%q src=%q score=%d prov=%s",
							tc.name, l.Company, l.Website, l.Email, l.Phone, l.Source, l.Score, l.FieldProvenance)
					}
				}
				if l.Website != "" {
					tot.websitesNonEmpty++
					if (isRel && strings.Contains(strings.ToLower(l.Website), wantDom)) ||
						(tc.name == "investor_discovery" && l.Source == "investor_seed") {
						tot.officialWebsites++
					}
				}
				if l.Email != "" || l.Phone != "" {
					tot.contactsPresent++
					clean := true
					if l.Email != "" && (leadweb.IsPlatformOrDirectoryDomain(emailDomain(l.Email)) || leadweb.IsGenericSystemEmail(l.Email) || (wantDom != "" && !leadweb.SameOrganizationDomain(emailDomain(l.Email), wantDom))) {
						clean = false
					}
					if l.Phone == "+91-9696969696" || l.Phone == "9700-318-318" {
						clean = false
					}
					if clean && isRel {
						tot.cleanContacts++
					}
				}
			}
		}
		tot.duration = time.Since(start)
		return tot
	}

	base := evalMode(false)
	impr := evalMode(true)

	pct := func(n, d int) float64 {
		if d == 0 {
			return 0
		}
		return 100 * float64(n) / float64(d)
	}
	t.Logf("BENCHMARK BASELINE (ModernProfiles=false): stored=%d relevant=%d non_company_or_offtarget=%d dups=%d precision=%.1f%% fp_rate=%.1f%% dup_rate=%.1f%% web_acc=%.1f%% contact_acc=%.1f%% elapsed=%s",
		base.stored, base.relevant, base.nonCompanyFP, base.duplicates,
		pct(base.relevant, base.stored), pct(base.nonCompanyFP, base.stored), pct(base.duplicates, base.stored),
		pct(base.officialWebsites, base.websitesNonEmpty), pct(base.cleanContacts, base.contactsPresent), base.duration)
	t.Logf("BENCHMARK IMPROVED (ModernProfiles=true):  stored=%d relevant=%d non_company_or_offtarget=%d dups=%d precision=%.1f%% fp_rate=%.1f%% dup_rate=%.1f%% web_acc=%.1f%% contact_acc=%.1f%% elapsed=%s",
		impr.stored, impr.relevant, impr.nonCompanyFP, impr.duplicates,
		pct(impr.relevant, impr.stored), pct(impr.nonCompanyFP, impr.stored), pct(impr.duplicates, impr.stored),
		pct(impr.officialWebsites, impr.websitesNonEmpty), pct(impr.cleanContacts, impr.contactsPresent), impr.duration)

	if impr.stored == 0 || impr.relevant < 10 {
		t.Fatalf("improved recall too low: stored=%d relevant=%d", impr.stored, impr.relevant)
	}
	if impr.nonCompanyFP != 0 {
		t.Fatalf("improved pipeline leaked %d non-company/off-target leads", impr.nonCompanyFP)
	}
	if impr.duplicates != 0 {
		t.Fatalf("improved pipeline produced %d duplicates", impr.duplicates)
	}
	if impr.websitesNonEmpty == 0 || impr.officialWebsites != impr.websitesNonEmpty {
		t.Fatalf("official website accuracy %d/%d != 100%%", impr.officialWebsites, impr.websitesNonEmpty)
	}
	if impr.contactsPresent == 0 || impr.cleanContacts != impr.contactsPresent {
		t.Fatalf("contact attribution accuracy %d/%d != 100%%", impr.cleanContacts, impr.contactsPresent)
	}
}
