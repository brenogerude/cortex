import type { Tone } from "@/components/atoms/status-dot"
import type { AgentInfo, AgentLinkRequest, JoinRequest } from "@/lib/types"

// Status of an agent as a dot: green pulse online, red pulse offline (it was
// linked and stopped answering), amber while it starts.
export function agentTone(a: Pick<AgentInfo, "state">): { tone: Tone; pulse: boolean; label: string } {
  switch (a.state) {
    case "online":
      return { tone: "ok", pulse: true, label: "Online" }
    case "offline":
      return { tone: "bad", pulse: true, label: "Offline" }
    default:
      return { tone: "warn", pulse: false, label: "Starting" }
  }
}

// linkError checks a simulated-node request before it is sent (the server
// checks again). Another machine is never linked this way: it joins.
export function linkError(r: AgentLinkRequest): string {
  if (r.host !== "local") return "Another machine joins by itself: create its join command."
  if (!/^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(r.name)) return "Name: 1-32 lowercase letters, digits or dashes."
  if (r.port < 1024 || r.port > 65535) return "Port: 1024-65535."
  if (r.capabilities.length === 0) return "Pick at least one capability."
  if (r.host === "local" && !r.simulated)
    return "On this machine a node must be simulated: this host's daemons are installed units (Services > Cortex)."
  if (r.simulated && r.capabilities.some((c) => c !== "network"))
    return "Only network can run simulated; storage always manages real disks."
  return ""
}

// JOIN_MODULES are the modules a joining node may detect, in port order
// after its core: core on Port, network on Port+1, storage on Port+2,
// containers on Port+3.
const JOIN_MODULES = ["network", "storage", "containers"] as const

// joinError checks a join request before it is sent (the server checks
// again). The node's modules are detected when it joins, so the name must
// leave room for every module daemon's name (<name>-<module>, 32
// characters) and the port for all of them.
export function joinError(r: JoinRequest): string {
  if (!/^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(r.name)) return "Name: lowercase letters, digits or dashes."
  if (JOIN_MODULES.some((c) => `${r.name}-${c}`.length > 32)) return "Name: too long for its module names (<name>-<module>, 32 characters)."
  if (r.port < 1024 || r.port + JOIN_MODULES.length > 65535) return `Port: 1024-${65535 - JOIN_MODULES.length}.`
  return ""
}

// joinPorts names the ports the master may dial on the joined machine: its
// core, then one per module it detects.
export function joinPorts(r: JoinRequest): string {
  return `${r.port}-${r.port + JOIN_MODULES.length}`
}

// joinedModules lists the modules a joined node exports, from the agents it
// was recorded as (its core is the node name, a module <node>-<module>).
export function joinedModules(nodeName: string, agents: { name: string; capabilities: string[] }[]): string[] {
  return agents
    .filter((a) => a.name === nodeName || a.name.startsWith(nodeName + "-"))
    .flatMap((a) => a.capabilities)
    .sort()
}
