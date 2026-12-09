import { afterEach, expect, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"

import { InvestorIntelligencePanel } from "../src/components/investor-intelligence-panel"
import { fetchLeadIntelligenceTimeline, type IntelFact, type InvestorIntelligence } from "../src/lib/api"

const originalFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = originalFetch
})

function fact(over: Partial<IntelFact>): IntelFact {
  return {
    value: "Seed",
    source_url: "https://delhiangelnetwork.in/",
    evidence_type: "first_party_page_text_citation",
    confidence: 0.8,
    validation_status: "verified_grounded",
    extractor: "llm",
    ...over,
  }
}

function investorIntel(over: Partial<InvestorIntelligence> = {}): InvestorIntelligence {
  return {
    schema_version: 1,
    status: "partial_truncated",
    website: "https://delhiangelnetwork.in",
    fund_name: "Delhi Angel Network",
    extracted_at: "2026-12-03T12:35:12Z",
    investment_thesis: [fact({ value: "Early-stage Indian tech startups" })],
    preferred_sectors: [fact({ value: "EdTech & B2B SaaS" })],
    funding_stages: [fact({ value: "Pre-Seed & Seed" })],
    geography: [fact({ value: "India" })],
    portfolio_companies: [fact({ value: "Spinny" })],
    check_size: [],
    team_roles: [fact({ value: "General Partner" })],
    source_urls: ["https://delhiangelnetwork.in/", "https://delhiangelnetwork.in/about.html"],
    confidence: 0.8,
    unverified: [fact({ value: "Unverified thesis note", validation_status: "unverified_inferred", confidence: 0.4 })],
    missing_fields: ["check_size"],
    discovery: { pages_analyzed: ["https://delhiangelnetwork.in/"] },
    ...over,
  }
}

test("InvestorIntelligencePanel renders verified fields, unverified signals, missing fields, and source links", () => {
  const html = renderToStaticMarkup(
    <InvestorIntelligencePanel
      website="https://delhiangelnetwork.in"
      investor={investorIntel()}
      loading={false}
      loadError={null}
      onRetryLoad={() => {}}
    />,
  )
  expect(html).toContain("Investor intelligence")
  expect(html).toContain("partial_truncated")
  expect(html).toContain("Confidence: 80%")
  expect(html).toContain("Early-stage Indian tech startups")
  expect(html).toContain("EdTech &amp; B2B SaaS")
  expect(html).toContain("Spinny")
  expect(html).toContain("Unverified thesis note")
  expect(html).toContain("Missing information (not fabricated)")
  expect(html).toContain("Check size")
  expect(html).toContain('href="https://delhiangelnetwork.in/about.html"')
})

test("fetchLeadIntelligenceTimeline requests /api/lead/{id}/intelligence-timeline", async () => {
  let calledUrl = ""
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    calledUrl = String(input)
    return new Response(JSON.stringify({ lead_id: 470, signals: [] }), { status: 200 })
  }) as typeof fetch

  const res = await fetchLeadIntelligenceTimeline(470)
  expect(calledUrl).toContain("/api/lead/470/intelligence-timeline")
  expect(res.lead_id).toBe(470)
})
