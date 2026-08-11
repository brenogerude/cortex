import { useState } from "react"

import { Icon, DashboardSpeedIcon, GpuIcon, LoadingIcon, NpuIcon, SettingsIcon, TimerIcon } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"
import { StatusDot } from "@/components/atoms/status-dot"
import { AccelPanel } from "@/components/organisms/accel-panel"
import { CpuPanel } from "@/components/organisms/cpu-panel"
import { MemoryPanel } from "@/components/organisms/memory-panel"
import { ProcessPanel } from "@/components/organisms/process-panel"
import { ThresholdsDialog } from "@/components/organisms/thresholds-dialog"
import { Button } from "@/components/ui/button"
import { useHealthStream } from "@/hooks/use-health-stream"
import { formatUptime } from "@/lib/format"
import { HEALTH_STATUS } from "@/lib/health"

function Summary({ icon, label, value }: { icon: typeof TimerIcon; label: string; value: string }) {
  return (
    <div className="flex items-center gap-2 well px-3 py-2.5">
      <Icon icon={icon} size={16} className="text-muted-foreground" />
      <div className="min-w-0">
        <p className="truncate text-sm font-medium num text-foreground">{value}</p>
        <p className="truncate text-xs text-muted-foreground">{label}</p>
      </div>
    </div>
  )
}

// SystemHealthPage is the live resource monitor: overall status, uptime and
// load, CPU and memory with their thresholds, GPU and NPU load, and the
// process manager. It owns
// its own stream (useHealthStream): opened on mount, closed on unmount.
export function SystemHealthPage() {
  const { frame, history, live } = useHealthStream()
  const [editing, setEditing] = useState(false)

  if (!frame) {
    return (
      <div className="flex min-h-40 items-center justify-center text-muted-foreground">
        <Icon icon={LoadingIcon} size={24} className="animate-spin" />
      </div>
    )
  }

  const s = HEALTH_STATUS[frame.status]
  return (
    <div className="flex flex-col gap-4">
      <Panel className="flex flex-wrap items-center gap-3">
        <div className="flex flex-col gap-0.5">
          <span className="flex items-center gap-2 text-sm font-medium text-foreground" data-testid="health-status">
            <StatusDot tone={s.tone} pulse={frame.status !== "healthy"} />
            {s.label}
          </span>
          <span className="text-xs text-muted-foreground" data-testid="stream-state">
            {live ? "Live" : "Reconnecting..."}
          </span>
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Summary icon={TimerIcon} label="Uptime" value={formatUptime(frame.uptimeSec)} />
          <Summary
            icon={DashboardSpeedIcon}
            label="Load 1 / 5 / 15 min"
            value={`${frame.load1.toFixed(2)} / ${frame.load5.toFixed(2)} / ${frame.load15.toFixed(2)}`}
          />
          <Button variant="ghost" className="rounded-lg" onClick={() => setEditing(true)}>
            <Icon icon={SettingsIcon} size={15} />
            Thresholds
          </Button>
        </div>
      </Panel>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <CpuPanel frame={frame} history={history} />
        <MemoryPanel frame={frame} history={history} />
        <AccelPanel
          title={frame.vpu ? "GPU and video engine" : "GPU"}
          icon={GpuIcon}
          accel={frame.gpu}
          history={history.gpu}
          coreHistory={[]}
          vpu={frame.vpu}
          vpuHistory={history.vpu}
          missing="This host exposes no GPU load counter (devfreq)."
          testId="gpu-panel"
        />
        <AccelPanel
          title="NPU"
          icon={NpuIcon}
          accel={frame.npu}
          history={history.npu}
          coreHistory={history.npuCores}
          missing="No NPU load counter: the rknpu driver's debugfs load file is missing."
          testId="npu-panel"
        />
      </div>
      <ProcessPanel processes={frame.processes} />

      {editing && <ThresholdsDialog current={frame.thresholds} onClose={() => setEditing(false)} />}
    </div>
  )
}
