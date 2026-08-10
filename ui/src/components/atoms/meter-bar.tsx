import { useEffect, useState } from "react"

import { cn } from "@/lib/utils"

// MeterBar is the thin progress bar: a rounded grey track whose fill is the
// shared blue gradient, so meters and graphs read as one family.
// Fill grows from 0 on mount and eases on every change.
export function MeterBar({
  pct,
  className,
}: {
  pct: number
  className?: string
}) {
  const clamped = Math.max(0, Math.min(100, pct))
  const [width, setWidth] = useState(0)

  useEffect(() => {
    const id = requestAnimationFrame(() => setWidth(clamped))
    return () => cancelAnimationFrame(id)
  }, [clamped])

  return (
    <div
      className={cn("relative h-1.5 overflow-hidden rounded-full bg-muted", className)}
    >
      <i
        className="absolute inset-y-0 left-0 rounded-full transition-[width] duration-700 ease-brand"
        style={{
          width: `${width}%`,
          background: "linear-gradient(90deg, var(--g2), var(--g1))",
        }}
      />
    </div>
  )
}
