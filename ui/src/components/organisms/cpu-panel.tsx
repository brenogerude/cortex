import { Icon, CpuIcon, ThermometerIcon } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { CoreBar } from "@/components/molecules/core-bar"
import { MeterBar } from "@/components/atoms/meter-bar"
import { AreaGraph } from "@/components/atoms/area-graph"
import type { HealthHistory } from "@/hooks/use-health-stream"
import { tempTone } from "@/lib/derive"
import { formatTemp } from "@/lib/format"
import { HEALTH_STATUS } from "@/lib/health"
import { cn } from "@/lib/utils"
import type { HealthFrame } from "@/lib/types"

// CpuPanel shows overall CPU %, its status against the thresholds, the live
// history window, and per-core sparks. Data comes from the page's stream.
// bare drops the card and the title, for a panel shown inside another card.
export function CpuPanel({ frame, history, bare }: { frame: HealthFrame; history: HealthHistory; bare?: boolean }) {
  const Box = bare ? "div" : Panel
  const s = HEALTH_STATUS[frame.cpuStatus]
  const th = frame.thresholds.cpu
  const tone = tempTone(frame.cpuTempC)
  return (
    <Box className="flex flex-col gap-3" data-testid="cpu-panel">
      <header className="flex items-center gap-2">
        {!bare && <Icon icon={CpuIcon} size={20} className="shrink-0 text-brand" />}
        {!bare && <h2 className="text-sm font-medium text-foreground">CPU</h2>}
        <StatusBadge tone={s.tone}>{s.label}</StatusBadge>
        <div className="ml-auto flex items-center gap-3">
          <span className="text-sm font-medium num text-foreground">{frame.cpuPct}%</span>
          <span
            className={cn(
              "flex items-center gap-1 text-sm font-medium num",
              tone === "bad" ? "text-danger" : tone === "warn" ? "text-warning" : "text-muted-foreground",
            )}
          >
            <Icon icon={ThermometerIcon} size={14} />
            {formatTemp(frame.cpuTempC)}
          </span>
        </div>
      </header>

      <AreaGraph data={history.cpu} max={100} rows={4} yLabels={{ top: "100", bottom: "0" }} />
      <MeterBar pct={frame.cpuPct} />
      <p className="text-xs text-muted-foreground">
        Warning from {th.warnPct}%, unhealthy at {th.critPct}%.
      </p>

      <div className="mt-1 grid grid-cols-[repeat(auto-fill,minmax(5.5rem,1fr))] gap-x-3 gap-y-2">
        {frame.cores.map((pct, i) => (
          <CoreBar key={i} index={i} pct={pct} history={history.cores[i]} />
        ))}
      </div>
    </Box>
  )
}
