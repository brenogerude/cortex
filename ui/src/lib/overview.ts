import type { Health } from "./cluster-health"
import type { Instance } from "./node"
import type { Filesystem, NodeSummary, ResourceSnapshot } from "./types"

// headline is the dashboard's one sentence about the cluster, the most
// urgent thing first: a service not answering, then a volume with device
// errors (failing names them), then what the load word means. ready is
// false until the first telemetry snapshot arrives.
export function headline(health: Health, ready: boolean, failing: string[] = []): string {
  if (!ready) return "Reading the cluster"
  const down = health.down
  if (down.length === 1) return `${down[0]} is not answering`
  if (down.length === 2) return `${down[0]} and ${down[1]} are not answering`
  if (down.length > 2) return `${down.length} services are not answering`
  if (failing.length === 1) return `${failing[0]} has device errors`
  if (failing.length > 1) return `${failing.length} volumes have device errors`
  if (health.tone === "bad") return "This machine is under heavy load"
  if (health.tone === "warn") return "This machine is running hot"
  return "Everything is running"
}

// usedPct is how full a volume is, as an integer 0-100.
export function usedPct(fs: Pick<Filesystem, "usedBytes" | "totalBytes">): number {
  if (fs.totalBytes <= 0) return 0
  return Math.min(100, Math.round((fs.usedBytes / fs.totalBytes) * 100))
}

// fillTone colors a capacity bar: calm until three quarters full, then a
// warning, then danger past nine tenths.
export function fillTone(pct: number): "ok" | "warn" | "bad" {
  return pct >= 90 ? "bad" : pct >= 75 ? "warn" : "ok"
}

// volumeErrors counts the device errors that mark a volume unhealthy.
export function volumeErrors(fs: Pick<Filesystem, "devErrors">): number {
  const e = fs.devErrors
  return e.read + e.write + e.flush + e.corruption + e.generation
}

// storageTotals sums every volume: bytes used and total, and the names of
// the volumes that report device errors.
export function storageTotals(fss: Filesystem[]): { used: number; total: number; failing: string[] } {
  return fss.reduce<{ used: number; total: number; failing: string[] }>(
    (t, f) => ({ used: t.used + f.usedBytes, total: t.total + f.totalBytes, failing: volumeErrors(f) > 0 ? [...t.failing, f.label || f.mount] : t.failing }),
    { used: 0, total: 0, failing: [] },
  )
}

// MachineReading is what a dashboard machine card shows. load1 is absent
// for a joined machine (the cluster poll does not carry it), and tempC when
// the machine reports none (no sensor, or a Cortex too old to send it).
export type MachineReading = {
  cpuPct: number
  memPct: number
  memUsed: number
  memTotal: number
  cores: number
  uptimeSec: number
  load1?: number
  tempC?: number
}

// machineReading reads a machine from data the page already holds, so the
// dashboard opens no stream per machine: this instance from the telemetry
// snapshot (/api/events), any other from its row of the cluster poll
// (/api/nodes). null while there is nothing to show.
export function machineReading(inst: Instance, nodes: NodeSummary[], snapshot: ResourceSnapshot | null): MachineReading | null {
  if (!inst.online) return null
  if (inst.node === null) {
    if (!snapshot) return null
    const m = snapshot.mem
    return {
      cpuPct: Math.round(snapshot.cpu.overallPct),
      memPct: usedPct({ usedBytes: m.usedBytes, totalBytes: m.totalBytes }),
      memUsed: m.usedBytes,
      memTotal: m.totalBytes,
      cores: snapshot.cpu.cores.length,
      uptimeSec: snapshot.uptimeSec,
      load1: snapshot.load1,
      tempC: snapshot.cpuTempC,
    }
  }
  const members = nodes.filter((n) => (n.host || (n.self ? "local" : n.name)) === inst.key && n.memTotalBytes > 0)
  const n = members.find((x) => !x.daemon) ?? members[0]
  if (!n) return null
  return {
    cpuPct: Math.round(n.cpuPct),
    memPct: usedPct({ usedBytes: n.memUsedBytes, totalBytes: n.memTotalBytes }),
    memUsed: n.memUsedBytes,
    memTotal: n.memTotalBytes,
    cores: n.specs?.cores ?? 0,
    uptimeSec: n.hostUptimeSec || n.uptimeSec,
    ...(n.cpuTempC ? { tempC: n.cpuTempC } : {}),
  }
}
