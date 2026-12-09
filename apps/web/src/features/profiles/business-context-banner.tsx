import { Link } from "react-router-dom"
import { useQuery } from "@tanstack/react-query"
import { AlertTriangle, Building2 } from "lucide-react"
import { useAuth } from "@/lib/auth-context"
import { profileAPI } from "@/features/profiles/profile-client"

/** Overview banner: prompt setup when Business Profile is missing, or review when targets are stale. */
export function BusinessContextBanner() {
  const { activeWorkspaceId } = useAuth()
  const q = useQuery({
    queryKey: ["workspace-profiles-banner", activeWorkspaceId],
    queryFn: async ({ signal }) => {
      const [business, customer, investor, competitor, partner] = await Promise.all([
        profileAPI.current("business", "approved", signal),
        profileAPI.current("customer_icp", undefined, signal),
        profileAPI.current("investor_target", undefined, signal),
        profileAPI.current("competitor_target", undefined, signal),
        profileAPI.current("partner_target", undefined, signal),
      ])
      const stale = [customer, investor, competitor, partner]
        .map(r => r.profile)
        .filter((p): p is NonNullable<typeof p> => !!p?.stale_context)
      return { business: business.profile, stale }
    },
    enabled: !!activeWorkspaceId,
    staleTime: 15000,
  })

  if (q.isLoading || q.isError) return null

  if (!q.data?.business) {
    return (
      <div className="rounded-md border border-border bg-muted/40 px-3 py-3 text-sm">
        <div className="flex items-start gap-2">
          <Building2 className="mt-0.5 size-4 shrink-0" aria-hidden />
          <div>
            <p className="font-medium">Set up your Business Profile</p>
            <p className="mt-1 text-xs text-muted-foreground">
              Approve a versioned business context so Customer and Investor searches inherit your product,
              industries, and value proposition without re-explaining each time.
            </p>
            <Link to="/settings?tab=business" className="mt-2 inline-flex text-xs font-medium underline">
              Open Business Setup
            </Link>
          </div>
        </div>
      </div>
    )
  }

  if (q.data.stale.length > 0) {
    return (
      <div className="rounded-md border border-border bg-muted/40 px-3 py-3 text-sm">
        <div className="flex items-start gap-2">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
          <div>
            <p className="font-medium">Target profiles need review</p>
            <p className="mt-1 text-xs text-muted-foreground">
              Your Business Profile changed. {q.data.stale.length} target profile
              {q.data.stale.length === 1 ? " is" : "s are"} marked stale and waiting for human review.
            </p>
            <Link to="/settings?tab=business" className="mt-2 inline-flex text-xs font-medium underline">
              Review target profiles
            </Link>
          </div>
        </div>
      </div>
    )
  }

  return null
}
