import { useEffect, useState } from "react"
import { Icon, AlertCircleIcon, ClockIcon } from "@/lib/icons"

import { relativeTime } from "@/lib/format"
import { cn } from "@/lib/utils"
import type { CardSlot } from "@/lib/types"

// Freshness shows how long ago a card last refreshed, re-ticking every second
// so "12s ago" stays honest between server pushes. Shows an error hint when
// the last collect failed.
export function Freshness({ slot }: { slot?: CardSlot }) {
  const [, force] = useState(0)
  useEffect(() => {
    const id = setInterval(() => force((n) => n + 1), 1000)
    return () => clearInterval(id)
  }, [])

  if (!slot) {
    return <span className="text-xs text-muted-foreground">Never</span>
  }
  if (slot.lastErr) {
    return (
      <span className="flex items-center gap-1 text-xs text-warning">
        <Icon icon={AlertCircleIcon} size={13} />
        stale
      </span>
    )
  }
  return (
    <span
      className={cn(
        "flex items-center gap-1 text-xs num text-brand",
      )}
    >
      <Icon icon={ClockIcon} size={13} />
      {relativeTime(slot.lastRun)}
    </span>
  )
}
