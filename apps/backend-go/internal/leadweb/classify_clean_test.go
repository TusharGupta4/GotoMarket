package leadweb

import (
	"net/url"
	"strings"
	"testing"
)

func TestClassifyPageURLIgnoresQueryStringNoiseAndUsesPathPlusAnchor(t *testing.T) {
	cases := []struct {
		name     string
		rawURL   string
		anchor   string
		tier     HostTier
		wantCat  PageCategory
		wantPrio int
	}{
		{
			name:     "query_noise_product_param_must_not_classify_as_offerings",
			rawURL:   "https://acme.example/search?product=123&category=services&utm_campaign=solutions",
			anchor:   "Filter results",
			tier:     HostPrimary,
			wantCat:  CatOther,
			wantPrio: 30,
		},
		{
			name:     "primary_homepage",
			rawURL:   "https://acme.example/",
			tier:     HostPrimary,
			wantCat:  CatHomepage,
			wantPrio: 100,
		},
		{
			name:     "about_path",
			rawURL:   "https://acme.example/about-us",
			tier:     HostPrimary,
			wantCat:  CatAbout,
			wantPrio: 90,
		},
		{
			name:     "offerings_from_anchor_on_opaque_path",
			rawURL:   "https://acme.example/p/482",
			anchor:   "Explore Our Products",
			tier:     HostPrimary,
			wantCat:  CatOfferings,
			wantPrio: 85,
		},
		{
			name:     "customers_case_studies",
			rawURL:   "https://acme.example/case-studies/fintech",
			tier:     HostPrimary,
			wantCat:  CatCustomers,
			wantPrio: 80,
		},
		{
			name:     "integrations_and_security",
			rawURL:   "https://acme.example/integrations/aws",
			tier:     HostPrimary,
			wantCat:  CatTechAndTrust,
			wantPrio: 75,
		},
		{
			name:     "secondary_docs_root_gets_offerings_not_homepage",
			rawURL:   "https://docs.acme.example/",
			tier:     HostSecondaryUseful,
			wantCat:  CatOfferings,
			wantPrio: 85,
		},
		{
			name:     "secondary_blog_gets_priority_adjustment",
			rawURL:   "https://blog.acme.example/2026/news",
			tier:     HostSecondaryUseful,
			wantCat:  CatOther,
			wantPrio: 20,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.rawURL)
			if err != nil {
				t.Fatal(err)
			}
			gotCat, gotPrio := ClassifyPageURL(u, tc.anchor, tc.tier)
			if gotCat != tc.wantCat || gotPrio != tc.wantPrio {
				t.Fatalf("ClassifyPageURL(%q, %q, %q) = (%q, %d), want (%q, %d)",
					tc.rawURL, tc.anchor, tc.tier, gotCat, gotPrio, tc.wantCat, tc.wantPrio)
			}
		})
	}
}

func TestPrioritizeCandidatesRespectsCategoryAndSubdomainCaps(t *testing.T) {
	cands := []DiscoveryCandidate{
		{URL: "https://acme.example/", HostTier: HostPrimary},
		{URL: "https://acme.example/products/a", HostTier: HostPrimary},
		{URL: "https://acme.example/products/b", HostTier: HostPrimary},
		{URL: "https://acme.example/products/c", HostTier: HostPrimary},
		{URL: "https://docs.acme.example/api", HostTier: HostSecondaryUseful},
		{URL: "https://docs.acme.example/sdk", HostTier: HostSecondaryUseful},
		{URL: "https://blog.acme.example/post-1", HostTier: HostSecondaryUseful},
		{URL: "https://acme.example/about", HostTier: HostPrimary},
		{URL: "https://acme.example/customers", HostTier: HostPrimary},
		{URL: "https://login.acme.example/", HostTier: HostExcluded},
	}

	sel := PrioritizeCandidates(cands, PriorityBudget{
		MaxPages:            6,
		MaxPerCategory:      2,
		MaxSubdomainPages:   2,
		MaxPerSubdomainHost: 1,
	})
	if !sel.Truncated || len(sel.Selected) != 6 {
		t.Fatalf("expected truncated selection of 6, got len=%d truncated=%v", len(sel.Selected), sel.Truncated)
	}
	if sel.Selected[0].URL != "https://acme.example/" {
		t.Fatalf("homepage should be first, got %q", sel.Selected[0].URL)
	}
	docsCount := 0
	for _, s := range sel.Selected {
		if strings.Contains(s.URL, "docs.acme.example") {
			docsCount++
		}
		if strings.Contains(s.URL, "login.acme.example") {
			t.Fatal("excluded host leaked into selection")
		}
	}
	if docsCount > 1 {
		t.Fatalf("MaxPerSubdomainHost=1 violated: got %d docs URLs", docsCount)
	}
}

func TestExtractCleanedPagePreservesHeadingsLinkContextAndStripsBoilerplate(t *testing.T) {
	htmlDoc := `<!doctype html>
<html>
<head>
	<title>Acme Cloud</title>
	<meta name="description" content="Enterprise workflow automation">
	<style>.hero { color: red; }</style>
</head>
<body>
	<header>
		<nav>
			<a href="/products?utm_source=nav">Products</a>
			<a href="/case-studies">Case Studies</a>
			<a href="https://docs.acme.example/api">API Docs</a>
			<a href="https://login.acme.example/">Sign In</a>
		</nav>
	</header>
	<div id="onetrust-banner-sdk" role="dialog" aria-label="Cookie Consent">
		We use cookies to track visitors. <a href="/cookie-policy">Cookie Settings</a>
	</div>
	<main>
		<h1>Acme Workflow Cloud</h1>
		<p>Automate revenue workflows using <a href="/products/orchestrator">Acme Orchestrator</a> and native <a href="https://stripe.com/docs/api">Stripe Billing</a> connectors.</p>
		<h2>Enterprise Compliance</h2>
		<p>Certified under SOC 2 Type II and ISO 27001.</p>
		<h3>Customer Outcomes</h3>
		<p>Read the <a href="/case-studies/northstar">Northstar Bank story</a>.</p>
	</main>
	<footer>
		Copyright 2026 Acme Inc. <a href="/about">About Us</a>
	</footer>
	<script>console.log("ignore me");</script>
</body>
</html>`

	cp := ExtractCleanedPage(htmlDoc, "https://acme.example/", "https://acme.example/", 12_000)
	if cp.Title != "Acme Cloud" || cp.MetaDesc != "Enterprise workflow automation" {
		t.Fatalf("unexpected meta: title=%q desc=%q", cp.Title, cp.MetaDesc)
	}
	if len(cp.Headings) != 3 ||
		cp.Headings[0] != (HeadingSection{Level: 1, Text: "Acme Workflow Cloud"}) ||
		cp.Headings[1] != (HeadingSection{Level: 2, Text: "Enterprise Compliance"}) ||
		cp.Headings[2] != (HeadingSection{Level: 3, Text: "Customer Outcomes"}) {
		t.Fatalf("unexpected headings: %+v", cp.Headings)
	}
	// CleanText preserves Markdown headings and useful inline link context.
	for _, want := range []string{
		"# Acme Workflow Cloud",
		"## Enterprise Compliance",
		"### Customer Outcomes",
		"Acme Orchestrator (/products/orchestrator)",
		"Stripe Billing (stripe.com/docs/api)",
		"Northstar Bank story (/case-studies/northstar)",
	} {
		if !strings.Contains(cp.CleanText, want) {
			t.Errorf("CleanText missing %q:\n%s", want, cp.CleanText)
		}
	}
	// Boilerplate nav, footer, script, style, and cookie banner stripped from CleanText.
	for _, unwanted := range []string{"Sign In", "Copyright 2026", "We use cookies", "console.log", ".hero"} {
		if strings.Contains(cp.CleanText, unwanted) {
			t.Errorf("boilerplate %q leaked into CleanText:\n%s", unwanted, cp.CleanText)
		}
	}
	// Nav/footer discovery links ARE captured in InternalLinks (normalized & boundary-checked), while login & cookie banner are excluded.
	links := map[string]InternalLink{}
	for _, l := range cp.InternalLinks {
		links[l.URL] = l
	}
	for _, want := range []string{
		"https://acme.example/products",
		"https://acme.example/case-studies",
		"https://docs.acme.example/api",
		"https://acme.example/about",
		"https://acme.example/products/orchestrator",
		"https://acme.example/case-studies/northstar",
	} {
		if _, ok := links[want]; !ok {
			t.Errorf("missing expected InternalLink %q (got %+v)", want, cp.InternalLinks)
		}
	}
	if _, ok := links["https://login.acme.example/"]; ok {
		t.Error("excluded login subdomain leaked into InternalLinks")
	}
	if _, ok := links["https://acme.example/cookie-policy"]; ok {
		t.Error("cookie overlay link leaked into InternalLinks")
	}
	if cp.ContentHash == 0 {
		t.Error("expected non-zero ContentHash")
	}

	// Verify truncation flag when maxChars is exceeded.
	short := ExtractCleanedPage(htmlDoc, "https://acme.example/", "https://acme.example/", 30)
	if !short.Truncated || len([]rune(short.CleanText)) != 30 {
		t.Fatalf("expected Truncated=true len=30, got truncated=%v len=%d", short.Truncated, len([]rune(short.CleanText)))
	}
}
