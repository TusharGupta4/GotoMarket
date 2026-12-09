import { afterEach, expect, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"

import { CompanyIntelligencePanel } from "../src/components/company-intelligence-panel"
import { enrichLead, fetchLeadIntelligence, type CompanyIntelligence, type IntelFact } from "../src/lib/api"

const originalFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = originalFetch
})

const emptyFields = {
  company_overview: null, business_model: null, products: null, services: null, target_industries: null,
  customer_segments: null, integrations_and_partners: null, customers_and_partnerships: null,
  case_studies: null, certifications_and_compliance: null,
}

function fact(over: Partial<IntelFact>): IntelFact {
  return {
    value: "x", source_url: "https://acme.example/", evidence_type: "first_party_page_text_citation",
    confidence: 0.9, validation_status: "verified_grounded", extractor: "llm", ...over,
  }
}

function intel(over: Partial<CompanyIntelligence> = {}): CompanyIntelligence {
  return {
    lead_id: 1, schema_version: 1, status: "complete", cached: false, extracted_at: "2026-12-01T00:00:00Z",
    website: "https://acme.example", discovery: { pages_analyzed: ["https://acme.example/"] },
    verified: { ...emptyFields, products: [fact({ value: "RouteIQ", source_url: "https://acme.example/products" })] },
    unverified: { ...emptyFields, case_studies: [fact({ value: "Saved Globex 40%", validation_status: "unverified_inferred", evidence_type: "ai_inference", source_url: "https://acme.example/blog" })] },
    ...over,
  }
}

const baseProps = { loading: false, onRetryLoad: () => {}, analyzing: false, onAnalyze: () => {} }

test("verified and unverified claims render in separate sections with source links and first-party labels", () => {
  const html = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={intel()} {...baseProps} />)
  const verified = html.slice(html.indexOf('data-testid="intel-verified"'), html.indexOf('data-testid="intel-unverified"'))
  const unverified = html.slice(html.indexOf('data-testid="intel-unverified"'))
  expect(verified).toContain("RouteIQ")
  expect(verified).not.toContain("Saved Globex")
  expect(unverified).toContain("Saved Globex 40%")
  expect(unverified).not.toContain("RouteIQ")
  expect(html).toContain('href="https://acme.example/products"')
  expect(html).toContain("Quoted on company site")
  expect(html).toContain("Unverified · AI inference")
  expect(html).toContain("not independently verified")
  expect(html).not.toContain(">Independently verified<")
})

test("cached, empty, loading, error and analyzing states are shown", () => {
  const cached = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={intel({ cached: true })} {...baseProps} />)
  expect(cached).toContain("Cached result")
  expect(cached).toContain("Re-analyze")

  const empty = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={intel({ status: "not_analyzed" })} {...baseProps} />)
  expect(empty).toContain('data-testid="intel-empty"')
  expect(empty).toContain("Analyze Company")

  const noSite = renderToStaticMarkup(<CompanyIntelligencePanel website="" data={undefined} {...baseProps} />)
  expect(noSite).toContain("has no website")
  expect(noSite).toMatch(/<button[^>]*disabled/)

  const loading = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={undefined} {...baseProps} loading />)
  expect(loading).not.toContain('data-testid="intel-empty"')

  const loadErr = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={undefined} {...baseProps} loadError={new Error("boom")} />)
  expect(loadErr).toContain("boom")
  expect(loadErr).toContain("Retry")

  const analyzing = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={undefined} {...baseProps} analyzing />)
  expect(analyzing).toContain("Crawling acme.example")

  const failed = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={undefined} {...baseProps} analyzeError={new Error("Lead has no website URL to analyze")} />)
  expect(failed).toContain("Lead has no website URL to analyze")
})

test("a seed-level stop explains the real cause instead of always blaming robots.txt", () => {
  const stopped = (outcome: string) => intel({
    status: "robots_blocked", verified: emptyFields, unverified: emptyFields,
    discovery: { pages_analyzed: null, robots_outcome: outcome },
  })
  const blocked = renderToStaticMarkup(<CompanyIntelligencePanel website="x.example" data={stopped("blocked_url")} {...baseProps} />)
  expect(blocked).toContain("network safety policy")
  expect(blocked).not.toContain("robots policy does not allow")
  const robots = renderToStaticMarkup(<CompanyIntelligencePanel website="x.example" data={stopped("restricted_403")} {...baseProps} />)
  expect(robots).toContain("robots policy does not allow crawling")
})

test("a non-http source link is never rendered as a link", () => {
  const data = intel({ verified: { ...emptyFields, products: [fact({ value: "P", source_url: "javascript:alert(1)" })] } })
  const html = renderToStaticMarkup(<CompanyIntelligencePanel website="acme.example" data={data} {...baseProps} />)
  expect(html).not.toContain('href="javascript')
  expect(html).toContain("<span>Source: javascript:alert(1)</span>") // shown as inert text only
})

test("fetchLeadIntelligence reads the GET route and surfaces failures", async () => {
  let url = ""
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    url = String(input)
    return new Response(JSON.stringify(intel()), { status: 200 })
  }) as typeof fetch
  expect((await fetchLeadIntelligence(7)).status).toBe("complete")
  expect(url).toContain("/api/lead/7/intelligence")

  globalThis.fetch = (async () => new Response("{}", { status: 500 })) as typeof fetch
  await expect(fetchLeadIntelligence(7)).rejects.toThrow("500")
})

test("enrichLead streams the company_intelligence result payload and passes force_refresh", async () => {
  let url = ""
  const frames = [
    { step: "start", action: "company_intelligence", message: "Analyzing" },
    { step: "result", action: "company_intelligence", cached: false, payload: intel() },
    { step: "done", status: "complete", cached: false },
  ]
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    url = String(input)
    expect(init?.method).toBe("POST")
    return new Response(frames.map(f => `data: ${JSON.stringify(f)}\n\n`).join(""), { status: 200 })
  }) as typeof fetch

  const seen: Array<Record<string, unknown>> = []
  await enrichLead(7, "company_intelligence", (e) => seen.push(e), { forceRefresh: true })
  expect(url).toContain("/api/lead/7/enrich?action=company_intelligence&force_refresh=true")
  expect(seen.map(e => e.step)).toEqual(["start", "result", "done"])
  expect((seen[1].payload as CompanyIntelligence).verified.products?.[0].value).toBe("RouteIQ")

  await enrichLead(7, "company_intelligence", () => {})
  expect(url).not.toContain("force_refresh")
})
