package leadweb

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
)

func TestOriginKeyCanonicalization(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://EXAMPLE.COM:443/about?x=1", "https://example.com"},
		{"http://Example.Com:80/", "http://example.com"},
		{"https://www.example.com/products", "https://www.example.com"},
		{"https://docs.example.com:8443/v1", "https://docs.example.com:8443"},
		{"http://blog.example.com:8080/posts", "http://blog.example.com:8080"},
	}
	for _, tc := range cases {
		got, err := OriginKey(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("OriginKey(%q) = (%q, %v), want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := OriginKey("mailto:hi@example.com"); err == nil {
		t.Error("expected error for mailto scheme")
	}
}

func TestParseRobotsPrecedenceWildcardsCrawlDelayAndSitemaps(t *testing.T) {
	body := "\xef\xbb\xbf" + `
# Global rules
User-agent: *
Disallow: /private/
Allow: /private/public-case-study
Disallow: /search*secret$
Crawl-delay: 2

User-agent: OpenGTM
Disallow: /internal/
Allow: /internal/docs
Crawl-delay: 12

Sitemap: https://acme.example/sitemap_index.xml
Sitemap: /sitemap-products.xml
`
	pol := ParseRobots(body, "https://acme.example")
	if !pol.AllowedToCrawl || pol.Outcome != RobotsAllowedParsed {
		t.Fatalf("unexpected policy: %+v", pol)
	}
	if pol.CrawlDelay != maxCrawlDelay {
		t.Fatalf("CrawlDelay = %v, want clamped %v", pol.CrawlDelay, maxCrawlDelay)
	}
	if len(pol.Sitemaps) != 2 || pol.Sitemaps[0] != "https://acme.example/sitemap_index.xml" || pol.Sitemaps[1] != "https://acme.example/sitemap-products.xml" {
		t.Fatalf("unexpected sitemaps: %v", pol.Sitemaps)
	}

	// Specific OpenGTM group overrides wildcard group.
	if pol.Allows("OpenGTM/1.0", "https://acme.example/internal/secret") {
		t.Error("expected /internal/secret disallowed for OpenGTM")
	}
	if !pol.Allows("OpenGTM/1.0", "https://acme.example/internal/docs/guide") {
		t.Error("expected longer Allow /internal/docs to override Disallow /internal/")
	}

	// Wildcard group tests for another UA.
	if pol.Allows("OtherBot", "https://acme.example/private/admin") {
		t.Error("expected /private/admin disallowed for OtherBot")
	}
	if !pol.Allows("OtherBot", "https://acme.example/private/public-case-study") {
		t.Error("expected Allow /private/public-case-study to win")
	}
	if pol.Allows("OtherBot", "https://acme.example/search?q=1&k=secret") {
		t.Error("expected wildcard+end-anchor /search*secret$ to disallow")
	}
	if !pol.Allows("OtherBot", "https://acme.example/search?q=secret&extra=1") {
		t.Error("expected /search*secret$ not to match when extra chars follow")
	}
}

func TestOriginRobotsCacheIsolatesOriginsAndEnforcesConservativeStatuses(t *testing.T) {
	var hits sync.Map // url -> *atomic.Int32
	inc := func(u string) int32 {
		v, _ := hits.LoadOrStore(u, &atomic.Int32{})
		return v.(*atomic.Int32).Add(1)
	}

	rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
		n := inc(r.URL.String())
		switch r.URL.String() {
		case "https://acme.example/robots.txt":
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}},
				Body: io.NopCloser(strings.NewReader("User-agent: *\nDisallow: /root-only\n"))}, nil
		case "https://www.acme.example/robots.txt":
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("not found"))}, nil
		case "https://gone.acme.example/robots.txt":
			return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("gone"))}, nil
		case "https://docs.acme.example/robots.txt":
			return &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("forbidden"))}, nil
		case "https://auth.acme.example/robots.txt":
			return &http.Response{StatusCode: 401, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("unauth"))}, nil
		case "https://flaky.acme.example/robots.txt":
			return &http.Response{StatusCode: 503, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("unavailable"))}, nil
		case "https://recover.acme.example/robots.txt":
			if n == 1 {
				return &http.Response{StatusCode: 502, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("bad gateway"))}, nil
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}},
				Body: io.NopCloser(strings.NewReader("User-agent: *\nAllow: /\n"))}, nil
		case "https://dead.acme.example/robots.txt":
			return nil, errors.New("connection refused")
		case "https://acme.example:8443/robots.txt":
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}},
				Body: io.NopCloser(strings.NewReader("User-agent: *\nDisallow: /\n"))}, nil
		default:
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})

	f, _ := newRawTestFetcher(rt)
	rc := NewOriginRobotsCache(f, RobotsCacheOptions{
		MaxRetries: 1,
		RetryDelay: 5 * time.Millisecond,
	})
	ctx := WithWorkspace(context.Background(), "ws-1")

	// 1. Distinct origins (root vs www vs custom port) keep independent rules.
	if ok, pol := rc.Allows(ctx, "https://acme.example/root-only"); ok || pol.Outcome != RobotsAllowedParsed {
		t.Fatalf("root should disallow /root-only: ok=%v pol=%+v", ok, pol)
	}
	if ok, pol := rc.Allows(ctx, "https://www.acme.example/root-only"); !ok || pol.Outcome != RobotsUnavailable404 {
		t.Fatalf("www 404 should allow /root-only independently of root: ok=%v pol=%+v", ok, pol)
	}
	if ok, pol := rc.Allows(ctx, "https://gone.acme.example/products"); !ok || pol.Outcome != RobotsUnavailable404 {
		t.Fatalf("410 should allow crawling: ok=%v pol=%+v", ok, pol)
	}
	if ok, _ := rc.Allows(ctx, "https://acme.example:8443/products"); ok {
		t.Fatal("custom port :8443 must use its own robots policy (Disallow: /)")
	}

	// 2. Conservative 401/403 restriction.
	if ok, pol := rc.Allows(ctx, "https://docs.acme.example/api"); ok || pol.Outcome != RobotsRestricted403 {
		t.Fatalf("403 must restrict origin, never fail open: ok=%v pol=%+v", ok, pol)
	}
	if ok, pol := rc.Allows(ctx, "https://auth.acme.example/api"); ok || pol.Outcome != RobotsRestricted403 {
		t.Fatalf("401 must restrict origin, never fail open: ok=%v pol=%+v", ok, pol)
	}

	// 3. 5xx retries once and does NOT fail open if still 5xx.
	if ok, pol := rc.Allows(ctx, "https://flaky.acme.example/about"); ok || pol.Outcome != RobotsServerError5xx {
		t.Fatalf("persistent 503 must stop/defer, not fail open: ok=%v pol=%+v", ok, pol)
	}
	if v, _ := hits.Load("https://flaky.acme.example/robots.txt"); v.(*atomic.Int32).Load() != 2 {
		t.Fatalf("expected 1 retry (2 total attempts) on 503, got %d", v.(*atomic.Int32).Load())
	}

	// 4. Transient 502 recovers on retry.
	if ok, pol := rc.Allows(ctx, "https://recover.acme.example/about"); !ok || pol.Outcome != RobotsAllowedParsed {
		t.Fatalf("transient 502 should succeed on retry: ok=%v pol=%+v", ok, pol)
	}

	// 5. Network failure retries once and fails closed.
	if ok, pol := rc.Allows(ctx, "https://dead.acme.example/about"); ok || pol.Outcome != RobotsUnreachableTimeout {
		t.Fatalf("unreachable host must fail closed: ok=%v pol=%+v", ok, pol)
	}
	if v, _ := hits.Load("https://dead.acme.example/robots.txt"); v.(*atomic.Int32).Load() != 2 {
		t.Fatalf("expected 2 attempts on network failure, got %d", v.(*atomic.Int32).Load())
	}
}

func TestOriginRobotsCacheWorkspaceIsolationAndLeaderCancelSafety(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
		n := calls.Add(1)
		if n == 1 {
			close(started)
			<-release
		}
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": {"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("User-agent: *\nAllow: /\n")),
		}, nil
	})
	f, _ := newRawTestFetcher(rt)
	rc := NewOriginRobotsCache(f, RobotsCacheOptions{MaxRetries: 0})

	leaderCtx, cancelLeader := context.WithCancel(WithWorkspace(context.Background(), "ws-alpha"))
	followerCtx := WithWorkspace(context.Background(), "ws-alpha")
	otherWS := WithWorkspace(context.Background(), "ws-beta")

	var leaderPol, followerPol *RobotsPolicy
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		leaderPol = rc.EvaluateOrigin(leaderCtx, "https://shared.example/page")
	}()
	<-started

	ready := make(chan struct{})
	go func() {
		defer wg.Done()
		close(ready)
		followerPol = rc.EvaluateOrigin(followerCtx, "https://shared.example/other")
	}()
	<-ready
	time.Sleep(15 * time.Millisecond)
	cancelLeader()
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if leaderPol.AllowedToCrawl {
		t.Errorf("cancelled leader should fail closed, got %+v", leaderPol)
	}
	if !followerPol.AllowedToCrawl || followerPol.Outcome != RobotsAllowedParsed {
		t.Fatalf("follower should succeed despite leader cancellation, got %+v", followerPol)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 singleflight fetch for ws-alpha, got %d", calls.Load())
	}

	// Second workspace must NOT share ws-alpha's cache entry.
	otherPol := rc.EvaluateOrigin(otherWS, "https://shared.example/page")
	if !otherPol.AllowedToCrawl || calls.Load() != 2 {
		t.Fatalf("expected isolated fetch for ws-beta (calls=%d, pol=%+v)", calls.Load(), otherPol)
	}
}
