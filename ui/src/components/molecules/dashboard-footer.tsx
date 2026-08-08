import { Freshness } from "@/components/atoms/freshness"
import type { CardSlot } from "@/lib/types"

// DashboardFooter is the quiet sign-off strip and holds the ONE freshness
// stamp for the page. `slot` is the page-level slot the Dashboard picks (see
// {@link stalestSlot}) rather than any single card's.
export function DashboardFooter({ slot }: { slot?: CardSlot }) {
  return (
    <div className="mt-8 flex flex-wrap items-center gap-4 border-t border-line pt-4 text-xs text-muted-foreground">
      <span className="font-medium">Cortex</span>
      <div className="ml-auto">
        <Freshness slot={slot} />
      </div>
    </div>
  )
}
