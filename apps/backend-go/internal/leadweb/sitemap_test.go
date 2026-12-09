package leadweb

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDiscoverSitemapURLsIndexPriorityGzipAndTruncation(t *testing.T) {
	// Sitemap index with 8 blog/image/author sitemaps listed BEFORE product/customer/company sitemaps.
	var idxBuf strings.Builder
	idxBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?><sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&idxBuf, `<sitemap><loc>https://acme.example/post-sitemap-%d.xml</loc></sitemap>`, i)
	}
	idxBuf.WriteString(`<sitemap><loc>https://acme.example/image-sitemap.xml</loc></sitemap>`)
	idxBuf.WriteString(`<sitemap><loc>https://acme.example/author-sitemap.xml</loc></sitemap>`)
	// Malicious SSRF child sitemap should be blocked safely.
	idxBuf.WriteString(`<sitemap><loc>http://127.0.0.1/evil-sitemap.xml</loc></sitemap>`)
	// High-priority sitemaps (including gzip-compressed products sitemap).
	idxBuf.WriteString(`<sitemap><loc>https://acme.example/products-sitemap.xml.gz</loc></sitemap>`)
	idxBuf.WriteString(`<sitemap><loc>https://acme.example/customers-sitemap.xml</loc></sitemap>`)
	idxBuf.WriteString(`<sitemap><loc>https://acme.example/company-pages-sitemap.xml</loc></sitemap>`)
	idxBuf.WriteString(`</sitemapindex>`)

	productsXML := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
		<url><loc>https://acme.example/products/cloud-platform?utm_source=sm</loc><lastmod>2026-11-01</lastmod></url>
		<url><loc>https://acme.example/solutions/enterprise?ref=v2</loc></url>
		<url><loc>https://docs.acme.example/integrations/salesforce</loc></url>
		<url><loc>https://login.acme.example/sso</loc></url>
		<url><loc>https://acme.example/private/secret</loc></url>
	</urlset>`
	productsGZ := gzipBytes(t, productsXML)

	customersXML := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
		<url><loc>https://acme.example/case-studies/global-bank</loc></url>
		<url><loc>https://acme.example/customers</loc></url>
	</urlset>`

	companyXML := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
		<url><loc>https://acme.example/about</loc></url>
		<url><loc>https://acme.example/security</loc></url>
	</urlset>`

	blogXML := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
		<url><loc>https://acme.example/blog/post-1</loc></url>
		<url><loc>https://acme.example/blog/post-2</loc></url>
	</urlset>`

	rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://acme.example/robots.txt":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"text/plain"}},
				Body: io.NopCloser(strings.NewReader(
					"User-agent: *\nDisallow: /private/\nSitemap: https://acme.example/sitemap_index.xml\n",
				)),
			}, nil
		case "https://acme.example/sitemap_index.xml":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"application/xml"}},
				Body:       io.NopCloser(strings.NewReader(idxBuf.String())),
			}, nil
		case "https://acme.example/products-sitemap.xml.gz":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"application/gzip"}},
				Body:       io.NopCloser(bytes.NewReader(productsGZ)),
			}, nil
		case "https://acme.example/customers-sitemap.xml":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"application/xml"}},
				Body:       io.NopCloser(strings.NewReader(customersXML)),
			}, nil
		case "https://acme.example/company-pages-sitemap.xml":
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"application/xml"}},
				Body:       io.NopCloser(strings.NewReader(companyXML)),
			}, nil
		default:
			if strings.Contains(r.URL.Path, "post-sitemap") {
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": {"application/xml"}},
					Body:       io.NopCloser(strings.NewReader(blogXML)),
				}, nil
			}
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})

	f, _ := newRawTestFetcher(rt)
	rc := NewOriginRobotsCache(f, RobotsCacheOptions{MaxRetries: 0})
	res := DiscoverSitemapURLs(WithWorkspace(context.Background(), "ws-1"), f, rc, "https://acme.example/", SitemapOptions{
		MaxChildSitemaps:            5,
		MaxLowPriorityChildSitemaps: 2,
		Concurrency:                 2,
	})

	if res.RobotsOutcome != RobotsAllowedParsed {
		t.Fatalf("RobotsOutcome = %q, want allowed_parsed", res.RobotsOutcome)
	}
	if !res.TruncatedChildSitemaps {
		t.Fatalf("expected TruncatedChildSitemaps=true when 12 children exceed cap 5")
	}
	if res.ChildSitemapsFetched != 5 {
		t.Fatalf("ChildSitemapsFetched = %d, want 5", res.ChildSitemapsFetched)
	}

	gotURLs := map[string]SitemapEntry{}
	for _, e := range res.KeptURLs {
		gotURLs[e.URL] = e
	}
	// All high-value product/solution/customer/about/security/docs URLs MUST be discovered despite 8 blog/image sitemaps listed first!
	for _, want := range []string{
		"https://acme.example/products/cloud-platform",
		"https://acme.example/solutions/enterprise?ref=v2",
		"https://docs.acme.example/integrations/salesforce",
		"https://acme.example/case-studies/global-bank",
		"https://acme.example/customers",
		"https://acme.example/about",
		"https://acme.example/security",
	} {
		if _, ok := gotURLs[want]; !ok {
			t.Errorf("missing expected high-priority URL %q in KeptURLs: %+v", want, res.KeptURLs)
		}
	}
	// Disallowed by robots (/private/secret) and Tier 3 excluded host (login.) must be filtered out.
	if _, ok := gotURLs["https://acme.example/private/secret"]; ok {
		t.Error("robots-disallowed URL should have been excluded")
	}
	if _, ok := gotURLs["https://login.acme.example/sso"]; ok {
		t.Error("excluded auth subdomain URL should have been filtered out")
	}
}

func TestDiscoverSitemapURLsPrioritizesURLsWhenTruncatedAndRejectsHTMLSoft404(t *testing.T) {
	// Fallback /sitemap.xml returns HTML soft-404; /sitemap_index.xml returns valid urlset
	// containing 30 generic blog posts FIRST followed by high-value product/service/case-study pages.
	var urlset strings.Builder
	urlset.WriteString(`<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&urlset, `<url><loc>https://beta.example/blog/article-%02d</loc></url>`, i)
	}
	urlset.WriteString(`<url><loc>https://beta.example/about</loc></url>`)
	urlset.WriteString(`<url><loc>https://beta.example/products/analytics</loc></url>`)
	urlset.WriteString(`<url><loc>https://beta.example/services/consulting</loc></url>`)
	urlset.WriteString(`<url><loc>https://beta.example/case-studies/retail</loc></url>`)
	urlset.WriteString(`<url><loc>https://beta.example/integrations/slack</loc></url>`)
	urlset.WriteString(`</urlset>`)

	rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://beta.example/robots.txt":
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("not found"))}, nil
		case "https://beta.example/sitemap.xml":
			// HTML 200 OK soft-404 must be rejected so fallback continues to /sitemap_index.xml.
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}},
				Body: io.NopCloser(strings.NewReader("<!doctype html><html><body>Page not found</body></html>"))}, nil
		case "https://beta.example/sitemap_index.xml":
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/xml"}},
				Body: io.NopCloser(strings.NewReader(urlset.String()))}, nil
		default:
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})

	f, _ := newRawTestFetcher(rt)
	rc := NewOriginRobotsCache(f, RobotsCacheOptions{MaxRetries: 0})
	res := DiscoverSitemapURLs(context.Background(), f, rc, "https://beta.example", SitemapOptions{
		MaxDiscoveredURLs: 5,
	})

	if !res.TruncatedURLs || res.TotalURLsSeen != 35 || len(res.KeptURLs) != 5 {
		t.Fatalf("expected TruncatedURLs=true TotalURLsSeen=35 Kept=5, got %+v", res)
	}
	// Every one of the 5 kept URLs must be the high-priority pages, NOT /blog/article-01..05!
	for _, e := range res.KeptURLs {
		if strings.Contains(e.URL, "/blog/") {
			t.Errorf("low-priority blog URL %q displaced high-priority pages when truncated", e.URL)
		}
	}
}

func TestDiscoverSitemapHaltsOnRestrictedRobotsAndCacheIsWorkspaceIsolated(t *testing.T) {
	var sitemapFetches atomic.Int32
	rt := rawRTFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/robots.txt") {
			return &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("forbidden"))}, nil
		}
		sitemapFetches.Add(1)
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<urlset></urlset>"))}, nil
	})
	f, _ := newRawTestFetcher(rt)
	rc := NewOriginRobotsCache(f, RobotsCacheOptions{MaxRetries: 0})
	res := DiscoverSitemapURLs(context.Background(), f, rc, "https://blocked.example/", SitemapOptions{})
	if res.RobotsOutcome != RobotsRestricted403 || sitemapFetches.Load() != 0 {
		t.Fatalf("expected zero sitemap fetches on 403 robots, got outcome=%q fetches=%d", res.RobotsOutcome, sitemapFetches.Load())
	}

	// Verify workspace isolation in SitemapCache.
	sc := NewSitemapCache("", 5*time.Minute, 16)
	ctxA := WithWorkspace(context.Background(), "ws-a")
	ctxB := WithWorkspace(context.Background(), "ws-b")
	sc.Put(ctxA, "https://acme.example", SitemapOptions{}, SitemapDiscoveryResult{Origin: "https://acme.example", TotalURLsSeen: 42})
	if got, ok := sc.Get(ctxA, "https://acme.example", SitemapOptions{}); !ok || got.TotalURLsSeen != 42 {
		t.Fatalf("ws-a cache miss: ok=%v got=%+v", ok, got)
	}
	if _, ok := sc.Get(ctxB, "https://acme.example", SitemapOptions{}); ok {
		t.Fatal("ws-b must not read ws-a's cached sitemap discovery")
	}
}
