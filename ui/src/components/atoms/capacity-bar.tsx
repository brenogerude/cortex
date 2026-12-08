import { useEffect, useState } from "react"

import { formatBytes } from "@/lib/format"
import { cn } from "@/lib/utils"

// CapacityBar is how full a volume is: the used size as the headline, the
// free size and the share on the right (under it on a narrow card), and a meter that turns amber at 75%
// and red at 90%. Fill grows from 0 on mount and eases on every change.
export function CapacityBar({ used, total, free, className }: { used: number; total: number; free: number; className?: string }) {
  const pct = total > 0 ? Math.round((used / total) * 100) : 0
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const id = requestAnimationFrame(() => setWidth(Math.max(0, Math.min(100, pct))))
    return () => cancelAnimationFrame(id)
  }, [pct])
  const fill = pct >= 90 ? "var(--danger)" : pct >= 75 ? "var(--warning)" : "linear-gradient(90deg, var(--g2), var(--g1))"
  return (
    <div className={cn("flex flex-col gap-2", className)} data-testid="capacity">
      <div className="flex flex-wrap items-end justify-between gap-x-3 gap-y-0.5">
        <p className="min-w-0">
          <span className="num text-lg leading-6 font-semibold tracking-tight text-foreground">{formatBytes(used)}</span>
          <span className="num text-xs text-muted-foreground"> used of {formatBytes(total)}</span>
        </p>
        <p className="shrink-0 num text-xs text-muted-foreground">
          {formatBytes(free)} free - <span className={cn("font-medium", pct >= 90 ? "text-danger" : pct >= 75 ? "text-warning" : "text-foreground")}>{pct}%</span>
        </p>
      </div>
      <div className="relative h-1.5 overflow-hidden rounded-full bg-muted">
        <i className="absolute inset-y-0 left-0 rounded-full transition-[width] duration-700 ease-brand" style={{ width: `${width}%`, background: fill }} />
      </div>
    </div>
  )
}
