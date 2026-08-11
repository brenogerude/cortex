import { AreaGraph } from "@/components/atoms/area-graph"
import { MeterBar } from "@/components/atoms/meter-bar"

// CoreBar is one CPU core's readout. With a history series it renders a
// label, a one-row area spark and the percent. Without history (telemetry
// exposes only the latest sample) it falls back to the meter row.
export function CoreBar({
  index,
  pct,
  history,
}: {
  index: number
  pct: number
  history?: number[]
}) {
  if (history && history.length > 1) {
    return (
      <div className="flex min-w-0 flex-1 flex-col items-start gap-0.5">
        <div className="flex w-full items-baseline justify-between text-2xs">
          <span className="font-medium text-muted-foreground">Core {index}</span>
          <span className="num text-foreground">{Math.round(pct)}%</span>
        </div>
        <AreaGraph data={history} max={100} rows={1} className="w-full" />
      </div>
    )
  }
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted-foreground">Core {index}</span>
        <span className="num text-foreground">{Math.round(pct)}%</span>
      </div>
      <MeterBar pct={pct} />
    </div>
  )
}
