/** Phase 4 score breakdown parsed from leads.field_provenance. */

export type ScoreSnapshot = {
  snapshotId: string
  stage: string
  score: number | null
  primaryKind: string
  timestamp: string
  reason: string
}

export type ScoreBreakdown = {
  icpFit: number | null
  buyingIntent: number | null
  investorFit: number | null
  productFit: number | null
  thesisAlignment: number | null
  stageAlignment: number | null
  geographyAlignment: number | null
  primary: number | null
  primaryKind: string
  confidence: number | null
  completeness: number | null
  unknowns: string[]
  contradictions: string[]
  discoveryScore: number | null
  enrichedScore: number | null
  scoreHistory: ScoreSnapshot[]
}

const empty: ScoreBreakdown = {
  icpFit: null,
  buyingIntent: null,
  investorFit: null,
  productFit: null,
  thesisAlignment: null,
  stageAlignment: null,
  geographyAlignment: null,
  primary: null,
  primaryKind: "",
  confidence: null,
  completeness: null,
  unknowns: [],
  contradictions: [],
  discoveryScore: null,
  enrichedScore: null,
  scoreHistory: [],
}

function asNum(v: unknown): number | null {
  return typeof v === "number" && Number.isFinite(v) ? v : null
}

function asStrList(v: unknown): string[] {
  if (!Array.isArray(v)) return []
  return v.filter((x): x is string => typeof x === "string" && x.trim() !== "")
}

function asHistory(v: unknown): ScoreSnapshot[] {
  if (!Array.isArray(v)) return []
  const out: ScoreSnapshot[] = []
  for (const item of v) {
    if (!item || typeof item !== "object") continue
    const r = item as Record<string, unknown>
    const dims = r.dimensions && typeof r.dimensions === "object" ? (r.dimensions as Record<string, unknown>) : {}
    const score = asNum(r.score)
    if (score === null) continue
    out.push({
      snapshotId: typeof r.snapshot_id === "string" ? r.snapshot_id : `${out.length}`,
      stage: typeof r.stage === "string" ? r.stage : "enriched",
      score,
      primaryKind: typeof dims.primary_kind === "string" ? dims.primary_kind : "",
      timestamp: typeof r.timestamp === "string" ? r.timestamp : "",
      reason: typeof r.reason === "string" ? r.reason : "",
    })
  }
  return out
}

export function parseScoreBreakdown(fieldProvenance?: string | Record<string, unknown> | null): ScoreBreakdown {
  if (!fieldProvenance) return { ...empty }
  try {
    const parsed = typeof fieldProvenance === "string" ? JSON.parse(fieldProvenance) : fieldProvenance
    if (!parsed || typeof parsed !== "object") return { ...empty }
    const scores = (parsed as Record<string, unknown>).scores
    const meta = (parsed as Record<string, unknown>).score_meta
    const s = scores && typeof scores === "object" ? (scores as Record<string, unknown>) : {}
    const m = meta && typeof meta === "object" ? (meta as Record<string, unknown>) : {}
    const root = parsed as Record<string, unknown>
    return {
      icpFit: asNum(s.icp_fit),
      buyingIntent: asNum(s.buying_intent),
      investorFit: asNum(s.investor_fit),
      productFit: asNum(s.product_fit),
      thesisAlignment: asNum(s.thesis_alignment),
      stageAlignment: asNum(s.stage_alignment),
      geographyAlignment: asNum(s.geography_alignment),
      primary: asNum(s.primary),
      primaryKind: typeof s.primary_kind === "string" ? s.primary_kind : "",
      confidence: asNum(m.confidence),
      completeness: asNum(m.data_completeness),
      unknowns: asStrList(m.unknown_factors),
      contradictions: asStrList(m.contradictions),
      discoveryScore: asNum(root.discovery_score),
      enrichedScore: asNum(root.enriched_score),
      scoreHistory: asHistory(root.score_history),
    }
  } catch {
    return { ...empty }
  }
}

export function scoreLabel(kind: string): string {
  switch (kind) {
    case "investor_fit":
      return "Investor Fit"
    case "buying_intent":
      return "Buying Intent"
    case "icp_fit":
      return "ICP Fit"
    case "product_fit":
      return "Product Fit"
    case "thesis_alignment":
      return "Thesis Alignment"
    case "stage_alignment":
      return "Stage Alignment"
    case "geography_alignment":
      return "Geography Alignment"
    default:
      return "Score"
  }
}
