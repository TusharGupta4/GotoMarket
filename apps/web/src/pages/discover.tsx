import { useMemo, useState } from "react"
import { useNavigate } from "react-router-dom"
import { useQuery } from "@tanstack/react-query"
import { Loader2, Rocket, Search as SearchIcon, Sparkles } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Separator } from "@/components/ui/separator"
import { useCollect } from "@/lib/hooks"
import { toast } from "@/lib/notify"
import {
  profileAPI,
  type BusinessData,
  type ProfileKind,
  type WorkspaceProfile,
} from "@/features/profiles/profile-client"

const PRESETS = [
  { label: "IT Staffing India", query: "IT staffing companies Bangalore" },
  { label: "HR Consulting Pune", query: "HR consulting agencies Pune" },
  { label: "SaaS Founders", query: "SaaS companies India founders" },
  { label: "Ecommerce Brands", query: "ecommerce brands Mumbai" },
  { label: "Marketing Agencies", query: "digital marketing agencies Delhi" },
  { label: "Recruitment Firms", query: "recruitment firms Hyderabad" },
]

type Track = "customer" | "investor"
type SearchMode = "combined" | "module" | "custom"

function strategyUsable(p: WorkspaceProfile | null | undefined): boolean {
  return !!p && p.status === "approved" && !p.stale_context
}

export default function DiscoverPage() {
  const navigate = useNavigate()
  const collect = useCollect()
  const [track, setTrack] = useState<Track>("customer")
  const [searchMode, setSearchMode] = useState<SearchMode>("combined")
  const [productID, setProductID] = useState("")
  const [moduleID, setModuleID] = useState("")
  const [query, setQuery] = useState("")
  const [tab, setTab] = useState("discover")

  const businessQ = useQuery({
    queryKey: ["workspace-profiles", "business", "approved"],
    queryFn: ({ signal }) => profileAPI.current("business", "approved", signal),
  })
  const business = (businessQ.data?.profile?.data || {}) as BusinessData
  const products = business.products || []

  const selectedProduct = useMemo(
    () => products.find((p) => p.id === productID) || products[0],
    [products, productID],
  )
  const effectiveProductID = selectedProduct?.id || ""
  const modules = selectedProduct?.modules || []
  const selectedModule = useMemo(
    () => modules.find((m) => m.id === moduleID),
    [modules, moduleID],
  )
  const effectiveModuleID = selectedModule?.id || ""

  const targetKind: ProfileKind = track === "investor" ? "investor_target" : "customer_icp"
  const strategyQ = useQuery({
    queryKey: ["workspace-profiles", "current", targetKind, effectiveProductID, effectiveModuleID, searchMode],
    queryFn: ({ signal }) =>
      profileAPI.current(targetKind, "approved", signal, {
        product_id: track === "customer" ? effectiveProductID || undefined : undefined,
        // Combined mode uses product-scoped strategy (no module pin).
        module_id:
          track === "customer" && searchMode === "module"
            ? effectiveModuleID || undefined
            : undefined,
        scope_key: track === "investor" ? "" : undefined,
      }),
  })
  const strategy = strategyQ.data?.profile || null
  const canAutonomous = strategyUsable(strategy) && !!businessQ.data?.profile

  const startAutonomous = () => {
    const mode: SearchMode =
      track === "customer"
        ? searchMode === "module" && !effectiveModuleID
          ? "combined"
          : searchMode
        : "module"
    collect.mutate(
      {
        query: "",
        mode: "autonomous",
        search_mode: mode,
        track,
        product_id: track === "customer" ? effectiveProductID || undefined : undefined,
        module_id:
          track === "customer" && mode === "module"
            ? effectiveModuleID || undefined
            : undefined,
        discovery_tier: 1,
        search_profile: { objective: track === "investor" ? "investors" : "customers" },
      },
      {
        onSuccess: (result) => {
          if (!result.ok) return
          toast.success(`Discovery started — tracking in Tasks`)
          navigate(`/agents/${result.job_id}`)
        },
        onError: (error) => toast.error(error.message || "Could not start discovery"),
      },
    )
  }

  const startExploratory = (q: string) => {
    const trimmed = q.trim()
    if (!trimmed) return
    collect.mutate(
      {
        query: trimmed,
        mode: "exploratory",
        search_mode: "custom",
        discovery_tier: 1,
      },
      {
        onSuccess: (result) => {
          if (!result.ok) return
          toast.success(`Search started: "${trimmed}" — tracking in Tasks`)
          setQuery("")
          navigate(`/agents/${result.job_id}`)
        },
        onError: (error) => toast.error(error.message || "Could not start search"),
      },
    )
  }

  return (
    <div className="p-4 space-y-4 max-w-4xl">
      <div>
        <h2 className="text-lg font-semibold">Discover Opportunities</h2>
        <p className="text-sm text-muted-foreground">
          Launch Customer or Investor discovery from an approved Target Strategy. Exploratory Search remains available
          for ad-hoc queries without a strategy.
        </p>
      </div>

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="discover">
            <Rocket className="size-3 mr-1" /> Discover
          </TabsTrigger>
          <TabsTrigger value="exploratory">
            <SearchIcon className="size-3 mr-1" /> Exploratory Search
          </TabsTrigger>
        </TabsList>

        <TabsContent value="discover" className="mt-4 space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-sm">
              <span className="text-muted-foreground">Track</span>
              <select
                className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm"
                value={track}
                onChange={(e) => {
                  setTrack(e.target.value === "investor" ? "investor" : "customer")
                  setModuleID("")
                }}
                aria-label="Discovery track"
              >
                <option value="customer">Customers</option>
                <option value="investor">Investors</option>
              </select>
            </label>
            <label className="space-y-1 text-sm">
              <span className="text-muted-foreground">Tier</span>
              <select
                className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm"
                value={1}
                disabled
                aria-label="Discovery tier"
                title="Tier 2 (500) remains disabled until PO-reviewed baseline thresholds pass"
              >
                <option value={1}>Tier 1 (100)</option>
              </select>
            </label>
          </div>

          {track === "customer" && (
            <label className="space-y-1 text-sm block">
              <span className="text-muted-foreground">Search Mode</span>
              <select
                className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm"
                value={searchMode}
                onChange={(e) => {
                  const v = e.target.value
                  setSearchMode(v === "module" || v === "custom" ? v : "combined")
                }}
                aria-label="Search mode"
              >
                <option value="combined">Combined (All Modules)</option>
                <option value="module">Module-Wise</option>
                <option value="custom">Custom</option>
              </select>
              <p className="text-xs text-muted-foreground">
                {searchMode === "combined" && "Searches across all modules under the selected product in one pass."}
                {searchMode === "module" && "Searches for a single selected module."}
                {searchMode === "custom" && "Use Exploratory Search for a free-form query."}
              </p>
            </label>
          )}

          {track === "customer" && products.length > 0 && searchMode !== "custom" && (
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm">
                <span className="text-muted-foreground">Product</span>
                <select
                  className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm"
                  value={effectiveProductID}
                  onChange={(e) => {
                    setProductID(e.target.value)
                    setModuleID("")
                  }}
                  aria-label="Product"
                >
                  {products.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name || p.id}
                    </option>
                  ))}
                </select>
              </label>
              {searchMode === "module" && (
                <label className="space-y-1 text-sm">
                  <span className="text-muted-foreground">Module</span>
                  <select
                    className="h-9 w-full rounded-md border border-input bg-background px-2 text-sm"
                    value={effectiveModuleID}
                    onChange={(e) => setModuleID(e.target.value)}
                    aria-label="Module"
                  >
                    <option value="">Select module</option>
                    {modules.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.name || m.id}
                      </option>
                    ))}
                  </select>
                </label>
              )}
            </div>
          )}

          {track === "customer" && searchMode === "custom" && (
            <p className="text-sm text-muted-foreground">
              Switch to the Exploratory Search tab to run a custom query without a Target Strategy.
            </p>
          )}

          <div className="rounded-md border p-3 space-y-2 text-sm">
            <div className="font-medium flex items-center gap-2">
              <Sparkles className="size-4" /> Target Strategy
            </div>
            {!businessQ.data?.profile && (
              <p className="text-muted-foreground">
                Approve a Business Profile first, then recommend and approve a Target Strategy.
              </p>
            )}
            {businessQ.data?.profile && !strategy && (
              <p className="text-muted-foreground">
                No approved strategy for this track/scope. Open Settings → Profiles to recommend and approve one.
              </p>
            )}
            {strategy && strategy.stale_context && (
              <p className="text-amber-700 dark:text-amber-400">
                Strategy v{strategy.version} is stale after a Business/Product update. Review and re-approve before
                autonomous discovery.
              </p>
            )}
            {canAutonomous && strategy && (
              <p className="text-muted-foreground">
                Using approved {track} strategy v{strategy.version}
                {selectedProduct ? ` · ${selectedProduct.name}` : ""}
                {selectedModule ? ` / ${selectedModule.name}` : ""}. Query will be synthesized automatically.
              </p>
            )}
          </div>

          <Button
            onClick={startAutonomous}
            disabled={
              !canAutonomous ||
              collect.isPending ||
              searchMode === "custom" ||
              (track === "customer" && searchMode === "module" && !effectiveModuleID)
            }
            title={
              searchMode === "custom"
                ? "Use Exploratory Search for custom queries"
                : !canAutonomous
                  ? "Requires approved non-stale Target Strategy"
                  : track === "customer" && searchMode === "module" && !effectiveModuleID
                    ? "Select a module for Module-Wise search"
                    : undefined
            }
          >
            {collect.isPending && tab === "discover" ? (
              <Loader2 className="size-4 animate-spin" />
            ) : (
              <Rocket className="size-4" />
            )}
            Discover Opportunities
          </Button>
        </TabsContent>

        <TabsContent value="exploratory" className="mt-4 space-y-4">
          <p className="text-sm text-muted-foreground">
            Ad-hoc market research without a Target Strategy. Results still feed Tasks; this path is labeled
            exploratory and does not require strategy approval.
          </p>
          <div className="flex items-center gap-2">
            <div className="relative flex-1">
              <SearchIcon className="absolute left-3 top-3 size-4 text-muted-foreground" />
              <Input
                placeholder="e.g. IT staffing companies in Bangalore..."
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => e.key === "Enter" && startExploratory(query)}
                className="pl-9 h-10"
              />
            </div>
            <Button onClick={() => startExploratory(query)} disabled={collect.isPending || !query.trim()}>
              {collect.isPending ? <Loader2 className="size-4 animate-spin" /> : <SearchIcon className="size-4" />}
              Search
            </Button>
          </div>
          <Separator />
          <div>
            <h3 className="text-sm font-medium mb-3">Quick Searches</h3>
            <div className="grid gap-2 md:grid-cols-3">
              {PRESETS.map((preset) => (
                <button
                  key={preset.query}
                  type="button"
                  className="text-left p-3 rounded-lg border hover:bg-muted/50 transition-colors"
                  onClick={() => startExploratory(preset.query)}
                >
                  <div className="text-sm font-medium">{preset.label}</div>
                  <div className="text-xs text-muted-foreground mt-0.5 truncate">{preset.query}</div>
                </button>
              ))}
            </div>
          </div>
        </TabsContent>
      </Tabs>
    </div>
  )
}
