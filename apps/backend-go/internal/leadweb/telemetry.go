package leadweb

import (
	"context"
	"maps"
	"sync"
)

// ProviderStats tracks request/result/cache/error/timeout/backoff counts for one search provider.
type ProviderStats struct {
	Requests     int            `json:"requests"`
	Results      int            `json:"results"`
	CacheHits    int            `json:"cache_hits"`
	Errors       int            `json:"errors"`
	Timeouts     int            `json:"timeouts"`
	BackoffSkips int            `json:"backoff_skips"`
	ErrorKinds   map[string]int `json:"error_kinds,omitempty"`
}

// SearchTelemetry is a job- or stage-scoped, concurrency-safe recorder of search provider activity.
type SearchTelemetry struct {
	mu           sync.Mutex
	providers    map[string]ProviderStats
	hitProviders map[string]string
}

// NewSearchTelemetry creates an empty SearchTelemetry recorder.
func NewSearchTelemetry() *SearchTelemetry {
	return &SearchTelemetry{
		providers:    map[string]ProviderStats{},
		hitProviders: map[string]string{},
	}
}

type telemetryCtxKey struct{}

// WithTelemetry attaches a SearchTelemetry recorder to ctx.
func WithTelemetry(ctx context.Context, t *SearchTelemetry) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, telemetryCtxKey{}, t)
}

// TelemetryFromContext returns the SearchTelemetry attached to ctx, or nil.
func TelemetryFromContext(ctx context.Context) *SearchTelemetry {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(telemetryCtxKey{}).(*SearchTelemetry)
	return t
}

func (t *SearchTelemetry) update(provider string, fn func(*ProviderStats)) {
	if t == nil || provider == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.providers == nil {
		t.providers = map[string]ProviderStats{}
	}
	s := t.providers[provider]
	fn(&s)
	t.providers[provider] = s
}

func (t *SearchTelemetry) RecordRequest(provider string) {
	t.update(provider, func(s *ProviderStats) { s.Requests++ })
}

func (t *SearchTelemetry) RecordResults(provider string, hits []Hit) {
	t.update(provider, func(s *ProviderStats) { s.Results += len(hits) })
	if t == nil || provider == "" || len(hits) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hitProviders == nil {
		t.hitProviders = map[string]string{}
	}
	for _, h := range hits {
		if h.Href != "" {
			t.hitProviders[h.Href] = provider
		}
	}
}

func (t *SearchTelemetry) RecordCacheHit(hits []Hit) {
	provider := "cache"
	if t != nil && len(hits) > 0 {
		t.mu.Lock()
		if p := t.hitProviders[hits[0].Href]; p != "" {
			provider = p
		}
		t.mu.Unlock()
	}
	t.update(provider, func(s *ProviderStats) {
		s.CacheHits++
		s.Results += len(hits)
	})
}

func (t *SearchTelemetry) ProviderForURL(href string) string {
	if t == nil || href == "" {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.hitProviders[href]
}

func (t *SearchTelemetry) RecordError(provider string, timeout bool) {
	kind := "error"
	if timeout {
		kind = "timeout"
	}
	t.RecordErrorKind(provider, kind)
}

func (t *SearchTelemetry) RecordErrorKind(provider, kind string) {
	if kind == "" {
		kind = "error"
	}
	t.update(provider, func(s *ProviderStats) {
		s.Errors++
		if kind == "timeout" {
			s.Timeouts++
		}
		if s.ErrorKinds == nil {
			s.ErrorKinds = map[string]int{}
		}
		s.ErrorKinds[kind]++
	})
}

func (t *SearchTelemetry) RecordBackoffSkip(provider string) {
	t.update(provider, func(s *ProviderStats) { s.BackoffSkips++ })
}

// Snapshot returns a copy of all recorded per-provider stats.
func (t *SearchTelemetry) Snapshot() map[string]ProviderStats {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.providers) == 0 {
		return nil
	}
	out := make(map[string]ProviderStats, len(t.providers))
	for k, v := range t.providers {
		if len(v.ErrorKinds) > 0 {
			ek := make(map[string]int, len(v.ErrorKinds))
			maps.Copy(ek, v.ErrorKinds)
			v.ErrorKinds = ek
		}
		out[k] = v
	}
	return out
}
