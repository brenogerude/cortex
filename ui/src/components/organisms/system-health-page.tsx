import { useState } from "react"

import { Icon, LoadingIcon, NpuIcon, GpuIcon, SettingsIcon } from "@/lib/icons"
import { AccelPanel, VpuSection } from "@/components/organisms/accel-panel"
import { CpuPanel } from "@/components/organisms/cpu-panel"
import { MemoryPanel } from "@/components/organisms/memory-panel"
import { ProcessPanel } from "@/components/organisms/process-panel"
import { Detail, ResourceTabs, type Metric } from "@/components/organisms/resources-card"
import { ThresholdsDialog } from "@/components/organisms/thresholds-dialog"
import { Button } from "@/components/ui/button"
import { useHealthStream, type HealthHistory } from "@/hooks/use-health-stream"
import type { HealthFrame } from "@/lib/types"

// SystemHealthPage is the live resource monitor of the picked machine: the
// same Resources card as the Dashboard (one row per metric, uptime by the
// title), but each metric opens its live charts here, and the Thresholds
// button sets where CPU and memory turn orange (warning) and red
// (unhealthy). Below it, the process manager. It owns its stream
// (useHealthStream): opened on mount, closed on unmount. The machine's
// overall health is the sidebar's master card; whether a machine answers is
// the node selector's.
export function SystemHealthPage() {
  const { frame, history, live } = useHealthStream()
  const [metric, setMetric] = useState<Metric>("cpu")
  const [editing, setEditing] = useState(false)

  if (!frame) {
    return (
      <div className="flex min-h-40 items-center justify-center text-muted-foreground">
        <Icon icon={LoadingIcon} size={24} className="animate-spin" />
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-4">
      <ResourceTabs
        frame={frame}
        metric={metric}
        onMetric={setMetric}
        testId="health-resources"
        aside={
          <div className="flex items-center gap-2">
            {!live && <span className="text-xs text-warning" data-testid="stream-state">Reconnecting...</span>}
            <Button variant="ghost" size="sm" className="rounded-lg" onClick={() => setEditing(true)}>
              <Icon icon={SettingsIcon} size={15} />
              Thresholds
            </Button>
          </div>
        }
        detail={(m, f) => <LiveDetail metric={m} frame={f} history={history} />}
      />
      <ProcessPanel processes={frame.processes} />

      {editing && <ThresholdsDialog current={frame.thresholds} onClose={() => setEditing(false)} />}
    </div>
  )
}

// LiveDetail is one metric with its history: CPU and memory with their
// charts and thresholds, the GPU and NPU with their load windows, the video
// engine's task rate. Temperature and load use the Dashboard's summary.
function LiveDetail({ metric, frame, history }: { metric: Metric; frame: HealthFrame; history: HealthHistory }) {
  switch (metric) {
    case "cpu":
      return <CpuPanel frame={frame} history={history} bare />
    case "mem":
      return <MemoryPanel frame={frame} history={history} bare />
    case "gpu":
      return <AccelPanel title="GPU" icon={GpuIcon} accel={frame.gpu} history={history.gpu} coreHistory={[]} missing="" testId="gpu-panel" bare />
    case "npu":
      return <AccelPanel title="NPU" icon={NpuIcon} accel={frame.npu} history={history.npu} coreHistory={history.npuCores} missing="" testId="npu-panel" bare />
    case "vpu":
      return frame.vpu ? <VpuSection vpu={frame.vpu} vpuHistory={history.vpu} testId="vpu-panel" /> : null
    default:
      return <Detail metric={metric} f={frame} />
  }
}
