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

export type ProcSort = "cpu" | "mem" | "pid" | "name"

export interface ProcFilter {
  query: string // matches a PID exactly or a name substring (case-insensitive)
  minCpu: number // percent of one core
  minMem: number // percent of RAM
  sort: ProcSort
}

export const NO_FILTER: ProcFilter = { query: "", minCpu: 0, minMem: 0, sort: "cpu" }

// filterProcesses applies the table's filters, then sorts by the chosen
// column: CPU and memory descending, name A to Z, PID ascending; PID breaks
// ties so rows do not jump between frames.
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
      const d =
        f.sort === "cpu" ? b.cpuPct - a.cpuPct
        : f.sort === "mem" ? b.memPct - a.memPct
        : f.sort === "name" ? a.name.localeCompare(b.name)
        : 0
      return d !== 0 ? d : a.pid - b.pid
    })
}

// activeFilters counts the filters that narrow the table (the sort does
// not), for the badge on the Filters button.
export function activeFilters(f: ProcFilter): number {
  return (f.query.trim() ? 1 : 0) + (f.minCpu > 0 ? 1 : 0) + (f.minMem > 0 ? 1 : 0)
}

// PAGE_SIZE is how many processes one page of the table shows.
export const PAGE_SIZE = 15

// paginate cuts one page out of the rows. The page is clamped, so a page
// emptied by a filter or by processes exiting shows the last one instead.
export function paginate<T>(rows: readonly T[], page: number, size = PAGE_SIZE): { rows: T[]; page: number; pages: number; from: number; to: number } {
  const pages = Math.max(1, Math.ceil(rows.length / size))
  const at = Math.min(Math.max(0, page), pages - 1)
  const from = at * size
  const slice = rows.slice(from, from + size)
  return { rows: slice, page: at, pages, from: slice.length ? from + 1 : 0, to: from + slice.length }
}
