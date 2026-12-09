package leadweb

import "testing"

func TestNormalizePageURLPreservesRefSlashesAndUnknownQueryParams(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{
			name: "preserves_ref_and_unknown_params_strips_tracking",
			in:   "HTTPS://ACME.EXAMPLE:443/products/?utm_source=google&ref=v2&fbclid=123&z=9&a=1#pricing",
			want: "https://acme.example/products?a=1&ref=v2&z=9",
			ok:   true,
		},
		{
			name: "preserves_repeated_internal_slashes",
			in:   "https://acme.example/docs//v2//guide/",
			want: "https://acme.example/docs//v2//guide",
			ok:   true,
		},
		{
			name: "preserves_trailing_double_slash",
			in:   "https://acme.example/route//",
			want: "https://acme.example/route//",
			ok:   true,
		},
		{
			name: "strips_default_http_port_and_keeps_root_slash",
			in:   "http://EXAMPLE.COM:80",
			want: "http://example.com/",
			ok:   true,
		},
		{
			name: "preserves_custom_port",
			in:   "https://acme.example:8443/about/",
			want: "https://acme.example:8443/about",
			ok:   true,
		},
		{
			name: "strips_hsa_and_mc_tracking_keeps_page_and_locale",
			in:   "https://acme.example/catalog?hsa_cam=99&mc_cid=abc&page=2&locale=en-US",
			want: "https://acme.example/catalog?locale=en-US&page=2",
			ok:   true,
		},
		{
			name: "rejects_non_http_schemes",
			in:   "mailto:sales@acme.example",
			ok:   false,
		},
		{
			name: "rejects_javascript_scheme",
			in:   "javascript:void(0)",
			ok:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, parsed, ok := NormalizePageURL(tc.in)
			if ok != tc.ok {
				t.Fatalf("NormalizePageURL(%q) ok=%v, want %v (got=%q)", tc.in, ok, tc.ok, got)
			}
			if !tc.ok {
				return
			}
			if got != tc.want || parsed == nil {
				t.Fatalf("NormalizePageURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestClassifyHostBoundaryThreeTierSubdomainPolicy(t *testing.T) {
	seed := "https://www.acme.co.uk/"

	cases := []struct {
		cand string
		want HostTier
	}{
		// Tier 1: Primary (root & www equivalence)
		{"https://acme.co.uk/products", HostPrimary},
		{"https://www.acme.co.uk/about", HostPrimary},

		// Tier 2: Secondary Useful subdomains
		{"https://docs.acme.co.uk/api", HostSecondaryUseful},
		{"https://blog.acme.co.uk/launch", HostSecondaryUseful},
		{"https://support.acme.co.uk/kb", HostSecondaryUseful},
		{"https://help.acme.co.uk/guide", HostSecondaryUseful},
		{"https://kb.acme.co.uk/article", HostSecondaryUseful},
		{"https://careers.acme.co.uk/eng", HostSecondaryUseful},
		{"https://jobs.acme.co.uk/openings", HostSecondaryUseful},
		{"https://customers.acme.co.uk/stories", HostSecondaryUseful},
		{"https://partners.acme.co.uk/ecosystem", HostSecondaryUseful},
		{"https://trust.acme.co.uk/soc2", HostSecondaryUseful},
		{"https://security.acme.co.uk/compliance", HostSecondaryUseful},
		{"https://developers.acme.co.uk/sdk", HostSecondaryUseful},

		// Tier 3: Excluded auth, infra, staging, unknown, off-org, directories
		{"https://login.acme.co.uk/", HostExcluded},
		{"https://auth.acme.co.uk/oauth", HostExcluded},
		{"https://accounts.acme.co.uk/", HostExcluded},
		{"https://sso.acme.co.uk/", HostExcluded},
		{"https://webmail.acme.co.uk/", HostExcluded},
		{"https://cdn.acme.co.uk/app.js", HostExcluded},
		{"https://staging.docs.acme.co.uk/", HostExcluded},
		{"https://randomhost.acme.co.uk/", HostExcluded},
		{"https://othercompany.co.uk/products", HostExcluded},
		{"https://www.linkedin.com/company/acme", HostExcluded},
	}

	for _, tc := range cases {
		if got := ClassifyHostBoundary(tc.cand, seed); got != tc.want {
			t.Errorf("ClassifyHostBoundary(%q, %q) = %q, want %q", tc.cand, seed, got, tc.want)
		}
	}
}

func TestIsExcludedCrawlPathAndDeduplicateURLs(t *testing.T) {
	for _, bad := range []string{
		"https://acme.example/login",
		"https://acme.example/auth/callback",
		"https://acme.example/checkout/step1",
		"https://acme.example/wp-admin/index.php",
		"https://acme.example/brochure.pdf",
		"https://acme.example/logo.png",
	} {
		if !IsExcludedCrawlPath(bad) {
			t.Errorf("expected %q to be excluded", bad)
		}
	}
	if IsExcludedCrawlPath("https://acme.example/products?ref=v2") {
		t.Error("expected /products?ref=v2 NOT to be excluded")
	}

	deduped := DeduplicateURLs([]string{
		"https://ACME.EXAMPLE/products/?utm_source=x&ref=v2",
		"https://acme.example/products?ref=v2&fbclid=abc",
		"https://acme.example/products?ref=v3",
	})
	if len(deduped) != 2 || deduped[0] != "https://acme.example/products?ref=v2" || deduped[1] != "https://acme.example/products?ref=v3" {
		t.Fatalf("unexpected DeduplicateURLs result: %v", deduped)
	}
}
