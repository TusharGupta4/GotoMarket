package firmo

import "testing"

func TestExtractStructuredFactsConservativeMapping(t *testing.T) {
	pageHTML := `<html><head>
	<script type="application/ld+json">{
		"@context": "https://schema.org",
		"@graph": [
			{
				"@type": "Organization",
				"name": "Acme Cloud",
				"description": "Enterprise workflow automation software.",
				"industry": "Enterprise Software",
				"knowsAbout": ["Workflow Automation", "Kubernetes", "Revenue Operations"],
				"award": ["Forbes Cloud 100", "G2 Leader 2025"],
				"audience": {"@type": "Audience", "audienceType": "Businesses"},
				"hasOfferCatalog": {
					"@type": "OfferCatalog",
					"itemListElement": [
						{"@type": "SoftwareApplication", "name": "Acme Flow", "description": "Visual workflow builder.", "applicationCategory": "BusinessApplication"},
						{"@type": "Service", "name": "Managed Migration", "description": "White-glove enterprise migration service."}
					]
				}
			}
		]
	}</script>
	</head><body></body></html>`

	got := ExtractStructuredFacts(pageHTML, "https://acme.io/products")
	if got.CompanyName != "Acme Cloud" {
		t.Fatalf("CompanyName = %q, want Acme Cloud", got.CompanyName)
	}
	if got.Industry != "Enterprise Software" {
		t.Fatalf("Industry = %q, want Enterprise Software", got.Industry)
	}
	if len(got.Products) != 1 || got.Products[0].Name != "Acme Flow" {
		t.Fatalf("Products = %+v, want [Acme Flow]", got.Products)
	}
	if len(got.Services) != 1 || got.Services[0].Name != "Managed Migration" {
		t.Fatalf("Services = %+v, want [Managed Migration]", got.Services)
	}
	// knowsAbout must stay in Capabilities and never leak into Products.
	if len(got.Capabilities) != 3 {
		t.Fatalf("Capabilities = %+v, want 3 knowsAbout items", got.Capabilities)
	}
	// award must stay in Awards only.
	if len(got.Awards) != 2 {
		t.Fatalf("Awards = %+v, want 2 award items", got.Awards)
	}
	if got.Truncated {
		t.Errorf("expected Truncated=false for well-formed script tag")
	}
}
