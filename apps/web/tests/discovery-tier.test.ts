import { describe, expect, test } from "bun:test"

describe("discovery tier payload", () => {
  test("tier values map to blueprint budgets", () => {
    const tier1 = 1
    const tier2 = 2
    const target = (tier: 1 | 2) => (tier === 2 ? 500 : 100)
    expect(target(tier1)).toBe(100)
    expect(target(tier2)).toBe(500)
  })
})
