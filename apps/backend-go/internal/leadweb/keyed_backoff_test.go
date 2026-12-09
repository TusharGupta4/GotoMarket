package leadweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
)

func TestKeyedEnginesHTTP401TriggersBackoffWithoutReplacingProvider(t *testing.T) {
	var serpCalls atomic.Int32
	serpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serpCalls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer serpSrv.Close()

	cfg := config.LeadwebSettings{
		SerpAPIKey:    "test-invalid-key",
		FallbackOrder: []string{"serpapi"},
		EngineTimeout: 2 * time.Second,
	}
	bo := NewBackoff(true, 1*time.Minute, 5*time.Minute)
	ke := NewKeyedEngines(cfg, serpSrv.Client(), bo)
	ke.Endpoints = map[string]string{"serpapi": serpSrv.URL}

	tel := NewSearchTelemetry()
	ctx := WithTelemetry(context.Background(), tel)

	// First call hits SerpAPI, gets HTTP 401, records error_kind=http_401 and arms backoff.
	if hits := ke.Search(ctx, "test query 1", 5); len(hits) != 0 {
		t.Fatalf("expected 0 hits on 401, got %d", len(hits))
	}
	// Second call within cooldown must be skipped via backoff (not hammer SerpAPI with 401s).
	if hits := ke.Search(ctx, "test query 2", 5); len(hits) != 0 {
		t.Fatalf("expected 0 hits during backoff, got %d", len(hits))
	}

	if got := serpCalls.Load(); got != 1 {
		t.Fatalf("expected 1 HTTP call to SerpAPI before backoff, got %d", got)
	}
	snap := tel.Snapshot()
	st, ok := snap["serpapi"]
	if !ok {
		t.Fatal("expected serpapi telemetry entry")
	}
	if st.ErrorKinds["http_401"] != 1 || st.BackoffSkips != 1 {
		t.Fatalf("expected http_401=1 and BackoffSkips=1, got %+v", st)
	}
}
