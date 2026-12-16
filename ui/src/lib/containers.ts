// containers.ts - pure helpers for the Containers page: how a container's and
// a stack's state read, and which rows a search and a filter keep.
import type { Tone } from "@/components/atoms/status-dot"
import type { Container, ContainerLogLine, ContainerPort, ContainersData, ContainerStack, ContainerUsage, ContainerUse } from "./types"

// containerState is the state pill: tone and words.
export function containerState(c: Container): { tone: Tone; label: string } {
  if (c.movedTo && c.state !== "running") return { tone: "idle", label: "Moving" }
  switch (c.state) {
    case "running":
      if (c.health === "unhealthy") return { tone: "bad", label: "Unhealthy" }
      if (c.health === "starting") return { tone: "warn", label: "Starting" }
      return { tone: "ok", label: "Running" }
    case "restarting":
      return { tone: "bad", label: "Restarting" }
    case "paused":
      return { tone: "warn", label: "Paused" }
    case "created":
      return c.attention ? { tone: "bad", label: "Failed" } : { tone: "idle", label: "Not started" }
    case "dead":
      return { tone: "bad", label: "Dead" }
    default:
      return c.attention ? { tone: "bad", label: "Failed" } : { tone: "idle", label: "Stopped" }
  }
}

// StackView is a stack with its containers.
export interface StackView extends ContainerStack {
  containers: Container[]
  running: number
  attention: number
}

export function stackViews(d: ContainersData): StackView[] {
  return d.stacks.map((s) => {
    const containers = d.containers.filter((c) => c.stack === s.name)
    return {
      ...s,
      containers,
      running: containers.filter((c) => c.state === "running").length,
      attention: containers.filter((c) => c.attention).length,
    }
  })
}

// stackState is a stack's pill: the worst of its containers. A stopped one
// that ended well (a setup job) does not count against it.
export function stackState(s: StackView): { tone: Tone; label: string } {
  if (s.job?.state === "running") return { tone: "warn", label: s.job.action === "remove" ? "Removing" : s.job.action === "update" ? "Updating" : "Deploying" }
  if (s.attention > 0 || s.job?.state === "failed") return { tone: "bad", label: "Needs a look" }
  if (s.containers.length === 0) return { tone: "idle", label: "Not deployed" }
  if (s.running === 0 && s.containers.every((c) => c.movedTo)) return { tone: "idle", label: "Moving" }
  if (s.running === 0) return { tone: "idle", label: "Stopped" }
  return { tone: "ok", label: "Running" }
}

export type ContainerFilter = "all" | "running" | "stopped" | "attention"

export const CONTAINER_FILTERS: { key: ContainerFilter; label: string }[] = [
  { key: "all", label: "All" },
  { key: "running", label: "Running" },
  { key: "stopped", label: "Stopped" },
  { key: "attention", label: "Needs a look" },
]

// filterContainers matches a search on name, image, stack and published
// port, so "8085" finds who holds it.
export function filterContainers(list: Container[], query: string, filter: ContainerFilter): Container[] {
  const q = query.trim().toLowerCase()
  return list.filter((c) => {
    if (filter === "running" && c.state !== "running") return false
    if (filter === "stopped" && c.state === "running") return false
    if (filter === "attention" && !c.attention) return false
    if (!q) return true
    return [c.name, c.image, c.stack ?? "", ...c.ports.map((p) => String(p.host))].some((v) => v.toLowerCase().includes(q))
  })
}

// portLabel is a published port in Compose's own order, server:container;
// the protocol only when it is not TCP, the address only when it is not
// every one.
export function portLabel(p: ContainerPort): string {
  const addr = p.address ? `${p.address.includes(":") ? `[${p.address}]` : p.address}:` : ""
  return `${addr}${p.host}:${p.container}${p.proto === "tcp" ? "" : `/${p.proto}`}`
}

// networkLine says what network a container uses when it has none of its own.
export function networkLine(c: Container): string {
  if (c.hostNetwork) return "The server's own network, no port mapping"
  return c.networkOf ? `Shares the network of ${c.networkOf}` : ""
}

// stackLine counts a stack's containers.
export function stackLine(s: StackView): string {
  if (s.containers.length === 0) return "Only its files are here"
  return `${s.running} of ${s.containers.length} container${s.containers.length === 1 ? "" : "s"} running`
}

// USAGE_KEPT is how many readings the charts hold: two minutes of them.
export const USAGE_KEPT = 60

export interface UsageSeries {
  cpu: number[]
  memory: number[]
  /** The newest reading, summed; null when none of them was read. */
  now: ContainerUse | null
}

// usageSeries sums what the containers ids use, reading by reading. A
// reading from before any of them ran is left out.
export function usageSeries(usage: ContainerUsage[], ids: string[]): UsageSeries {
  const out: UsageSeries = { cpu: [], memory: [], now: null }
  for (const [i, u] of usage.entries()) {
    const parts = ids.flatMap((id) => u.use[id] ?? [])
    if (parts.length === 0) continue
    const sum = parts.reduce((a, b) => ({
      cpu: a.cpu + b.cpu, memory: a.memory + b.memory, memoryLimit: Math.max(a.memoryLimit, b.memoryLimit),
      rx: a.rx + b.rx, tx: a.tx + b.tx, read: a.read + b.read, write: a.write + b.write, pids: a.pids + b.pids,
    }))
    out.cpu.push(sum.cpu)
    out.memory.push(sum.memory)
    if (i === usage.length - 1) out.now = sum
  }
  return out
}

// cpuText is a share of one core: "0.4%", "120%".
export function cpuText(v: number): string {
  return `${v < 10 ? v.toFixed(1) : Math.round(v)}%`
}

// LOG_KEPT is how many log lines the page holds; older ones fall off.
export const LOG_KEPT = 5000

// plainText takes terminal colors and other escape codes out of a log line.
export function plainText(s: string): string {
  // oxlint-disable-next-line no-control-regex
  return s.replace(/\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\)|[@-_])/g, "")
}

// filterLogs keeps the lines that hold every word of query.
export function filterLogs<T extends ContainerLogLine>(lines: T[], query: string): T[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return lines
  return lines.filter((l) => words.every((w) => l.text.toLowerCase().includes(w)))
}

// confirmText words what an action costs, before it runs.
export function confirmText(verb: string, name: string, sharing: string[]): { title: string; body: string } {
  const others = sharing.length > 0 ? ` ${sharing.join(", ")} ${sharing.length === 1 ? "uses" : "use"} its network and ` : ""
  switch (verb) {
    case "stop":
      return { title: `Stop ${name}?`, body: `It stops now. It stays stopped unless its restart policy is always.${others && `${others}will be cut off.`}` }
    case "restart":
      return { title: `Restart ${name}?`, body: `It stops and starts again. Whoever is connected to it is dropped.${others && `${others}will restart after it.`}` }
    case "kill":
      return { title: `Kill ${name}?`, body: `It ends at once, with no time to save what it is writing.${others && `${others}will be cut off.`}` }
    default:
      return { title: `Remove ${name}?`, body: "The container and what it wrote outside its volumes and folders are deleted. Volumes, folders and the image stay." }
  }
}
