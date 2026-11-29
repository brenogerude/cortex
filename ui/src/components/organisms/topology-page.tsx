import { useEffect, useMemo, useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { useNodes } from "@/hooks/use-nodes"
import { useReducedMotion } from "@/hooks/use-reduced-motion"
import { getFirewallOf, getGatewayOf } from "@/lib/api"
import { formatBps } from "@/lib/format"
import { buildTopology, flowSeconds, HEIGHT, type LinkState, type RouterView, type TopoLink, type TopoNode, type TopoState, WIDTH } from "@/lib/topology"

const POLL_MS = 5000

const NODE_STROKE: Record<TopoState, string> = {
  ok: "stroke-success",
  warn: "stroke-warning",
  bad: "stroke-danger",
  idle: "stroke-muted-foreground/50",
}
const LINK_STROKE: Record<LinkState, string> = {
  ok: "stroke-success/70",
  warn: "stroke-warning/80",
  bad: "stroke-danger/80",
  blocked: "stroke-danger",
  idle: "stroke-muted-foreground/30",
}


// pathOf draws a link: nodes on one row bow below it, the rest go straight.
function pathOf(a: TopoNode, b: TopoNode): string {
  if (Math.abs(a.y - b.y) < 1) {
    const mx = (a.x + b.x) / 2
    const bow = 40 + Math.abs(a.x - b.x) / 8
    return `M ${a.x} ${a.y + 26} Q ${mx} ${a.y + 26 + bow} ${b.x} ${b.y + 26}`
  }
  return `M ${a.x} ${a.y} L ${b.x} ${b.y}`
}

function Link({ l, a, b, reduced }: { l: TopoLink; a: TopoNode; b: TopoNode; reduced: boolean }) {
  const d = pathOf(a, b)
  const secs = flowSeconds(l.bps)
  const stroke = l.kind === "vpn" && l.state === "ok" ? "stroke-violet-500/80" : LINK_STROKE[l.state]
  const dashed = l.state === "blocked" || l.state === "bad"
  const flowing = !reduced && secs > 0
  const mx = (a.x + b.x) / 2
  const my = Math.abs(a.y - b.y) < 1 ? a.y + 26 + (40 + Math.abs(a.x - b.x) / 8) / 2 + 8 : (a.y + b.y) / 2
  return (
    <g data-testid={`link-${l.id}`} data-state={l.state} data-kind={l.kind}>
      <path d={d} fill="none" strokeWidth={l.kind === "lan" || l.kind === "vpn" ? 1.5 : 2.5} className={stroke}
        strokeDasharray={dashed ? "6 5" : flowing ? "7 7" : undefined}
        style={flowing ? { animation: `cx-flow ${secs}s linear infinite` } : undefined} />
      {/* The gRPC heartbeat: a pulse travels master -> agent every poll. */}
      {l.kind === "grpc" && l.state === "ok" && !reduced && (
        <circle r={3.5} className="fill-success">
          <animateMotion dur="2.5s" repeatCount="indefinite" path={d} />
        </circle>
      )}
      {l.state === "blocked" && (
        <g transform={`translate(${mx} ${my})`} className="stroke-danger" strokeWidth={2}>
          <line x1={-5} y1={-5} x2={5} y2={5} />
          <line x1={-5} y1={5} x2={5} y2={-5} />
        </g>
      )}
      {(l.label || l.bps > 0) && (
        <text x={mx} y={my - 6} textAnchor="middle" className="fill-muted-foreground text-2xs">
          {[l.label, l.bps > 0 ? formatBps(l.bps) : ""].filter(Boolean).join("  ")}
        </text>
      )}
    </g>
  )
}

function Node({ n, reduced }: { n: TopoNode; reduced: boolean }) {
  const r = n.kind === "device" ? 13 : n.kind === "internet" ? 30 : 26
  return (
    <g data-testid={`node-${n.id}`} data-state={n.state} transform={`translate(${n.x} ${n.y})`}>
      {n.state === "ok" && n.kind !== "device" && !reduced && (
        <circle r={r} fill="none" strokeWidth={2} className={`${NODE_STROKE.ok} cx-ring`} />
      )}
      <circle r={r} strokeWidth={n.kind === "device" ? 1.5 : 2.5} className={`fill-background ${NODE_STROKE[n.state]}`} />
      <text y={n.kind === "device" ? 4 : 5} textAnchor="middle" className="fill-foreground text-2xs font-medium">
        {n.kind === "internet" ? "WAN" : n.kind === "master" ? "M" : n.kind === "agent" ? "A" : ""}
      </text>
      <text y={r + 16} textAnchor="middle" className="fill-foreground text-xs font-medium">{n.label}</text>
      {n.sub && <text y={r + 30} textAnchor="middle" className="fill-muted-foreground text-2xs">{n.sub}</text>}
      {n.cpuPct !== undefined && (
        <g transform={`translate(-30 ${r + 38})`}>
          <rect width={60} height={4} rx={2} className="fill-muted" />
          <rect width={(60 * Math.min(100, n.cpuPct)) / 100} height={4} rx={2} className="fill-brand" />
          <rect y={7} width={60} height={4} rx={2} className="fill-muted" />
          <rect y={7} width={(60 * Math.min(100, n.memPct ?? 0)) / 100} height={4} rx={2} className="fill-violet-500" />
        </g>
      )}
    </g>
  )
}

// TopologyPage maps the cluster live: the internet, every node with its
// pulse (state ring, gRPC heartbeat, latency, CPU and RAM), each router's
// WAN with its traffic flowing, and the LAN devices behind it (violet via
// the VPN, red and crossed when isolated).
export function TopologyPage() {
  const { nodes } = useNodes()
  const reduced = useReducedMotion()
  const [routers, setRouters] = useState<Record<string, RouterView>>({})
  const routerNames = nodes.filter((n) => n.capabilities.includes("network") && n.state === "online").map((n) => n.name).join(",")

  useEffect(() => {
    if (!routerNames) return
    let alive = true
    const load = async () => {
      const out: Record<string, RouterView> = {}
      await Promise.all(routerNames.split(",").map(async (name) => {
        const [gw, fw] = await Promise.all([getGatewayOf(name).catch(() => null), getFirewallOf(name).catch(() => null)])
        out[name] = { gw, fw }
      }))
      if (alive) setRouters(out)
    }
    void load()
    const t = setInterval(() => void load(), POLL_MS)
    return () => {
      alive = false
      clearInterval(t)
    }
  }, [routerNames])

  const topo = useMemo(() => buildTopology(nodes, routers), [nodes, routers])
  const byId = new Map(topo.nodes.map((n) => [n.id, n]))
  const offline = nodes.filter((n) => n.state !== "online").length
  const blocked = Object.values(routers).reduce((a, r) => a + (r.fw?.dropped ?? 0), 0)

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 num text-sm text-muted-foreground" data-testid="topology-summary">
        <span>{nodes.length} nodes</span>
        <span className={offline ? "text-danger" : undefined}>{offline} offline</span>
        <span className={blocked ? "text-danger" : undefined}>{blocked} packets blocked</span>
        {topo.hidden > 0 && <span>{topo.hidden} more devices not drawn</span>}
      </div>
      <Panel className="overflow-x-auto p-2">
        <svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} className="h-auto w-full min-w-[640px]" role="img" aria-label="Cluster topology" data-testid="topology">
          <style>{`
            @keyframes cx-flow { to { stroke-dashoffset: -28; } }
            @keyframes cx-ring { 0% { transform: scale(1); opacity: .55; } 100% { transform: scale(1.6); opacity: 0; } }
            .cx-ring { transform-box: fill-box; transform-origin: center; animation: cx-ring 2.4s ease-out infinite; }
            @media (prefers-reduced-motion: reduce) { .cx-ring { animation: none; } path { animation: none !important; } }
          `}</style>
          {topo.links.map((l) => {
            const a = byId.get(l.from)
            const b = byId.get(l.to)
            return a && b ? <Link key={l.id} l={l} a={a} b={b} reduced={reduced} /> : null
          })}
          {topo.nodes.map((n) => <Node key={n.id} n={n} reduced={reduced} />)}
        </svg>
      </Panel>
      <div className="flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted-foreground" aria-label="Legend">
        <span><span className="mr-1.5 inline-block h-0.5 w-5 bg-success align-middle" />Online, traffic flowing</span>
        <span><span className="mr-1.5 inline-block h-0.5 w-5 bg-violet-500 align-middle" />Via the VPN</span>
        <span><span className="mr-1.5 inline-block h-0.5 w-5 bg-danger align-middle" />Offline, down or isolated</span>
        <span>Dot on a link: the master's gRPC heartbeat; bars: CPU and RAM</span>
      </div>
    </div>
  )
}
