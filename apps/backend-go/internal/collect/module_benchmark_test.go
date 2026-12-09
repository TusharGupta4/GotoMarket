package collect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect/scrapers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

type moduleBenchCase struct {
	module       string
	name         string
	query        string
	groundTruth  map[string]string
	mockSearches func(q string) []leadweb.Hit
	mockPages    map[string]string
}

type moduleBenchMetrics struct {
	module                 string
	stored                 int
	genuineEntities        int
	intentRelevant         int
	officialWebsites       int
	websitesNonEmpty       int
	cleanContacts          int
	contactsPresent        int
	hardCriteriaVerified   int
	hardCriteriaApplicable int
	falsePositives         int
	duplicates             int
	recallHits             int
	recallExpected         int
	partialMislabeledFull  int
	duration               time.Duration
}

// TestMultiModuleSearchQualityBenchmark measures the eight acceptance metrics separately
// for Customer, Investor, Competitor, Partner, and General Company Search fixtures.
// Results are fixture-based; they do not claim live-search accuracy.
func TestMultiModuleSearchQualityBenchmark(t *testing.T) {
	ctx := context.Background()
	cases := []moduleBenchCase{
		{
			module: searchprofile.TargetRoleCustomer,
			name:   "customer_icp",
			query:  "We built an AI recruitment platform automating screening. Find SaaS companies hiring engineers in Austin as customers.",
			groundTruth: map[string]string{
				"acme cloud": "acmecloud.io",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Acme Cloud | Engineering SaaS in Austin", Href: "https://acmecloud.io", Body: "SaaS platform hiring software engineers in Austin."},
					{Title: "Top 10 SaaS Companies in Austin", Href: "https://builtinaustin.com/saas", Body: "editorial list"},
					{Title: "Careers · Join Our Team", Href: "https://jobs.example/careers", Body: "we're hiring"},
				}
			},
			mockPages: map[string]string{
				"https://acmecloud.io": `<html><head><title>Acme Cloud</title></head><body><h1>Acme Cloud</h1><p>Austin SaaS platform hiring software engineers. careers@acmecloud.io</p></body></html>`,
			},
		},
		{
			module: searchprofile.TargetRoleInvestor,
			name:   "investor_discovery",
			query:  "Seed investors for AI SaaS startups in India",
			groundTruth: map[string]string{
				"peak horizon ventures": "peakhorizon.vc",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "Peak Horizon Ventures | Seed VC", Href: "https://peakhorizon.vc", Body: "Seed stage venture capital fund investing in AI SaaS in India. Our portfolio."},
					{Title: "Neysa AI raises Series A", Href: "https://neysa.ai", Body: "AI SaaS startup. We raised Series A funding."},
					{Title: "Top 10 VC Firms in India", Href: "https://inc42.com/vc-list", Body: "investor listicle"},
					{Title: "Startup India Portal", Href: "https://startupindia.gov.in", Body: "government portal"},
				}
			},
			mockPages: map[string]string{
				"https://peakhorizon.vc": `<html><head><title>Peak Horizon Ventures</title></head><body><h1>Peak Horizon Ventures</h1><p>Venture capital fund backing Seed AI and SaaS founders in India. Our portfolio includes AI startups. pitch@peakhorizon.vc india@peakhorizon.vc</p></body></html>`,
				"https://neysa.ai":       `<html><head><title>Neysa AI</title></head><body><h1>Neysa AI</h1><p>AI SaaS startup. We raised Series A. contact@neysa.ai</p></body></html>`,
			},
		},
		{
			module: searchprofile.TargetRoleCompetitor,
			name:   "competitor_discovery",
			query:  "Competitors to Freshworks CRM",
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
			module: searchprofile.TargetRolePartner,
			name:   "partner_discovery",
			query:  "Channel partners and system integrators for SaaS in India",
			groundTruth: map[string]string{
				"cloudbridge integrators": "cloudbridge.io",
			},
			mockSearches: func(q string) []leadweb.Hit {
				return []leadweb.Hit{
					{Title: "CloudBridge Integrators | SaaS Reseller", Href: "https://cloudbridge.io", Body: "System integrator and technology partner for SaaS in India."},
					{Title: "Top IT Partners Directory", Href: "https://clutch.co/it-services", Body: "directory"},
				}
			},
			mockPages: map[string]string{
				"https://cloudbridge.io": `<html><head><title>CloudBridge Integrators</title></head><body><h1>CloudBridge Integrators</h1><p>Channel partner and system integrator for SaaS platforms in India. partners@cloudbridge.io</p></body></html>`,
			},
		},
		{
			module: "general",
			name:   "general_company_search",
			query:  "Logistics companies in India",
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
	}

	var all []moduleBenchMetrics
	startAll := time.Now()
	for _, tc := range cases {
		m := runModuleBenchCase(t, ctx, tc)
		all = append(all, m)
		t.Logf("MODULE[%s/%s]: stored=%d genuine=%d intent=%d web=%d/%d contact=%d/%d hard=%d/%d fp=%d dups=%d recall=%d/%d partial_mislabel=%d elapsed=%s",
			tc.module, tc.name, m.stored, m.genuineEntities, m.intentRelevant,
			m.officialWebsites, m.websitesNonEmpty, m.cleanContacts, m.contactsPresent,
			m.hardCriteriaVerified, m.hardCriteriaApplicable, m.falsePositives, m.duplicates,
			m.recallHits, m.recallExpected, m.partialMislabeledFull, m.duration)
	}

	var tot moduleBenchMetrics
	for _, m := range all {
		tot.stored += m.stored
		tot.genuineEntities += m.genuineEntities
		tot.intentRelevant += m.intentRelevant
		tot.officialWebsites += m.officialWebsites
		tot.websitesNonEmpty += m.websitesNonEmpty
		tot.cleanContacts += m.cleanContacts
		tot.contactsPresent += m.contactsPresent
		tot.hardCriteriaVerified += m.hardCriteriaVerified
		tot.hardCriteriaApplicable += m.hardCriteriaApplicable
		tot.falsePositives += m.falsePositives
		tot.duplicates += m.duplicates
		tot.recallHits += m.recallHits
		tot.recallExpected += m.recallExpected
		tot.partialMislabeledFull += m.partialMislabeledFull
	}
	tot.duration = time.Since(startAll)

	pct := func(n, d int) float64 {
		if d == 0 {
			return 0
		}
		return 100 * float64(n) / float64(d)
	}
	precision := pct(tot.genuineEntities, tot.stored)
	fpRate := pct(tot.falsePositives, tot.stored)
	t.Logf("MULTI-MODULE TOTAL: precision=%.1f%% fp_rate=%.1f%% dup_rate=%.1f%% web_acc=%.1f%% contact_acc=%.1f%% hard_verify=%.1f%% recall=%.1f%% partial_mislabel=%d elapsed=%s",
		precision, fpRate, pct(tot.duplicates, tot.stored),
		pct(tot.officialWebsites, tot.websitesNonEmpty), pct(tot.cleanContacts, tot.contactsPresent),
		pct(tot.hardCriteriaVerified, tot.hardCriteriaApplicable), pct(tot.recallHits, tot.recallExpected),
		tot.partialMislabeledFull, tot.duration)

	if tot.stored == 0 {
		t.Fatal("no leads stored across modules")
	}
	if precision < 90 {
		t.Fatalf("genuine entity precision %.1f%% < 90%% target", precision)
	}
	if fpRate > 5 {
		t.Fatalf("false-positive rate %.1f%% > 5%% target", fpRate)
	}
	if tot.duplicates != 0 {
		t.Fatalf("duplicates=%d, want 0", tot.duplicates)
	}
	if tot.partialMislabeledFull != 0 {
		t.Fatalf("partially qualified mislabeled as fully qualified: %d", tot.partialMislabeledFull)
	}
	if tot.websitesNonEmpty > 0 && tot.officialWebsites != tot.websitesNonEmpty {
		t.Fatalf("official website accuracy %d/%d != 100%%", tot.officialWebsites, tot.websitesNonEmpty)
	}
	if tot.contactsPresent > 0 && tot.cleanContacts != tot.contactsPresent {
		t.Fatalf("contact attribution accuracy %d/%d != 100%%", tot.cleanContacts, tot.contactsPresent)
	}
}

func runModuleBenchCase(t *testing.T, ctx context.Context, tc moduleBenchCase) moduleBenchMetrics {
	t.Helper()
	start := time.Now()
	w := &profMockWeb{searches: tc.mockSearches, pages: tc.mockPages}
	knobs := DefaultKnobs()
	knobs.ModernProfiles = true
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
	if err := r.Process(ctx, Job{ID: "modbench_" + tc.name, Query: tc.query, WorkspaceID: "ws1", Ledger: newFakeLedger(0), Store: st, Emit: &fakeEmitter{}}); err != nil {
		t.Fatalf("module bench %s failed: %v", tc.name, err)
	}

	m := moduleBenchMetrics{module: tc.module, recallExpected: uniqueDomainCount(tc.groundTruth), duration: time.Since(start)}
	seen := map[string]bool{}
	hitDomains := map[string]bool{}
	for _, l := range st.upserts {
		m.stored++
		low := strings.ToLower(l.Company)
		if seen[low] {
			m.duplicates++
		}
		seen[low] = true
		wantDom, isRel := tc.groundTruth[low]
		if isRel || (tc.module == "investor" && l.Source == "investor_seed") {
			m.genuineEntities++
			m.intentRelevant++
			if wantDom != "" {
				hitDomains[wantDom] = true
			}
		} else {
			m.falsePositives++
			t.Logf("UNEXPECTED [%s/%s]: company=%q site=%q email=%q score=%d prov=%s",
				tc.module, tc.name, l.Company, l.Website, l.Email, l.Score, l.FieldProvenance)
		}
		if l.Website != "" {
			m.websitesNonEmpty++
			if (isRel && strings.Contains(strings.ToLower(l.Website), wantDom)) ||
				(tc.module == "investor" && l.Source == "investor_seed") {
				m.officialWebsites++
			}
		}
		if l.Email != "" || l.Phone != "" {
			m.contactsPresent++
			clean := true
			if l.Email != "" && (leadweb.IsPlatformOrDirectoryDomain(emailDomain(l.Email)) || leadweb.IsGenericSystemEmail(l.Email) || (wantDom != "" && !leadweb.SameOrganizationDomain(emailDomain(l.Email), wantDom))) {
				clean = false
			}
			if l.Phone == "+91-9696969696" || l.Phone == "9700-318-318" {
				clean = false
			}
			if clean && isRel {
				m.cleanContacts++
			}
		}
		state, criteria := parseQualProv(l.FieldProvenance)
		hardN, hardOK := countHardCriteria(criteria)
		if hardN > 0 {
			m.hardCriteriaApplicable += hardN
			m.hardCriteriaVerified += hardOK
		}
		if state == "qualified" {
			for _, stv := range criteria {
				if stv == "unknown" || stv == "contradicted" {
					m.partialMislabeledFull++
					break
				}
			}
		}
	}
	m.recallHits = len(hitDomains)
	return m
}

func uniqueDomainCount(gt map[string]string) int {
	seen := map[string]bool{}
	for _, d := range gt {
		if d != "" {
			seen[d] = true
		}
	}
	return len(seen)
}

func parseQualProv(raw string) (state string, criteria map[string]string) {
	criteria = map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return "", criteria
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return "", criteria
	}
	if s, ok := m["qualification_state"].(string); ok {
		state = s
	}
	switch c := m["criteria_status"].(type) {
	case map[string]any:
		for k, v := range c {
			if s, ok := v.(string); ok {
				criteria[k] = s
			}
		}
	}
	return state, criteria
}

func countHardCriteria(criteria map[string]string) (total, verified int) {
	for k, v := range criteria {
		if k == "official_website" {
			continue
		}
		total++
		if v == "verified" {
			verified++
		}
	}
	return total, verified
}
