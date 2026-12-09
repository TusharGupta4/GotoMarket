import { useEffect, useMemo, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Loader2, Sparkles } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Badge } from "@/components/ui/badge"
import { Separator } from "@/components/ui/separator"
import { toast } from "@/lib/notify"
import { useAuth } from "@/lib/auth-context"
import {
  profileAPI,
  type BusinessData,
  type ProfileKind,
  type TargetData,
  type WorkspaceProfile,
} from "@/features/profiles/profile-client"

function csv(value: string): string[] {
  return value
    .split(",")
    .map(s => s.trim())
    .filter(Boolean)
}

function lines(value: string): string[] {
  return value
    .split("\n")
    .map(s => s.trim())
    .filter(Boolean)
}

export function TargetStrategyPanel() {
  const { activeWorkspaceId } = useAuth()
  const qc = useQueryClient()
  const qKey = ["workspace-profiles", activeWorkspaceId]

  const businessQ = useQuery({
    queryKey: [...qKey, "business-approved"],
    queryFn: ({ signal }) => profileAPI.current("business", "approved", signal),
    enabled: !!activeWorkspaceId,
  })

  const business = (businessQ.data?.profile?.data ?? {}) as BusinessData
  const products = business.products ?? []

  const [kind, setKind] = useState<ProfileKind>("customer_icp")
  const [productId, setProductId] = useState("")
  const [moduleId, setModuleId] = useState("")
  const [form, setForm] = useState<TargetData>({})
  const [segmentsText, setSegmentsText] = useState("")
  const [sectorsText, setSectorsText] = useState("")
  const [keywordsText, setKeywordsText] = useState("")
  const [dmText, setDmText] = useState("")
  const [stagesText, setStagesText] = useState("")
  const [hypothesesText, setHypothesesText] = useState("")

  const selectedProduct = useMemo(
    () => products.find(p => p.id === productId),
    [products, productId]
  )
  const modules = selectedProduct?.modules ?? []

  useEffect(() => {
    if (kind === "investor_target") {
      setProductId("")
      setModuleId("")
    } else if (!productId && products[0]?.id) {
      setProductId(products[0].id)
    }
  }, [kind, products, productId])

  useEffect(() => {
    if (moduleId && !modules.some(m => m.id === moduleId)) {
      setModuleId("")
    }
  }, [modules, moduleId])

  const scope =
    kind === "customer_icp"
      ? { product_id: productId || undefined, module_id: moduleId || undefined }
      : undefined

  const strategyQ = useQuery({
    queryKey: [...qKey, "strategy", kind, productId, moduleId],
    queryFn: ({ signal }) => profileAPI.current(kind, "draft", signal, scope),
    enabled: !!activeWorkspaceId && (kind !== "customer_icp" || !!productId || products.length === 0),
  })

  useEffect(() => {
    const data = (strategyQ.data?.profile?.data ?? {}) as TargetData
    setForm(data)
    setSegmentsText((data.target_segments ?? []).join("\n"))
    setSectorsText((data.sectors ?? []).join(", "))
    setKeywordsText((data.keywords ?? []).join(", "))
    setDmText((data.decision_makers ?? []).join(", "))
    setStagesText((data.investment_stage ?? []).join(", "))
    setHypothesesText((data.problem_hypotheses ?? []).join("\n"))
  }, [strategyQ.data?.profile?.id, strategyQ.data?.profile?.updated_at])

  const current: WorkspaceProfile | null | undefined = strategyQ.data?.profile

  const buildPayload = (): TargetData => ({
    ...form,
    mode: form.mode ?? "user_defined",
    target_segments: lines(segmentsText),
    sectors: csv(sectorsText),
    keywords: csv(keywordsText),
    decision_makers: csv(dmText),
    investment_stage: csv(stagesText),
    problem_hypotheses: lines(hypothesesText),
  })

  const save = useMutation({
    mutationFn: async () => {
      const label =
        kind === "investor_target"
          ? "Investor Target Strategy"
          : [selectedProduct?.name, modules.find(m => m.id === moduleId)?.name]
              .filter(Boolean)
              .join(" / ") || "Customer Target Strategy"
      return profileAPI.saveDraft(kind, label, buildPayload(), scope)
    },
    onSuccess: () => {
      toast.success("Target strategy draft saved (not approved)")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const recommend = useMutation({
    mutationFn: () =>
      profileAPI.recommendTarget({
        kind,
        product_id: kind === "customer_icp" ? productId || undefined : undefined,
        module_id: kind === "customer_icp" ? moduleId || undefined : undefined,
      }),
    onSuccess: res => {
      if (res.auto_approved) {
        toast.error("AI strategy was unexpectedly auto-approved")
        return
      }
      setForm(res.suggestion)
      setSegmentsText((res.suggestion.target_segments ?? []).join("\n"))
      setSectorsText((res.suggestion.sectors ?? []).join(", "))
      setKeywordsText((res.suggestion.keywords ?? []).join(", "))
      setDmText((res.suggestion.decision_makers ?? []).join(", "))
      setStagesText((res.suggestion.investment_stage ?? []).join(", "))
      setHypothesesText((res.suggestion.problem_hypotheses ?? []).join("\n"))
      toast.success("AI draft ready — review and approve manually")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const approve = useMutation({
    mutationFn: async () => {
      const saved = await save.mutateAsync()
      return profileAPI.approve(saved.profile.id)
    },
    onSuccess: res => {
      toast.success(`Strategy v${res.profile.version} approved`)
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  return (
    <div className="space-y-4">
      <div>
        <h2 className="text-sm font-medium">Target Strategy</h2>
        <p className="mt-1 text-xs text-muted-foreground">
          Customer strategies are selectable per product/module. Investor strategies stay company-level.
          AI recommendations stay drafts until you approve. Stale strategies cannot drive autonomous discovery.
        </p>
      </div>

      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          size="sm"
          variant={kind === "customer_icp" ? "default" : "outline"}
          onClick={() => setKind("customer_icp")}
        >
          Customer
        </Button>
        <Button
          type="button"
          size="sm"
          variant={kind === "investor_target" ? "default" : "outline"}
          onClick={() => setKind("investor_target")}
        >
          Investor
        </Button>
      </div>

      {kind === "customer_icp" && (
        <div className="grid gap-3 md:grid-cols-2">
          <div className="space-y-1.5">
            <Label>Product</Label>
            <select
              className="h-9 w-full rounded-md border border-border bg-background px-2 text-sm"
              value={productId}
              onChange={e => {
                setProductId(e.target.value)
                setModuleId("")
              }}
            >
              <option value="">Select product</option>
              {products.map(p => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <Label>Module (optional)</Label>
            <select
              className="h-9 w-full rounded-md border border-border bg-background px-2 text-sm"
              value={moduleId}
              onChange={e => setModuleId(e.target.value)}
              disabled={!productId}
            >
              <option value="">Product-level strategy</option>
              {modules.map(m => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </div>
        </div>
      )}

      {current && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <Badge variant="outline">
            {current.status} v{current.version}
          </Badge>
          {current.stale_context && <Badge variant="destructive">Stale — re-approve required</Badge>}
          {form.mode === "ai_recommended" && <Badge variant="outline">AI recommended draft</Badge>}
        </div>
      )}

      {current?.stale_context && (
        <div className="rounded-md border border-destructive/40 bg-destructive/5 p-3 text-xs">
          Business/Product context changed. Acknowledging is not enough — edit if needed and approve a
          compatible strategy version before autonomous discovery can run.
        </div>
      )}

      <div className="grid gap-3 md:grid-cols-2">
        <div className="space-y-1.5 md:col-span-2">
          <Label>Target segments</Label>
          <textarea
            className="min-h-16 w-full rounded-md border border-border bg-background px-3 py-2 text-sm"
            value={segmentsText}
            onChange={e => setSegmentsText(e.target.value)}
            placeholder="One segment per line"
          />
        </div>
        <div className="space-y-1.5">
          <Label>Sectors</Label>
          <Input value={sectorsText} onChange={e => setSectorsText(e.target.value)} placeholder="EdTech, SaaS" />
        </div>
        <div className="space-y-1.5">
          <Label>Keywords</Label>
          <Input value={keywordsText} onChange={e => setKeywordsText(e.target.value)} />
        </div>
        <div className="space-y-1.5">
          <Label>Decision makers</Label>
          <Input value={dmText} onChange={e => setDmText(e.target.value)} />
        </div>
        {kind === "investor_target" && (
          <>
            <div className="space-y-1.5">
              <Label>Investment stages</Label>
              <Input value={stagesText} onChange={e => setStagesText(e.target.value)} placeholder="Seed, Series A" />
            </div>
            <div className="space-y-1.5">
              <Label>Cheque size</Label>
              <Input
                value={form.cheque_size ?? ""}
                onChange={e => setForm(f => ({ ...f, cheque_size: e.target.value, mode: f.mode ?? "user_defined" }))}
              />
            </div>
            <div className="space-y-1.5">
              <Label>Recency window</Label>
              <Input
                value={form.recency_window ?? ""}
                onChange={e => setForm(f => ({ ...f, recency_window: e.target.value, mode: f.mode ?? "user_defined" }))}
              />
            </div>
          </>
        )}
        <div className="space-y-1.5 md:col-span-2">
          <Label>Problem hypotheses</Label>
          <textarea
            className="min-h-16 w-full rounded-md border border-border bg-background px-3 py-2 text-sm"
            value={hypothesesText}
            onChange={e => setHypothesesText(e.target.value)}
          />
        </div>
        <div className="space-y-1.5 md:col-span-2">
          <Label>Notes</Label>
          <Input
            value={form.notes ?? ""}
            onChange={e => setForm(f => ({ ...f, notes: e.target.value, mode: f.mode ?? "user_defined" }))}
          />
        </div>
      </div>

      {(form.ai_rationale || (form.inferred_assumptions?.length ?? 0) > 0) && (
        <div className="space-y-2 rounded-md border border-border p-3">
          <div className="text-xs font-medium">AI rationale & assumptions</div>
          {form.ai_rationale && <p className="text-xs text-muted-foreground">{form.ai_rationale}</p>}
          {(form.inferred_assumptions ?? []).map(a => (
            <div key={a} className="text-xs text-muted-foreground">
              • {a}
            </div>
          ))}
        </div>
      )}

      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant="outline"
          disabled={recommend.isPending || !businessQ.data?.profile}
          onClick={() => recommend.mutate()}
        >
          {recommend.isPending ? <Loader2 className="animate-spin" /> : <Sparkles />}
          Recommend from Product Intelligence
        </Button>
        <Button type="button" variant="outline" disabled={save.isPending} onClick={() => save.mutate()}>
          Save draft
        </Button>
        <Button type="button" disabled={approve.isPending} onClick={() => approve.mutate()}>
          Approve strategy
        </Button>
      </div>

      <Separator />
      <p className="text-xs text-muted-foreground">
        Use Discover Opportunities (`/search`) for autonomous discovery after approval. Exploratory Search stays available
        as a secondary tab without an approved strategy.
      </p>
    </div>
  )
}
