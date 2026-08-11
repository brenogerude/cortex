import type { ProcInfo, SystemStatus } from "@/lib/types"
import type { Tone } from "@/components/atoms/status-dot"

// HEALTH_WINDOW is how many samples the System Health charts keep.
export const HEALTH_WINDOW = 60

// pushWindow appends a value on the right and, once the window is full, drops
// the oldest on the left, so a chart reads oldest -> newest at a fixed width.
export function pushWindow(buf: readonly number[], value: number, size = HEALTH_WINDOW): number[] {
  const next = buf.length >= size ? buf.slice(buf.length - size + 1) : buf.slice()
  next.push(value)
  return next
}

// The API's status names, shown with the words the page uses.
export const HEALTH_STATUS: Record<SystemStatus, { tone: Tone; label: string }> = {
  healthy: { tone: "ok", label: "Healthy" },
  warning: { tone: "warn", label: "Warning" },
  critical: { tone: "bad", label: "Unhealthy" },
}

export interface ProcFilter {
  query: string // matches a PID exactly or a name substring (case-insensitive)
  minCpu: number // percent of one core
  minMem: number // percent of RAM
  sort: "cpu" | "mem"
}

export const NO_FILTER: ProcFilter = { query: "", minCpu: 0, minMem: 0, sort: "cpu" }

// filterProcesses applies the table's filters, then sorts by the chosen
// column (descending), PID breaking ties so rows do not jump between frames.
export function filterProcesses(procs: readonly ProcInfo[], f: ProcFilter): ProcInfo[] {
  const q = f.query.trim().toLowerCase()
  const byPid = /^\d+$/.test(q)
  return procs
    .filter((p) => {
      if (q && !(byPid ? String(p.pid) === q || p.name.toLowerCase().includes(q) : p.name.toLowerCase().includes(q))) {
        return false
      }
      return p.cpuPct >= f.minCpu && p.memPct >= f.minMem
    })
    .sort((a, b) => {
      const d = f.sort === "cpu" ? b.cpuPct - a.cpuPct : b.memPct - a.memPct
      return d !== 0 ? d : a.pid - b.pid
    })
}
