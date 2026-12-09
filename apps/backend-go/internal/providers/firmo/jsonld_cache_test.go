package firmo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

func TestJSONLDOversizedHTMLBoundedReadAndParse(t *testing.T) {
	resetJSONLDMemory()
	// Simulate Linear / Cloudflare (>1 MiB and >2 MiB HTML) with JSON-LD in <head>.
	head := `<html><head><script type="application/ld+json">{"@context":"https://schema.org","@type":"Organization","name":"Linear","description":"Purpose-built tool for planning and building products","foundingDate":"2019","sameAs":["https://www.linkedin.com/company/linearapp","https://x.com/linear"]}</script></head><body>`
	hugePage := head + strings.Repeat("<div>padding</div>", 250_000) + "</body></html>" // ~4.5 MiB

	var bytesRead atomic.Int64
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
			Body:       io.NopCloser(&countingReader{r: strings.NewReader(hugePage), n: &bytesRead}),
		}, nil
	})

	p, _ := providers.Get("jsonld_firmographics")
	out, err := p.Enrich(context.Background(), &http.Client{Transport: rt}, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://linear.app"}, Field: "description"})
	if err != nil {
		t.Fatalf("Enrich error: %v", err)
	}
	if out.Error != "" {
		t.Fatalf("expected structured data from oversized HTML, got error %q", out.Error)
	}
	if got := out.Value; got != "Purpose-built tool for planning and building products" {
		t.Errorf("description = %v", got)
	}
	if out.Confidence >= 0.85 {
		t.Errorf("truncated oversized HTML must lower confidence below 0.85, got %v", out.Confidence)
	}
	if trunc, _ := out.Extra.Get("jsonld_truncated"); trunc != true {
		t.Errorf("expected jsonld_truncated=true provenance metadata, got %v", trunc)
	}
	if comp, _ := out.Extra.Get("jsonld_completeness"); comp != "truncated_body" {
		t.Errorf("expected jsonld_completeness=truncated_body, got %v", comp)
	}
	if got, _ := out.Extra.Get("founded_year"); got != "2019" {
		t.Errorf("founded_year = %v", got)
	}
	if got, _ := out.Extra.Get("linkedin_url"); got != "https://www.linkedin.com/company/linearapp" {
		t.Errorf("linkedin_url = %v", got)
	}
	if read := bytesRead.Load(); read > int64(jsonldMaxBody)+1 {
		t.Errorf("read %d bytes from 4.5 MiB body, exceeding bounded cap %d", read, jsonldMaxBody+1)
	}
}

func TestJSONLDCacheReusesHomepageAcrossFieldsAndConcurrentCalls(t *testing.T) {
	resetJSONLDMemory()
	page := `<html><head><script type="application/ld+json">{"@context":"https://schema.org","@type":"Organization","name":"Cloudflare","description":"Connectivity cloud","foundingDate":"2009","sameAs":["https://www.linkedin.com/company/cloudflare"]}</script></head></html>`
	var hits atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return reply(200, page), nil
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")

	fields := []string{"description", "founded_year", "founding_year", "linkedin_url", "company"}
	var wg sync.WaitGroup
	for _, f := range fields {
		f := f
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := p.Enrich(context.Background(), client, func() (string, error) { return "", nil },
				providers.Input{Lead: map[string]any{"website": "https://www.cloudflare.com"}, Field: f})
			if err != nil || out.Error != "" {
				t.Errorf("field %s: err=%v out.Error=%q", f, err, out.Error)
			}
			if out.Value == nil || out.Value == "" {
				t.Errorf("field %s: empty value", f)
			}
		}()
	}
	wg.Wait()

	// Also verify per-call company removal still works on cache hit.
	outWithCompany, err := p.Enrich(context.Background(), client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://www.cloudflare.com", "company": "Cloudflare"}, Field: "description"})
	if err != nil || outWithCompany.Error != "" {
		t.Fatalf("cache hit with company: err=%v out.Error=%q", err, outWithCompany.Error)
	}
	if _, has := outWithCompany.Extra.Get("company"); has {
		t.Errorf("expected company field to be omitted when lead already has company")
	}

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 homepage fetch across 6 calls, got %d", got)
	}
}

func TestJSONLDDoesNotCacheTransportError(t *testing.T) {
	resetJSONLDMemory()
	var calls atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary network failure")
		}
		return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"RetryCo","description":"Recovered"}</script>`), nil
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")

	out1, _ := p.Enrich(context.Background(), client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://retryco.example"}, Field: "description"})
	if out1.Error == "" {
		t.Fatal("expected error on first attempt")
	}

	out2, _ := p.Enrich(context.Background(), client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://retryco.example"}, Field: "description"})
	if out2.Error != "" || out2.Value != "Recovered" {
		t.Fatalf("expected second attempt to succeed after transient error, got err=%q val=%v", out2.Error, out2.Value)
	}
}

// ── Area 3: JSON-LD Truncation and Data Validation regression tests ────────

func TestJSONLDTruncatedAcrossJSONLDScriptNotPromoted(t *testing.T) {
	resetJSONLDMemory()
	// Weak early OG metadata followed by an unclosed/truncated JSON-LD script block.
	prefix := `<html><head><meta property="og:site_name" content="EarlyOG"><meta property="og:description" content="Weak OG description">`
	pad := strings.Repeat("a", jsonldCap-len(prefix)-40)
	cutJSONLD := `<script type="application/ld+json">{"@type":"Organization","name":"Authoritative Corp","description":"Real desc`
	page := prefix + pad + cutJSONLD

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return reply(200, page), nil
	})
	p, _ := providers.Get("jsonld_firmographics")
	out, err := p.Enrich(context.Background(), &http.Client{Transport: rt}, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://cut-jsonld.example"}, Field: "description"})
	if err != nil {
		t.Fatalf("Enrich err: %v", err)
	}
	if out.Error != "truncated_incomplete_metadata" {
		t.Fatalf("expected truncated_incomplete_metadata when JSON-LD script is cut across boundary, got err=%q conf=%v val=%v", out.Error, out.Confidence, out.Value)
	}
}

func TestJSONLDTruncatedAcrossMetaTagNotPromoted(t *testing.T) {
	resetJSONLDMemory()
	// HTML cut directly mid-<meta tag with only an earlier OG site_name present.
	page := `<html><head><meta property="og:site_name" content="CutMetaCo"><meta property="og:description" content="Truncated mid tag`
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return reply(200, page), nil
	})
	p, _ := providers.Get("jsonld_firmographics")
	out, err := p.Enrich(context.Background(), &http.Client{Transport: rt}, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://cut-meta.example"}, Field: "company"})
	if err != nil {
		t.Fatalf("Enrich err: %v", err)
	}
	if out.Error != "truncated_incomplete_metadata" {
		t.Fatalf("expected truncated_incomplete_metadata when HTML cuts mid-<meta tag, got err=%q conf=%v", out.Error, out.Confidence)
	}
}

func TestJSONLDWeakEarlyMetadataWithAuthoritativeJSONLDAfterCutoff(t *testing.T) {
	resetJSONLDMemory()
	// Weak early OG metadata in <head>, then >300k runes of padding, then authoritative Organization JSON-LD past jsonldCap.
	head := `<html><head><meta property="og:site_name" content="WeakOG"><meta property="og:description" content="Generic tagline"></head><body>`
	padding := strings.Repeat("x", jsonldCap+1000)
	lateJSONLD := `<script type="application/ld+json">{"@type":"Organization","name":"Authoritative Late Corp","description":"Real authoritative description"}</script></body></html>`
	page := head + padding + lateJSONLD

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return reply(200, page), nil
	})
	p, _ := providers.Get("jsonld_firmographics")
	out, err := p.Enrich(context.Background(), &http.Client{Transport: rt}, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://late-jsonld.example"}, Field: "description"})
	if err != nil {
		t.Fatalf("Enrich err: %v", err)
	}
	if out.Error != "truncated_incomplete_metadata" {
		t.Fatalf("must not silently promote early OG metadata when authoritative JSON-LD is past cutoff; got err=%q conf=%v val=%v", out.Error, out.Confidence, out.Value)
	}
}

func TestJSONLDMultiByteUTF8AtResponseBoundary(t *testing.T) {
	resetJSONLDMemory()
	// Construct a response whose byte length exceeds jsonldMaxBody AND splits a 4-byte UTF-8 rune ("🚀") right at jsonldMaxBody.
	head := `<html><head><script type="application/ld+json">{"@type":"Organization","name":"RocketCo","description":"Handles UTF-8 cleanly"}</script></head><body>`
	// Fill so that jsonldMaxBody lands in the middle of the 4-byte emoji "🚀" (bytes: F0 9F 9A 80).
	fillerLen := jsonldMaxBody - len(head) - 2 // 2 bytes of the 4-byte emoji before jsonldMaxBody, 2 bytes after
	page := head + strings.Repeat("a", fillerLen) + "🚀" + strings.Repeat("z", 100) + "</body></html>"

	// Verify helper directly as well.
	cut := []byte(page)[:jsonldMaxBody]
	if utf8.Valid(cut) {
		t.Fatalf("test setup error: expected raw cut at jsonldMaxBody to split UTF-8 rune")
	}
	trimmed := trimIncompleteTrailingUTF8(cut)
	if !utf8.Valid(trimmed) {
		t.Fatalf("trimIncompleteTrailingUTF8 produced invalid UTF-8")
	}

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return reply(200, page), nil
	})
	p, _ := providers.Get("jsonld_firmographics")
	out, err := p.Enrich(context.Background(), &http.Client{Transport: rt}, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://utf8-boundary.example"}, Field: "description"})
	if err != nil {
		t.Fatalf("Enrich err: %v", err)
	}
	if out.Error != "" {
		t.Fatalf("expected valid extraction with lowered confidence, got error %q", out.Error)
	}
	if out.Value != "Handles UTF-8 cleanly" {
		t.Errorf("description = %v", out.Value)
	}
	if out.Confidence >= 0.85 {
		t.Errorf("expected lowered confidence on truncated response, got %v", out.Confidence)
	}
	if trunc, _ := out.Extra.Get("jsonld_truncated"); trunc != true {
		t.Errorf("expected jsonld_truncated=true, got %v", trunc)
	}
}

func TestJSONLDRejectsPlaceholderEmailsAndPhones(t *testing.T) {
	resetJSONLDMemory()
	page := `<html><head><script type="application/ld+json">{
		"@type": "Organization",
		"name": "PlaceholderCo",
		"email": "test@example.com",
		"telephone": "0000-000000",
		"description": "Valid company description"
	}</script></head></html>`

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return reply(200, page), nil
	})
	p, _ := providers.Get("jsonld_firmographics")
	out, err := p.Enrich(context.Background(), &http.Client{Transport: rt}, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://placeholder.example"}, Field: "description"})
	if err != nil || out.Error != "" {
		t.Fatalf("Enrich failed: err=%v out.Error=%q", err, out.Error)
	}
	if email, ok := out.Extra.Get("email"); ok {
		t.Errorf("placeholder email should have been rejected, got %v", email)
	}
	if phone, ok := out.Extra.Get("phone"); ok {
		t.Errorf("placeholder phone should have been rejected, got %v", phone)
	}
	if desc, _ := out.Extra.Get("description"); desc != "Valid company description" {
		t.Errorf("description = %v", desc)
	}
}

// ── Area 4: JSON-LD Cache Isolation & Singleflight regression tests ────────

func TestJSONLDCacheIsolatedByWorkspace(t *testing.T) {
	resetJSONLDMemory()
	var hits atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := hits.Add(1)
		name := "WorkspaceA"
		if n == 2 {
			name = "WorkspaceB"
		}
		return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"`+name+`","description":"Desc `+name+`"}</script>`), nil
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")

	ctxA := providers.WithWorkspace(context.Background(), "ws-alpha")
	ctxB := providers.WithWorkspace(context.Background(), "ws-beta")

	outA, err := p.Enrich(ctxA, client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://shared-target.example"}, Field: "company"})
	if err != nil || outA.Error != "" || outA.Value != "WorkspaceA" {
		t.Fatalf("ws-alpha unexpected: err=%v out=%+v", err, outA)
	}
	outB, err := p.Enrich(ctxB, client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://shared-target.example"}, Field: "company"})
	if err != nil || outB.Error != "" || outB.Value != "WorkspaceB" {
		t.Fatalf("ws-beta unexpected: err=%v out=%+v", err, outB)
	}
	// Repeat in ws-alpha must hit ws-alpha's cache, not ws-beta's.
	outA2, _ := p.Enrich(ctxA, client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://shared-target.example"}, Field: "company"})
	if outA2.Value != "WorkspaceA" {
		t.Fatalf("ws-alpha cache polluted: got %v, want WorkspaceA", outA2.Value)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("expected 2 isolated fetches (1 per workspace), got %d", got)
	}
}

func TestJSONLDCacheSeparatesSharedHostPathsAndMeaningfulQueryParams(t *testing.T) {
	resetJSONLDMemory()
	var hits atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		switch r.URL.String() {
		case "https://sites.google.com/view/company-a":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Company A","description":"Alpha Co"}</script>`), nil
		case "https://sites.google.com/view/company-b":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Company B","description":"Beta Co"}</script>`), nil
		case "https://directory.example/profile?id=101":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Dir 101","description":"First listing"}</script>`), nil
		case "https://directory.example/profile?id=202":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Dir 202","description":"Second listing"}</script>`), nil
		default:
			t.Errorf("unexpected URL fetched: %s", r.URL.String())
			return reply(404, ""), nil
		}
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")
	ctx := providers.WithWorkspace(context.Background(), "ws-shared")

	check := func(u, want string) {
		t.Helper()
		out, err := p.Enrich(ctx, client, func() (string, error) { return "", nil },
			providers.Input{Lead: map[string]any{"website": u}, Field: "company"})
		if err != nil || out.Error != "" || out.Value != want {
			t.Fatalf("url %s: err=%v out=%+v want %q", u, err, out, want)
		}
	}

	check("https://sites.google.com/view/company-a", "Company A")
	check("https://sites.google.com/view/company-b", "Company B")
	// Tracking params stripped -> cache hit on company-a!
	check("https://sites.google.com/view/company-a/?utm_source=newsletter&fbclid=xyz#top", "Company A")
	// Meaningful query params preserved -> distinct cache entries!
	check("https://directory.example/profile?id=101", "Dir 101")
	check("https://directory.example/profile?id=202", "Dir 202")

	if got := hits.Load(); got != 4 {
		t.Fatalf("expected 4 distinct fetches (no shared-host collision, tracking params deduped), got %d", got)
	}
}

func TestJSONLDCacheCanonicalizesHostnameCaseAndDefaultPorts(t *testing.T) {
	resetJSONLDMemory()
	var hits atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		switch r.URL.String() {
		case "https://acme.example":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Acme HTTPS"}</script>`), nil
		case "http://acme.example":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Acme HTTP"}</script>`), nil
		case "https://acme.example:8443":
			return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"Acme 8443"}</script>`), nil
		default:
			t.Errorf("unexpected canonical URL: %s", r.URL.String())
			return reply(404, ""), nil
		}
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")
	ctx := providers.WithWorkspace(context.Background(), "ws-norm")

	for _, u := range []string{
		"https://ACME.EXAMPLE",
		"HTTPS://Acme.Example:443/",
		"https://acme.example:443",
		"acme.example",
	} {
		out, err := p.Enrich(ctx, client, func() (string, error) { return "", nil },
			providers.Input{Lead: map[string]any{"website": u}, Field: "company"})
		if err != nil || out.Value != "Acme HTTPS" {
			t.Fatalf("url %s -> err=%v out=%+v", u, err, out)
		}
	}
	for _, u := range []string{"http://ACME.EXAMPLE:80/", "http://acme.example"} {
		out, err := p.Enrich(ctx, client, func() (string, error) { return "", nil },
			providers.Input{Lead: map[string]any{"website": u}, Field: "company"})
		if err != nil || out.Value != "Acme HTTP" {
			t.Fatalf("url %s -> err=%v out=%+v", u, err, out)
		}
	}
	outCustom, err := p.Enrich(ctx, client, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "https://ACME.EXAMPLE:8443"}, Field: "company"})
	if err != nil || outCustom.Value != "Acme 8443" {
		t.Fatalf("custom port -> err=%v out=%+v", err, outCustom)
	}
	if got := hits.Load(); got != 3 {
		t.Fatalf("expected 3 fetches (https, http, custom :8443), got %d", got)
	}
}

func TestJSONLDSingleflightLeaderCancellationDoesNotFailFollowerAndPreservesWorkspace(t *testing.T) {
	resetJSONLDMemory()
	started := make(chan struct{})
	release := make(chan struct{})
	var observedWS atomic.Value
	var hits atomic.Int32

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		observedWS.Store(providers.WorkspaceFrom(r.Context()))
		close(started)
		<-release
		return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"ResilientCo","description":"Survived leader cancel"}</script>`), nil
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")

	leaderCtx, cancelLeader := context.WithCancel(providers.WithWorkspace(context.Background(), "ws-sf"))
	followerCtx := providers.WithWorkspace(context.Background(), "ws-sf")

	var leaderErr error
	var followerOut providers.Output
	var followerErr error
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, leaderErr = p.Enrich(leaderCtx, client, func() (string, error) { return "", nil },
			providers.Input{Lead: map[string]any{"website": "https://resilient.example"}, Field: "description"})
	}()

	<-started

	// Launch follower while leader's fetch is in flight, then cancel leader.
	followerReady := make(chan struct{})
	go func() {
		defer wg.Done()
		close(followerReady)
		followerOut, followerErr = p.Enrich(followerCtx, client, func() (string, error) { return "", nil },
			providers.Input{Lead: map[string]any{"website": "https://resilient.example"}, Field: "description"})
	}()

	<-followerReady
	time.Sleep(15 * time.Millisecond)
	cancelLeader()
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if !errors.Is(leaderErr, context.Canceled) {
		t.Errorf("expected leader to receive context.Canceled, got %v", leaderErr)
	}
	if followerErr != nil || followerOut.Error != "" || followerOut.Value != "Survived leader cancel" {
		t.Fatalf("follower should have succeeded despite leader cancellation: err=%v out=%+v", followerErr, followerOut)
	}
	if ws, _ := observedWS.Load().(string); ws != "ws-sf" {
		t.Errorf("shared fetch lost workspace context: got %q, want ws-sf", ws)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("expected exactly 1 shared HTTP fetch, got %d", got)
	}
}

func TestJSONLDCacheTTLExpiryAndEviction(t *testing.T) {
	resetJSONLDMemory()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	oldNow, oldMax := jsonldNow, jsonldCacheMax
	jsonldNow = func() time.Time { return now }
	jsonldCacheMax = 2
	t.Cleanup(func() {
		jsonldNow = oldNow
		jsonldCacheMax = oldMax
		resetJSONLDMemory()
	})

	var hits atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"`+r.URL.Host+`"}</script>`), nil
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")
	ctx := providers.WithWorkspace(context.Background(), "ws-ttl")

	call := func(u string) {
		t.Helper()
		out, err := p.Enrich(ctx, client, func() (string, error) { return "", nil },
			providers.Input{Lead: map[string]any{"website": u}, Field: "company"})
		if err != nil || out.Error != "" {
			t.Fatalf("%s: err=%v out=%+v", u, err, out)
		}
	}

	// Populate 1 entry and verify cache hit before TTL.
	call("https://one.example")
	call("https://one.example")
	if hits.Load() != 1 {
		t.Fatalf("expected cache hit before TTL, got %d hits", hits.Load())
	}

	// Advance past TTL -> must re-fetch.
	now = now.Add(jsonldCacheTTL + time.Second)
	call("https://one.example")
	if hits.Load() != 2 {
		t.Fatalf("expected re-fetch after TTL expiry, got %d hits", hits.Load())
	}

	// Fill beyond jsonldCacheMax (2) -> cache size stays bounded <= 2.
	call("https://two.example")
	call("https://three.example")
	jsonldMemory.mu.Lock()
	size := len(jsonldMemory.m)
	jsonldMemory.mu.Unlock()
	if size > 2 {
		t.Fatalf("expected cache size <= 2 after eviction, got %d", size)
	}
}

func TestJSONLDCacheConcurrentAccessAndCloneSafety(t *testing.T) {
	resetJSONLDMemory()
	// Verify cloneOfields deep-clones mutable values so caller mutations cannot corrupt cached data.
	orig := ofields{
		{k: "tags", v: []any{"a", map[string]any{"nested": "orig"}}},
		{k: "meta", v: map[string]any{"k": "v"}},
	}
	cp := cloneOfields(orig)
	cp[0].v.([]any)[0] = "mutated"
	cp[0].v.([]any)[1].(map[string]any)["nested"] = "mutated"
	cp[1].v.(map[string]any)["k"] = "mutated"
	if orig[0].v.([]any)[0] != "a" || orig[0].v.([]any)[1].(map[string]any)["nested"] != "orig" || orig[1].v.(map[string]any)["k"] != "v" {
		t.Fatalf("cloneOfields leaked mutable references into original slice/map: %+v", orig)
	}

	// Hammer the cache concurrently across multiple workspaces and URLs (verified under -race).
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return reply(200, `<script type="application/ld+json">{"@type":"Organization","name":"`+r.URL.Host+`","description":"Concurrent ok"}</script>`), nil
	})
	client := &http.Client{Transport: rt}
	p, _ := providers.Get("jsonld_firmographics")

	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			ws := "ws-1"
			if i%2 == 1 {
				ws = "ws-2"
			}
			u := "https://concurrent-a.example"
			if i%3 == 0 {
				u = "https://concurrent-b.example"
			}
			out, err := p.Enrich(providers.WithWorkspace(context.Background(), ws), client, func() (string, error) { return "", nil },
				providers.Input{Lead: map[string]any{"website": u}, Field: "description"})
			if err != nil || out.Error != "" || out.Value != "Concurrent ok" {
				t.Errorf("concurrent call %d failed: err=%v out=%+v", i, err, out)
			}
		}()
	}
	wg.Wait()
}
