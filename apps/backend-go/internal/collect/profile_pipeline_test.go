package collect

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/collect/scrapers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/llm"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

type profMockWeb struct {
	mu       sync.Mutex
	queries  []string
	searches func(q string) []leadweb.Hit
	pages    map[string]string
}

func (m *profMockWeb) Search(_ context.Context, q string, n int) []leadweb.Hit {
	m.mu.Lock()
	m.queries = append(m.queries, q)
	m.mu.Unlock()
	if m.searches == nil {
		return nil
	}
	hits := m.searches(q)
	if n > 0 && len(hits) > n {
		return hits[:n]
	}
	return hits
}

func (m *profMockWeb) Fetch(_ context.Context, url string, _ int, _ time.Duration) (string, bool) {
	if m.pages == nil {
		return "", false
	}
	if html, ok := m.pages[url]; ok {
		return html, html != ""
	}
	if html, ok := m.pages[strings.TrimRight(url, "/")]; ok {
		return html, html != ""
	}
	return "", false
}

type profMockDiscovery struct {
	placesByCity map[string][]scrapers.Place
	dmsByCompany map[string][]scrapers.Person
}

func (d *profMockDiscovery) Maps(_ context.Context, _, city string, n int) ([]scrapers.Place, error) {
	if d.placesByCity == nil {
		return nil, nil
	}
	out := d.placesByCity[strings.ToLower(city)]
	if out == nil {
		out = d.placesByCity["default"]
	}
	if n > 0 && len(out) > n {
		return out[:n], nil
	}
	return out, nil
}

func (d *profMockDiscovery) DecisionMakers(_ context.Context, company string, n int) ([]scrapers.Person, error) {
	if d.dmsByCompany == nil {
		return nil, nil
	}
	out := d.dmsByCompany[strings.ToLower(company)]
	if n > 0 && len(out) > n {
		return out[:n], nil
	}
	return out, nil
}

type profMockSources struct {
	enabled map[string]bool
}

func (s profMockSources) Enabled(_ context.Context, id string) bool {
	if s.enabled == nil {
		return true
	}
	return s.enabled[id]
}

func (s profMockSources) HealthDisabled(context.Context) map[string]bool { return nil }

type profMockEnrich struct {
	crossLinked map[string]map[string]any
}

func (profMockEnrich) Waterfall(context.Context, string, *Lead) error { return nil }
func (profMockEnrich) Deliverability(_ context.Context, _ string, l *Lead) (bool, string, bool) {
	if l.Email == "" {
		return false, "", true
	}
	if l.EmailConfidence == "website_verified" {
		return true, "website_verified", true
	}
	return true, l.EmailConfidence, true
}
func (e profMockEnrich) Provider(_ context.Context, _, name string, l *Lead) (ProviderResult, error) {
	if name == "crosslinked" && e.crossLinked != nil {
		if m, ok := e.crossLinked[l.Company]; ok {
			return ProviderResult{Success: true, Fields: m}, nil
		}
		lowCo := strings.ToLower(l.Company)
		for k, m := range e.crossLinked {
			if strings.Contains(lowCo, strings.ToLower(k)) {
				return ProviderResult{Success: true, Fields: m}, nil
			}
		}
	}
	return ProviderResult{}, nil
}
func (profMockEnrich) HasMX(context.Context, string) bool { return true }
func (profMockEnrich) PickBestEmail(context.Context, []string) (string, string, *bool) {
	return "", "", nil
}
func (profMockEnrich) VerifyEmail(context.Context, string) *bool { return nil }
func (profMockEnrich) Disposable(string) bool                    { return false }

type profMockLLM struct{}

func (profMockLLM) ExtractJSON(context.Context, string, string, int) (map[string]any, error) {
	return nil, context.DeadlineExceeded
}
func (profMockLLM) Usage() llm.TokenUsage { return llm.TokenUsage{} }

func newProfileTestRunner(w Web, d Discovery, s Sources, e Enrichers) *Runner {
	knobs := DefaultKnobs()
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

func TestPipelineScenario1_ICloudEMSCollegesAsCustomers(t *testing.T) {
	prof := searchprofile.PresetEducationICloudEMS()
	prof.Geography.Cities = []string{"Pune"}

	w := &profMockWeb{
		searches: func(q string) []leadweb.Hit {
			return []leadweb.Hit{
				{Title: "COEP Technological University | Official Website", Href: "https://www.coep.ac.in", Body: "Autonomous public university in Pune offering engineering degrees."},
				{Title: "MIT World Peace University Pune - Admissions", Href: "https://mitwpu.edu.in", Body: "Private university in Pune. Email: covidhelpdesk@mitwpu.edu.in"},
				{Title: "University Grants Commission (UGC)", Href: "https://www.ugc.gov.in", Body: "Statutory body coordinating higher education standards."},
				{Title: "Government Aided Colleges in Pune", Href: "https://dtemaharashtra.gov.in/aided", Body: "Directory listing of government aided colleges."},
				{Title: "Top 10 Engineering Colleges in Pune", Href: "https://www.shiksha.com/b-tech/colleges-pune", Body: "Compare rankings, fees, cutoffs on Shiksha."},
				{Title: "Accurate Engineering Co Pvt Ltd", Href: "https://www.accurateindia.com", Body: "Precision gauging and industrial manufacturing in Pune."},
			}
		},
		pages: map[string]string{
			"https://www.coep.ac.in": `<html><head><title>COEP Technological University, Pune</title><meta name="description" content="Premier autonomous engineering university in Pune with NAAC accreditation."></head><body><h1>COEP Technological University</h1><p>Registrar Office: registrar@coep.ac.in | +91-20-25507000</p></body></html>`,
			"https://mitwpu.edu.in":  `<html><head><title>MIT World Peace University Pune | Official Website</title><meta name="description" content="Private engineering and management university in Pune."></head><body><h1>MIT World Peace University</h1><p>Admissions: admissions@mitwpu.edu.in</p></body></html>`,
			"https://www.accurateindia.com": `<html><head><title>Accurate Engineering Co Pvt Ltd</title></head><body><p>Industrial manufacturing company.</p></body></html>`,
		},
	}
	disc := &profMockDiscovery{
		placesByCity: map[string][]scrapers.Place{
			"pune": {
				{Company: "Symbiosis Institute of Technology", Website: "https://www.sitpune.edu.in", Phone: "+91 20 2811 6300", City: "Pune", Source: "google_maps"},
				{Company: "Accurate Engineering Co Pvt Ltd", Website: "https://www.accurateindia.com", City: "Pune", Source: "google_maps"},
			},
		},
	}
	w.pages["https://www.sitpune.edu.in"] = `<html><head><title>Symbiosis Institute of Technology, Pune</title></head><body><h1>Symbiosis Institute of Technology</h1><p>Engineering institute under Symbiosis International University. Contact director@sitpune.edu.in</p></body></html>`

	src := profMockSources{enabled: map[string]bool{
		"duckduckgo": true, "google_maps": true, "google_search": true, "shiksha": true, "collegedunia": true,
	}}
	enrich := profMockEnrich{
		crossLinked: map[string]map[string]any{
			"COEP Technological University": {
				"contact_person":  "Dr. Sunil Bhirud",
				"contact_title":   "Vice Chancellor",
				"decision_makers": `[{"name":"Dr. Sunil Bhirud","title":"Vice Chancellor"}]`,
			},
		},
	}

	r := newProfileTestRunner(w, disc, src, enrich)
	led := newFakeLedger(0)
	st := &fakeStore{}
	em := &fakeEmitter{}

	prompt := "iCloudEMS higher education ERP looking for private universities, deemed universities, and engineering colleges in Pune as customers"
	err := r.Process(context.Background(), Job{
		ID: "edu1", Query: prompt, WorkspaceID: "ws1", Profile: prof, Ledger: led, Store: st, Emit: em,
	})
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if len(st.upserts) == 0 {
		t.Fatal("expected qualified institutions to be stored")
	}

	seen := map[string]*Lead{}
	for _, l := range st.upserts {
		seen[strings.ToLower(l.Company)] = l
		if strings.Contains(strings.ToLower(l.Specialization), "looking for private universities") {
			t.Fatalf("Specialization leaked raw prompt for %q: %q", l.Company, l.Specialization)
		}
		if strings.Contains(strings.ToLower(l.Company), "grants commission") ||
			strings.Contains(strings.ToLower(l.Company), "government aided") ||
			strings.Contains(strings.ToLower(l.Company), "accurate engineering") ||
			strings.Contains(strings.ToLower(l.Company), "top 10 engineering") {
			t.Fatalf("non-institution leaked into stored leads: %q", l.Company)
		}
	}
	var coep, mit *Lead
	for k, l := range seen {
		if strings.Contains(k, "coep technological university") {
			coep = l
		}
		if strings.Contains(k, "mit world peace university") {
			mit = l
		}
	}
	if coep == nil {
		t.Fatalf("expected COEP Technological University in upserts, got %v", seen)
	} else {
		if coep.Email != "registrar@coep.ac.in" || coep.EmailConfidence != "website_verified" {
			t.Fatalf("COEP email/confidence = %q / %q", coep.Email, coep.EmailConfidence)
		}
		if coep.ContactPerson != "Dr. Sunil Bhirud" {
			t.Fatalf("COEP ContactPerson = %q", coep.ContactPerson)
		}
	}
	if mit == nil || mit.Email != "admissions@mitwpu.edu.in" {
		t.Fatalf("expected MIT WPU with verified admissions email (no covidhelpdesk), got %+v", mit)
	}
}

func TestPipelineScenario2_AIRecruitmentPlatformCustomers(t *testing.T) {
	prompt := "We built an AI recruitment platform that automates technical screening and interviews. Find mid-size technology companies hiring software engineers in Bangalore as potential customers."
	w := &profMockWeb{
		searches: func(q string) []leadweb.Hit {
			return []leadweb.Hit{
				{Title: "Acme Cloud Systems — Enterprise Cloud & AI Infrastructure", Href: "https://acmecloud.io", Body: "We are hiring senior Go & ML software engineers in Bangalore."},
				{Title: "NovaFin Core Tech — Engineering Careers & Platform", Href: "https://novafin.tech", Body: "Scaling engineering teams in Bangalore, hiring backend engineers."},
				{Title: "Top 10 Recruitment Agencies in Bangalore", Href: "https://blog.recruitinglist.example/top-10", Body: "Compare staffing firms and HR blogs."},
				{Title: "Senior Software Engineer Job Opening — Stealth", Href: "https://examplejobs.com/job/123", Body: "Job description and salary for developers."},
			}
		},
		pages: map[string]string{
			"https://acmecloud.io": `<html><head><title>Acme Cloud Systems | Cloud Platform</title><meta name="description" content="B2B software and cloud platform in Bangalore actively hiring engineers."></head><body><h1>Acme Cloud Systems</h1><p>Tech careers and engineering team: talent@acmecloud.io | info@acmecloud.io</p></body></html>`,
			"https://novafin.tech": `<html><head><title>NovaFin Core Tech</title><meta name="description" content="Software engineering and fintech platform hiring developers in Bangalore."></head><body><h1>NovaFin Core Tech</h1><p>Careers & talent office: careers@novafin.tech</p></body></html>`,
		},
	}
	disc := &profMockDiscovery{
		placesByCity: map[string][]scrapers.Place{
			"bangalore": {
				{Company: "Acme Cloud Systems", Website: "https://acmecloud.io", Phone: "+91 80 4000 1111", City: "Bangalore", Source: "google_maps"},
			},
		},
	}
	enrich := profMockEnrich{
		crossLinked: map[string]map[string]any{
			"Acme Cloud Systems": {
				"contact_person":  "Priya Nair",
				"contact_title":   "Head of Talent Acquisition",
				"decision_makers": `[{"name":"Priya Nair","title":"Head of Talent Acquisition"}]`,
			},
		},
	}
	src := profMockSources{enabled: map[string]bool{
		"duckduckgo": true, "google_maps": true, "google_search": true, "linkedin_companies": true, "naukri": true,
	}}

	r := newProfileTestRunner(w, disc, src, enrich)
	led := newFakeLedger(0)
	st := &fakeStore{}
	err := r.Process(context.Background(), Job{
		ID: "rec1", Query: prompt, WorkspaceID: "ws1", Ledger: led, Store: st, Emit: &fakeEmitter{},
	})
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if len(st.upserts) == 0 {
		t.Fatal("expected hiring technology companies to be stored as customers")
	}
	var gotAcme bool
	for _, l := range st.upserts {
		if strings.Contains(strings.ToLower(l.Company), "top 10 recruitment") ||
			strings.Contains(strings.ToLower(l.Company), "job opening") {
			t.Fatalf("non-company listicle/job post leaked into customer leads: %q", l.Company)
		}
		if strings.Contains(strings.ToLower(l.Specialization), "we built") ||
			strings.Contains(strings.ToLower(l.Description), "automates technical screening") {
			t.Fatalf("lead %q leaked raw prompt into Specialization/Description: spec=%q desc=%q", l.Company, l.Specialization, l.Description)
		}
		if !strings.HasPrefix(l.Specialization, "Customer") {
			t.Fatalf("expected Customer specialization tag, got %q", l.Specialization)
		}
		if strings.EqualFold(l.Company, "Acme Cloud Systems") {
			gotAcme = true
			if l.Email == "" || l.EmailConfidence != "website_verified" {
				t.Fatalf("Acme Cloud email/conf = %q / %q", l.Email, l.EmailConfidence)
			}
			if l.ContactPerson != "Priya Nair" {
				t.Fatalf("Acme Cloud ContactPerson = %q, want Priya Nair", l.ContactPerson)
			}
		}
	}
	if !gotAcme {
		t.Fatal("expected Acme Cloud Systems to qualify and persist")
	}
}

func TestPipelineScenario3_AIEdTechStartupInvestors(t *testing.T) {
	prompt := "We are an AI EdTech startup building adaptive tutors and raising Seed and Series A funding. Find venture capital funds and angel investors in Bangalore and San Francisco."
	w := &profMockWeb{
		searches: func(q string) []leadweb.Hit {
			return []leadweb.Hit{
				{Title: "Peak Horizon Ventures | Seed & Series A AI & EdTech Fund", Href: "https://peakhorizon.vc", Body: "Venture capital firm investing in AI and EdTech startups at Seed and Series A."},
				{Title: "LearnSpark Angel Network", Href: "https://learnspark.angels", Body: "Syndicate of angel investors backing EdTech and AI founders."},
				{Title: "Bangalore Engineering College", Href: "https://blrcollege.ac.in", Body: "Private engineering college admissions in Bangalore."},
				{Title: "Top 15 VC Firms Investing in EdTech", Href: "https://inc42.com/buzz/top-vc-edtech", Body: "News article listing investors."},
			}
		},
		pages: map[string]string{
			"https://peakhorizon.vc": `<html><head><title>Peak Horizon Ventures | Seed & Series A Venture Capital</title><meta name="description" content="VC fund in Bangalore & San Francisco investing in AI and EdTech founders."></head><body><h1>Peak Horizon Ventures</h1><p>Send deck: pitch@peakhorizon.vc | info@peakhorizon.vc</p></body></html>`,
			"https://learnspark.angels": `<html><head><title>LearnSpark Angel Network</title><meta name="description" content="Pre-Seed and Seed angel syndicate focused on EdTech & AI."></head><body><h1>LearnSpark Angel Network</h1><p>Deals: deals@learnspark.angels</p></body></html>`,
			"https://blrcollege.ac.in": `<html><head><title>Bangalore Engineering College</title></head><body><p>B.Tech admissions and campus placements.</p></body></html>`,
		},
	}
	disc := &profMockDiscovery{}
	enrich := profMockEnrich{
		crossLinked: map[string]map[string]any{
			"Peak Horizon Ventures": {
				"contact_person":  "Vikram Mehta",
				"contact_title":   "Managing Partner",
				"decision_makers": `[{"name":"Vikram Mehta","title":"Managing Partner"}]`,
			},
		},
	}
	src := profMockSources{enabled: map[string]bool{
		"duckduckgo": true, "google_search": true, "crunchbase": true, "tracxn": true, "linkedin_companies": true, "indiamart": true,
	}}

	r := newProfileTestRunner(w, disc, src, enrich)
	led := newFakeLedger(0)
	st := &fakeStore{}
	err := r.Process(context.Background(), Job{
		ID: "inv1", Query: prompt, WorkspaceID: "ws1", Ledger: led, Store: st, Emit: &fakeEmitter{},
	})
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if len(st.upserts) == 0 {
		t.Fatal("expected VC/angel investor funds to be stored")
	}

	var gotPeak bool
	for _, l := range st.upserts {
		if strings.Contains(strings.ToLower(l.Company), "college") ||
			strings.Contains(strings.ToLower(l.Company), "top 15 vc") {
			t.Fatalf("non-investor leaked into investor results: %q", l.Company)
		}
		if !strings.HasPrefix(l.Specialization, "Investor") {
			t.Fatalf("expected Investor specialization prefix, got %q for %q", l.Specialization, l.Company)
		}
		if strings.EqualFold(l.Company, "Peak Horizon Ventures") {
			gotPeak = true
			if l.Email != "pitch@peakhorizon.vc" {
				t.Fatalf("Peak Horizon email = %q, want pitch@peakhorizon.vc", l.Email)
			}
			if l.Score < 70 {
				t.Fatalf("Peak Horizon investor score = %d, expected >= 70", l.Score)
			}
			if l.ContactPerson != "Vikram Mehta" {
				t.Fatalf("Peak Horizon ContactPerson = %q", l.ContactPerson)
			}
		}
	}
	if !gotPeak {
		t.Fatal("expected Peak Horizon Ventures to qualify and persist")
	}
}

func TestPipelineScenario4_DualCustomersAndInvestorsSeparated(t *testing.T) {
	prompt := "We built an AI EdTech campus assessment platform for engineering colleges. Find both potential customers and Seed investors in Bangalore."
	w := &profMockWeb{
		searches: func(q string) []leadweb.Hit {
			low := strings.ToLower(q)
			if strings.Contains(low, "venture") || strings.Contains(low, "vc") || strings.Contains(low, "angel") || strings.Contains(low, "seed") || strings.Contains(low, "investor") {
				return []leadweb.Hit{
					{Title: "Summit Seed Ventures", Href: "https://summitseed.vc", Body: "Seed venture capital fund investing in AI and EdTech."},
				}
			}
			return []leadweb.Hit{
				{Title: "RV College of Engineering", Href: "https://rvce.edu.in", Body: "Autonomous engineering college in Bangalore offering B.E. and MBA."},
			}
		},
		pages: map[string]string{
			"https://rvce.edu.in": `<html><head><title>RV College of Engineering, Bangalore</title><meta name="description" content="Autonomous engineering institution in Bangalore."></head><body><h1>RV College of Engineering</h1><p>Principal Office: principal@rvce.edu.in</p></body></html>`,
			"https://summitseed.vc": `<html><head><title>Summit Seed Ventures | Early Stage VC</title><meta name="description" content="Seed venture capital fund backing AI and EdTech founders."></head><body><h1>Summit Seed Ventures</h1><p>Investments: pitch@summitseed.vc</p></body></html>`,
		},
	}
	disc := &profMockDiscovery{}
	src := profMockSources{enabled: map[string]bool{
		"duckduckgo": true, "google_search": true, "crunchbase": true, "collegedunia": true, "linkedin_companies": true,
	}}
	r := newProfileTestRunner(w, disc, src, profMockEnrich{})
	led := newFakeLedger(0)
	st := &fakeStore{}

	err := r.Process(context.Background(), Job{
		ID: "dual1", Query: prompt, WorkspaceID: "ws1", Ledger: led, Store: st, Emit: &fakeEmitter{},
	})
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	var hasCustomer, hasInvestor bool
	for _, l := range st.upserts {
		var prov map[string]any
		_ = json.Unmarshal([]byte(l.FieldProvenance), &prov)
		switch prov["target_type"] {
		case searchprofile.TargetRoleCustomer:
			hasCustomer = true
			if !strings.HasPrefix(l.Specialization, "Customer") {
				t.Fatalf("customer lead %q missing Customer specialization: %q", l.Company, l.Specialization)
			}
		case searchprofile.TargetRoleInvestor:
			hasInvestor = true
			if !strings.HasPrefix(l.Specialization, "Investor") {
				t.Fatalf("investor lead %q missing Investor specialization: %q", l.Company, l.Specialization)
			}
		}
	}
	if !hasCustomer || !hasInvestor {
		t.Fatalf("expected clearly separated customer AND investor leads from dual prompt; got customer=%v investor=%v (%d upserts)", hasCustomer, hasInvestor, len(st.upserts))
	}
}
