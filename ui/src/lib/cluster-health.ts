import type { NodeSummary, SystemStatus } from "./types"

export type Health = { label: "Healthy" | "Degraded" | "Unhealthy"; tone: "ok" | "warn" | "bad"; down: string[] }

// clusterHealth is the overview's one word: this machine's load (the
// resource status from the thresholds in System Health) together with the
// cluster's services. One service or node down is Degraded, two or more is
// Unhealthy; a removed service is not in the list, so it never counts.
export function clusterHealth(resources: SystemStatus | undefined, nodes: NodeSummary[]): Health {
  const down = nodes.filter((n) => !n.self && !n.simulated && n.state !== "online").map((n) => n.name)
  if (resources === "critical" || down.length >= 2) return { label: "Unhealthy", tone: "bad", down }
  if (resources === "warning" || down.length === 1) return { label: "Degraded", tone: "warn", down }
  return { label: "Healthy", tone: "ok", down }
}
