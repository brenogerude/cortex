import { Icon, GlobalIcon } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"

import { NetIfaceStat } from "@/components/molecules/net-iface-stat"
import { AreaGraph } from "@/components/atoms/area-graph"
import { useTelemetry } from "@/hooks/telemetry-context"

// NetworkPanel shows per-interface throughput plus a live download-rate history
// chart per interface.
export function NetworkPanel() {
  const { snapshot, histories } = useTelemetry()
  if (!snapshot || !histories) return null

  return (
    <Panel className="flex flex-col gap-3">
      <header className="flex items-center gap-2">
        <Icon
          icon={GlobalIcon}
          size={20}
          className="shrink-0 text-brand"
        />
        <h2 className="text-sm font-medium text-foreground">Network</h2>
      </header>

      <div className="flex flex-col gap-4">
        {snapshot.net.map((n) => (
          <div key={n.iface} className="flex flex-col gap-1.5">
            <NetIfaceStat iface={n.iface} rxBps={n.rxBps} txBps={n.txBps} />
            <AreaGraph data={histories.net[n.iface]?.rx ?? []} rows={2} />
          </div>
        ))}
      </div>
    </Panel>
  )
}
