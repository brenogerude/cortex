import { Icon, ChipIcon } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { MeterBar } from "@/components/atoms/meter-bar"
import { MetricRow } from "@/components/atoms/metric-row"
import { AreaGraph } from "@/components/atoms/area-graph"
import type { HealthHistory } from "@/hooks/use-health-stream"
import { formatBytes } from "@/lib/format"
import { HEALTH_STATUS } from "@/lib/health"
import type { HealthFrame } from "@/lib/types"

// MemoryPanel shows RAM use, its status against the thresholds, the live
// history window, and the used / cache / buffers / free breakdown.
export function MemoryPanel({ frame, history }: { frame: HealthFrame; history: HealthHistory }) {
  const { usedBytes, cacheBytes, buffersBytes, freeBytes, totalBytes } = frame.mem
  const s = HEALTH_STATUS[frame.memStatus]
  const th = frame.thresholds.mem
  return (
    <Panel className="flex flex-col gap-3" data-testid="memory-panel">
      <header className="flex items-center gap-2">
        <Icon icon={ChipIcon} size={20} className="shrink-0 text-brand" />
        <h2 className="text-sm font-medium text-foreground">Memory</h2>
        <StatusBadge tone={s.tone}>{s.label}</StatusBadge>
        <span className="ml-auto text-sm font-medium num text-foreground">
          {formatBytes(usedBytes)} / {formatBytes(totalBytes)}
        </span>
      </header>

      <AreaGraph data={history.mem} max={100} rows={3} yLabels={{ top: "100", bottom: "0" }} />
      <MeterBar pct={frame.memPct} />
      <p className="text-xs text-muted-foreground">
        {frame.memPct.toFixed(1)}% used. Warning from {th.warnPct}%, unhealthy at {th.critPct}%.
      </p>

      <div className="mt-1 flex flex-col gap-1.5">
        <MetricRow label="Used" value={formatBytes(usedBytes)} />
        <MetricRow label="Cache" value={formatBytes(cacheBytes)} />
        <MetricRow label="Buffers" value={formatBytes(buffersBytes)} />
        <MetricRow label="Free" value={formatBytes(freeBytes)} />
      </div>
    </Panel>
  )
}
