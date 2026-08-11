import { useId } from "react"

import { cn } from "@/lib/utils"

// Plot height per `rows` step; rows=4 is the tall CPU history, 1 a spark.
const ROW_PX = 22

// AreaGraph draws a time-series as a blue line over a fading area fill, the
// newest sample at the right edge. The SVG stretches to the container width
// (non-scaling stroke keeps the line crisp at any size). Axis labels sit in a
// column beside the plot, never on it, so they cannot cover the line.
export function AreaGraph({
  data,
  max,
  rows = 3,
  className,
  yLabels,
}: {
  data: number[]
  max?: number
  rows?: number
  className?: string
  yLabels?: { top?: string; bottom?: string }
}) {
  const gid = useId()
  const h = rows * ROW_PX
  const top = Math.max(max ?? 0, ...data, 1)
  const n = data.length
  const pts = data.map((v, i) => {
    const x = n > 1 ? (i / (n - 1)) * 100 : 100
    const y = h - (Math.max(0, v) / top) * (h - 2) - 1
    return `${x.toFixed(2)} ${y.toFixed(2)}`
  })
  const line = pts.length ? "M" + pts.join(" L") : ""
  const area = pts.length ? `${line} L100 ${h} L${n > 1 ? 0 : 100} ${h} Z` : ""

  return (
    <div className={cn("flex items-stretch gap-2", className)}>
      <svg
        data-graph="area"
        data-points={n}
        viewBox={`0 0 100 ${h}`}
        preserveAspectRatio="none"
        className={"anim-gdraw block min-w-0 flex-1"}
        style={{ height: h }}
        aria-hidden="true"
      >
        <defs>
          <linearGradient id={gid} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stopColor="var(--brand)" stopOpacity="0.22" />
            <stop offset="1" stopColor="var(--brand)" stopOpacity="0" />
          </linearGradient>
        </defs>
        <line x1="0" y1={h - 0.5} x2="100" y2={h - 0.5} stroke="var(--line)" vectorEffect="non-scaling-stroke" />
        {area && <path d={area} fill={`url(#${gid})`} />}
        {line && (
          <path
            d={line}
            fill="none"
            stroke="var(--brand)"
            strokeWidth="1.6"
            strokeLinejoin="round"
            vectorEffect="non-scaling-stroke"
          />
        )}
      </svg>
      {(yLabels?.top || yLabels?.bottom) && (
        <div className="flex flex-col justify-between text-2xs num text-muted-foreground">
          <span>{yLabels.top}</span>
          <span>{yLabels.bottom}</span>
        </div>
      )}
    </div>
  )
}
