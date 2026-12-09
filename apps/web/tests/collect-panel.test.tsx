import { afterEach, describe, expect, test } from "bun:test"
import { renderToStaticMarkup } from "react-dom/server"

import {
  CollectPanel,
  buildCollectPanelOptions,
  isCollectSubmitDisabled,
} from "@/components/collect-panel"
import { submitCollect } from "@/lib/api"

const originalFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = originalFetch
})

describe("CollectPanel autonomous & exploratory discovery", () => {
  test("autonomous mode permits empty query and preserves customer/investor tracks", () => {
    expect(
      isCollectSubmitDisabled({
        loading: false,
        query: "",
        mode: "autonomous",
        profileMode: "customers",
      }),
    ).toBe(false)

    expect(
      isCollectSubmitDisabled({
        loading: false,
        query: "   ",
        mode: "autonomous",
        profileMode: "investors",
      }),
    ).toBe(false)

    const custOpts = buildCollectPanelOptions({
      mode: "autonomous",
      profileMode: "customers",
      discoveryTier: 1,
      industries: "",
      dmTitles: "",
      stages: "",
      exclusions: "",
    })
    expect(custOpts.mode).toBe("autonomous")
    expect(custOpts.track).toBe("customer")
    expect(custOpts.discovery_tier).toBe(1)

    const invOpts = buildCollectPanelOptions({
      mode: "autonomous",
      profileMode: "investors",
      discoveryTier: 1,
      industries: "",
      dmTitles: "",
      stages: "",
      exclusions: "",
    })
    expect(invOpts.mode).toBe("autonomous")
    expect(invOpts.track).toBe("investor")
  })

  test("exploratory mode continues requiring a manual query", () => {
    expect(
      isCollectSubmitDisabled({
        loading: false,
        query: "",
        mode: "exploratory",
        profileMode: "customers",
      }),
    ).toBe(true)

    expect(
      isCollectSubmitDisabled({
        loading: false,
        query: "SaaS founders India",
        mode: "exploratory",
        profileMode: "customers",
      }),
    ).toBe(false)

    const expOpts = buildCollectPanelOptions({
      mode: "exploratory",
      profileMode: "customers",
      discoveryTier: 1,
      industries: "",
      dmTitles: "",
      stages: "",
      exclusions: "",
    })
    expect(expOpts.mode).toBe("exploratory")
    expect(expOpts.track).toBeUndefined()
  })

  test("submitCollect sends mode=autonomous with empty query and surfaces HTTP 409 strategy errors", async () => {
    let seenBody: Record<string, unknown> | null = null
    globalThis.fetch = (async (_url, init) => {
      seenBody = JSON.parse(String(init?.body || "{}"))
      return new Response(JSON.stringify({ ok: true, job_id: "job-1", query: "synthesized" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      })
    }) as typeof fetch

    const opts = buildCollectPanelOptions({
      mode: "autonomous",
      profileMode: "customers",
      discoveryTier: 1,
      industries: "",
      dmTitles: "",
      stages: "",
      exclusions: "",
    })
    const res = await submitCollect("", undefined, undefined, opts)
    expect(res.ok).toBe(true)
    expect(seenBody).toMatchObject({
      mode: "autonomous",
      track: "customer",
      discovery_tier: 1,
    })
    expect(seenBody?.query).toBeUndefined()

    globalThis.fetch = (async () =>
      new Response(
        JSON.stringify({ detail: "approved non-stale Target Strategy required before autonomous discovery" }),
        { status: 409, headers: { "Content-Type": "application/json" } },
      )) as typeof fetch

    await expect(submitCollect("", undefined, undefined, opts)).rejects.toThrow(
      "approved non-stale Target Strategy required",
    )
  })

  test("CollectPanel renders enabled Collect button by default and keeps Tier 2 disabled", () => {
    const html = renderToStaticMarkup(<CollectPanel />)
    expect(html).toContain('aria-label="Discovery mode"')
    expect(html).toContain('aria-label="Search profile"')
    expect(html).toContain("Tier 1 (100)")
    expect(html).not.toContain("Tier 2 (500)</option>")
    expect(html).toContain('<button type="submit"')
    expect(html).not.toMatch(/<button type="submit"[^>]*disabled=""/)
  })
})
