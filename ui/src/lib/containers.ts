// containers.ts - pure helpers for the Containers page: how a container's and
// a stack's state read, and which rows a search and a filter keep.
import type { Tone } from "@/components/atoms/status-dot"
import type { Container, ContainerPort, ContainersData, ContainerStack } from "./types"

// containerState is the state pill: tone and words.
export function containerState(c: Container): { tone: Tone; label: string } {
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
  if (s.attention > 0) return { tone: "bad", label: "Needs a look" }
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
  return `${s.running} of ${s.containers.length} container${s.containers.length === 1 ? "" : "s"} running`
}
