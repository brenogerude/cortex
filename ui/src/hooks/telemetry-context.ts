import { createContext, useContext } from "react"

import type { MemBreakdown, ResourceSnapshot } from "@/lib/types"

export const HISTORY = 40

export interface NetHistory {
  rx: number[]
  tx: number[]
}
export interface Histories {
  cpu: number[]
  mem: number[]
  // per-core rolling windows, indexed like snapshot.cpu.cores. Real SSE
  // samples only - the UI never fabricates series.
  cores: number[][]
  net: Record<string, NetHistory>
}
export interface TelemetryValue {
  snapshot: ResourceSnapshot | null
  histories: Histories | null
}

// TelemetryContext carries the live snapshot + histories. Lives here (a plain
// module) so the provider file can export only its component, keeping HMR fast
// refresh happy. The provider is the only writer.
export const TelemetryContext = createContext<TelemetryValue | null>(null)

function memPct(m: MemBreakdown): number {
  return (m.usedBytes / m.totalBytes) * 100
}

export function seedHistories(s: ResourceSnapshot): Histories {
  const net: Record<string, NetHistory> = {}
  for (const n of s.net) net[n.iface] = { rx: [n.rxBps], tx: [n.txBps] }
  return {
    cpu: [s.cpu.overallPct],
    mem: [memPct(s.mem)],
    cores: s.cpu.cores.map((c) => [c]),
    net,
  }
}

export function pushHistories(h: Histories, s: ResourceSnapshot): Histories {
  const net: Record<string, NetHistory> = {}
  for (const n of s.net) {
    const prev = h.net[n.iface] ?? { rx: [], tx: [] }
    net[n.iface] = {
      rx: [...prev.rx, n.rxBps].slice(-HISTORY),
      tx: [...prev.tx, n.txBps].slice(-HISTORY),
    }
  }
  return {
    cpu: [...h.cpu, s.cpu.overallPct].slice(-HISTORY),
    mem: [...h.mem, memPct(s.mem)].slice(-HISTORY),
    cores: s.cpu.cores.map((c, i) => [...(h.cores[i] ?? []), c].slice(-HISTORY)),
    net,
  }
}

export function useTelemetry(): TelemetryValue {
  const v = useContext(TelemetryContext)
  if (!v) throw new Error("useTelemetry must be used within TelemetryProvider")
  return v
}
