import { ExternalLink, RefreshCw, ShieldAlert, ShieldCheck, Sparkles } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import type { IntelFact, InvestorIntelligence } from "@/lib/api"

const SECTION_LABELS: Array<{ key: keyof Pick<InvestorIntelligence, "investment_thesis" | "preferred_sectors" | "funding_stages" | "geography" | "portfolio_companies" | "check_size" | "team_roles">; label: string }> = [
  { key: "investment_thesis", label: "Investment thesis" },
  { key: "preferred_sectors", label: "Preferred sectors" },
  { key: "funding_stages", label: "Funding stages" },
  { key: "geography", label: "Geography" },
  { key: "portfolio_companies", label: "Portfolio companies" },
  { key: "check_size", label: "Check size" },
  { key: "team_roles", label: "Team roles" },
]

const MISSING_LABELS: Record<string, string> = {
  investment_thesis: "Investment thesis",
  preferred_sectors: "Preferred sectors",
  funding_stages: "Funding stages",
  geography: "Geography",
  portfolio_companies: "Portfolio companies",
  check_size: "Check size",
  team_roles: "Team roles",
}

function safeHref(raw?: string): string | null {
  if (!raw) return null
  try {
    const u = new URL(raw)
    if (u.protocol === "http:" || u.protocol === "https:") return u.toString()
  } catch {
    return null
  }
  return null
}

function FactList({ facts, emptyText }: { facts: IntelFact[]; emptyText: string }) {
  if (!facts || facts.length === 0) {
    return <p className="text-xs text-muted-foreground italic">{emptyText}</p>
  }
  return (
    <ul className="space-y-2">
      {facts.map((f, idx) => {
        const href = safeHref(f.source_url)
        return (
          <li key={`${f.value}-${idx}`} className="rounded-md border bg-muted/20 p-2.5 text-xs space-y-1">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-medium text-foreground">{f.value}</span>
              {typeof f.confidence === "number" && (
                <Badge variant="outline" className="text-[10px]">
                  {Math.round(f.confidence * 100)}% conf
                </Badge>
              )}
            </div>
            {f.details && <p className="text-muted-foreground">{f.details}</p>}
            {f.quote && <p className="text-muted-foreground/90 italic">“{f.quote}”</p>}
            {href && (
              <a
                href={href}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 text-[11px] text-primary hover:underline break-all"
              >
                <ExternalLink className="size-3 shrink-0" />
                {href}
              </a>
            )}
          </li>
        )
      })}
    </ul>
  )
}

export function InvestorIntelligencePanel({
  website,
  data,
  investor,
  loading,
  loadError,
  onRetryLoad,
}: {
  website?: string
  data?: { status?: string; extracted_at?: string }
  investor?: InvestorIntelligence
  loading: boolean
  loadError: unknown
  onRetryLoad: () => void
}) {
  const status = investor?.status ?? data?.status ?? "not_analyzed"

  return (
    <section className="space-y-4 rounded-lg border p-5" data-testid="investor-intelligence">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Sparkles className="size-4 text-amber-500" />
          <h3 className="text-sm font-medium">Investor intelligence</h3>
          <Badge variant="outline" className="text-xs">
            {status}
          </Badge>
          {investor && (
            <Badge variant="secondary" className="text-xs">
              Confidence: {Math.round((investor.confidence ?? 0) * 100)}%
            </Badge>
          )}
        </div>
        {investor?.extracted_at && (
          <span className="text-xs text-muted-foreground">
            Updated {new Date(investor.extracted_at).toLocaleString()}
          </span>
        )}
      </div>

      {loading && <Skeleton className="h-28 w-full" />}

      {!loading && Boolean(loadError) && (
        <div className="flex items-center justify-between rounded-md border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive">
          <span>Failed to load investor intelligence.</span>
          <Button size="sm" variant="outline" onClick={onRetryLoad}>
            <RefreshCw className="mr-1.5 size-3" /> Retry
          </Button>
        </div>
      )}

      {!loading && !loadError && (!investor || status === "not_analyzed") && (
        <p className="text-sm text-muted-foreground italic">
          {website
            ? "No investor intelligence cached yet for this fund."
            : "No official website on record for investor research."}
        </p>
      )}

      {!loading && !loadError && investor && status !== "not_analyzed" && (
        <div className="space-y-5">
          {status === "partial_truncated" && (
            <p className="text-xs text-amber-600 dark:text-amber-400">
              Crawl reached site or text budget limits; only grounded facts from analyzed pages are shown as verified.
            </p>
          )}

          <div className="space-y-3">
            <div className="flex items-center gap-1.5 text-xs font-medium text-emerald-700 dark:text-emerald-400">
              <ShieldCheck className="size-3.5" /> Verified investor profile
            </div>
            <div className="grid gap-4 md:grid-cols-2">
              {SECTION_LABELS.map(({ key, label }) => {
                const facts = investor[key] ?? []
                return (
                  <div key={key} className="space-y-1.5">
                    <h4 className="text-xs font-medium text-muted-foreground">{label}</h4>
                    <FactList facts={facts} emptyText={`No verified ${label.toLowerCase()} found.`} />
                  </div>
                )
              })}
            </div>
          </div>

          <div className="space-y-2 border-t pt-3">
            <div className="flex items-center gap-1.5 text-xs font-medium text-amber-700 dark:text-amber-400">
              <ShieldAlert className="size-3.5" /> Unverified / inferred signals
            </div>
            <FactList
              facts={investor.unverified ?? []}
              emptyText="No unverified signals recorded."
            />
          </div>

          {investor.missing_fields && investor.missing_fields.length > 0 && (
            <div className="space-y-1.5 border-t pt-3">
              <h4 className="text-xs font-medium text-muted-foreground">Missing information (not fabricated)</h4>
              <div className="flex flex-wrap gap-1.5">
                {investor.missing_fields.map((f) => (
                  <Badge key={f} variant="outline" className="text-xs text-muted-foreground">
                    {MISSING_LABELS[f] ?? f}
                  </Badge>
                ))}
              </div>
            </div>
          )}

          {investor.source_urls && investor.source_urls.length > 0 && (
            <div className="space-y-1.5 border-t pt-3">
              <h4 className="text-xs font-medium text-muted-foreground">
                Supporting sources ({investor.source_urls.length})
              </h4>
              <ul className="space-y-1">
                {investor.source_urls.map((raw) => {
                  const href = safeHref(raw)
                  if (!href) return null
                  return (
                    <li key={href}>
                      <a
                        href={href}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-1 text-xs text-primary hover:underline break-all"
                      >
                        <ExternalLink className="size-3 shrink-0" />
                        {href}
                      </a>
                    </li>
                  )
                })}
              </ul>
            </div>
          )}
        </div>
      )}
    </section>
  )
}
