package leadweb

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/browserclient"
)

type routeResp struct {
	status   int
	ctype    string
	body     string
	location string
	delay    time.Duration
}

type routeTransport struct {
	mu     sync.Mutex
	routes map[string]routeResp
	hits   []string
	times  map[string][]time.Time
}

func newRouteTransport(routes map[string]routeResp) *routeTransport {
	return &routeTransport{routes: routes, times: map[string][]time.Time{}}
}

func (rt *routeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	rt.mu.Lock()
	rt.hits = append(rt.hits, u)
	rt.times[req.URL.Host] = append(rt.times[req.URL.Host], time.Now())
	r, ok := rt.routes[u]
	rt.mu.Unlock()

	if r.delay > 0 {
		select {
		case <-time.After(r.delay):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}

	if !ok {
		return &http.Response{
			StatusCode: 404,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("not found")),
			Request:    req,
		}, nil
	}
	status := r.status
	if status == 0 {
		status = 200
	}
	ctype := r.ctype
	if ctype == "" {
		ctype = "text/html; charset=utf-8"
	}
	h := http.Header{"Content-Type": []string{ctype}}
	if r.location != "" {
		h.Set("Location", r.location)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(r.body)),
		Request:    req,
	}, nil
}

func newCrawlTestFetcher(rt http.RoundTripper) *Fetcher {
	f := NewFetcher(nil, nil, nil, "", nil)
	f.SetRawHTTP(&http.Client{Transport: rt})
	return f
}

func pageHTML(title, heading, body string, links ...string) string {
	var b strings.Builder
	b.WriteString("<html><head><title>")
	b.WriteString(title)
	b.WriteString(`</title><meta name="description" content="`)
	b.WriteString(title)
	b.WriteString(` description"></head><body><main><h1>`)
	b.WriteString(heading)
	b.WriteString("</h1><p>")
	b.WriteString(body)
	b.WriteString("</p>")
	for _, l := range links {
		b.WriteString(l)
	}
	b.WriteString("</main></body></html>")
	return b.String()
}

func TestCrawlSiteHomepageAndSitemapPriorityBFS(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://acme.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\nSitemap: https://acme.example/sitemap.xml\n",
		},
		"https://acme.example/sitemap.xml": {
			ctype: "application/xml",
			body: `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://acme.example/misc/archive-2021</loc></url>
  <url><loc>https://acme.example/products/analytics</loc></url>
  <url><loc>https://acme.example/customers/case-studies</loc></url>
  <url><loc>https://acme.example/integrations</loc></url>
  <url><loc>https://acme.example/security</loc></url>
</urlset>`,
		},
		"https://acme.example/": {
			body: pageHTML("Acme Home", "Acme Revenue OS", "Enterprise revenue platform for B2B teams.",
				`<a href="/about">About Us</a>`,
				`<a href="/services">Services</a>`,
				`<a href="/solutions">Solutions</a>`,
				`<a href="/random-notes">Random Notes</a>`,
			),
		},
		"https://acme.example/about": {
			body: pageHTML("About Acme", "About Acme Corp", "Founded in 2019 in Austin with 140 employees building workflow automation."),
		},
		"https://acme.example/products/analytics": {
			body: pageHTML("Acme Analytics", "Revenue Analytics Product", "Real-time pipeline analytics for enterprise GTM teams."),
		},
		"https://acme.example/services": {
			body: pageHTML("Acme Services", "Implementation Services", "Dedicated onboarding and migration services."),
		},
		"https://acme.example/solutions": {
			body: pageHTML("Acme Solutions", "Enterprise Solutions", "Tailored solutions for RevOps and Sales leaders."),
		},
		"https://acme.example/customers/case-studies": {
			body: pageHTML("Acme Customers", "Customer Case Studies", "How Globex increased pipeline conversion by 42 percent."),
		},
		"https://acme.example/integrations": {
			body: pageHTML("Acme Integrations", "CRM Integrations", "Native bi-directional sync with Salesforce and HubSpot."),
		},
		"https://acme.example/security": {
			body: pageHTML("Acme Security", "Security and Compliance", "SOC 2 Type II certified with SAML SSO and encryption at rest."),
		},
		"https://acme.example/misc/archive-2021": {
			body: pageHTML("Archive 2021", "Old Archive", "Low priority historical archive item."),
		},
		"https://acme.example/random-notes": {
			body: pageHTML("Random Notes", "Notes", "Low priority generic notes page."),
		},
	})

	f := newCrawlTestFetcher(rt)
	res := CrawlSite(context.Background(), f, "https://acme.example/", CrawlOptions{
		MaxPages:          8,
		MaxDepth:          2,
		MaxPerCategory:    3,
		Concurrency:       1, // deterministic priority ordering
		SkipFallbackSeeds: true,
	})

	if res.StoppedByRobots {
		t.Fatalf("unexpected robots stop: %+v", res)
	}
	if len(res.Pages) != 8 {
		t.Fatalf("got %d pages, want 8 (pages=%v)", len(res.Pages), pageURLs(res.Pages))
	}
	if res.Pages[0].SourceURL != "https://acme.example/" || res.Pages[0].Depth != 0 {
		t.Fatalf("first page must be homepage: %+v", res.Pages[0])
	}

	gotURLs := map[string]CrawledPage{}
	for _, p := range res.Pages {
		gotURLs[p.SourceURL] = p
		if p.Cleaned.CleanText == "" || p.Cleaned.ContentHash == 0 || len(p.Cleaned.Headings) == 0 {
			t.Errorf("missing cleaned fields on %s: %+v", p.SourceURL, p.Cleaned)
		}
	}
	// High-value pages must be fetched ahead of low-priority archive/random-notes.
	for _, want := range []string{
		"https://acme.example/about",
		"https://acme.example/products/analytics",
		"https://acme.example/customers/case-studies",
		"https://acme.example/integrations",
		"https://acme.example/security",
	} {
		if _, ok := gotURLs[want]; !ok {
			t.Errorf("expected high-value page %s in %v", want, pageURLs(res.Pages))
		}
	}
	if _, ok := gotURLs["https://acme.example/misc/archive-2021"]; ok {
		t.Errorf("low-priority archive page should not displace high-value pages")
	}
	if !res.Truncated {
		t.Errorf("expected Truncated=true after hitting MaxPages with remaining frontier")
	}
	if len(res.Pages[0].Cleaned.InternalLinks) < 3 {
		t.Errorf("homepage should preserve internal links, got %d", len(res.Pages[0].Cleaned.InternalLinks))
	}
}

func TestCrawlSiteThreeTierSubdomainAndPerOriginRobots(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://acme.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
		// Secondary subdomain #1: robots returns 403 -> conservative halt for THIS origin only.
		"https://docs.acme.example/robots.txt": {
			status: 403,
			ctype:  "text/plain",
			body:   "forbidden",
		},
		"https://docs.acme.example/api": {
			body: pageHTML("Docs API", "API Reference", "Should never be fetched because docs robots returned 403."),
		},
		// Secondary subdomain #2: robots allows -> fetched within cap.
		"https://customers.acme.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
		"https://customers.acme.example/story-1": {
			body: pageHTML("Story 1", "Enterprise Story 1", "Customer success story one on secondary host."),
		},
		"https://customers.acme.example/story-2": {
			body: pageHTML("Story 2", "Enterprise Story 2", "Customer success story two on secondary host."),
		},
		// Secondary subdomain #3: allowed by robots, should hit MaxSubdomainPages cap if cap=1.
		"https://trust.acme.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
		"https://trust.acme.example/compliance": {
			body: pageHTML("Trust Center", "SOC 2 Compliance", "Trust center security controls."),
		},
		// Excluded subdomain & external host: must NEVER be fetched.
		"https://app.acme.example/dashboard": {
			body: pageHTML("App", "Dashboard", "Excluded subdomain."),
		},
		"https://othercorp.example/about": {
			body: pageHTML("Other", "Other Corp", "External domain."),
		},
		"https://acme.example/": {
			body: pageHTML("Acme", "Acme Platform", "Main company homepage with links across subdomain tiers.",
				`<a href="https://docs.acme.example/api">API Docs</a>`,
				`<a href="https://customers.acme.example/story-1">Case Study 1</a>`,
				`<a href="https://customers.acme.example/story-2">Case Study 2</a>`,
				`<a href="https://trust.acme.example/compliance">Trust Center</a>`,
				`<a href="https://app.acme.example/dashboard">App</a>`,
				`<a href="https://othercorp.example/about">Partner</a>`,
			),
		},
	})

	f := newCrawlTestFetcher(rt)
	res := CrawlSite(context.Background(), f, "https://acme.example/", CrawlOptions{
		MaxPages:            6,
		MaxSubdomainPages:   1,
		MaxPerSubdomainHost: 1,
		Concurrency:         1,
		SkipSitemap:         true,
		SkipFallbackSeeds:   true,
	})

	if res.SubdomainPagesFetched != 1 {
		t.Fatalf("SubdomainPagesFetched=%d, want 1 (pages=%v)", res.SubdomainPagesFetched, pageURLs(res.Pages))
	}
	if res.RobotsOrigins["https://docs.acme.example"] != RobotsRestricted403 {
		t.Errorf("expected docs.acme.example robots outcome restricted_403, got %v", res.RobotsOrigins)
	}
	if res.SkippedByRobots == 0 {
		t.Errorf("expected docs.acme.example page skipped by robots")
	}

	for _, hit := range rt.hits {
		if hit == "https://docs.acme.example/api" {
			t.Errorf("fetched %s despite 403 on docs origin robots.txt", hit)
		}
		if strings.Contains(hit, "app.acme.example") || strings.Contains(hit, "othercorp.example") {
			t.Errorf("fetched excluded host URL %s", hit)
		}
	}
}

func TestCrawlSiteSeedOriginRobotsHalts(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://strict.example/robots.txt": {
			status: 403,
			ctype:  "text/plain",
			body:   "forbidden",
		},
		"https://strict.example/": {
			body: pageHTML("Strict", "Home", "Should not be fetched."),
		},
	})
	res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://strict.example/", CrawlOptions{})
	if !res.StoppedByRobots || res.RobotsOutcome != RobotsRestricted403 {
		t.Fatalf("expected conservative halt on 403 robots, got %+v", res)
	}
	if len(res.Pages) != 0 || res.PagesAttempted != 0 {
		t.Fatalf("expected zero page fetches, got pages=%d attempted=%d", len(res.Pages), res.PagesAttempted)
	}
}

func TestCrawlSiteSSRFAndRedirectValidation(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://redir.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
		"https://docs.redir.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nDisallow: /\n",
		},
		"https://redir.example/": {
			body: pageHTML("Redir", "Home", "Homepage linking to redirect test routes.",
				`<a href="/ssrf">SSRF Redirect</a>`,
				`<a href="/to-login">Login Redirect</a>`,
				`<a href="/to-docs-disallowed">Docs Redirect</a>`,
				`<a href="/about">About Redirect</a>`,
			),
		},
		"https://redir.example/ssrf": {
			status:   302,
			location: "http://169.254.169.254/latest/meta-data/",
		},
		"https://redir.example/to-login": {
			status:   302,
			location: "https://redir.example/login",
		},
		"https://redir.example/login": {
			body: pageHTML("Sign In", "Sign In", "Enter your credentials."),
		},
		"https://redir.example/to-docs-disallowed": {
			status:   302,
			location: "https://docs.redir.example/guide",
		},
		"https://docs.redir.example/guide": {
			body: pageHTML("Docs Guide", "Guide", "Disallowed by docs origin robots.txt."),
		},
		"https://redir.example/about": {
			status:   301,
			location: "/company/about-us",
		},
		"https://redir.example/company/about-us": {
			body: pageHTML("About Redir", "About Us", "Valid redirected company overview page."),
		},
	})

	res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://redir.example/", CrawlOptions{
		MaxPages:          6,
		Concurrency:       1,
		SkipSitemap:       true,
		SkipFallbackSeeds: true,
	})

	for _, h := range rt.hits {
		if strings.Contains(h, "169.254.169.254") {
			t.Fatalf("SSRF target contacted: %s", h)
		}
	}
	urls := pageURLs(res.Pages)
	if len(urls) != 2 || urls[0] != "https://redir.example/" || urls[1] != "https://redir.example/company/about-us" {
		t.Fatalf("expected only homepage and /company/about-us, got %v (res=%+v)", urls, res)
	}
	if res.SkippedByRobots < 1 {
		t.Errorf("expected post-redirect docs.redir.example page skipped by destination origin robots.txt")
	}
	if res.SkippedAuthOrSoft404 < 1 {
		t.Errorf("expected /to-login redirect skipped as auth_redirect")
	}
}

func TestCrawlSiteCrawlDelayRespected(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://paced.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\nCrawl-delay: 0.1\n",
		},
		"https://paced.example/": {
			body: pageHTML("Paced", "Home", "Homepage for crawl delay pacing.", `<a href="/about">About</a>`, `<a href="/products">Products</a>`),
		},
		"https://paced.example/about": {
			body: pageHTML("About", "About Paced", "Company information page for pacing test."),
		},
		"https://paced.example/products": {
			body: pageHTML("Products", "Paced Products", "Product suite page for pacing test."),
		},
	})

	start := time.Now()
	res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://paced.example/", CrawlOptions{
		MaxPages:          3,
		Concurrency:       2,
		SkipSitemap:       true,
		SkipFallbackSeeds: true,
	})
	elapsed := time.Since(start)
	if len(res.Pages) != 3 {
		t.Fatalf("got %d pages, want 3", len(res.Pages))
	}
	// 3 pages paced at 100ms each requires at least ~180ms total separation.
	if elapsed < 170*time.Millisecond {
		t.Fatalf("crawl completed too fast (%v) to honor 100ms Crawl-delay across 3 pages", elapsed)
	}
}

func TestCrawlSiteAuthAndSoft404Detection(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://filter.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
		"https://filter.example/": {
			body: pageHTML("Filter Co", "Filter Platform", "Real company homepage.",
				`<a href="/about">About</a>`,
				`<a href="/products">Products</a>`,
				`<a href="/customers">Customers</a>`,
			),
		},
		// High-priority /about returns an auth password wall -> skipped.
		"https://filter.example/about": {
			body: `<html><head><title>Sign In to Filter</title></head><body><form><input type="email"><input type="password"><button>Log in</button></form></body></html>`,
		},
		// High-priority /products returns a soft-404 on HTTP 200 -> skipped.
		"https://filter.example/products": {
			status: 200,
			body:   `<html><head><title>404 - Page Not Found</title></head><body><h1>Page Not Found</h1><p>The page you requested does not exist.</p></body></html>`,
		},
		// /customers is a real content page -> fills MaxPages slot 2.
		"https://filter.example/customers": {
			body: pageHTML("Filter Customers", "Customer Stories", "Enterprise data teams rely on Filter for automated pipeline monitoring."),
		},
	})

	res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://filter.example/", CrawlOptions{
		MaxPages:          2,
		Concurrency:       1,
		SkipSitemap:       true,
		SkipFallbackSeeds: true,
	})

	if res.SkippedAuthOrSoft404 != 2 {
		t.Fatalf("SkippedAuthOrSoft404=%d, want 2", res.SkippedAuthOrSoft404)
	}
	urls := pageURLs(res.Pages)
	if len(urls) != 2 || urls[1] != "https://filter.example/customers" {
		t.Fatalf("expected skipped auth/soft-404 not to consume MaxPages; got %v", urls)
	}
}

func TestCrawlSiteURLAndContentDeduplication(t *testing.T) {
	spaBody := pageHTML("Acme SPA", "Acme Cloud", "Identical fallback content rendered by catch-all route.")
	rt := newRouteTransport(map[string]routeResp{
		"https://dedup.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
		"https://dedup.example/": {
			body: pageHTML("Dedup Home", "Dedup Home", "Primary home page with duplicate links.",
				`<a href="/about">About 1</a>`,
				`<a href="/about/">About 2</a>`,
				`<a href="/about?utm_source=nav#team">About 3</a>`,
				`<a href="/products">SPA Catchall 1</a>`,
				`<a href="/solutions">SPA Catchall 2</a>`,
			),
		},
		"https://dedup.example/about": {
			body: pageHTML("About Dedup", "About Us", "Unique about page text."),
		},
		"https://dedup.example/products": {
			body: spaBody,
		},
		"https://dedup.example/solutions": {
			body: spaBody,
		},
	})

	res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://dedup.example/", CrawlOptions{
		MaxPages:          6,
		Concurrency:       1,
		SkipSitemap:       true,
		SkipFallbackSeeds: true,
	})

	if len(res.Pages) != 3 {
		t.Fatalf("expected 3 unique pages (home, about, 1 SPA page), got %d: %v", len(res.Pages), pageURLs(res.Pages))
	}
	if res.SkippedDuplicates != 1 {
		t.Fatalf("expected 1 content-hash duplicate skipped, got %d", res.SkippedDuplicates)
	}
	aboutHits := 0
	for _, h := range rt.hits {
		if strings.HasPrefix(h, "https://dedup.example/about") {
			aboutHits++
		}
	}
	if aboutHits != 1 {
		t.Fatalf("normalized /about URLs should be fetched once, got %d hits (%v)", aboutHits, rt.hits)
	}
}

func TestCrawlSiteBudgetsPageDepthSizeAndTime(t *testing.T) {
	t.Run("depth and size truncation", func(t *testing.T) {
		longBody := strings.Repeat("Enterprise software platform capabilities and integrations. ", 80)
		rt := newRouteTransport(map[string]routeResp{
			"https://budget.example/robots.txt": {
				ctype: "text/plain",
				body:  "User-agent: *\nAllow: /\n",
			},
			"https://budget.example/": {
				// Place the /about link before the long paragraph so it survives
				// MaxPageBytes=1024 truncation while still triggering both raw and
				// clean-text truncation flags.
				body: `<html><head><title>Budget Home</title></head><body><nav><a href="/about">About</a></nav><main><h1>Home</h1><p>` + longBody + `</p></main></body></html>`,
			},
			"https://budget.example/about": {
				body: pageHTML("Budget About", "About", "Depth 1 page.", `<a href="/products">Depth 2 Product</a>`),
			},
			"https://budget.example/products": {
				body: pageHTML("Budget Products", "Products", "Should be excluded by MaxDepth=1."),
			},
		})
		res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://budget.example/", CrawlOptions{
			MaxPages:          5,
			MaxDepth:          1,
			MaxPageBytes:      1024,
			MaxCleanChars:     120,
			Concurrency:       1,
			SkipSitemap:       true,
			SkipFallbackSeeds: true,
		})
		if len(res.Pages) != 2 {
			t.Fatalf("MaxDepth=1 should stop at depth 1 (home + about), got %v", pageURLs(res.Pages))
		}
		if !res.Pages[0].RawTruncated || !res.Pages[0].Cleaned.Truncated {
			t.Errorf("expected both RawTruncated and Cleaned.Truncated on large homepage: raw=%v clean=%v",
				res.Pages[0].RawTruncated, res.Pages[0].Cleaned.Truncated)
		}
		if !res.Truncated {
			t.Errorf("expected CrawlResult.Truncated=true")
		}
	})

	t.Run("site time budget", func(t *testing.T) {
		rt := newRouteTransport(map[string]routeResp{
			"https://slow.example/robots.txt": {
				ctype: "text/plain",
				body:  "User-agent: *\nAllow: /\n",
			},
			"https://slow.example/": {
				body: pageHTML("Slow Home", "Home", "Fast homepage.", `<a href="/about">Slow About</a>`),
			},
			"https://slow.example/about": {
				delay: 300 * time.Millisecond,
				body:  pageHTML("Slow About", "About", "Slow response exceeding site budget."),
			},
		})
		res := CrawlSite(context.Background(), newCrawlTestFetcher(rt), "https://slow.example/", CrawlOptions{
			MaxPages:          5,
			SiteBudget:        120 * time.Millisecond,
			PerPageTimeout:    500 * time.Millisecond,
			Concurrency:       1,
			SkipSitemap:       true,
			SkipFallbackSeeds: true,
		})
		if len(res.Pages) != 1 {
			t.Fatalf("expected timeout before slow /about finishes, got %v", pageURLs(res.Pages))
		}
		if !res.Truncated {
			t.Fatalf("expected Truncated=true on site budget timeout: %+v", res)
		}
	})
}

func TestCrawlSiteBrowserTierEscalationAndFinalURL(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://spa.example/robots.txt": {
			ctype: "text/plain",
			body:  "User-agent: *\nAllow: /\n",
		},
	})
	var browserCalls atomic.Int32
	longText := strings.Repeat("Enterprise revenue automation platform with CRM integrations and customer analytics. ", 6)
	fakeB := &fakeBrowser{
		render: func(r browserclient.RenderRequest) (browserclient.RenderResult, error) {
			browserCalls.Add(1)
			if r.URL == "https://spa.example/" {
				return browserclient.RenderResult{
					Status:   200,
					FinalURL: "https://spa.example/",
					HTML:     pageHTML("SPA Home", "SPA Co", longText, `<a href="/about">About</a>`),
				}, nil
			}
			return browserclient.RenderResult{
				Status:   200,
				FinalURL: "https://spa.example/company/about",
				HTML:     pageHTML("SPA About", "About SPA Co", "About SPA Co: "+longText),
			}, nil
		},
	}
	f := NewFetcher(fakeB, NewRateLimiter(), nil, "", nil)
	f.SetRawHTTP(&http.Client{Transport: rt})

	res := CrawlSite(context.Background(), f, "https://spa.example/", CrawlOptions{
		MaxPages:          3,
		Concurrency:       1,
		SkipSitemap:       true,
		SkipFallbackSeeds: true,
	})
	if len(res.Pages) != 2 {
		t.Fatalf("got %d pages, want 2: %v", len(res.Pages), pageURLs(res.Pages))
	}
	if browserCalls.Load() != 2 {
		t.Fatalf("expected 2 browser-tier Fetch calls, got %d", browserCalls.Load())
	}
	if res.Pages[1].SourceURL != "https://spa.example/company/about" || res.Pages[1].TierUsed != 2 {
		t.Fatalf("expected FinalURL and TierUsed=2 preserved, got %+v", res.Pages[1])
	}
}

func TestCrawlSiteConcurrentRaceSafety(t *testing.T) {
	routes := map[string]routeResp{
		"https://race.example/robots.txt":           {ctype: "text/plain", body: "User-agent: *\nAllow: /\n"},
		"https://trust.race.example/robots.txt":     {ctype: "text/plain", body: "User-agent: *\nAllow: /\n"},
		"https://customers.race.example/robots.txt": {ctype: "text/plain", body: "User-agent: *\nAllow: /\n"},
	}
	var links []string
	for i := 1; i <= 12; i++ {
		p := fmt.Sprintf("/products/item-%d", i)
		links = append(links, fmt.Sprintf(`<a href="%s">Product %d</a>`, p, i))
		routes["https://race.example"+p] = routeResp{
			body: pageHTML(fmt.Sprintf("Product %d", i), fmt.Sprintf("Product %d", i), fmt.Sprintf("Unique product description number %d.", i)),
		}
	}
	links = append(links,
		`<a href="https://trust.race.example/security">Security</a>`,
		`<a href="https://customers.race.example/acme">Customer</a>`,
	)
	routes["https://race.example/"] = routeResp{body: pageHTML("Race Home", "Race Co", "Home page.", links...)}
	routes["https://trust.race.example/security"] = routeResp{body: pageHTML("Security", "Security", "SOC 2 Type II security guide.")}
	routes["https://customers.race.example/acme"] = routeResp{body: pageHTML("Customer", "Customer", "Customer story.")}

	res := CrawlSite(context.Background(), newCrawlTestFetcher(newRouteTransport(routes)), "https://race.example/", CrawlOptions{
		MaxPages:          8,
		MaxPerCategory:    5,
		Concurrency:       4,
		SkipSitemap:       true,
		SkipFallbackSeeds: true,
	})
	if len(res.Pages) != 8 {
		t.Fatalf("got %d pages, want 8: pages=%v skippedCap=%d skippedRobots=%d skippedDup=%d skippedAuth=%d reasons=%v",
			len(res.Pages), pageURLs(res.Pages), res.SkippedByCap, res.SkippedByRobots, res.SkippedDuplicates, res.SkippedAuthOrSoft404, res.TruncationReasons)
	}
}

func pageURLs(pages []CrawledPage) []string {
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i] = p.SourceURL
	}
	return out
}

// leadweb.New passes a nil *browserclient.Client as a non-nil Browser interface when no browser service is
// configured (docker-compose.lite.yml). The crawler must then use the raw HTTP path, not fail every page.
func TestCrawlSiteUnconfiguredBrowserFallsBackToRawHTTP(t *testing.T) {
	rt := newRouteTransport(map[string]routeResp{
		"https://lite.example/robots.txt": {ctype: "text/plain", body: "User-agent: *\nAllow: /\n"},
		"https://lite.example/": {
			body: pageHTML("Lite Home", "Lite", "A small company site that is served without any browser service.",
				`<a href="/about">About Us</a>`),
		},
		"https://lite.example/about": {
			body: pageHTML("About Lite", "About Lite", "Lite was founded in 2020 and builds small tools."),
		},
	})
	var nilClient *browserclient.Client
	f := NewFetcher(nilClient, NewRateLimiter(), nil, "", nil)
	f.SetRawHTTP(&http.Client{Transport: rt})
	if !f.browserIsInterfaceNonNil() {
		t.Fatal("test setup must reproduce the typed-nil Browser")
	}
	res := CrawlSite(context.Background(), f, "https://lite.example/", CrawlOptions{})
	if len(res.Pages) < 2 {
		t.Fatalf("expected the homepage and /about via raw HTTP, got %d pages (stopped=%v outcome=%s)", len(res.Pages), res.StoppedByRobots, res.RobotsOutcome)
	}
}

func (f *Fetcher) browserIsInterfaceNonNil() bool { return f.browser != nil }
