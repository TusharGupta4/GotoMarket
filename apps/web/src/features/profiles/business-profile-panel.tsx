import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState } from "react"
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
  type ProvenanceSource,
  type TargetData,
  type WorkspaceProfile,
} from "@/features/profiles/profile-client"
import { ProductModuleEditor } from "@/features/profiles/product-module-editor"
import { BusinessDocumentUpload } from "@/features/profiles/business-document-upload"
import { TargetStrategyPanel } from "@/features/profiles/target-strategy-panel"

const TARGET_KINDS: { kind: ProfileKind; label: string }[] = [
  { kind: "customer_icp", label: "Customer ICP" },
  { kind: "investor_target", label: "Investor Target" },
  { kind: "competitor_target", label: "Competitor Target" },
  { kind: "partner_target", label: "Partner Target" },
]

function provenanceLabel(src: ProvenanceSource) {
  switch (src) {
    case "ai_inferred":
      return "AI inferred"
    case "user_entered":
      return "User entered"
    case "doc_extracted":
      return "Doc extracted"
    case "website_extracted":
      return "Website extracted"
    default:
      return "Merged"
  }
}

function provenanceBadge(data: BusinessData | TargetData | undefined, field: string) {
  const src = data?.field_provenance?.[field]?.source
  if (!src) return null
  return (
    <Badge variant="outline" className="ml-2 text-[10px] font-normal">
      {provenanceLabel(src)}
    </Badge>
  )
}

function csv(value: string): string[] {
  return value
    .split(",")
    .map(s => s.trim())
    .filter(Boolean)
}

function withFieldProvenance(
  prev: Record<string, { source: ProvenanceSource }> | undefined,
  field: string,
  hasValue: boolean
) {
  const next = { ...(prev ?? {}) }
  if (hasValue) {
    next[field] = { source: "user_entered" }
  } else {
    delete next[field]
  }
  return next
}

export function BusinessProfilePanel() {
  const { activeWorkspaceId } = useAuth()
  const qc = useQueryClient()
  const qKey = ["workspace-profiles", activeWorkspaceId]

  const businessQ = useQuery({
    queryKey: [...qKey, "business"],
    queryFn: ({ signal }) => profileAPI.current("business", "draft", signal),
    enabled: !!activeWorkspaceId,
  })
  const targetsQ = useQuery({
    queryKey: [...qKey, "targets"],
    queryFn: async ({ signal }) => {
      const rows = await Promise.all(
        TARGET_KINDS.map(async t => {
          const res = await profileAPI.current(t.kind, "draft", signal)
          return { ...t, profile: res.profile }
        })
      )
      return rows
    },
    enabled: !!activeWorkspaceId,
  })

  const [form, setForm] = useState<BusinessData>({})
  const [industryText, setIndustryText] = useState("")
  const [geoText, setGeoText] = useState("")
  const [targetNotes, setTargetNotes] = useState<Record<string, string>>({})

  useEffect(() => {
    const p = businessQ.data?.profile
    const data = (p?.data ?? {}) as BusinessData
    setForm(data)
    setIndustryText((data.industries ?? []).join(", "))
    setGeoText((data.geography ?? []).join(", "))
  }, [businessQ.data?.profile?.id, businessQ.data?.profile?.updated_at])

  useEffect(() => {
    const next: Record<string, string> = {}
    for (const row of targetsQ.data ?? []) {
      const data = (row.profile?.data ?? {}) as TargetData
      next[row.kind] = data.notes ?? ""
    }
    setTargetNotes(next)
  }, [targetsQ.data])

  const saveBusiness = useMutation({
    mutationFn: async () => {
      const data: BusinessData = {
        ...form,
        industries: csv(industryText),
        geography: csv(geoText),
      }
      return profileAPI.saveDraft("business", "Business Profile", data)
    },
    onSuccess: () => {
      toast.success("Business profile draft saved")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const suggest = useMutation({
    mutationFn: () => {
      const currentIndustries = csv(industryText)
      const currentGeo = csv(geoText)
      return profileAPI.suggest({
        website: form.website,
        product_summary: form.product_summary,
        company_name: form.company_name,
        value_proposition: form.value_proposition,
        ...(currentIndustries.length > 0 ? { industries: currentIndustries } : {}),
        ...(currentGeo.length > 0 ? { geography: currentGeo } : {}),
        field_provenance: form.field_provenance,
      })
    },
    onSuccess: res => {
      const currentIndustries = csv(industryText)
      const currentGeo = csv(geoText)
      const isUser = (field: string, hasCurrent: boolean) =>
        hasCurrent && form.field_provenance?.[field]?.source === "user_entered"

      const preserveCompany = isUser("company_name", Boolean(form.company_name?.trim()))
      const preserveWebsite = isUser("website", Boolean(form.website?.trim()))
      const preserveSummary = isUser("product_summary", Boolean(form.product_summary?.trim()))
      const preserveVP = isUser("value_proposition", Boolean(form.value_proposition?.trim()))
      const preserveIndustries = isUser("industries", currentIndustries.length > 0)
      const preserveGeo = isUser("geography", currentGeo.length > 0)

      const nextIndustries = preserveIndustries
        ? currentIndustries
        : (res.suggestion.industries ?? [])
      const nextGeo = preserveGeo
        ? currentGeo
        : (res.suggestion.geography ?? [])

      setForm(prev => {
        const mergedProvenance = {
          ...(res.suggestion.field_provenance ?? {}),
        }
        const preserveEntry = (field: string, keep: boolean) => {
          if (keep) {
            mergedProvenance[field] = prev.field_provenance?.[field] ?? {
              source: "user_entered",
            }
          }
        }
        preserveEntry("company_name", preserveCompany)
        preserveEntry("website", preserveWebsite)
        preserveEntry("product_summary", preserveSummary)
        preserveEntry("value_proposition", preserveVP)
        preserveEntry("industries", preserveIndustries)
        preserveEntry("geography", preserveGeo)

        return {
          ...prev,
          ...res.suggestion,
          company_name: preserveCompany ? prev.company_name : res.suggestion.company_name,
          website: preserveWebsite ? prev.website : res.suggestion.website,
          product_summary: preserveSummary ? prev.product_summary : res.suggestion.product_summary,
          value_proposition: preserveVP ? prev.value_proposition : res.suggestion.value_proposition,
          industries: nextIndustries,
          geography: nextGeo,
          field_provenance: mergedProvenance,
        }
      })
      if (!preserveIndustries) {
        setIndustryText(nextIndustries.join(", "))
      }
      if (!preserveGeo) {
        setGeoText(nextGeo.join(", "))
      }
      toast.success("AI suggestion ready — review and save as draft")
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const approveBusiness = useMutation({
    mutationFn: async () => {
      const draft = businessQ.data?.profile
      if (!draft || draft.status !== "draft") {
        const saved = await profileAPI.saveDraft("business", "Business Profile", {
          ...form,
          industries: csv(industryText),
          geography: csv(geoText),
        })
        return profileAPI.approve(saved.profile.id)
      }
      return profileAPI.approve(draft.id)
    },
    onSuccess: res => {
      toast.success(`Business Profile v${res.profile.version} approved`)
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const saveTarget = useMutation({
    mutationFn: async (kind: ProfileKind) => {
      const existing = (targetsQ.data ?? []).find(t => t.kind === kind)?.profile
      const data: TargetData = {
        ...((existing?.data as TargetData) ?? {}),
        notes: targetNotes[kind] ?? "",
      }
      const label = TARGET_KINDS.find(t => t.kind === kind)?.label ?? kind
      return profileAPI.saveDraft(kind, label, data)
    },
    onSuccess: () => {
      toast.success("Target profile draft saved")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const approveTarget = useMutation({
    mutationFn: async (kind: ProfileKind) => {
      const row = (targetsQ.data ?? []).find(t => t.kind === kind)
      let id = row?.profile?.id
      if (!id || row?.profile?.status !== "draft") {
        const saved = await saveTarget.mutateAsync(kind)
        id = saved.profile.id
      }
      return profileAPI.approve(id)
    },
    onSuccess: res => {
      toast.success(`${res.profile.name} v${res.profile.version} approved`)
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const ackStale = useMutation({
    mutationFn: (id: string) => profileAPI.acknowledgeStale(id),
    onSuccess: () => {
      toast.success("Draft stale flag cleared — approve a compatible version to unlock discovery")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) =>
      toast.error(
        e.message.includes("re-approval") || e.message.includes("stale")
          ? "Stale approved strategies must be edited and re-approved; acknowledging alone cannot unlock discovery"
          : e.message
      ),
  })

  const current: WorkspaceProfile | null | undefined = businessQ.data?.profile
  const approvedVersion =
    current?.status === "approved"
      ? current.version
      : undefined

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-sm font-medium">Business Profile</h2>
        <p className="mt-1 text-xs text-muted-foreground">
          Enter your website and product once. Approve an immutable version that Customer and Investor
          searches inherit. Updates create a new version without overwriting prior approvals.
        </p>
        {current && (
          <p className="mt-2 text-xs text-muted-foreground">
            Current: <strong>{current.status}</strong> v{current.version}
            {approvedVersion ? ` (approved v${approvedVersion})` : ""}
          </p>
        )}
      </div>

      <div className="grid gap-3 md:grid-cols-2">
        <div className="space-y-1.5">
          <Label htmlFor="bp-company">
            Company name{provenanceBadge(form, "company_name")}
          </Label>
          <Input
            id="bp-company"
            value={form.company_name ?? ""}
            onChange={e => {
              const v = e.target.value
              setForm(f => ({
                ...f,
                company_name: v,
                field_provenance: withFieldProvenance(f.field_provenance, "company_name", v.trim() !== ""),
              }))
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="bp-website">
            Website{provenanceBadge(form, "website")}
          </Label>
          <Input
            id="bp-website"
            value={form.website ?? ""}
            onChange={e => {
              const v = e.target.value
              setForm(f => ({
                ...f,
                website: v,
                field_provenance: withFieldProvenance(f.field_provenance, "website", v.trim() !== ""),
              }))
            }}
            placeholder="https://"
          />
        </div>
        <div className="space-y-1.5 md:col-span-2">
          <Label htmlFor="bp-summary">
            Product summary{provenanceBadge(form, "product_summary")}
          </Label>
          <textarea
            id="bp-summary"
            className="min-h-24 w-full rounded-md border border-border bg-background px-3 py-2 text-sm"
            value={form.product_summary ?? ""}
            onChange={e => {
              const v = e.target.value
              setForm(f => ({
                ...f,
                product_summary: v,
                field_provenance: withFieldProvenance(f.field_provenance, "product_summary", v.trim() !== ""),
              }))
            }}
          />
        </div>
        <div className="space-y-1.5 md:col-span-2">
          <Label htmlFor="bp-vp">
            Value proposition{provenanceBadge(form, "value_proposition")}
          </Label>
          <Input
            id="bp-vp"
            value={form.value_proposition ?? ""}
            onChange={e => {
              const v = e.target.value
              setForm(f => ({
                ...f,
                value_proposition: v,
                field_provenance: withFieldProvenance(f.field_provenance, "value_proposition", v.trim() !== ""),
              }))
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="bp-industries">
            Industries{provenanceBadge(form, "industries")}
          </Label>
          <Input
            id="bp-industries"
            value={industryText}
            onChange={e => {
              const v = e.target.value
              setIndustryText(v)
              setForm(f => ({
                ...f,
                field_provenance: withFieldProvenance(f.field_provenance, "industries", csv(v).length > 0),
              }))
            }}
            placeholder="SaaS, AI, …"
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="bp-geo">
            Geography{provenanceBadge(form, "geography")}
          </Label>
          <Input
            id="bp-geo"
            value={geoText}
            onChange={e => {
              const v = e.target.value
              setGeoText(v)
              setForm(f => ({
                ...f,
                field_provenance: withFieldProvenance(f.field_provenance, "geography", csv(v).length > 0),
              }))
            }}
            placeholder="India, United States, …"
          />
        </div>
      </div>

      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant="outline"
          disabled={suggest.isPending || (!form.website && !form.product_summary)}
          onClick={() => suggest.mutate()}
        >
          {suggest.isPending ? <Loader2 className="animate-spin" /> : <Sparkles />}
          Suggest with AI
        </Button>
        <Button type="button" variant="outline" disabled={saveBusiness.isPending} onClick={() => saveBusiness.mutate()}>
          Save draft
        </Button>
        <Button type="button" disabled={approveBusiness.isPending} onClick={() => approveBusiness.mutate()}>
          Approve version
        </Button>
      </div>

      <Separator />

      <ProductModuleEditor
        products={form.products ?? []}
        onChange={products =>
          setForm(f => ({
            ...f,
            products,
            field_provenance: withFieldProvenance(f.field_provenance, "products", products.length > 0),
          }))
        }
      />

      <Separator />

      <BusinessDocumentUpload
        website={form.website}
        profileId={current?.id}
        onExtracted={() => {
          void qc.invalidateQueries({ queryKey: qKey })
        }}
      />

      <Separator />

      <TargetStrategyPanel />

      <Separator />

      <div>
        <h2 className="text-sm font-medium">Legacy target notes</h2>
        <p className="mt-1 text-xs text-muted-foreground">
          Separate Customer, Investor, Competitor, and Partner targets. When the Business Profile
          changes, these are flagged for review (`stale context`) without auto-overwrite.
        </p>
      </div>

      <div className="grid gap-3 md:grid-cols-2">
        {(targetsQ.data ?? TARGET_KINDS.map(t => ({ ...t, profile: null }))).map(row => (
          <div key={row.kind} className="rounded-md border border-border p-3 space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">{row.label}</span>
              <div className="flex items-center gap-1">
                {row.profile?.stale_context && (
                  <Badge variant="destructive" className="text-[10px]">Needs review</Badge>
                )}
                {row.profile && (
                  <Badge variant="outline" className="text-[10px]">
                    {row.profile.status} v{row.profile.version}
                  </Badge>
                )}
              </div>
            </div>
            <textarea
              className="min-h-16 w-full rounded-md border border-border bg-background px-3 py-2 text-xs"
              placeholder="Notes / thesis / exclusions for this track"
              value={targetNotes[row.kind] ?? ""}
              onChange={e => setTargetNotes(m => ({ ...m, [row.kind]: e.target.value }))}
            />
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={saveTarget.isPending}
                onClick={() => saveTarget.mutate(row.kind)}
              >
                Save draft
              </Button>
              <Button
                type="button"
                size="sm"
                disabled={approveTarget.isPending}
                onClick={() => approveTarget.mutate(row.kind)}
              >
                Approve
              </Button>
              {row.profile?.stale_context && row.profile.id && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={ackStale.isPending}
                  onClick={() => ackStale.mutate(row.profile!.id)}
                >
                  Mark reviewed
                </Button>
              )}
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
