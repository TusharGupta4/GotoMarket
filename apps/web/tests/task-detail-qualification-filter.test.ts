import { describe, expect, test } from "bun:test"
import { filterLeadsByQualification, formatOrgClassLabel, getLeadQualificationState } from "../src/components/task-detail-card"

describe("task-detail-card qualification filtering", () => {
  const mkLead = (id: number, state?: string, scoreTier = "warm") => ({
    id,
    company: `Company ${id}`,
    score_tier: scoreTier,
    field_provenance: state ? JSON.stringify({ qualification_state: state }) : "{}",
  })

  const leads = [
    ...Array.from({ length: 4 }, (_, i) => mkLead(i + 1, "qualified", "hot")),
    ...Array.from({ length: 12 }, (_, i) => mkLead(i + 5, "partially_qualified", "warm")),
  ]

  test("Qualified filter displays exactly 4 records", () => {
    const res = filterLeadsByQualification(leads, "qualified")
    expect(res).toHaveLength(4)
    expect(res.every(l => getLeadQualificationState(l) === "qualified")).toBe(true)
  })

  test("Partial filter displays exactly 12 records", () => {
    const res = filterLeadsByQualification(leads, "partially_qualified")
    expect(res).toHaveLength(12)
    expect(res.every(l => getLeadQualificationState(l) === "partially_qualified")).toBe(true)
  })

  test("All filter displays all 16 stored records and excludes rejected", () => {
    const withRejected = [...leads, mkLead(99, "rejected", "unqualified")]
    const res = filterLeadsByQualification(withRejected, "all")
    expect(res).toHaveLength(16)
    expect(res.some(l => l.id === 99)).toBe(false)
  })

  test("Switching filters repeatedly updates results consistently", () => {
    expect(filterLeadsByQualification(leads, "qualified")).toHaveLength(4)
    expect(filterLeadsByQualification(leads, "partially_qualified")).toHaveLength(12)
    expect(filterLeadsByQualification(leads, "all")).toHaveLength(16)
    expect(filterLeadsByQualification(leads, "qualified")).toHaveLength(4)
  })

  test("Missing qualification_state is never silently treated as qualified", () => {
    const missing = [{ id: 50, company: "NoState Co", score_tier: "hot", field_provenance: "{}" }]
    expect(getLeadQualificationState(missing[0])).toBe("")
    expect(filterLeadsByQualification(missing, "qualified")).toHaveLength(0)
    expect(filterLeadsByQualification(missing, "partially_qualified")).toHaveLength(0)
    expect(filterLeadsByQualification(missing, "all")).toHaveLength(1)
  })

  test("Investor and customer org class labels are human-readable", () => {
    expect(formatOrgClassLabel("genuine_vc")).toBe("Genuine VC")
    expect(formatOrgClassLabel("portfolio_company")).toBe("Portfolio company")
    expect(formatOrgClassLabel("investor_directory")).toBe("Investor directory")
    expect(formatOrgClassLabel("potential_customer")).toBe("Potential customer")
    expect(formatOrgClassLabel("competitor_vendor")).toBe("Competitor / vendor")
    expect(formatOrgClassLabel("")).toBe("—")
  })
})
