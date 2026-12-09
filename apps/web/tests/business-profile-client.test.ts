import { describe, expect, test } from "bun:test"
import type { BusinessData, Fact } from "@/features/profiles/profile-client"
import { linesToFacts } from "@/features/profiles/product-module-editor"

describe("business profile client types", () => {
  test("business data accepts provenance badges", () => {
    const data: BusinessData = {
      company_name: "Acme",
      website: "https://acme.example",
      value_proposition: "AI for ops",
      field_provenance: {
        website: { source: "user_entered" },
        value_proposition: { source: "ai_inferred" },
      },
    }
    expect(data.field_provenance?.website?.source).toBe("user_entered")
    expect(data.field_provenance?.value_proposition?.source).toBe("ai_inferred")
  })
})

describe("linesToFacts provenance preservation", () => {
  const existing: Fact[] = [
    {
      text: "Attendance integration",
      provenance: {
        source: "doc_extracted",
        doc_id: "doc-1",
        filename: "catalogue.pdf",
        page: 3,
        section: "01. Academics Management",
        quote: "Attendance integration",
      },
    },
    {
      text: "Cloud campus portal",
      provenance: {
        source: "website_extracted",
        source_url: "https://example.com/product",
      },
    },
    {
      text: "University Registrars",
      provenance: {
        source: "ai_inferred",
      },
    },
  ]

  test("preserves original provenance for unchanged lines (including normalized whitespace/case)", () => {
    const out = linesToFacts(
      "  attendance integration  \nCloud campus portal\nUniversity Registrars",
      existing
    )
    expect(out).toHaveLength(3)
    expect(out[0]?.provenance).toEqual(existing[0]?.provenance)
    expect(out[1]?.provenance).toEqual(existing[1]?.provenance)
    expect(out[2]?.provenance).toEqual(existing[2]?.provenance)
  })

  test("marks materially edited and newly added lines as user_entered and drops deleted lines", () => {
    // Keep 1st, edit 2nd, delete 3rd, add a 4th line.
    const out = linesToFacts(
      "Attendance integration\nCloud campus portal with SSO\nManual fee reconciliation",
      existing
    )
    expect(out).toHaveLength(3)
    expect(out[0]).toEqual({
      text: "Attendance integration",
      provenance: existing[0]?.provenance,
    })
    expect(out[1]).toEqual({
      text: "Cloud campus portal with SSO",
      provenance: { source: "user_entered" },
    })
    expect(out[2]).toEqual({
      text: "Manual fee reconciliation",
      provenance: { source: "user_entered" },
    })
  })
})
