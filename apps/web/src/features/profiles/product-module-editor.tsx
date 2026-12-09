import { Plus, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Badge } from "@/components/ui/badge"
import { randomId } from "@/lib/insecure-context"
import type { Fact, Product, ProductModule, ProvenanceSource } from "@/features/profiles/profile-client"

function factsToLines(facts?: Fact[]) {
  return (facts ?? []).map(f => f.text).join("\n")
}

export function linesToFacts(
  text: string,
  existing?: Fact[],
  source: ProvenanceSource = "user_entered"
): Fact[] {
  const byText = new Map<string, Fact>()
  for (const f of existing ?? []) {
    const key = f.text.trim().toLowerCase()
    if (key && !byText.has(key)) {
      byText.set(key, f)
    }
  }
  return text
    .split("\n")
    .map(s => s.trim())
    .filter(Boolean)
    .map(t => {
      const prev = byText.get(t.toLowerCase())
      if (prev) {
        return { text: t, provenance: prev.provenance ?? { source } }
      }
      return { text: t, provenance: { source } }
    })
}

function FactLines({
  label,
  value,
  onChange,
}: {
  label: string
  value: string
  onChange: (v: string) => void
}) {
  return (
    <div className="space-y-1">
      <Label className="text-xs text-muted-foreground">{label}</Label>
      <textarea
        className="min-h-16 w-full rounded-md border border-border bg-background px-2 py-1.5 text-xs"
        placeholder="One item per line"
        value={value}
        onChange={e => onChange(e.target.value)}
      />
    </div>
  )
}

function ModuleEditor({
  module,
  onChange,
  onRemove,
}: {
  module: ProductModule
  onChange: (m: ProductModule) => void
  onRemove: () => void
}) {
  return (
    <div className="space-y-2 rounded-md border border-dashed border-border p-2">
      <div className="flex items-center justify-between gap-2">
        <Input
          className="h-8 text-sm"
          value={module.name}
          placeholder="Module name"
          onChange={e => onChange({ ...module, name: e.target.value })}
        />
        <Button type="button" size="sm" variant="ghost" onClick={onRemove}>
          <Trash2 className="size-3.5" />
        </Button>
      </div>
      <Input
        className="h-8 text-xs"
        value={module.description ?? ""}
        placeholder="Module description"
        onChange={e => onChange({ ...module, description: e.target.value })}
      />
      {(module.docs?.length ?? 0) > 0 && (
        <div className="flex flex-wrap gap-1">
          {module.docs!.map(d => (
            <Badge key={d.doc_id} variant="outline" className="text-[10px] font-normal">
              doc: {d.filename || d.doc_id.slice(0, 8)}
            </Badge>
          ))}
        </div>
      )}
      <div className="grid gap-2 md:grid-cols-2">
        <FactLines
          label="Capabilities"
          value={factsToLines(module.capabilities)}
          onChange={v => onChange({ ...module, capabilities: linesToFacts(v, module.capabilities) })}
        />
        <FactLines
          label="Problems solved"
          value={factsToLines(module.problems_solved)}
          onChange={v => onChange({ ...module, problems_solved: linesToFacts(v, module.problems_solved) })}
        />
        <FactLines
          label="Use cases"
          value={factsToLines(module.use_cases)}
          onChange={v => onChange({ ...module, use_cases: linesToFacts(v, module.use_cases) })}
        />
        <FactLines
          label="Workflows"
          value={factsToLines(module.workflows)}
          onChange={v => onChange({ ...module, workflows: linesToFacts(v, module.workflows) })}
        />
        <FactLines
          label="Buyer personas"
          value={factsToLines(module.personas)}
          onChange={v => onChange({ ...module, personas: linesToFacts(v, module.personas) })}
        />
        <FactLines
          label="Module keywords"
          value={(module.keywords ?? []).join("\n")}
          onChange={v =>
            onChange({
              ...module,
              keywords: v
                .split("\n")
                .map(s => s.trim())
                .filter(Boolean),
            })
          }
        />
      </div>
    </div>
  )
}

export function ProductModuleEditor({
  products,
  onChange,
}: {
  products: Product[]
  onChange: (next: Product[]) => void
}) {
  const update = (idx: number, patch: Product) => {
    const next = products.slice()
    next[idx] = patch
    onChange(next)
  }

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-medium">Products & modules</h3>
          <p className="text-xs text-muted-foreground">
            Structured product intelligence used later for Product Fit / Thesis Alignment.
          </p>
        </div>
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() =>
            onChange([
              ...products,
              {
                id: randomId(),
                name: "New product",
                description: "",
                modules: [],
                capabilities: [],
                problems_solved: [],
              },
            ])
          }
        >
          <Plus className="size-3.5" />
          Add product
        </Button>
      </div>

      {products.length === 0 && (
        <p className="text-xs text-muted-foreground">No products yet. Add one or extract from a document/website.</p>
      )}

      {products.map((p, idx) => (
        <div key={p.id || idx} className="space-y-2 rounded-md border border-border p-3">
          <div className="flex items-start justify-between gap-2">
            <div className="grid flex-1 gap-2 md:grid-cols-2">
              <Input
                value={p.name}
                placeholder="Product name"
                onChange={e => update(idx, { ...p, name: e.target.value })}
              />
              <Input
                value={p.description ?? ""}
                placeholder="Short description"
                onChange={e => update(idx, { ...p, description: e.target.value })}
              />
            </div>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              onClick={() => onChange(products.filter((_, i) => i !== idx))}
            >
              <Trash2 className="size-3.5" />
            </Button>
          </div>

          {(p.docs?.length ?? 0) > 0 && (
            <div className="flex flex-wrap gap-1">
              {p.docs!.map(d => (
                <Badge key={d.doc_id} variant="outline" className="text-[10px] font-normal">
                  doc: {d.filename || d.doc_id.slice(0, 8)}
                </Badge>
              ))}
            </div>
          )}

          <div className="grid gap-2 md:grid-cols-2">
            <FactLines
              label="Capabilities"
              value={factsToLines(p.capabilities)}
              onChange={v => update(idx, { ...p, capabilities: linesToFacts(v, p.capabilities) })}
            />
            <FactLines
              label="Problems solved"
              value={factsToLines(p.problems_solved)}
              onChange={v => update(idx, { ...p, problems_solved: linesToFacts(v, p.problems_solved) })}
            />
            <FactLines
              label="Use cases"
              value={factsToLines(p.use_cases)}
              onChange={v => update(idx, { ...p, use_cases: linesToFacts(v, p.use_cases) })}
            />
            <FactLines
              label="Workflows"
              value={factsToLines(p.workflows)}
              onChange={v => update(idx, { ...p, workflows: linesToFacts(v, p.workflows) })}
            />
            <FactLines
              label="Buyer personas"
              value={factsToLines(p.personas)}
              onChange={v => update(idx, { ...p, personas: linesToFacts(v, p.personas) })}
            />
            <FactLines
              label="Product keywords"
              value={(p.keywords ?? []).join("\n")}
              onChange={v =>
                update(idx, {
                  ...p,
                  keywords: v
                    .split("\n")
                    .map(s => s.trim())
                    .filter(Boolean),
                })
              }
            />
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <Label className="text-xs">Modules</Label>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() =>
                  update(idx, {
                    ...p,
                    modules: [
                      ...(p.modules ?? []),
                      { id: randomId(), name: "New module", description: "", capabilities: [] },
                    ],
                  })
                }
              >
                <Plus className="size-3.5" />
                Add module
              </Button>
            </div>
            {(p.modules ?? []).map((m, mi) => (
              <ModuleEditor
                key={m.id || mi}
                module={m}
                onChange={next => {
                  const modules = (p.modules ?? []).slice()
                  modules[mi] = next
                  update(idx, { ...p, modules })
                }}
                onRemove={() =>
                  update(idx, { ...p, modules: (p.modules ?? []).filter((_, i) => i !== mi) })
                }
              />
            ))}
          </div>
        </div>
      ))}
    </div>
  )
}
