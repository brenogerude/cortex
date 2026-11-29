import { isolationOf } from "@/lib/firewall"
import { nodeTitle } from "@/lib/node"
import type { FirewallData, GatewayData, NodeSummary } from "@/lib/types"

// The topology map: the internet, the cluster's nodes and the LAN devices
// behind each router, as positioned nodes and typed links. Pure, so the
// drawing only renders it.

export type TopoKind = "internet" | "master" | "agent" | "device"
export type TopoState = "ok" | "warn" | "bad" | "idle"
export type LinkKind = "grpc" | "wan" | "lan" | "vpn"
export type LinkState = "ok" | "warn" | "bad" | "blocked" | "idle"

export interface TopoNode {
  id: string
  kind: TopoKind
  label: string
  sub: string
  state: TopoState
  x: number
  y: number
  cpuPct?: number
  memPct?: number
}

export interface TopoLink {
  id: string
  from: string
  to: string
  kind: LinkKind
  state: LinkState
  label: string
  // bps drives the flow speed; 0 draws a still line.
  bps: number
}

// RouterView is what the map knows of one router node.
export interface RouterView {
  gw: GatewayData | null
  fw: FirewallData | null
}

export const WIDTH = 1000
export const HEIGHT = 620
const ROW_INTERNET = 70
const ROW_NODES = 270
const ROW_DEVICES = 500
// MAX_DEVICES caps the devices drawn under one router; the rest are counted.
export const MAX_DEVICES = 10

const nodeState = (s: string): TopoState => (s === "online" ? "ok" : s === "starting" ? "warn" : "bad")

// spread places n items evenly across [left, right].
function spread(n: number, left: number, right: number): number[] {
  if (n <= 0) return []
  if (n === 1) return [(left + right) / 2]
  const step = (right - left) / (n - 1)
  return Array.from({ length: n }, (_, i) => left + i * step)
}

// wanRate is the WAN interface's traffic on a node (both directions).
function wanRate(n: NodeSummary, gw: GatewayData | null): number {
  const wan = gw?.wanIface
  const r = (n.net ?? []).find((x) => x.iface === wan)
  return r ? r.rxBps + r.txBps : 0
}

// flowSeconds is how long one dash cycle takes: faster with more traffic,
// still (0) with none.
export function flowSeconds(bps: number): number {
  if (bps <= 0) return 0
  const s = 4 - Math.log10(bps) / 2 // 1 kB/s -> 2.5 s, 1 MB/s -> 1 s, 100 MB/s -> 0.4 s
  return Math.min(4, Math.max(0.3, s))
}

export function buildTopology(nodes: NodeSummary[], routers: Record<string, RouterView>): { nodes: TopoNode[]; links: TopoLink[]; hidden: number } {
  const out: TopoNode[] = [{ id: "internet", kind: "internet", label: "Internet", sub: "", state: "idle", x: WIDTH / 2, y: ROW_INTERNET }]
  const links: TopoLink[] = []
  const master = nodes.find((n) => n.self)
  const agents = nodes.filter((n) => !n.self)
  // The master in the middle, agents to both sides.
  const order = master ? [...agents.slice(0, Math.ceil(agents.length / 2)), master, ...agents.slice(Math.ceil(agents.length / 2))] : agents
  const xs = spread(order.length, 140, WIDTH - 140)
  order.forEach((n, i) => {
    const mem = n.memTotalBytes > 0 ? Math.round((n.memUsedBytes / n.memTotalBytes) * 100) : 0
    out.push({ id: "node:" + n.name, kind: n.self ? "master" : "agent", label: nodeTitle(n),
      sub: [n.self ? "master" : n.daemon ? "daemon" : n.simulated ? "simulated node" : "node", ...n.capabilities].join(" - "),
      state: nodeState(n.state), x: xs[i], y: ROW_NODES, cpuPct: n.state === "online" ? n.cpuPct : undefined, memPct: n.state === "online" ? mem : undefined })
    if (!n.self && master) {
      links.push({ id: "grpc:" + n.name, from: "node:" + master.name, to: "node:" + n.name, kind: "grpc",
        state: n.state === "online" ? "ok" : n.state === "starting" ? "warn" : "bad",
        label: n.state === "online" ? `${n.latencyMs} ms` : n.state, bps: 0 })
    }
  })
  let hidden = 0
  // Each router: its WAN to the internet, its LAN devices below it.
  const routerNodes = order.filter((n) => n.capabilities.includes("network"))
  const deviceSlots = routerNodes.map((n) => Math.min(routers[n.name]?.gw?.clients.length ?? 0, MAX_DEVICES))
  // Each router's devices fan out under it, inside its share of the width.
  const share = WIDTH / Math.max(1, routerNodes.length)
  routerNodes.forEach((n, ri) => {
    const rx = out.find((o) => o.id === "node:" + n.name)?.x ?? WIDTH / 2
    const half = Math.min(share / 2 - 30, 45 * (deviceSlots[ri] - 1))
    const lo = Math.max(60, rx - half)
    const hi = Math.min(WIDTH - 60, lo + 2 * half)
    const deviceXs = spread(deviceSlots[ri], lo, hi)
    let slot = 0
    const view = routers[n.name]
    const gw = view?.gw ?? null
    const wan = gw?.links.find((l) => l.name === gw.wanIface)
    const down = n.state !== "online" || !gw || !wan || wan.state !== "up"
    links.push({ id: "wan:" + n.name, from: "node:" + n.name, to: "internet", kind: "wan", state: down ? "bad" : "ok",
      label: gw?.wanIface ? `WAN ${gw.wanIface}` : "WAN", bps: down ? 0 : wanRate(n, gw) })
    const clients = gw?.clients ?? []
    hidden += Math.max(0, clients.length - MAX_DEVICES)
    const rules = view?.fw?.rules ?? []
    const policies = gw?.policies ?? []
    clients.slice(0, deviceSlots[ri]).forEach((c) => {
      const id = `dev:${n.name}:${c.ip}`
      const isolated = !!isolationOf(rules, c.ip)
      const vpn = !isolated && policies.some((p) => p.enabled && p.address === c.ip) && !!gw?.vpn.enabled
      out.push({ id, kind: "device", label: c.hostname || c.ip, sub: c.ip, state: isolated ? "bad" : c.reachable ? "ok" : "idle", x: deviceXs[slot++], y: ROW_DEVICES })
      links.push({ id: "lan:" + id, from: "node:" + n.name, to: id, kind: vpn ? "vpn" : "lan",
        state: isolated ? "blocked" : c.reachable ? "ok" : "idle", label: isolated ? "isolated" : vpn ? "via VPN" : "", bps: 0 })
    })
  })
  return { nodes: out, links, hidden }
}
