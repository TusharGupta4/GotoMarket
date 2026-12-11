/** Parsers for Batch 1 / Step 7 field_provenance keys shown on Lead Detail & Lists. */

export type InstitutionStatus =
  | "discovered"
  | "researched"
  | "contactable"
  | "qualified"
  | "needs_review"

export type ModuleAvailStatus = "available" | "not_found_publicly" | "unknown"

export interface StudentStrength {
  value: number | null
  status: "verified" | "estimated" | "unknown" | string
  source_url?: string
  source_type?: string
  academic_year?: string
  estimation_method?: string
}

export interface ERPDetection {
  vendor?: string
  portal_urls?: string[]
  facilities_detected?: string[]
  evidence_urls?: string[]
}

export interface ModuleAvailEntry {
  status: ModuleAvailStatus | string
  evidence_url?: string
}

export interface PriorityFit {
  priority_tier?: string
  outreach_recommendation?: string
  fit_explanation?: string
}

export interface ActiveOpportunity {
  signal_type?: string
  strength?: string
  title?: string
  summary?: string
  source_url?: string
  evidence_excerpt?: string
  detected_at?: string
}

export interface InstitutionIntel {
  institutionStatus?: InstitutionStatus | string
  studentStrength?: StudentStrength
  erpDetection?: ERPDetection
  moduleAvailability?: Record<string, ModuleAvailEntry>
  priorityFit?: PriorityFit
  moduleFits?: Array<Record<string, unknown>>
  activeOpportunities?: ActiveOpportunity[]
}

export function parseProvenanceObject(raw?: string | null): Record<string, unknown> {
  if (!raw || !raw.trim()) return {}
  try {
    const v = JSON.parse(raw)
    return v && typeof v === "object" ? (v as Record<string, unknown>) : {}
  } catch {
    return {}
  }
}

export function parseInstitutionIntel(fieldProvenance?: string | null): InstitutionIntel {
  const p = parseProvenanceObject(fieldProvenance)
  const ss = p.student_strength as StudentStrength | undefined
  const erp = p.erp_detection as ERPDetection | undefined
  const avail = p.module_availability as Record<string, ModuleAvailEntry> | undefined
  let priority = p.priority_fit as PriorityFit | undefined
  const phase4 = p.phase4_fit as Record<string, unknown> | undefined
  if (!priority && phase4) {
    if (phase4.priority_fit && typeof phase4.priority_fit === "object") {
      priority = phase4.priority_fit as PriorityFit
    } else if (typeof phase4.priority_tier === "string") {
      priority = {
        priority_tier: String(phase4.priority_tier),
        outreach_recommendation: phase4.outreach_recommendation ? String(phase4.outreach_recommendation) : undefined,
        fit_explanation: phase4.fit_explanation ? String(phase4.fit_explanation) : undefined,
      }
    }
  }
  const opps = Array.isArray(p.active_opportunities)
    ? (p.active_opportunities as ActiveOpportunity[])
    : undefined
  const moduleFits = Array.isArray(phase4?.module_fits)
    ? (phase4!.module_fits as Array<Record<string, unknown>>)
    : Array.isArray(p.module_fits)
      ? (p.module_fits as Array<Record<string, unknown>>)
      : undefined

  return {
    institutionStatus: typeof p.institution_status === "string" ? p.institution_status : undefined,
    studentStrength: ss,
    erpDetection: erp,
    moduleAvailability: avail,
    priorityFit: priority,
    moduleFits,
    activeOpportunities: opps,
  }
}

export function formatStudentStrength(ss?: StudentStrength): string {
  if (!ss || ss.status === "unknown" || ss.value == null) return "Unavailable"
  if (ss.status === "estimated") {
    const method = ss.estimation_method ? ` · ${ss.estimation_method}` : ""
    return `Estimated (~${ss.value.toLocaleString()})${method}`
  }
  const year = ss.academic_year ? ` · ${ss.academic_year}` : ""
  const src = ss.source_type ? ` · ${ss.source_type}` : ""
  return `${ss.value.toLocaleString()}${src}${year}`
}

export function formatModuleStatus(status?: string): string {
  switch (status) {
    case "available":
      return "Available"
    case "not_found_publicly":
      return "Not Found Publicly"
    case "unknown":
    default:
      return "Unknown"
  }
}

export function formatOutreach(rec?: string): string {
  switch (rec) {
    case "contact_first":
      return "Contact First"
    case "contact_later":
      return "Contact Later"
    case "enrich_first":
      return "Enrich First"
    default:
      return rec || "—"
  }
}

export function hasActiveOpportunities(fieldProvenance?: string | null): boolean {
  const intel = parseInstitutionIntel(fieldProvenance)
  return (intel.activeOpportunities?.length ?? 0) > 0
}
