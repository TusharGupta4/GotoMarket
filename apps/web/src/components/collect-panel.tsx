import { useCallback, useEffect, useState } from "react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Ban, ChartNoAxesColumn, Clock, Globe, LoaderCircle, Lock, Search, SlidersHorizontal } from "lucide-react"
import { StatusIcon, type RunStatus } from "@/components/semantic-icons"
import { toast } from "@/lib/notify"
import {
  COLLECTION_CLARIFICATION_EVENT,
  submitCollect,
  fetchJobs,
  fetchSystemStats,
  type Job,
  type SearchProfileConfig,
  type SystemStats,
} from "@/lib/api"

export type CollectDiscoveryMode = "autonomous" | "exploratory"

export function effectiveCollectMode(mode: CollectDiscoveryMode, profileMode: string): CollectDiscoveryMode {
  if (mode === "exploratory") return "exploratory"
  if (profileMode === "auto" || profileMode === "customers" || profileMode === "investors") {
    return "autonomous"
  }
  return "exploratory"
}

export function isCollectSubmitDisabled(opts: {
  loading: boolean
  query: string
  mode: CollectDiscoveryMode
  profileMode: string
}): boolean {
  if (opts.loading) return true
  return effectiveCollectMode(opts.mode, opts.profileMode) === "exploratory" && !opts.query.trim()
}

export function buildCollectPanelOptions(opts: {
  mode: CollectDiscoveryMode
  profileMode: string
  discoveryTier: 1 | 2
  industries: string
  dmTitles: string
  stages: string
  exclusions: string
}): {
  profile_id?: string
  search_profile?: SearchProfileConfig
  discovery_tier: 1 | 2
  mode: CollectDiscoveryMode
  track?: "customer" | "investor"
} {
  const mode = effectiveCollectMode(opts.mode, opts.profileMode)
  const sp: SearchProfileConfig = {}
  let profileID = ""
  if (opts.profileMode === "education_icloudems") {
    profileID = "education_icloudems"
  } else if (opts.profileMode !== "auto") {
    sp.objective = opts.profileMode as SearchProfileConfig["objective"]
  }
  if (opts.industries.trim()) sp.target_industries = splitCSV(opts.industries)
  if (opts.dmTitles.trim()) sp.decision_maker_titles = splitCSV(opts.dmTitles)
  if (opts.stages.trim()) sp.investment_stage = splitCSV(opts.stages)
  if (opts.exclusions.trim()) {
    sp.exclusion_rules = {
      excluded_keywords: splitCSV(opts.exclusions),
      exclude_directories: true,
      exclude_free_webmail: true,
    }
  }
  const track: "customer" | "investor" | undefined =
    mode === "autonomous"
      ? opts.profileMode === "investors"
        ? "investor"
        : opts.profileMode === "customers"
          ? "customer"
          : undefined
      : undefined
  return {
    profile_id: profileID || undefined,
    search_profile: Object.keys(sp).length > 0 ? sp : undefined,
    discovery_tier: opts.discoveryTier,
    mode,
    track,
  }
}

const JOB_STATUSES = new Set<RunStatus>(["pending", "running", "done", "failed", "skipped"])
const jobStatus = (status: string): RunStatus => (JOB_STATUSES.has(status as RunStatus) ? status as RunStatus : "pending")

const splitCSV = (raw: string): string[] =>
  raw.split(",").map((s) => s.trim()).filter(Boolean)

export function CollectPanel({ onCollected }: { onCollected?: () => void }) {
  const [query, setQuery] = useState("")
  const [mode, setMode] = useState<CollectDiscoveryMode>("autonomous")
  const [profileMode, setProfileMode] = useState("auto")
  const [discoveryTier, setDiscoveryTier] = useState<1 | 2>(1)
  const [showAdvanced, setShowAdvanced] = useState(false)
  const [industries, setIndustries] = useState("")
  const [dmTitles, setDmTitles] = useState("")
  const [stages, setStages] = useState("")
  const [exclusions, setExclusions] = useState("")
  const [loading, setLoading] = useState(false)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)
  const [jobs, setJobs] = useState<Job[]>([])
  const [sysStats, setSysStats] = useState<SystemStats | null>(null)

  const loadJobs = useCallback(async () => {
    const data = await fetchJobs()
    setJobs(data)
  }, [])

  const loadSystem = useCallback(async () => {
    const data = await fetchSystemStats()
    setSysStats(data)
  }, [])

  useEffect(() => {
    loadJobs()
    loadSystem()
    const interval = setInterval(() => {
      loadJobs()
      loadSystem()
    }, 15000)
    return () => clearInterval(interval)
  }, [loadJobs, loadSystem])

  const submitDisabled = isCollectSubmitDisabled({ loading, query, mode, profileMode })
  const activeMode = effectiveCollectMode(mode, profileMode)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (submitDisabled) return
    setErrorMsg(null)
    setLoading(true)
    try {
      const opts = buildCollectPanelOptions({
        mode,
        profileMode,
        discoveryTier,
        industries,
        dmTitles,
        stages,
        exclusions,
      })
      const result = await submitCollect(query.trim(), undefined, undefined, opts)
      if (!result.ok) {
        window.dispatchEvent(new CustomEvent(COLLECTION_CLARIFICATION_EVENT, {
          detail: result,
        }))
        return
      }
      setQuery("")
      await loadJobs()
      onCollected?.()
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Could not start collection"
      setErrorMsg(msg)
      toast.error(msg)
    } finally {
      setLoading(false)
    }
  }

  const pp = sysStats?.proxy_pool
  const jq = sysStats?.jobs

  return (
    <div className="flex flex-col gap-2 p-3 bg-[var(--t-background-secondary)] border-b border-border">
      {/* ── Submit Row ── */}
      <form onSubmit={handleSubmit} className="flex flex-col gap-1.5">
        <div className="flex gap-2">
          <select
            aria-label="Discovery mode"
            value={activeMode}
            onChange={(e) => setMode(e.target.value === "exploratory" ? "exploratory" : "autonomous")}
            className="h-7 text-xs rounded-md border border-input bg-background px-2"
          >
            <option value="autonomous">Autonomous</option>
            <option value="exploratory">Exploratory</option>
          </select>
          <select
            aria-label="Search profile"
            value={profileMode}
            onChange={(e) => setProfileMode(e.target.value)}
            className="h-7 text-xs rounded-md border border-input bg-background px-2"
          >
            <option value="auto">Auto-detect target</option>
            <option value="customers">Customers</option>
            <option value="investors">Investors</option>
            <option value="partners">Partners</option>
            <option value="both">Customers + Investors</option>
            <option value="education_icloudems">Education (iCloudEMS preset)</option>
          </select>
          <select
            aria-label="Discovery tier"
            value={discoveryTier === 2 ? 1 : discoveryTier}
            onChange={(e) => setDiscoveryTier(Number(e.target.value) === 2 ? 1 : 1)}
            className="h-7 text-xs rounded-md border border-input bg-background px-2"
            title="Tier 2 (500) remains disabled until PO-reviewed baseline thresholds pass"
          >
            <option value={1}>Tier 1 (100)</option>
          </select>
          <Input
            placeholder={
              activeMode === "autonomous"
                ? "Optional focus (leave empty to synthesize from approved Target Strategy)"
                : "Describe idea, product, or target (e.g. AI recruitment platform for companies hiring engineers)"
            }
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="h-7 text-sm flex-1"
          />
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setShowAdvanced((v) => !v)}
            title="Configure target industries, decision makers, stage, and exclusions"
          >
            <SlidersHorizontal aria-hidden="true" />
          </Button>
          <Button type="submit" size="sm" disabled={submitDisabled}>
            {loading ? <LoaderCircle aria-hidden="true" className="animate-spin" /> : <Search aria-hidden="true" />}
            Collect
          </Button>
        </div>
        {errorMsg && (
          <p role="alert" className="text-xs text-destructive">
            {errorMsg}
          </p>
        )}
        {showAdvanced && (
          <div className="grid grid-cols-2 gap-1.5 pt-1">
            <Input
              placeholder="Target industries (comma-separated)"
              value={industries}
              onChange={(e) => setIndustries(e.target.value)}
              className="h-7 text-xs"
            />
            <Input
              placeholder="Decision maker titles (e.g. CTO, Partner, Registrar)"
              value={dmTitles}
              onChange={(e) => setDmTitles(e.target.value)}
              className="h-7 text-xs"
            />
            <Input
              placeholder="Investment stage if investor (e.g. Pre-Seed, Seed, Series A)"
              value={stages}
              onChange={(e) => setStages(e.target.value)}
              className="h-7 text-xs"
            />
            <Input
              placeholder="Exclude keywords (comma-separated)"
              value={exclusions}
              onChange={(e) => setExclusions(e.target.value)}
              className="h-7 text-xs"
            />
          </div>
        )}
      </form>

      {/* ── System Badges ── */}
      <div className="flex items-center gap-1.5 flex-wrap">
        {pp && (
          <>
            <Badge variant="outline" className="text-muted-foreground">
              <Globe aria-hidden="true" />{pp.total} proxies
            </Badge>
            <Badge variant="outline" className="text-muted-foreground">
              <Lock aria-hidden="true" />{pp.socks5} SOCKS5
            </Badge>
            {pp.blocked > 0 && (
              <Badge variant="destructive">
                <Ban aria-hidden="true" />{pp.blocked} blocked
              </Badge>
            )}
          </>
        )}
        {jq && (
          <>
            {jq.running > 0 && (
              <Badge variant="outline" className="text-[var(--t-color-blue9)]">
                <LoaderCircle aria-hidden="true" className="animate-spin" />{jq.running} running
              </Badge>
            )}
            {jq.pending > 0 && (
              <Badge variant="outline" className="text-[var(--t-color-orange9)]">
                <Clock aria-hidden="true" />{jq.pending} pending
              </Badge>
            )}
            <Badge variant="outline" className="text-muted-foreground">
              <ChartNoAxesColumn aria-hidden="true" />{jq.done}/{jq.total} jobs done
            </Badge>
          </>
        )}
      </div>

      {/* ── Recent Jobs ── */}
      {jobs.length > 0 && (
        <div className="flex flex-col gap-0.5 max-h-24 overflow-y-auto">
          {jobs.slice(0, 5).map((job) => (
            <div key={job.id} className="flex items-center gap-2 text-xs text-muted-foreground px-1">
              <StatusIcon status={jobStatus(job.status)} className="size-3" />
              <span className="font-mono text-muted-foreground w-16">{job.id}</span>
              <span className="flex-1 truncate">{job.query}</span>
              {job.leads_found > 0 && (
                <Badge variant="secondary" className="text-[var(--t-color-green9)]">
                  {job.leads_found} leads
                </Badge>
              )}
              {job.error && job.status === "failed" && (
                <span className="text-destructive truncate max-w-32">{job.error}</span>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
