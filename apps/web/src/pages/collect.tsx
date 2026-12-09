import { CollectPanel } from "@/components/collect-panel"

export default function CollectPage() {
  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4 p-6">
      <div>
        <h1 className="text-lg font-semibold tracking-tight">Collect</h1>
        <p className="text-sm text-muted-foreground">
          Run targeted customer, investor, or partner discovery jobs with Tier 1 (100) or Tier 2 (500) coverage.
        </p>
      </div>
      <div className="overflow-hidden rounded-lg border border-border bg-card">
        <CollectPanel />
      </div>
    </div>
  )
}
