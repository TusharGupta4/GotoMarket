import { describe, expect, test } from "bun:test"
import type { TargetData, WorkspaceProfile } from "@/features/profiles/profile-client"

describe("target strategy client types", () => {
  test("accepts AI rationale, assumptions, and scoped profile fields", () => {
    const data: TargetData = {
      mode: "ai_recommended",
      target_segments: ["Private Universities"],
      problem_hypotheses: ["Manual attendance"],
      cheque_size: "$250k",
      ai_rationale: "Grounded in Academics module capabilities",
      inferred_assumptions: ["Buyer titles are placeholders"],
      field_provenance: { target_segments: { source: "ai_inferred" } },
    }
    const profile: WorkspaceProfile = {
      id: "1",
      workspace_id: "ws",
      kind: "customer_icp",
      name: "Academics strategy",
      version: 1,
      status: "draft",
      stale_context: false,
      scope_key: "product:p1:module:m1",
      product_id: "p1",
      module_id: "m1",
      data,
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-01T00:00:00Z",
    }
    expect(profile.scope_key).toContain("module")
    expect(data.mode).toBe("ai_recommended")
  })
})
