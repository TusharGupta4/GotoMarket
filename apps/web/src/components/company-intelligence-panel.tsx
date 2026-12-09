import { AlertCircle, CheckCircle2, ExternalLink, HelpCircle, Loader2, RefreshCw, ShieldAlert, Sparkles } from "lucide-react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import type { CompanyIntelligence, IntelFact, IntelFieldKey, IntelFields, IntelValidationStatus } from "@/lib/api"

// Display order and labels for the ten intelligence categories.
const FIELD_LABELS: Array<[IntelFieldKey, string]> = [
  ["company_overview", "Company overview"],
  ["business_model", "Business model"],
  ["products", "Products"],
  ["services", "Services"],
  ["target_industries", "Target industries"],
  ["customer_segments", "Customer segments"],
  ["integrations_and_partners", "Integrations & partners"],
  ["customers_and_partnerships", "Customers & partnerships"],
  ["case_studies", "Case studies"],
  ["certifications_and_compliance", "Certifications & compliance"],
]

// Website claims are first-party. Only a third-party registry may be labelled independently verified.
const STATUS_LABEL: Record<IntelValidationStatus, string> = {
  verified_structured_data: "Site structured data",
  verified_grounded: "Quoted on company site",
  unverified_inferred: "Unverified · AI inference",
  independently_verified: "Independently verified",
}

const STATUS_STYLE: Record<IntelValidationStatus, string> = {
  verified_structured_data: "border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
  verified_grounded: "border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400",
  unverified_inferred: "border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400",
  independently_verified: "border-blue-500/30 bg-blue-500/10 text-blue-600 dark:text-blue-400",
}

// robots_blocked is the status for every seed-level stop, so the robots outcome picks the wording.
const SEED_STOP_NOTE: Record<string, string> = {
  blocked_url: "This website address was refused by the network safety policy (private, invalid or unsupported address), so nothing was analyzed.",
  unreachable_timeout: "The website could not be reached, so nothing was analyzed.",
  server_error_5xx: "The website's robots.txt returned a server error, so the crawl was not attempted.",
}

function runStatusNote(data: CompanyIntelligence): string | undefined {
  if (data.status === "robots_blocked") {
    return SEED_STOP_NOTE[data.discovery?.robots_outcome ?? ""] ?? "The site's robots policy does not allow crawling, so nothing was analyzed."
  }
  return RUN_STATUS_NOTE[data.status]
}

const RUN_STATUS_NOTE: Record<string, string> = {
  no_pages: "No readable pages were found on this website.",
  llm_error_structured_only: "The AI synthesis step failed. Only structured data found on the site is shown.",
  partial_truncated: "The crawl hit a size or time limit, so the results may be incomplete.",
}

function safeHref(url: string): string | null {
  try {
    const u = new URL(url)
    return u.protocol === "http:" || u.protocol === "https:" ? u.toString() : null
  } catch {
    return null
  }
}

function shortUrl(url: string): string {
  try {
    const u = new URL(url)
    const path = u.pathname === "/" ? "" : u.pathname
    const s = u.hostname.replace(/^www\./, "") + path
    return s.length > 48 ? s.slice(0, 47) + "…" : s
  } catch {
    return url
  }
}

function countFacts(fields: IntelFields | undefined): number {
  if (!fields) return 0
  return FIELD_LABELS.reduce((n, [k]) => n + (fields[k]?.length ?? 0), 0)
}

function FactRow({ fact }: { fact: IntelFact }) {
  const status = fact.validation_status
  const href = safeHref(fact.source_url)
  return (
    <li className="space-y-1 rounded-md border bg-card/50 p-2.5" data-testid="intel-fact" data-status={status}>
      <div className="flex flex-wrap items-start gap-x-2 gap-y-1">
        <span className="min-w-0 flex-1 text-sm">{fact.value}</span>
        <Badge variant="outline" className={`shrink-0 text-xs ${STATUS_STYLE[status] ?? ""}`}>
          {STATUS_LABEL[status] ?? status}
        </Badge>
      </div>
      {fact.details && <p className="text-xs text-muted-foreground">{fact.details}</p>}
      {fact.quote && fact.quote !== fact.value && (
        <p className="border-l-2 pl-2 text-xs italic text-muted-foreground">“{fact.quote}”</p>
      )}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
        {href ? (
          <a href={href} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 hover:text-foreground">
            <ExternalLink className="size-3" /> Source: {shortUrl(fact.source_url)}
          </a>
        ) : (
          <span>Source: {fact.source_url || "unavailable"}</span>
        )}
        <span>Confidence {Math.round(fact.confidence * 100)}%</span>
        {fact.page_truncated && <span>Page truncated</span>}
      </div>
    </li>
  )
}

function FactGroup({ fields }: { fields: IntelFields }) {
  return (
    <div className="space-y-3">
      {FIELD_LABELS.map(([key, label]) => {
        const facts = fields[key] ?? []
        if (facts.length === 0) return null
        return (
          <div key={key} className="space-y-1.5">
            <h5 className="text-xs font-medium text-muted-foreground">{label} ({facts.length})</h5>
            <ul className="space-y-1.5">
              {facts.map((f, i) => <FactRow key={`${key}-${i}-${f.value}`} fact={f} />)}
            </ul>
          </div>
        )
      })}
    </div>
  )
}

interface PanelProps {
  website?: string | null
  data?: CompanyIntelligence
  loading: boolean
  loadError?: Error | null
  onRetryLoad: () => void
  analyzing: boolean
  analyzeError?: Error | null
  disabled?: boolean
  onAnalyze: (forceRefresh: boolean) => void
}

export function CompanyIntelligencePanel({
  website, data, loading, loadError, onRetryLoad, analyzing, analyzeError, disabled, onAnalyze,
}: PanelProps) {
  const analyzed = !!data && data.status !== "not_analyzed"
  const verifiedCount = countFacts(data?.verified)
  const unverifiedCount = countFacts(data?.unverified)
  const pages = data?.discovery?.pages_analyzed?.length ?? 0
  const runNote = data ? runStatusNote(data) : undefined
  const noWebsite = !website?.trim()
  const busy = analyzing || !!disabled

  return (
    <section className="space-y-4 rounded-lg border p-5" data-testid="company-intelligence">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-sm font-medium">
          <Sparkles className="size-4 text-amber-500" /> Company intelligence
        </h3>
        <div className="flex items-center gap-2">
          {analyzed && data?.extracted_at && (
            <span className="text-xs text-muted-foreground">
              {data.cached ? "Cached result · " : ""}Analyzed {new Date(data.extracted_at).toLocaleString()}
            </span>
          )}
          <Button size="sm" variant={analyzed ? "outline" : "default"} className="h-7 gap-1.5 text-xs"
            disabled={busy || noWebsite} onClick={() => onAnalyze(analyzed)}
            title={noWebsite ? "Add a website to this lead to analyze the company" : undefined}>
            {analyzing ? <Loader2 className="size-3 animate-spin" /> : analyzed ? <RefreshCw className="size-3" /> : <Sparkles className="size-3" />}
            {analyzing ? "Analyzing…" : analyzed ? "Re-analyze" : "Analyze Company"}
          </Button>
        </div>
      </div>

      {analyzing && (
        <div className="flex items-start gap-2 rounded-md border border-dashed p-3 text-sm text-muted-foreground" role="status">
          <Loader2 className="mt-0.5 size-4 shrink-0 animate-spin" />
          <span>Crawling {website} and extracting claims. This can take up to a minute.</span>
        </div>
      )}

      {analyzeError && !analyzing && (
        <div className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/5 p-3 text-sm" role="alert">
          <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />
          <span>{analyzeError.message}</span>
        </div>
      )}

      {loading && !data && <Skeleton className="h-24 w-full" />}

      {loadError && !data && (
        <div className="flex items-center justify-between gap-2 rounded-md border border-destructive/40 bg-destructive/5 p-3 text-sm" role="alert">
          <span className="flex items-center gap-2"><AlertCircle className="size-4 text-destructive" /> {loadError.message}</span>
          <Button size="sm" variant="outline" className="h-7 text-xs" onClick={onRetryLoad}>Retry</Button>
        </div>
      )}

      {!loading && !loadError && !analyzing && !analyzed && (
        <p className="text-sm italic text-muted-foreground" data-testid="intel-empty">
          {noWebsite
            ? "This lead has no website. Add one to analyze the company."
            : "Not analyzed yet. Analyze Company reads the company's own website and lists what it says, with a source link for every claim."}
        </p>
      )}

      {analyzed && data && (
        <div className="space-y-5">
          {runNote && (
            <div className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/5 p-3 text-xs">
              <ShieldAlert className="mt-0.5 size-4 shrink-0 text-amber-500" /> <span>{runNote}</span>
            </div>
          )}
          <p className="text-xs text-muted-foreground">
            {pages} page{pages === 1 ? "" : "s"} analyzed on {data.website || website}.
            {" "}Claims come from the company's own website, so they are first-party statements and are not independently verified.
          </p>

          <div className="space-y-3" data-testid="intel-verified">
            <h4 className="flex items-center gap-1.5 text-sm font-medium">
              <CheckCircle2 className="size-4 text-emerald-500" /> Supported by the company's website ({verifiedCount})
            </h4>
            {verifiedCount > 0
              ? <FactGroup fields={data.verified} />
              : <p className="text-xs italic text-muted-foreground">No claims could be tied to a quote or structured data on the site.</p>}
          </div>

          {unverifiedCount > 0 && (
            <div className="space-y-3 rounded-md border border-dashed border-amber-500/40 p-3" data-testid="intel-unverified">
              <h4 className="flex items-center gap-1.5 text-sm font-medium">
                <HelpCircle className="size-4 text-amber-500" /> Unverified or inferred ({unverifiedCount})
              </h4>
              <p className="text-xs text-muted-foreground">
                These could not be tied to a quote on the site. They are not saved to the company record. Treat them as leads to check, not facts.
              </p>
              <FactGroup fields={data.unverified} />
            </div>
          )}

          {data.errors && data.errors.length > 0 && (
            <ul className="space-y-0.5 text-xs text-muted-foreground">
              {data.errors.map((e, i) => <li key={i}>• {e}</li>)}
            </ul>
          )}
        </div>
      )}
    </section>
  )
}
