import type { NodeInfo, NodeSummary } from "@/lib/types"

// Which capability serves each control panel section. Sections not listed are
// core: every node serves them. "master" sections describe the cluster.
export const SECTION_CAPABILITY: Record<string, string> = {
  topology: "master",
  containers: "containers",
  firewall: "network",
  storage: "storage",
  "shared-folder": "storage",
  "file-services": "storage",
  backup: "storage",
  network: "network",
}

// DAEMON_UNIT is the systemd unit of the daemon serving each capability.
export const DAEMON_UNIT: Record<string, string> = {
  containers: "cortex-containersd",
  network: "cortex-networkd",
  storage: "cortex-storaged",
}

// Where a section's data comes from, for the navigation tag:
// - local: this process (a core or baseline section, or a daemon's own);
// - remote: a daemon serves it (on this host or another);
// - stopped: its daemons are known but none answers (the page falls back to
//   the host baseline, or says the daemon is stopped);
// - unlinked: no daemon serves it anywhere;
// - absent: this process does not serve it at all (a daemon's other domains).
export type SectionPlace = "local" | "remote" | "stopped" | "unlinked" | "absent"

// SECTION_BASELINE: the host basics a section shows without its daemon
// (every node manages its own disks and its own host network).
const SECTION_BASELINE: Record<string, string> = { disks: "disks", network: "net" }

// sectionPlace reads it from GET /api/node. Before the node is known (null)
// every section counts as local, so nothing flickers away on load.
export function sectionPlace(node: NodeInfo | null, section: string): SectionPlace {
  const cap = SECTION_CAPABILITY[section]
  const base = SECTION_BASELINE[section]
  const hasBase = !!node && !!base && (node.baseline ?? [base]).includes(base)
  if (node && section === "disks") return hasBase ? "local" : "absent"
  if (!node || !cap) return "local"
  if (cap === "master") return node.role === "master" ? "local" : "absent"
  const b = node.capabilities.find((c) => c.name === cap)
  if (b?.location === "local") return "local"
  if (b?.available) return "remote"
  if (b && (b.nodes?.length ?? 0) > 0) return "stopped"
  if (hasBase) return "local"
  return b ? "unlinked" : "absent"
}

// MODULES describes each module Cortex gates features behind: what it adds
// on top of the core every node serves (health, disks, mount points,
// services, scheduler, packages, its own WAN port).
export const MODULES: Record<string, { label: string; features: string[] }> = {
  network: {
    label: "Network module",
    features: ["LAN gateway and DHCP server", "VPN policy routing", "DNS redirection", "mDNS (.local) announcement", "Firewall rules and static routes"],
  },
  storage: {
    label: "Storage module",
    features: ["Btrfs pools and bays", "Scrubs", "Snapshots", "Shared folders", "File sharing (SMB)", "Backup and restore"],
  },
  containers: {
    label: "Containers module",
    features: ["Docker containers and their state", "Compose stacks", "Published ports, storage and networks", "Environment of each container"],
  },
}

// NavEntry is how a section reads in the navigation:
// - tag: "" (nothing to say), "missing" (no node exports its module),
//   "disabled" (its module is installed but stopped everywhere) or "basic"
//   (its module is absent or stopped, but the core part still works:
//   Network's own ports);
// - clickable: false for a gated section with no core part left;
// - hint: the tooltip that says why.
export type NavEntry = { tag: "" | "missing" | "disabled" | "basic"; clickable: boolean; hint: string }

// navEntry reads a section's entry from GET /api/node (sectionPlace).
export function navEntry(node: NodeInfo | null, section: string): NavEntry {
  const place = sectionPlace(node, section)
  const cap = SECTION_CAPABILITY[section] ?? ""
  const mod = MODULES[cap]
  const base = SECTION_BASELINE[section]
  const hasBase = !!node && !!base && (node.baseline ?? [base]).includes(base)
  const name = mod?.label ?? "its module"
  if (place === "unlinked") return { tag: "missing", clickable: false, hint: `Needs the ${name}: no node exports it` }
  if (place === "stopped") {
    if (hasBase) return { tag: "basic", clickable: true, hint: `${DAEMON_UNIT[cap] ?? name} is stopped: only this host's own ports` }
    return { tag: "disabled", clickable: false, hint: `${DAEMON_UNIT[cap] ?? name} is stopped on every node` }
  }
  if (place === "local" && mod && hasBase && node) {
    const b = node.capabilities.find((c) => c.name === cap)
    if (!b || (!b.available && b.location !== "local")) return { tag: "basic", clickable: true, hint: `No ${name}: only this host's own ports` }
  }
  return { tag: "", clickable: true, hint: "" }
}

// What a section is about on a host, for the content-level node selector:
// - baseline: the host's own disks;
// - core: the host's own pages (services, scheduler, packages);
// - net: the host's own network, with the router when its network daemon runs;
// - a capability: what that daemon serves (no fallback).
// Sections not listed (nodes, topology) are the master's own and show no
// selector. System Health streams its live data from the picked host (the
// master relays a daemon's stream over gRPC).
export const SECTION_SCOPE: Record<string, string> = {
  "system-health": "core",
  disks: "baseline",
  services: "core",
  scheduler: "core",
  updates: "core",
  kernel: "core",
  dependencies: "core",
  users: "core",
  containers: "containers",
  storage: "storage",
  "shared-folder": "storage",
  "file-services": "storage",
  backup: "storage",
  network: "net",
  firewall: "network",
}

// SCOPE_CAPABILITY: the daemon capability that fills a scope best.
const SCOPE_CAPABILITY: Record<string, string> = { net: "network", network: "network", storage: "storage", containers: "containers" }

// Host is one machine of the cluster with the Cortex processes on it: the
// master's own host carries the master and its daemons; another host its
// node (a standalone daemon, which also manages that host's baseline).
export type Host = {
  key: string
  hostname: string
  self: boolean
  simulated: boolean
  members: NodeSummary[]
}

// groupHosts groups the nodes by machine, the master's host first.
export function groupHosts(nodes: NodeSummary[]): Host[] {
  const out: Host[] = []
  for (const n of nodes) {
    const key = n.host || (n.self ? "local" : n.name)
    let h = out.find((x) => x.key === key)
    if (!h) {
      h = { key, hostname: "", self: false, simulated: false, members: [] }
      out.push(h)
    }
    h.members.push(n)
    h.self = h.self || n.self
    h.simulated = h.simulated || n.simulated
    if (!h.hostname || n.self) h.hostname = n.hostname || h.hostname
  }
  return out.sort((a, b) => Number(b.self) - Number(a.self))
}

// hostRole names what a host is for: the master's, a gateway (it routes), a
// storage node, or a plain node. The master is the host whose Cortex has
// the master's role (on a node's own UI, the other card).
export function hostRole(h: Host): string {
  if (h.members.some((m) => m.role === "master")) return "Master Node"
  const caps = h.members.flatMap((m) => m.capabilities)
  if (caps.includes("network")) return "Gateway Node"
  if (caps.includes("storage")) return "Storage Node"
  return "Node"
}

// hostTitle is how a host reads in the selector, e.g. "nas (Master Node)".
export function hostTitle(h: Host): string {
  const name = h.hostname || h.members[0]?.name || h.key
  return `${name} (${hostRole(h)})`
}

// primary is a host's own Cortex: the master on its host; on a joined node
// its core (no module of its own), else its first process.
function primary(h: Host): NodeSummary | null {
  return (
    h.members.find((m) => m.self) ??
    h.members.find((m) => !m.daemon && m.capabilities.length === 0) ??
    h.members.find((m) => !m.daemon) ??
    h.members[0] ??
    null
  )
}

// hostState is a host's pulse: its primary process (the master, else the
// node's core) decides.
export function hostState(h: Host): string {
  return primary(h)?.state ?? "offline"
}

// Resolved is what a section shows on a host:
// - target: the node a request names (X-Cortex-Node), null when none can;
// - degraded: the daemon for it is stopped and the host baseline fills in;
// - stopped: the daemon unit that is not answering ("" when it answers).
export type Resolved = { target: string | null; degraded: boolean; stopped: string }

// resolveSection picks a section's node on a host. A daemon serving the
// section's capability wins while it answers; else the host's baseline owner
// (the master on its host, the node elsewhere) fills in what the host does
// for itself, and the stopped daemon is named so the page can say so.
export function resolveSection(h: Host, section: string): Resolved {
  const scope = SECTION_SCOPE[section]
  const none: Resolved = { target: null, degraded: false, stopped: "" }
  if (!scope) return none
  const owner = primary(h)
  const ownerFor = (base: string) =>
    h.members.find((m) => m.self && m.baseline.includes(base)) ??
    h.members.find((m) => m.baseline.includes(base) && m.state === "online") ??
    null
  if (scope === "core") return { ...none, target: owner?.name ?? h.members[0]?.name ?? null }
  if (scope === "baseline") return { ...none, target: ownerFor("disks")?.name ?? null }
  const cap = SCOPE_CAPABILITY[scope]
  const servers = h.members.filter((m) => m.capabilities.includes(cap))
  const live = servers.find((m) => m.state === "online")
  if (live) return { ...none, target: live.name }
  const stopped = servers.length > 0 ? servers[0].daemon || DAEMON_UNIT[cap] || servers[0].name : ""
  if (scope === "net") {
    const base = ownerFor("net")
    if (base) return { target: base.name, degraded: servers.length > 0, stopped }
  }
  return { target: null, degraded: false, stopped }
}

// sectionHosts lists the hosts a section can show, the master's first: every
// host for its own pages, the hosts with disks for Disks, and for a domain
// the hosts with its daemon (running or stopped) or, for Network, any host.
export function sectionHosts(nodes: NodeSummary[], section: string): Host[] {
  const scope = SECTION_SCOPE[section]
  if (!scope) return []
  return groupHosts(nodes).filter((h) => {
    if (scope === "core") return true
    if (scope === "baseline") return h.members.some((m) => m.baseline.includes("disks"))
    const cap = SCOPE_CAPABILITY[scope]
    if (h.members.some((m) => m.capabilities.includes(cap))) return true
    return scope === "net" && h.members.some((m) => m.baseline.includes("net"))
  })
}

// pickHost is the host a section shows: the stored pick while it can still
// fill the section; else a host whose daemon for the section answers (the
// master's first), else the master's host, else the first. null when none.
export function pickHost(candidates: Host[], stored: string | null, section = ""): string | null {
  if (candidates.length === 0) return null
  if (stored && candidates.some((h) => h.key === stored)) return stored
  const cap = SCOPE_CAPABILITY[SECTION_SCOPE[section] ?? ""]
  if (cap) {
    const serving = candidates.filter((h) => h.members.some((m) => m.capabilities.includes(cap) && m.state === "online"))
    const pick = serving.find((h) => h.self) ?? serving[0]
    if (pick) return pick.key
  }
  return (candidates.find((h) => h.self) ?? candidates[0]).key
}

// instanceParam is how a host is named in the URL (?instance=): the name
// its dashboard card shows, so a link can be built from either.
export function instanceParam(h: Host): string {
  return h.hostname || h.members[0]?.name || h.key
}

// Routed is the host a section shows and the ?instance= value its URL must
// carry (null: none, this instance's host).
export type Routed = { key: string | null; param: string | null }

// routeHost reads a section's host from the URL. No parameter shows this
// instance's host; a parameter naming a host (by its URL name or key) shows
// that one. When neither fills the section (this host does not serve it,
// or the name is unknown) the section's default host is shown and named in
// the URL, so a link to a node's page always says which node it is.
export function routeHost(hosts: Host[], param: string | null, section: string): Routed {
  if (hosts.length === 0) return { key: null, param }
  const named = param ? hosts.find((h) => instanceParam(h) === param || h.key === param) : undefined
  const chosen =
    named ??
    (param === null ? hosts.find((h) => h.self) : undefined) ??
    hosts.find((h) => h.key === pickHost(hosts, null, section))!
  return { key: chosen.key, param: chosen.self ? null : instanceParam(chosen) }
}

// nodeTitle is how one process reads (topology, lists): the master by its
// host name, a daemon by its unit, a node by the name it was linked under.
export function nodeTitle(n: NodeSummary): string {
  if (n.self) return n.hostname || "master"
  return n.daemon || n.name
}

// Instance is one machine a dashboard card reads from: the name it is tagged
// with, whether it answers, and the node a request names (null: the instance
// serving this page).
export type Instance = { key: string; name: string; online: boolean; node: string | null }

function instanceOf(h: Host): Instance {
  return {
    key: h.key,
    name: h.hostname || h.members[0]?.name || h.key,
    online: hostState(h) === "online",
    node: h.self ? null : resolveSection(h, "system-health").target,
  }
}

// instances lists every machine of the cluster, the master's first. Without
// /api/nodes (a node's own UI) it is this instance alone, named selfName.
export function instances(nodes: NodeSummary[], selfName: string): Instance[] {
  const hosts = groupHosts(nodes)
  if (hosts.length === 0) return [{ key: "local", name: selfName, online: true, node: null }]
  return hosts.map(instanceOf)
}

// storageInstance is the machine the storage cards come from: the host whose
// storage daemon serves them, this instance on a node's own UI, null when no
// machine of the cluster has storage.
export function storageInstance(nodes: NodeSummary[], selfName: string): Instance | null {
  if (nodes.length === 0) return { key: "local", name: selfName, online: true, node: null }
  const hosts = sectionHosts(nodes, "storage")
  const key = pickHost(hosts, null, "storage")
  const h = hosts.find((x) => x.key === key)
  return h ? instanceOf(h) : null
}
