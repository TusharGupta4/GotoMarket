package leadweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/browserclient"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
)

func TestSearchTelemetryIsolationAndAttribution(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"organic_results":[{"title":"Blume Ventures","link":"https://blume.vc","snippet":"Early stage VC"}]}`))
	}))
	defer srv.Close()

	cfg := config.LeadwebSettings{
		SerpAPIKey:         "secret-test-key",
		FallbackOrder:      []string{"serpapi"},
		CacheEnabled:       true,
		CacheTTL:           60 * time.Second,
		SearchAttemptOrder: []string{"direct"},
	}
	ke := NewKeyedEngines(cfg, srv.Client(), NewBackoff(true, time.Minute, time.Minute))
	ke.Endpoints = map[string]string{"serpapi": srv.URL}
	s := &Searcher{
		cfg:     cfg,
		browser: &emptyBrowserStub{},
		cache:   NewCache(60*time.Second, 10*time.Second, 64),
		backoff: NewBackoff(true, time.Minute, time.Minute),
		keyed:   ke,
	}

	telA := NewSearchTelemetry()
	telB := NewSearchTelemetry()

	hits := s.Text(WithTelemetry(context.Background(), telA), "vc india", SearchOptions{Workspace: "wsA", MaxResults: 5})
	if len(hits) != 1 || telA.ProviderForURL(hits[0].Href) != "serpapi" {
		t.Fatalf("expected 1 serpapi-attributed hit, got hits=%+v prov=%q", hits, telA.ProviderForURL(hits[0].Href))
	}
	// Second identical call should hit cache without incrementing serpapi.Requests.
	cached := s.Text(WithTelemetry(context.Background(), telA), "vc india", SearchOptions{Workspace: "wsA", MaxResults: 5})
	if len(cached) != 1 || telA.ProviderForURL(cached[0].Href) != "serpapi" {
		t.Fatalf("expected cached hit to retain serpapi attribution, got %+v", cached)
	}

	snapA := telA.Snapshot()
	if snapA["serpapi"].Requests != 1 || snapA["serpapi"].CacheHits != 1 || snapA["serpapi"].Results != 2 {
		t.Fatalf("unexpected telA serpapi stats: %+v", snapA["serpapi"])
	}
	if snapB := telB.Snapshot(); len(snapB) != 0 {
		t.Fatalf("expected isolated telB to be empty, got %+v", snapB)
	}

	// Verify sanitized HTTP status error_kinds (no URL or key leaked).
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer errSrv.Close()
	ke.Endpoints["serpapi"] = errSrv.URL
	telErr := NewSearchTelemetry()
	_ = ke.Search(WithTelemetry(context.Background(), telErr), "vc india", 5)
	snapErr := telErr.Snapshot()
	if snapErr["serpapi"].Errors != 1 || snapErr["serpapi"].ErrorKinds["http_401"] != 1 {
		t.Fatalf("expected http_401 error_kind recorded, got %+v", snapErr["serpapi"])
	}
}

type emptyBrowserStub struct{}

func (emptyBrowserStub) Render(context.Context, browserclient.RenderRequest) (browserclient.RenderResult, error) {
	return browserclient.RenderResult{}, nil
}
func (emptyBrowserStub) Search(context.Context, browserclient.SearchRequest) (browserclient.SearchOut, error) {
	return browserclient.SearchOut{}, nil
}
