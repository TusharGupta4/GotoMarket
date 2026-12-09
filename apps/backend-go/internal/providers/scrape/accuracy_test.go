package scrape

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

func runDeepPages(t *testing.T, website string, pages map[string]string) providers.Output {
	t.Helper()
	Configure(Deps{})
	t.Cleanup(func() { Configure(Deps{}) })
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, ok := pages[r.URL.Path]
		if !ok {
			return &http.Response{
				StatusCode: 404,
				Header:     http.Header{"Content-Type": {"text/html"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		}
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
	out, err := (deepScraper{}).Enrich(context.Background(), &http.Client{Transport: rt}, nil,
		providers.Input{Lead: map[string]any{"website": website}, Field: "email"})
	if err != nil {
		t.Fatalf("Enrich error: %v", err)
	}
	return out
}

func TestDeepScraperRejectsPhase0ContactAndSizeFalsePositives(t *testing.T) {
	t.Run("postmark_parent_company_and_junk_contacts_and_keyword_size", func(t *testing.T) {
		out := runDeepPages(t, "https://postmarkapp.com", map[string]string{
			"/": `<html><head><meta name="description" content="Fast and reliable transactional email delivery for startups and small businesses."></head><body>
				<p>Telemetry: examplePublicKey@o0.ingest.sentry.io</p>
				<p>Package: my-project-name@2.3.12</p>
				<p>Placeholder phone: 0000-000000</p>
				<footer>An ActiveCampaign company. Contact info@activecampaign.com</footer>
			</body></html>`,
			"/privacy": `<html><body>
				<a href="mailto:info@activecampaign.com">Privacy</a>
				<a href="https://www.facebook.com/activecampaign">Facebook</a>
			</body></html>`,
		})
		if v, ok := out.Extra.Get("email"); ok {
			t.Errorf("unexpected email %v (must reject Sentry DSN, semver, and parent-company email)", v)
		}
		if v, ok := out.Extra.Get("phone"); ok {
			t.Errorf("unexpected phone %v (must reject 0000-000000)", v)
		}
		if v, ok := out.Extra.Get("facebook_url"); ok {
			t.Errorf("unexpected facebook_url %v (must not leak parent-company social from /privacy)", v)
		}
		if v, ok := out.Extra.Get("company_size"); ok {
			t.Errorf("unexpected company_size %v (must not infer 1-10 from 'startups'/'small')", v)
		}
	})

	t.Run("linear_heading_not_person_no_pattern_guess_no_personal_linkedin", func(t *testing.T) {
		out := runDeepPages(t, "https://linear.app", map[string]string{
			"/": `<html><head><meta name="description" content="Linear is built for small teams and startups."></head><body>
				<a href="https://www.linkedin.com/in/karrisaarinen/">Karri</a>
				<a href="https://x.com/linear">X</a>
			</body></html>`,
			"/about": `<html><body>
				<section class="team-section"><h2>Meet the teambehind Linear</h2><p>Building the future of software.</p></section>
			</body></html>`,
		})
		if v, ok := out.Extra.Get("contact_person"); ok {
			t.Errorf("heading misclassified as contact_person: %v", v)
		}
		if v, ok := out.Extra.Get("email"); ok {
			t.Errorf("unexpected fabricated email: %v", v)
		}
		if v, ok := out.Extra.Get("email_confidence"); ok && v == "pattern_guess" {
			t.Errorf("pattern_guess must never be emitted")
		}
		if v, ok := out.Extra.Get("linkedin_url"); ok {
			t.Errorf("personal LinkedIn profile should not be company linkedin_url: %v", v)
		}
		if v, ok := out.Extra.Get("company_size"); ok {
			t.Errorf("unexpected company_size %v (must not infer 1-10 from 'small'/'startups')", v)
		}
		if v, _ := out.Extra.Get("twitter_url"); v != "https://x.com/linear" {
			t.Errorf("twitter_url = %v, want https://x.com/linear", v)
		}
	})

	t.Run("digitalocean_headings_and_keyword_size_rejected", func(t *testing.T) {
		out := runDeepPages(t, "https://www.digitalocean.com", map[string]string{
			"/": `<html><head><meta name="description" content="Cloud infrastructure for growing startups and small businesses."></head><body>
				<p>Tracking ID 1495738492</p>
			</body></html>`,
			"/about": `<html><body>
				<div class="card"><h3>DigitalOcean in the news</h3><p>Press releases</p></div>
				<div class="team-card"><h3>The Humans Behind the Code</h3><p>Our culture</p></div>
			</body></html>`,
		})
		if v, ok := out.Extra.Get("contact_person"); ok {
			t.Errorf("heading misclassified as contact_person: %v", v)
		}
		if v, ok := out.Extra.Get("phone"); ok {
			t.Errorf("tracking ID misclassified as phone: %v", v)
		}
		if v, ok := out.Extra.Get("company_size"); ok {
			t.Errorf("keyword copy misclassified as company_size: %v", v)
		}
	})

	t.Run("explicit_numeric_company_size_and_real_discovered_contacts_preserved", func(t *testing.T) {
		out := runDeepPages(t, "https://acmecloud.io", map[string]string{
			"/": `<html><head><meta name="description" content="Acme Cloud serves global teams."></head><body>
				<a href="mailto:sales@acmecloud.io">Sales</a>
				<a href="https://www.linkedin.com/company/acmecloud">LinkedIn</a>
			</body></html>`,
			"/about": `<html><body>
				<p>We are a team of 450 employees worldwide.</p>
				<div class="team-member"><h3>Jane Doe</h3><p class="role">Chief Executive Officer</p></div>
			</body></html>`,
		})
		if v, _ := out.Extra.Get("email"); v != "sales@acmecloud.io" {
			t.Errorf("email = %v, want sales@acmecloud.io", v)
		}
		if v, _ := out.Extra.Get("email_confidence"); v != "discovered" {
			t.Errorf("email_confidence = %v, want discovered", v)
		}
		if v, _ := out.Extra.Get("company_size"); v != "450" {
			t.Errorf("company_size = %v, want 450", v)
		}
		if v, _ := out.Extra.Get("contact_person"); v != "Jane Doe" {
			t.Errorf("contact_person = %v, want Jane Doe", v)
		}
		if v, _ := out.Extra.Get("linkedin_url"); v != "https://www.linkedin.com/company/acmecloud" {
			t.Errorf("linkedin_url = %v", v)
		}
	})
}

func TestCompanySizeRequiresExplicitEvidence(t *testing.T) {
	noEvidence := []string{
		"Built for startups and small teams.",
		"The cloud for growing, mid-size businesses.",
		"Trusted by large enterprise and global organizations.",
		"Early-stage founders love our product.",
	}
	for _, s := range noEvidence {
		if got := companySize(s); got != "" {
			t.Errorf("companySize(%q) = %q, want empty", s, got)
		}
	}

	explicit := map[string]string{
		"Our company has 1,250 employees across 4 offices.": "1250",
		"Team of 85 building developer tools.":              "85",
		"We are 50-200 employees strong.":                   "50-200",
	}
	for text, want := range explicit {
		if got := companySize(text); got != want {
			t.Errorf("companySize(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestDeepScraperUsesCrawlerSitemapAndLinkDiscovery(t *testing.T) {
	resetSiteMemory()
	Configure(Deps{})
	t.Cleanup(func() { Configure(Deps{}); resetSiteMemory() })

	// Non-hardcoded leadership path (/company/executive-leadership) is discovered
	// via sitemap.xml and homepage link through leadweb.CrawlSite.
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := ""
		ctype := "text/html; charset=utf-8"
		status := 200
		switch req.URL.Path {
		case "/robots.txt":
			ctype = "text/plain"
			body = "User-agent: *\nAllow: /\nSitemap: https://crawlco.io/sitemap.xml\n"
		case "/sitemap.xml":
			ctype = "application/xml"
			body = `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://crawlco.io/company/executive-leadership</loc></url></urlset>`
		case "/":
			body = `<html><head><title>CrawlCo</title><meta name="description" content="B2B workflow software"></head><body><h1>CrawlCo</h1><a href="/company/executive-leadership">Leadership</a></body></html>`
		case "/company/executive-leadership":
			body = `<html><body><h1>Executive Leadership</h1><div class="team-card"><h3>Priya Nair</h3><p class="title">Chief Executive Officer</p></div><p>Contact hello@crawlco.io. Team of 120 employees.</p></body></html>`
		default:
			status = 404
		}
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{ctype}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	out, err := (deepScraper{}).Enrich(context.Background(), &http.Client{Transport: rt}, nil, providers.Input{
		Lead:  map[string]any{"website": "https://crawlco.io"},
		Field: "contact_person",
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Error != "" {
		t.Fatalf("expected success, got %+v", out)
	}
	if v, _ := out.Extra.Get("contact_person"); v != "Priya Nair" {
		t.Errorf("contact_person = %v, want Priya Nair", v)
	}
	if v, _ := out.Extra.Get("email"); v != "hello@crawlco.io" {
		t.Errorf("email = %v, want hello@crawlco.io", v)
	}
	if v, _ := out.Extra.Get("company_size"); v != "120" {
		t.Errorf("company_size = %v, want 120", v)
	}
}

func TestDeepScraperRespectsRobotsTxt(t *testing.T) {
	resetSiteMemory()
	Configure(Deps{})
	t.Cleanup(func() { Configure(Deps{}); resetSiteMemory() })

	var pageHits int
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/robots.txt" {
			return &http.Response{
				StatusCode: 403,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("forbidden")),
				Request:    req,
			}, nil
		}
		pageHits++
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/html"}},
			Body:       io.NopCloser(strings.NewReader("<html><body>info@blockedco.example</body></html>")),
			Request:    req,
		}, nil
	})

	out, err := (deepScraper{}).Enrich(context.Background(), &http.Client{Transport: rt}, nil, providers.Input{
		Lead:  map[string]any{"website": "https://blockedco.example"},
		Field: "email",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pageHits != 0 {
		t.Fatalf("expected 0 page fetches when robots.txt returns 403, got %d", pageHits)
	}
	if out.Error == "" {
		t.Fatalf("expected no extracted data when stopped by robots, got %+v", out)
	}
}
