import { cn } from "@/lib/utils"

const ROW_PX = 22

// BarGraph draws a time-series as thin grey columns scaled to `max` (or the
// window peak): resting bars are light, active ones darker, and the newest
// active bar carries the purple-to-pink accent. A zero sample keeps a 2px
// stub so the timeline stays readable while idle.
export function BarGraph({
  data,
  max,
  rows = 3,
  className,
}: {
  data: number[]
  max?: number
  rows?: number
  className?: string
}) {
  const top = Math.max(max ?? 0, ...data, 1)
  const last = data.length - 1
  return (
    <div
      data-graph="bar"
      className={cn("flex items-end gap-[2px]", className)}
      style={{ height: rows * ROW_PX }}
      aria-hidden="true"
    >
      {data.map((v, i) => (
        <i
          key={i}
          className="min-w-px flex-1 rounded-t-sm transition-[height] duration-500 ease-brand"
          style={{
            height: v > 0 ? `${Math.max(4, (v / top) * 100)}%` : "2px",
            background:
              v > 0 && i === last
                ? "linear-gradient(var(--tile-purple-a), var(--tile-pink-b))"
                : v > 0
                  ? "var(--bar-hot)"
                  : "var(--bar-rest)",
          }}
        />
      ))}
    </div>
  )
}
