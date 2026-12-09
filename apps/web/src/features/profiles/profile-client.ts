export type ProfileKind =
  | "business"
  | "customer_icp"
  | "investor_target"
  | "competitor_target"
  | "partner_target"

export type ProvenanceSource =
  | "user_entered"
  | "ai_inferred"
  | "merged"
  | "doc_extracted"
  | "website_extracted"

export type FieldProvenance = { source: ProvenanceSource }

export type FactProvenance = {
  source: ProvenanceSource
  doc_id?: string
  filename?: string
  source_url?: string
  page?: number | null
  section?: string
  quote?: string
}

export type Fact = {
  text: string
  provenance?: FactProvenance
}

export type DocRef = {
  doc_id: string
  filename?: string
}

export type ProductModule = {
  id: string
  name: string
  description?: string
  capabilities?: Fact[]
  problems_solved?: Fact[]
  use_cases?: Fact[]
  workflows?: Fact[]
  personas?: Fact[]
  keywords?: string[]
  docs?: DocRef[]
}

export type Product = {
  id: string
  name: string
  description?: string
  capabilities?: Fact[]
  problems_solved?: Fact[]
  use_cases?: Fact[]
  workflows?: Fact[]
  personas?: Fact[]
  keywords?: string[]
  modules?: ProductModule[]
  docs?: DocRef[]
}

export type BusinessData = {
  company_name?: string
  website?: string
  one_liner?: string
  product_summary?: string
  value_proposition?: string
  industries?: string[]
  geography?: string[]
  pricing_model?: string
  ideal_customer_note?: string
  fundraising_note?: string
  products?: Product[]
  field_provenance?: Record<string, FieldProvenance>
}

export type TargetData = {
  mode?: "user_defined" | "ai_recommended"
  hard_requirements?: Record<string, unknown>
  soft_preferences?: Record<string, unknown>
  exclusions?: Record<string, unknown>
  investment_stage?: string[]
  sectors?: string[]
  target_segments?: string[]
  problem_hypotheses?: string[]
  cheque_size?: string
  recency_window?: string
  keywords?: string[]
  decision_makers?: string[]
  notes?: string
  ai_rationale?: string
  inferred_assumptions?: string[]
  parent_product_versions?: Record<string, number>
  field_provenance?: Record<string, FieldProvenance>
}

export type WorkspaceProfile = {
  id: string
  workspace_id: string
  kind: ProfileKind
  name: string
  version: number
  status: "draft" | "approved" | "archived"
  stale_context: boolean
  scope_key?: string
  product_id?: string
  module_id?: string
  parent_business_version?: number | null
  data: BusinessData | TargetData
  approved_at?: string | null
  created_at: string
  updated_at: string
}

export type BusinessDocument = {
  id: string
  workspace_id: string
  business_profile_id?: string | null
  product_id?: string
  module_id?: string
  filename: string
  content_type: string
  byte_size: number
  sha256: string
  storage_path: string
  extracted_char_count: number
  extraction_status: "pending" | "extracted" | "failed"
  error_message?: string
  created_at: string
  updated_at: string
}

async function parseJSON<T>(res: Response): Promise<T> {
  if (!res.ok) {
    const text = await res.text().catch(() => "")
    throw new Error(text || `Request failed (${res.status})`)
  }
  return res.json() as Promise<T>
}

export const profileAPI = {
  list(kind?: ProfileKind, status?: string, signal?: AbortSignal) {
    const q = new URLSearchParams()
    if (kind) q.set("kind", kind)
    if (status) q.set("status", status)
    const suffix = q.toString() ? `?${q}` : ""
    return fetch(`/api/workspace-profiles${suffix}`, { signal }).then(r =>
      parseJSON<{ profiles: WorkspaceProfile[] }>(r)
    )
  },
  current(
    kind: ProfileKind,
    prefer?: "draft" | "approved",
    signal?: AbortSignal,
    scope?: { product_id?: string; module_id?: string; scope_key?: string }
  ) {
    const q = new URLSearchParams({ kind })
    if (prefer) q.set("prefer", prefer)
    if (scope?.product_id) q.set("product_id", scope.product_id)
    if (scope?.module_id) q.set("module_id", scope.module_id)
    if (scope?.scope_key != null) q.set("scope_key", scope.scope_key)
    return fetch(`/api/workspace-profiles/current?${q}`, { signal }).then(r =>
      parseJSON<{ profile: WorkspaceProfile | null }>(r)
    )
  },
  saveDraft(
    kind: ProfileKind,
    name: string,
    data: BusinessData | TargetData,
    scope?: { product_id?: string; module_id?: string; scope_key?: string }
  ) {
    return fetch(`/api/workspace-profiles`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        kind,
        name,
        data,
        product_id: scope?.product_id,
        module_id: scope?.module_id,
        scope_key: scope?.scope_key,
      }),
    }).then(r => parseJSON<{ profile: WorkspaceProfile }>(r))
  },
  recommendTarget(input: { kind: ProfileKind; product_id?: string; module_id?: string }) {
    return fetch(`/api/workspace-profiles/recommend-target`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then(r =>
      parseJSON<{ suggestion: TargetData; profile: WorkspaceProfile; auto_approved: boolean }>(r)
    )
  },
  approve(id: string) {
    return fetch(`/api/workspace-profiles/${id}/approve`, { method: "POST" }).then(r =>
      parseJSON<{ profile: WorkspaceProfile }>(r)
    )
  },
  acknowledgeStale(id: string) {
    return fetch(`/api/workspace-profiles/${id}/acknowledge-stale`, { method: "POST" }).then(r =>
      parseJSON<{ profile: WorkspaceProfile }>(r)
    )
  },
  suggest(input: {
    website?: string
    product_summary?: string
    company_name?: string
    value_proposition?: string
    industries?: string[]
    geography?: string[]
    field_provenance?: Record<string, FieldProvenance>
  }) {
    return fetch(`/api/workspace-profiles/suggest`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then(r => parseJSON<{ suggestion: BusinessData }>(r))
  },
  listDocuments(signal?: AbortSignal) {
    return fetch(`/api/workspace-profiles/business/documents`, { signal }).then(r =>
      parseJSON<{ documents: BusinessDocument[] }>(r)
    )
  },
  uploadDocument(file: File, meta?: { business_profile_id?: string; product_id?: string; module_id?: string }) {
    const fd = new FormData()
    fd.append("file", file)
    if (meta?.business_profile_id) fd.append("business_profile_id", meta.business_profile_id)
    if (meta?.product_id) fd.append("product_id", meta.product_id)
    if (meta?.module_id) fd.append("module_id", meta.module_id)
    return fetch(`/api/workspace-profiles/business/documents`, {
      method: "POST",
      body: fd,
    }).then(r => parseJSON<{ document: BusinessDocument }>(r))
  },
  deleteDocument(id: string) {
    return fetch(`/api/workspace-profiles/business/documents/${id}`, { method: "DELETE" }).then(r =>
      parseJSON<{ ok: boolean }>(r)
    )
  },
  extractDocument(id: string) {
    return fetch(`/api/workspace-profiles/business/documents/${id}/extract`, { method: "POST" }).then(r =>
      parseJSON<{ document: BusinessDocument; products: Product[]; error?: string }>(r)
    )
  },
  extractWebsite(website: string) {
    return fetch(`/api/workspace-profiles/business/extract-website`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ website }),
    }).then(r => parseJSON<{ products: Product[] }>(r))
  },
}
