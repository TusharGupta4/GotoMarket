package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/companyintel"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/identity"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadsread"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

type intelTestTransport struct {
	mu     sync.Mutex
	routes map[string]string
	delay  time.Duration
}

func (t *intelTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.delay > 0 {
		time.Sleep(t.delay)
	}
	u := req.URL.String()
	t.mu.Lock()
	body, ok := t.routes[u]
	t.mu.Unlock()
	if !ok {
		return &http.Response{
			StatusCode: 404,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("not found")),
			Request:    req,
		}, nil
	}
	ctype := "text/html; charset=utf-8"
	if strings.HasSuffix(u, "/robots.txt") {
		ctype = "text/plain"
	}
	return &http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": []string{ctype}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

type intelStubExtractor struct {
	calls atomic.Int32
	resp  map[string]any
}

func (s *intelStubExtractor) ExtractJSON(_ context.Context, _, _ string, _ int) (map[string]any, error) {
	s.calls.Add(1)
	return s.resp, nil
}

func withWS(req *http.Request, ws string) *http.Request {
	return req.WithContext(identity.ContextWithWorkspace(req.Context(), identity.WorkspaceCtx{WorkspaceID: ws, Role: "admin"}))
}

func TestLeadCompanyIntelligenceHTTPFlowAndDeduplication(t *testing.T) {
	site := "https://acmeintel.io"
	rt := &intelTestTransport{
		delay: 35 * time.Millisecond,
		routes: map[string]string{
			"https://acmeintel.io/robots.txt": "User-agent: *\nAllow: /\n",
			"https://acmeintel.io/": `<html><head><title>Acme Intel</title></head><body><main>
				<h1>Acme Intel</h1>
				<p>Acme Intel provides B2B SaaS workflow automation for enterprise RevOps teams.</p>
				<a href="/products">Products</a>
				<a href="/security">Security</a>
			</main></body></html>`,
			"https://acmeintel.io/products": `<html><head><title>Products</title></head><body><main>
				<h1>Products</h1>
				<p>Acme Studio automates multi-step revenue workflows across Salesforce.</p>
			</main></body></html>`,
			"https://acmeintel.io/security": `<html><head><title>Security</title></head><body><main>
				<h1>Security</h1>
				<p>Acme Intel is SOC 2 Type II certified.</p>
			</main></body></html>`,
		},
	}
	fetcher := leadweb.NewFetcher(nil, nil, nil, "", nil)
	fetcher.SetRawHTTP(&http.Client{Transport: rt})

	ext := &intelStubExtractor{
		resp: map[string]any{
			"business_model": []any{
				map[string]any{
					"value":      "B2B SaaS workflow automation",
					"source_url": "https://acmeintel.io/",
					"quote":      "Acme Intel provides B2B SaaS workflow automation for enterprise RevOps teams.",
				},
			},
			"products": []any{
				map[string]any{
					"value":      "Acme Studio",
					"details":    "Automates multi-step revenue workflows",
					"source_url": "https://acmeintel.io/products",
					"quote":      "Acme Studio automates multi-step revenue workflows across Salesforce.",
				},
			},
			"certifications_and_compliance": []any{
				map[string]any{
					"value":      "SOC 2 Type II",
					"source_url": "https://acmeintel.io/security",
					"quote":      "Acme Intel is SOC 2 Type II certified.",
				},
			},
			"services": []any{
				map[string]any{
					"value":      "Enterprise RevOps consulting",
					"source_url": "https://acmeintel.io/",
					"quote":      "not verbatim",
					"inferred":   true,
				},
			},
		},
	}

	memStore := companyintel.NewMemoryStore()
	memStore.BindLeadEntity("ws-a", 10, "ent_10")

	leadStore := &fakeLeadStore{
		leads: map[int64]*leadsread.Lead{
			10: leadFrom(t, map[string]any{"id": 10, "company": "Acme Intel", "website": site}),
		},
	}
	h := &llmRoutes{
		store:         leadStore,
		intelStore:    memStore,
		intelFetcher:  fetcher,
		intelInflight: map[string]*intelFlight{},
		newLLM: func(context.Context, string) llmBundle {
			return llmBundle{Intel: ext}
		},
	}

	// 1. Before analysis: GET /api/lead/10/intelligence returns status=not_analyzed.
	reqGet0 := withWS(httptest.NewRequest(http.MethodGet, "/api/lead/10/intelligence", nil), "ws-a")
	reqGet0.SetPathValue("lead_id", "10")
	recGet0 := httptest.NewRecorder()
	h.leadIntelligence(recGet0, reqGet0)
	if recGet0.Code != http.StatusOK {
		t.Fatalf("GET before analysis status = %d, want 200", recGet0.Code)
	}
	var before leadIntelligenceResponse
	if err := json.Unmarshal(recGet0.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before.Status != "not_analyzed" || before.Cached {
		t.Fatalf("expected not_analyzed empty state, got %+v", before)
	}

	// 2. Two concurrent POST /api/lead/10/enrich?action=company_intelligence
	//    requests coalesce into ONE crawl + ONE LLM extraction call.
	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := withWS(httptest.NewRequest(http.MethodPost, "/api/lead/10/enrich?action=company_intelligence", nil), "ws-a")
			req.SetPathValue("lead_id", "10")
			rec := httptest.NewRecorder()
			h.leadEnrich(rec, req)
			recs[idx] = rec
		}(i)
	}
	wg.Wait()

	if ext.calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced LLM call for duplicate concurrent requests, got %d", ext.calls.Load())
	}
	for i, rec := range recs {
		if rec.Code != http.StatusOK {
			t.Fatalf("POST[%d] status = %d, want 200", i, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"step":"result"`) || !strings.Contains(body, `"step":"done"`) || !strings.Contains(body, `"Acme Studio"`) {
			t.Fatalf("POST[%d] missing expected SSE frames: %s", i, body)
		}
	}

	// 3. GET /api/lead/10/intelligence now returns cached persisted result.
	reqGet1 := withWS(httptest.NewRequest(http.MethodGet, "/api/lead/10/intelligence", nil), "ws-a")
	reqGet1.SetPathValue("lead_id", "10")
	recGet1 := httptest.NewRecorder()
	h.leadIntelligence(recGet1, reqGet1)
	if recGet1.Code != http.StatusOK {
		t.Fatalf("GET after analysis status = %d", recGet1.Code)
	}
	var after leadIntelligenceResponse
	if err := json.Unmarshal(recGet1.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if !after.Cached || after.Status != "complete" || len(after.Verified.Products) != 1 || len(after.Verified.CertificationsAndCompliance) != 1 {
		t.Fatalf("unexpected GET response: %+v", after)
	}

	// 4. Workspace isolation: ws-b must NOT see ws-a's cached intelligence.
	reqGetB := withWS(httptest.NewRequest(http.MethodGet, "/api/lead/10/intelligence", nil), "ws-b")
	reqGetB.SetPathValue("lead_id", "10")
	recGetB := httptest.NewRecorder()
	h.leadIntelligence(recGetB, reqGetB)
	var respB leadIntelligenceResponse
	_ = json.Unmarshal(recGetB.Body.Bytes(), &respB)
	if respB.Status != "not_analyzed" || respB.Cached {
		t.Fatalf("ws-b must not read ws-a cache, got %+v", respB)
	}

	// 5. Force refresh bypasses cache and triggers a second LLM call.
	reqRefresh := withWS(httptest.NewRequest(http.MethodPost, "/api/lead/10/enrich?action=company_intelligence&force_refresh=true", nil), "ws-a")
	reqRefresh.SetPathValue("lead_id", "10")
	recRefresh := httptest.NewRecorder()
	h.leadEnrich(recRefresh, reqRefresh)
	if ext.calls.Load() != 2 {
		t.Fatalf("expected force_refresh=true to invoke LLM again, got %d calls", ext.calls.Load())
	}
}

func TestLeadIntelligenceInvestorTrackAndWorkspaceIsolation(t *testing.T) {
	memStore := companyintel.NewMemoryStore()
	invWeb := "https://delhiangelnetwork.in"
	invSpec := "Investor · Pre-Seed · EdTech Investors"
	invProv := `{"target_type":"investor","qualification_module":"investor","profile_id":"startup_investors"}`
	ls := &fakeLeadStore{
		leads: map[int64]*leadsread.Lead{
			470: leadFrom(t, map[string]any{
				"id":               470,
				"company":          "Delhi Angel Network",
				"website":          invWeb,
				"specialization":   invSpec,
				"field_provenance": invProv,
			}),
		},
	}
	h := &llmRoutes{
		store:         ls,
		intelStore:    memStore,
		intelInflight: map[string]*intelFlight{},
	}

	_, err := memStore.SaveInvestorCached(context.Background(), "ws-a", companyintel.InvestorIntelligenceResult{
		SchemaVersion: 1,
		Status:        "partial_truncated",
		Website:       invWeb,
		FundName:      "Delhi Angel Network",
		ExtractedAt:   "2026-12-03T12:35:12Z",
		Thesis: []companyintel.SourcedFact{
			{Value: "₹25L micro-checks to ₹10Cr+ syndicated rounds", Category: "sector_edtech", SourceURL: "https://delhiangelnetwork.in/", Confidence: 0.8},
		},
		Stages: []companyintel.SourcedFact{
			{Value: "Seed", SourceURL: "https://delhiangelnetwork.in/", Confidence: 0.8},
		},
		Portfolio: []companyintel.SourcedFact{
			{Value: "Spinny", SourceURL: "https://delhiangelnetwork.in/about.html", Confidence: 0.8},
		},
		TeamRoles: []companyintel.SourcedFact{
			{Value: "General Partner", SourceURL: "https://delhiangelnetwork.in/about.html", Confidence: 0.8},
		},
		Geography: []companyintel.SourcedFact{
			{Value: "India", SourceURL: "https://delhiangelnetwork.in/", Confidence: 0.8},
		},
		Unverified: []companyintel.SourcedFact{
			{Value: "B2B SaaS focus", ValidationStatus: "unverified_inferred", SourceURL: "https://delhiangelnetwork.in/", Confidence: 0.4},
		},
		Discovery: companyintel.DiscoveryMeta{
			PagesAnalyzed: []string{"https://delhiangelnetwork.in/", "https://delhiangelnetwork.in/about.html"},
		},
	}, time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	reqA := withWS(httptest.NewRequest(http.MethodGet, "/api/lead/470/intelligence", nil), "ws-a")
	reqA.SetPathValue("lead_id", "470")
	recA := httptest.NewRecorder()
	h.leadIntelligence(recA, reqA)
	if recA.Code != http.StatusOK {
		t.Fatalf("GET investor intelligence status = %d", recA.Code)
	}
	var got leadIntelligenceResponse
	if err := json.Unmarshal(recA.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Track != "investor" || got.InvestorIntelligence == nil {
		t.Fatalf("expected track=investor with investor_intelligence payload, got %+v", got)
	}
	inv := got.InvestorIntelligence
	if len(inv.InvestmentThesis) != 1 || len(inv.PreferredSectors) != 1 || len(inv.FundingStages) != 1 ||
		len(inv.PortfolioCompanies) != 1 || len(inv.CheckSize) != 1 || len(inv.TeamRoles) != 1 || len(inv.Geography) != 1 {
		t.Fatalf("missing expected investor fields: %+v", inv)
	}
	if len(inv.SourceURLs) < 2 || inv.Confidence <= 0 || len(inv.MissingFields) != 0 || len(inv.Unverified) != 1 {
		t.Fatalf("unexpected source/confidence/missing/unverified: %+v", inv)
	}

	// Workspace isolation: ws-b must not read ws-a investor intelligence.
	reqB := withWS(httptest.NewRequest(http.MethodGet, "/api/lead/470/intelligence", nil), "ws-b")
	reqB.SetPathValue("lead_id", "470")
	recB := httptest.NewRecorder()
	h.leadIntelligence(recB, reqB)
	var gotB leadIntelligenceResponse
	_ = json.Unmarshal(recB.Body.Bytes(), &gotB)
	if gotB.Status != "not_analyzed" || gotB.InvestorIntelligence != nil {
		t.Fatalf("ws-b must not read ws-a investor cache, got %+v", gotB)
	}
}
