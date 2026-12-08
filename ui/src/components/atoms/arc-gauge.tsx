import { useEffect, useState } from "react"

import { cn } from "@/lib/utils"

export type GaugeTone = "brand" | "purple" | "ok" | "warn" | "bad"

const STROKE: Record<GaugeTone, string> = {
  brand: "var(--brand)",
  purple: "var(--tile-purple-b)",
  ok: "var(--success)",
  warn: "var(--warning)",
  bad: "var(--danger)",
}

// The dial is a 240 degree arc open at the bottom, radius 40 around (50, 50)
// in a 100 x 80 box: it starts lower-left at 150 degrees and sweeps
// clockwise to 30. The reading centers on the circle's middle, 50/80 down.
const ARC = "M15.36 70 A40 40 0 1 1 84.64 70"

// ArcGauge is one dial of a machine card: the reading large in the middle,
// its name under the dial, a quiet second line below. The arc fills from 0
// on first paint and then glides to each new reading; pct is null when there
// is no reading, which leaves the track empty.
export function ArcGauge({
  label,
  value,
  unit,
  pct,
  tone,
  sub,
  testId,
}: {
  label: string
  value: string
  unit?: string
  pct: number | null
  tone: GaugeTone
  sub?: string
  testId?: string
}) {
  const [shown, setShown] = useState(false)
  useEffect(() => {
    const id = requestAnimationFrame(() => setShown(true))
    return () => cancelAnimationFrame(id)
  }, [])
  const fill = shown && pct !== null ? Math.max(0, Math.min(100, pct)) : 0

  return (
    <div className="flex min-w-0 flex-col items-center" data-testid={testId} data-pct={pct ?? ""}>
      <div className="relative w-full max-w-[132px]">
        <svg viewBox="0 0 100 80" className="block w-full" aria-hidden="true">
          <path d={ARC} fill="none" stroke="color-mix(in srgb, var(--foreground) 8%, transparent)" strokeWidth="7" strokeLinecap="round" />
          <path
            d={ARC}
            fill="none"
            stroke={STROKE[tone]}
            strokeWidth="7"
            strokeLinecap="round"
            pathLength={100}
            strokeDasharray={`${fill} 100`}
            className={cn(
              "transition-[stroke-dasharray,stroke] duration-1000 ease-brand motion-reduce:transition-none",
              fill === 0 && "opacity-0",
            )}
          />
        </svg>
        <div className="absolute inset-x-0 top-[62.5%] flex -translate-y-1/2 items-baseline justify-center gap-0.5">
          <span className="num text-2xl leading-none font-semibold tracking-tight text-foreground">{value}</span>
          {unit && <span className="num text-xs font-medium text-muted-foreground">{unit}</span>}
        </div>
      </div>
      <span className="-mt-2 text-xs font-medium text-foreground">{label}</span>
      {sub && <span className="num truncate text-2xs text-muted-foreground">{sub}</span>}
    </div>
  )
}
