import { type CSSProperties, type ReactNode, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { SectionHead } from "@/components/molecules/section-head"
import { useNodes } from "@/hooks/use-nodes"
import { usePanZoom } from "@/hooks/use-pan-zoom"
import { useReducedMotion } from "@/hooks/use-reduced-motion"
import { getFirewallOf, getGatewayOf, getNodeState } from "@/lib/api"
import { NetworkIcon } from "@/lib/icons"
import { formatBytes, formatUptime } from "@/lib/format"
import { groupHosts, resolveSection } from "@/lib/node"
import { buildTopology, type Counters, type Daemon, type Device, type HostView, type Lan, type Machine, type Peripheral, type TopoModel, type Tunnel } from "@/lib/topology"
import { type Box, cells, columns, ids, type Label, type Line, type LineKind, pathOf, type Pt, rate, route, speed } from "@/lib/topology-layout"
import type { DisksData, FilesystemsData } from "@/lib/types"

const POLL_MS = 5000

const COLOR: Record<LineKind, string> = {
  ok: "var(--success)", vpn: "var(--color-violet-600)", rpc: "var(--brand)", sock: "var(--brand)", usb: "var(--muted-foreground)",
  manage: "var(--foreground)", idle: "var(--muted-foreground)", blocked: "var(--danger)", down: "var(--danger)",
}
const STYLE: Record<LineKind, { w: number; o: number; dash?: string; cap?: "round" }> = {
  ok: { w: 2, o: 0.55 }, vpn: { w: 2, o: 0.55 }, rpc: { w: 2, o: 0.55 }, sock: { w: 1.6, o: 0.7, dash: "5 4" },
  usb: { w: 4, o: 0.45, cap: "round" }, manage: { w: 1.3, o: 0.5, dash: "1.5 4", cap: "round" }, idle: { w: 1.2, o: 0.3 },
  blocked: { w: 1.4, o: 0.7, dash: "4 4" }, down: { w: 1.6, o: 0.7, dash: "6 5" },
}
const LEGEND: [LineKind, string, CSSProperties][] = [
  ["ok", "Traffic out by the WAN", {}],
  ["vpn", "Traffic out by a VPN", {}],
  ["rpc", "RPC between machines (mTLS)", {}],
  ["sock", "RPC to a daemon (unix socket)", { borderTopStyle: "dashed" }],
  ["usb", "USB cable", { borderTopWidth: 4 }],
  ["manage", "Daemon manages", { borderTopStyle: "dotted", borderTopWidth: 2 }],
  ["idle", "No traffic", { opacity: 0.4 }],
  ["blocked", "Isolated by the firewall", { borderTopStyle: "dashed" }],
  ["down", "Offline or down", { borderTopStyle: "dashed" }],
]

// ---------------------------------------------------------------------------
// Icons.
// ---------------------------------------------------------------------------
const svg = (children: ReactNode, w = 1.8) => (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={w} strokeLinecap="round" aria-hidden>{children}</svg>
)
const ICON = {
  desktop: svg(<><rect x="3" y="4" width="18" height="12" rx="2" /><path d="M8 20h8M12 16v4" /></>),
  laptop: svg(<><rect x="5" y="5" width="14" height="10" rx="1.5" /><path d="M3 19h18" /></>),
  server: svg(<><rect x="4" y="4" width="16" height="7" rx="1.5" /><rect x="4" y="13" width="16" height="7" rx="1.5" /><path d="M8 7.5h.01M8 16.5h.01" /></>),
  board: svg(<><rect x="4" y="4" width="16" height="16" rx="2" /><rect x="9" y="9" width="6" height="6" rx="1" /></>),
  cpu: svg(<><rect x="5" y="5" width="14" height="14" rx="2" /><path d="M9 1v4M15 1v4M9 19v4M15 19v4M1 9h4M1 15h4M19 9h4M19 15h4" /></>),
  eth: svg(<><rect x="3" y="6" width="18" height="12" rx="2" /><path d="M8 18v-4h8v4M10 14v-2M14 14v-2" /></>),
  usb: svg(<><path d="M12 3v14M8 7l4-4 4 4M7 13v2a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2v-3" /><circle cx="12" cy="20" r="1.8" /></>),
  nic: svg(<><rect x="3" y="7" width="13" height="10" rx="2" /><path d="M16 10h5v4h-5M7 17v-3h5v3" /></>),
  disks: svg(<><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M3 9h18M3 14h18M7 6.5h.01M7 11.5h.01M7 16.5h.01" /></>),
  lock: svg(<><rect x="4" y="10" width="16" height="10" rx="2.5" /><path d="M8 10V7a4 4 0 0 1 8 0v3" /></>),
  sock: svg(<><circle cx="12" cy="12" r="8" /><circle cx="12" cy="12" r="2.5" /></>),
  globe: svg(<><circle cx="12" cy="12" r="9.5" /><ellipse cx="12" cy="12" rx="4.2" ry="9.5" /><path d="M2.5 12h19M4 7h16M4 17h16" /></>, 1.5),
}
const FORM_ICON: Record<string, ReactNode> = { desktop: ICON.desktop, laptop: ICON.laptop, server: ICON.server }
const MODULE_TONE: Record<string, string> = { network: "tp-h-blue", storage: "tp-h-green", containers: "tp-h-purple" }

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? "" : "s"}`
const usbName = (v: string) => (v ? `USB ${v.replace(/\.0+$/, "")}` : "USB")

// ---------------------------------------------------------------------------
// Cards.
// ---------------------------------------------------------------------------
function Chip({ tone, children }: { tone?: "ok" | "vpn" | "bad"; children: ReactNode }) {
  return <span className={`tp-chip ${tone ?? ""}`}>{children}</span>
}

const stateTone = (s: string) => (s === "online" ? "ok" : s === "starting" ? undefined : "bad")
const stateText = (s: string) => (s === "online" ? "Online" : s === "starting" ? "Starting" : "Offline")

function MachineCard({ m }: { m: Machine }) {
  const role = (r: string) => (r === "wan" ? "WAN" : r === "lan" ? "LAN" : r === "uplink" ? "uplink" : "")
  return (
    <div className="tp-card tp-machine" data-box={ids.machine(m.key)} data-testid={`machine-${m.key}`} data-state={m.state}>
      <div className="tp-kind">Machine - {m.master ? "master" : "node"}</div>
      <div className="tp-head">
        <span className="tp-tile tp-h-ink">{FORM_ICON[m.form] ?? ICON.board}</span>
        <div><div className="tp-name">{m.name}</div>{m.model && <div className="tp-meta">{m.model}</div>}</div>
        <Chip tone={stateTone(m.state)}>{stateText(m.state)}</Chip>
      </div>
      <div className="tp-bars">
        <div>CPU {Math.round(m.cpuPct)}%<div className="tp-bar"><i style={{ width: `${Math.max(Math.min(m.cpuPct, 100), 2)}%`, background: "var(--brand)" }} /></div></div>
        <div>RAM {m.memPct}%<div className="tp-bar"><i style={{ width: `${Math.min(m.memPct, 100)}%`, background: COLOR.vpn }} /></div></div>
      </div>
      <div className="tp-hw">
        <div className="tp-row tp-core" data-box={ids.core(m.key)}>{ICON.cpu}<b>cortex-core</b><span className="tp-meta">{m.core}</span></div>
        {m.ports.map((p) => (
          <div key={p.id} className="tp-row" data-box={ids.port(m.key, p.id)}>{ICON.eth}<b>{p.id}</b>
            <span className="tp-meta">{[role(p.role), speed(p.speedMbps)].filter(Boolean).join(" - ")}</span></div>
        ))}
        {m.usb.map((u) => (
          <div key={u.id} className="tp-row">{ICON.usb}<b>{usbName(u.version)} port</b><span className="tp-meta">{speed(u.mbps)}</span></div>
        ))}
      </div>
    </div>
  )
}

function DaemonCard({ d, refName }: { d: Daemon; refName: (ref: string) => string }) {
  return (
    <div className="tp-card tp-daemon" data-box={ids.daemon(d.key)} data-testid={`daemon-${d.key}`} data-state={d.state}>
      <div className="tp-kind" style={{ color: "var(--brand)" }}>Daemon</div>
      <div className="tp-head">
        <span className={`tp-tile ${MODULE_TONE[d.module] ?? "tp-h-purple"}`}>{d.module.slice(0, 1).toUpperCase()}</span>
        <div><div className="tp-name">{d.unit}</div><div className="tp-meta">{d.module} module{d.uptimeSec > 0 ? ` - up ${formatUptime(d.uptimeSec)}` : ""}</div></div>
        <Chip tone={stateTone(d.state)}>{stateText(d.state)}</Chip>
      </div>
      {d.manages.length > 0 && (
        <div className="tp-facts"><span>Manages</span><span>{d.manages.map(refName).join(", ")}</span></div>
      )}
    </div>
  )
}

function TunnelCard({ t, lans }: { t: Tunnel; lans: Lan[] }) {
  const lan = lans.find((l) => l.devices.some((d) => d.tunnel === t.id))
  const n = lan ? lan.devices.filter((d) => d.tunnel === t.id).length : 0
  return (
    <div className="tp-card tp-tunnel" data-box={ids.tunnel(t.id)} data-testid={`tunnel-${t.id}`}>
      <div className="tp-kind" style={{ color: COLOR.vpn }}>Tunnel{t.container ? " - container" : ""}</div>
      <div className="tp-head">
        <span className="tp-tile tp-h-purple">{ICON.lock}</span>
        <div><div className="tp-name">{t.name}</div><div className="tp-meta">{[t.backend, t.container].filter(Boolean).join(" - ")}</div></div>
        <Chip tone={t.up ? "vpn" : "bad"}>{t.up ? "Up" : "Down"}</Chip>
      </div>
      <div className="tp-facts">
        {t.address && <><span>Address</span><span>{t.address}</span></>}
        {t.endpoint && <><span>Server</span><span>{t.endpoint}</span></>}
        <span>Kill switch</span><span>{t.killSwitch ? "on" : "off"}</span>
        <span>Policy</span><span>{plural(n, "device")}{lan ? ` from ${lan.port}` : ""}</span>
      </div>
    </div>
  )
}

function PeripheralCard({ p }: { p: Peripheral }) {
  if (p.type === "nic") {
    return (
      <div className="tp-card tp-periph" data-box={ids.periph(p.id)} data-testid={`periph-${p.id}`}>
        <div className="tp-kind" style={{ color: COLOR.usb }}>USB peripheral - network adapter</div>
        <div className="tp-head">
          <span className="tp-tile tp-h-blue">{ICON.nic}</span>
          <div><div className="tp-name">{p.name}{p.role ? ` - ${p.role.toUpperCase()}` : ""}</div>
            <div className="tp-meta">{[p.product, speed(p.speedMbps)].filter(Boolean).join(" - ")}</div></div>
          <Chip tone={p.up ? "ok" : "bad"}>{p.up ? "Up" : "Down"}</Chip>
        </div>
        <div className="tp-facts">
          {p.address && <><span>Address</span><span>{p.address}</span></>}
          {p.role === "lan" && <><span>DHCP</span><span>{plural(p.leases, "lease")}</span></>}
        </div>
      </div>
    )
  }
  const many = p.slots.length > 1
  const used = p.slots.filter((s) => s.dev).length
  return (
    <div className="tp-card tp-periph" data-box={ids.periph(p.id)} data-testid={`periph-${p.id}`}>
      <div className="tp-kind" style={{ color: COLOR.usb }}>USB peripheral - {many ? "disk enclosure" : "drive"}</div>
      <div className="tp-head">
        <span className="tp-tile tp-h-ink">{ICON.disks}</span>
        <div><div className="tp-name">{many ? `USB enclosure - ${p.slots.length} bays` : "USB drive"}</div>
          <div className="tp-meta">{[p.product, p.usb.driver].filter(Boolean).join(" - ")}</div></div>
        <Chip tone="ok">{used === p.slots.length ? (many ? "All attached" : "Attached") : `${used} of ${p.slots.length}`}</Chip>
      </div>
      <div className="tp-slots" style={{ gridTemplateColumns: `repeat(${p.slots.length}, 1fr)` }}>
        {p.slots.map((s, i) => s.dev ? (
          <div key={i} className="tp-slot"><b>{s.dev}</b>{formatBytes(s.size)}<br /><span className="tp-meta">{s.pool || "\u00a0"}</span></div>
        ) : (
          <div key={i} className="tp-slot empty"><b>empty</b>{s.label}<br />{"\u00a0"}</div>
        ))}
      </div>
    </div>
  )
}

function DeviceCard({ d, box, tunnels }: { d: Device; box: string; tunnels: Tunnel[] }) {
  const exit = d.exit === "vpn" ? tunnels.find((t) => t.id === d.tunnel)?.name ?? "VPN" : d.exit === "wan" ? "WAN" : ""
  return (
    <div className={`tp-dev ${d.exit}`} data-box={box} data-testid={`device-${d.ip}`} data-exit={d.exit}>
      <b>{d.name}</b>
      <div className="tp-meta"><span>{d.ip}</span><span className="rate">{d.exit === "blocked" ? "isolated" : rate(d.bps)}</span></div>
      {exit && <span className={`tp-exit ${d.exit}`}>out by {exit}</span>}
    </div>
  )
}

function LanGroup({ l, tunnels }: { l: Lan; tunnels: Tunnel[] }) {
  const active = l.devices.filter((d) => d.exit === "wan" || d.exit === "vpn").length
  return (
    <div className="tp-group" data-box={ids.lan(l.id)} data-testid={`lan-${l.id}`}>
      <div className="tp-group-head">LAN {l.port}{l.subnet ? ` - ${l.subnet}` : ""}
        <span className="tp-meta">{plural(l.devices.length, "device")} - {active} active</span></div>
      {l.devices.length > 0 ? (
        <div className="tp-devices" style={{ gridTemplateColumns: `repeat(${l.devices.length}, 136px)` }}>
          {l.devices.map((d, i) => <DeviceCard key={d.ip} d={d} box={ids.device(l.id, i)} tunnels={tunnels} />)}
        </div>
      ) : <div className="tp-meta">No devices yet</div>}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Lines: a measured path per link, with packets riding it.
// ---------------------------------------------------------------------------
const packetSecs = (bps: number) => Math.min(9, Math.max(3.5, 11 - Math.log10(Math.max(bps, 1)) * 1.1))

function LinkPath({ l, reduced }: { l: Line; reduced: boolean }) {
  const d = pathOf(l.pts)
  const st = STYLE[l.kind], color = COLOR[l.kind]
  const secs = packetSecs(l.bps), count = l.bps > 1e6 ? 2 : 1
  return (
    <g data-testid={`line-${l.id}`} data-kind={l.kind}>
      {l.tube && <path d={d} fill="none" stroke={color} strokeOpacity={0.12} strokeWidth={14} strokeLinecap="round" />}
      <path d={d} fill="none" stroke={color} strokeOpacity={l.overlay ? 0 : st.o} strokeWidth={st.w} strokeDasharray={st.dash} strokeLinecap={st.cap} />
      {!reduced && l.bps > 0 && (l.both ? [false, true] : [false]).flatMap((rev) => Array.from({ length: count }, (_, i) => (
        <g key={`${rev}-${i}`}>
          <circle r={3} fill={color} className="tp-halo" />
          <circle r={2.8} fill={color} opacity={0.9} />
          <animateMotion dur={`${secs}s`} repeatCount="indefinite" path={d} begin={`${-(secs / count) * i - (rev ? secs / 2 : 0)}s`}
            calcMode="spline" keyTimes="0;1" keySplines=".45 0 .55 1" keyPoints={rev ? "1;0" : "0;1"} />
        </g>
      )))}
    </g>
  )
}

const PILL_SHIFT: Record<Label["side"], string> = {
  right: "translate(10px, -50%)", above: "translate(-50%, calc(-100% - 10px))", center: "translate(-50%, -50%)",
}

function Pill({ l }: { l: Label }) {
  const icon = l.icon === "lock" ? ICON.lock : l.icon === "sock" ? ICON.sock : l.icon === "usb" ? ICON.usb : null
  return (
    <div className={`tp-pill ${l.kind}${l.stack ? " stack" : ""}`} style={{ left: l.at[0], top: l.at[1], transform: PILL_SHIFT[l.side] }} data-testid={`label-${l.id}`}>
      {l.stack ? (
        <><span className="tp-pill-row">{icon}<span>{l.text}</span></span>{l.dim && <span className="dim">{l.dim}</span>}</>
      ) : (
        <>{icon}<span>{l.text}</span>{l.dim && <span className="dim">{l.dim}</span>}</>
      )}
    </div>
  )
}

// ---------------------------------------------------------------------------
// The page.
// ---------------------------------------------------------------------------
type Drawn = { lines: Line[]; labels: Label[]; ports: { at: Pt; kind: LineKind }[] }

// TopologyPage draws the cluster from what it reports: each machine with its
// ports and USB links, the daemons beside its core (unix socket) and what
// they manage, the USB peripherals on their cables, the internet over the
// WAN, the VPN tunnels and every LAN device by how it reaches the internet.
// Nothing is configured: change the hardware and the next read redraws it.
export function TopologyPage() {
  const { nodes } = useNodes()
  const reduced = useReducedMotion()
  const [views, setViews] = useState<Record<string, HostView>>({})
  const counters = useRef<Counters>({})
  const vp = useRef<HTMLDivElement>(null)
  const stage = useRef<HTMLDivElement>(null)
  const { view, viewRef, height, zoomAt, fit } = usePanZoom(vp, stage)
  const [drawn, setDrawn] = useState<Drawn>({ lines: [], labels: [], ports: [] })

  // Which node answers for each host: its network (any host serves
  // /api/gateway), its firewall when it routes, its disk cards.
  const targets = useMemo(() => groupHosts(nodes).map((h) => ({
    key: h.key,
    net: resolveSection(h, "network").target,
    fw: resolveSection(h, "firewall").target,
    disks: resolveSection(h, "disks").target,
  })), [nodes])
  const targetKey = JSON.stringify(targets)

  useEffect(() => {
    if (!targets.length) return
    let alive = true
    const load = async () => {
      const out: Record<string, HostView> = {}
      await Promise.all(targets.map(async (t) => {
        const [gw, state] = await Promise.all([
          t.net ? getGatewayOf(t.net).catch(() => null) : null,
          t.disks ? getNodeState(t.disks).catch(() => null) : null,
        ])
        const fw = gw?.router && t.fw ? await getFirewallOf(t.fw).catch(() => null) : null
        out[t.key] = {
          gw, fw,
          disks: (state?.cards?.disks?.data as DisksData | undefined) ?? null,
          filesystems: (state?.cards?.filesystems?.data as FilesystemsData | undefined) ?? null,
        }
      }))
      if (alive) setViews(out)
    }
    void load()
    const timer = setInterval(() => void load(), POLL_MS)
    return () => {
      alive = false
      clearInterval(timer)
    }
    // targetKey stands for targets: a new array each render, the same hosts.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [targetKey])

  const model: TopoModel = useMemo(() => buildTopology(nodes, views, counters.current), [nodes, views])
  const cols = useMemo(() => columns(model), [model])
  const row3 = useMemo(() => cells(model, cols), [model, cols])
  const shape = [cols.length, model.peripherals.length, model.tunnels.length, model.lans.map((l) => l.devices.length).join("-")].join(":")

  // Measure every card in stage coordinates, whatever the zoom, then route.
  const draw = useCallback(() => {
    const st = stage.current
    if (!st) return
    const s = viewRef.current.s
    const origin = st.getBoundingClientRect()
    const rel = (el: Element): Box => {
      const r = el.getBoundingClientRect()
      return { l: (r.left - origin.left) / s, t: (r.top - origin.top) / s, r: (r.right - origin.left) / s, b: (r.bottom - origin.top) / s, w: r.width / s, h: r.height / s }
    }
    // Each daemon column starts level with its machine's core row, so the
    // socket into the core runs straight.
    cols.forEach((c, i) => {
      if (c.type !== "daemon") return
      const cell = st.querySelector<HTMLElement>(`[data-box="${ids.col(i)}"]`)
      const core = st.querySelector(`[data-box="${ids.core(c.machine)}"]`)
      if (!cell || !core) return
      cell.style.marginTop = "0px"
      const k = rel(core), top = rel(cell).t
      cell.style.marginTop = `${Math.max(0, k.t + k.h / 2 - 66 - top)}px`
    })
    const boxes = new Map<string, Box>()
    st.querySelectorAll<HTMLElement>("[data-box]").forEach((el) => boxes.set(el.dataset.box ?? "", rel(el)))
    setDrawn(route(model, cols, (id) => boxes.get(id)))
  }, [model, cols, viewRef])

  useLayoutEffect(() => draw(), [draw])
  useEffect(() => {
    const st = stage.current
    if (!st || typeof ResizeObserver === "undefined") return
    const ro = new ResizeObserver(() => draw())
    st.querySelectorAll("[data-box]").forEach((el) => ro.observe(el))
    return () => ro.disconnect()
  }, [draw, shape])
  // Fit when the board changes shape (a machine, peripheral or device comes
  // or goes), not on every read, so a zoom the viewer chose stays.
  useLayoutEffect(() => fit(), [fit, shape])
  useEffect(() => {
    const on = () => fit()
    window.addEventListener("resize", on)
    void document.fonts?.ready.then(() => draw())
    return () => window.removeEventListener("resize", on)
  }, [fit, draw])

  const refName = (ref: string) => {
    const p = model.peripherals.find((x) => x.id === ref)
    if (p) return p.type === "nic" ? p.name : p.slots.length > 1 ? "USB enclosure" : "USB drive"
    const t = model.tunnels.find((x) => x.id === ref)
    if (t) return `VPN ${t.name}`
    return ref.split(":").pop() ?? ref
  }
  const wanCol = model.wan ? cols.findIndex((c) => c.type === "machine" && c.machine === model.wan?.machine) : -1
  const devices = model.lans.flatMap((l) => l.devices)
  const offline = model.machines.filter((m) => m.state !== "online").length + model.daemons.filter((d) => d.state !== "online").length
  const used = new Set(drawn.lines.filter((l) => !l.overlay).map((l) => l.kind))

  return (
    <div className="flex flex-col gap-4">
      <style>{CSS}</style>
      <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="topology-summary">
        <FigureStrip>
          <Figure label="Machines" value={String(model.machines.length)}
            sub={`${plural(model.daemons.length, "daemon")}, ${plural(model.peripherals.length, "USB peripheral")}`} />
          <Figure label="LAN devices" value={String(devices.length)} sub={`${devices.filter((d) => d.exit === "wan" || d.exit === "vpn").length} active`} />
          <Figure label="Offline" value={String(offline)} sub="machines and daemons" tone={offline ? "bad" : "ok"} testId="topology-offline" />
          <Figure label="Blocked" value={String(model.blocked)} sub="packets by the firewall" tone={model.blocked ? "bad" : "ok"} testId="topology-blocked" />
        </FigureStrip>
      </div>
      <Panel className="flex flex-col gap-4">
      <SectionHead icon={NetworkIcon} hue="blue" title="Cluster map"
        sub="Machines, their daemons and peripherals, and how traffic leaves the LAN" />
      <div ref={vp} className="tp-viewport" tabIndex={0} style={height ? { height } : undefined} data-testid="topology"
        role="img" aria-label="Cluster topology">
        <div ref={stage} className="tp-stage" style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.s})` }}>
          <svg className="tp-links" aria-hidden>
            {drawn.lines.map((l) => <LinkPath key={l.id} l={l} reduced={reduced} />)}
          </svg>
          <div className="tp-grid" style={{ gridTemplateColumns: cols.map((c) => (c.type === "daemon" ? "248px" : "324px")).join(" ") }}>
            {model.wan && wanCol >= 0 && (
              <div className="tp-net" style={{ gridRow: 1, gridColumn: wanCol + 1 }}>
                <span className="tp-globe" data-box={ids.globe}>{ICON.globe}</span>
                <div className="tp-net-label">Internet<small>{model.wan.up ? `reachable by ${model.wan.port}` : "unreachable"}</small></div>
              </div>
            )}
            {cols.map((c, i) => (
              <div key={`c${i}`} className="tp-cell" data-box={ids.col(i)} style={{ gridRow: 2, gridColumn: i + 1 }}>
                {c.type === "machine"
                  ? model.machines.filter((m) => m.key === c.machine).map((m) => <MachineCard key={m.key} m={m} />)
                  : model.daemons.filter((d) => c.daemons.includes(d.key)).map((d) => <DaemonCard key={d.key} d={d} refName={refName} />)}
              </div>
            ))}
            {row3.map((c) => (
              <div key={`r${c.col}`} className={`tp-cell${c.peripherals.length ? " row" : ""}`} data-box={ids.cell(c.col)}
                style={{ gridRow: 3, gridColumn: `${c.col + 1} / span ${c.span}` }}>
                {c.tunnels.map((id) => model.tunnels.filter((t) => t.id === id).map((t) => <TunnelCard key={t.id} t={t} lans={model.lans} />))}
                {c.peripherals.map((id) => model.peripherals.filter((p) => p.id === id).map((p) => <PeripheralCard key={p.id} p={p} />))}
              </div>
            ))}
            {model.lans.length > 0 && (
              <div className="tp-lans" style={{ gridRow: 4 }}>
                {model.lans.map((l) => <LanGroup key={l.id} l={l} tunnels={model.tunnels} />)}
              </div>
            )}
          </div>
          {drawn.labels.map((l) => <Pill key={l.id} l={l} />)}
          {drawn.ports.map((p, i) => (
            <span key={i} className="tp-port" style={{ left: p.at[0], top: p.at[1], borderColor: COLOR[p.kind] }} />
          ))}
        </div>
        <div className="tp-hint">Scroll or pinch to zoom - drag to move - double-click to zoom in</div>
        <div className="tp-zoombar" data-zoombar>
          <button type="button" onClick={() => zoomAt(0.8)} aria-label="Zoom out">-</button>
          <button type="button" className="pct" onClick={() => zoomAt(1 / view.s)} title="Reset to 100%">{Math.round(view.s * 100)}%</button>
          <button type="button" onClick={() => zoomAt(1.25)} aria-label="Zoom in">+</button>
          <button type="button" className="txt" onClick={fit} title="Fit to screen">Fit</button>
        </div>
      </div>
      <div className="flex flex-wrap gap-1.5" aria-label="Legend">
        {LEGEND.filter(([k]) => used.has(k)).map(([k, text, style]) => (
          <span key={k} className="inline-flex h-6 items-center rounded-md bg-muted px-2 text-2xs font-medium text-muted-foreground">
            <i className="tp-legend" style={{ borderColor: COLOR[k], ...style }} />{text}
          </span>
        ))}
      </div>
      </Panel>
    </div>
  )
}

// Scoped styles: the board is drawn in stage pixels and zoomed as a whole,
// so its sizes are fixed rather than responsive utilities.
const CSS = `
.tp-viewport { position: relative; height: min(78vh, 980px); min-height: 320px; border: 1px solid var(--card-line); border-radius: 14px;
  overflow: hidden; background: var(--card); touch-action: none; cursor: grab; outline: none; }
.tp-viewport:focus-visible { box-shadow: 0 0 0 2px var(--ring); }
.tp-viewport[data-drag] { cursor: grabbing; }
.tp-stage { position: absolute; left: 0; top: 0; transform-origin: 0 0; width: max-content; padding: 36px 64px 48px; user-select: none;
  background: radial-gradient(circle, color-mix(in oklab, var(--foreground) 8%, transparent) 1px, transparent 1.2px) 0 0 / 18px 18px, var(--card); }
.tp-links { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; overflow: visible; }
.tp-grid { display: grid; column-gap: 88px; row-gap: 96px; align-items: start; }
.tp-cell { display: flex; flex-direction: column; gap: 40px; }
.tp-cell.row { flex-direction: row; gap: 16px; }
.tp-cell.row > * { flex: 1; }
.tp-zoombar { position: absolute; right: 12px; bottom: 12px; z-index: 5; display: flex; align-items: center; gap: 2px; background: var(--card);
  border: 1px solid var(--card-line); border-radius: 10px; padding: 3px; box-shadow: 0 4px 14px -6px #00000030; cursor: default; }
.tp-zoombar button { border: 0; background: transparent; font-size: 14px; font-weight: 500; color: var(--foreground); min-width: 30px; height: var(--control); border-radius: 7px; cursor: pointer; padding: 0 8px; }
.tp-zoombar button:hover { background: var(--muted); }
.tp-zoombar .pct { font: 11px var(--font-mono); min-width: 52px; }
.tp-zoombar .txt { font-size: 12px; }
.tp-hint { position: absolute; left: 12px; bottom: 12px; z-index: 5; font-size: 11px; color: var(--muted-foreground);
  background: color-mix(in oklab, var(--card) 85%, transparent); border-radius: 8px; padding: 3px 8px; pointer-events: none; }
/* A phone has no room for the hint beside the zoom bar; pinch and drag are what a touch screen does anyway. */
@media (max-width: 639px) { .tp-hint { display: none; } }
.tp-net { display: flex; flex-direction: column; align-items: center; gap: 6px; }
.tp-globe { width: 64px; height: 64px; border-radius: 50%; display: grid; place-items: center; color: var(--brand);
  background: color-mix(in oklab, var(--brand) 5%, var(--card)); border: 1.5px solid color-mix(in oklab, var(--brand) 35%, transparent);
  box-shadow: 0 0 0 6px color-mix(in oklab, var(--brand) 6%, transparent); }
.tp-globe svg { width: 34px; height: 34px; }
.tp-net-label { text-align: center; font-size: 13px; font-weight: 600; }
.tp-net-label small { display: block; font-weight: 400; color: var(--muted-foreground); font-size: 11px; }
.tp-card { position: relative; background: var(--card); border: 1px solid var(--card-line); border-radius: 14px;
  box-shadow: 0 1px 2px #0000000a, 0 8px 24px -12px #00000024; padding: 12px 14px; font-size: 14px; line-height: 1.45; }
.tp-head { display: flex; align-items: center; gap: 10px; }
.tp-head > div { min-width: 0; }
.tp-tile { width: 30px; height: 30px; border-radius: 9px; display: inline-grid; place-items: center; font-weight: 600; font-size: 12px; flex: none; }
.tp-tile svg { width: 17px; height: 17px; }
.tp-h-purple { background: color-mix(in oklab, var(--color-violet-600) 12%, var(--card)); color: var(--color-violet-600); }
.tp-h-blue { background: color-mix(in oklab, var(--brand) 12%, var(--card)); color: var(--brand); }
.tp-h-green { background: color-mix(in oklab, var(--success) 12%, var(--card)); color: var(--success); }
.tp-h-ink { background: var(--muted); color: var(--foreground); }
.tp-name { font-weight: 600; font-size: 13.5px; line-height: 1.2; overflow-wrap: anywhere; }
.tp-meta { font: 11px var(--font-mono); color: var(--muted-foreground); }
.tp-chip { font-size: 10.5px; font-weight: 500; padding: 1px 7px; border-radius: 999px; border: 1px solid var(--card-line); color: var(--muted-foreground); white-space: nowrap; margin-left: auto; }
.tp-chip.ok, .tp-chip.vpn, .tp-chip.bad { border-color: color-mix(in oklab, currentColor 30%, transparent); background: color-mix(in oklab, currentColor 5%, transparent); }
.tp-chip.ok { color: var(--success); } .tp-chip.vpn { color: var(--color-violet-600); } .tp-chip.bad { color: var(--danger); }
.tp-chip.ok::before, .tp-chip.vpn::before, .tp-chip.bad::before { content: ""; display: inline-block; width: 6px; height: 6px; border-radius: 50%; background: currentColor; margin-right: 5px; vertical-align: 1px; }
.tp-kind { font-size: 10px; letter-spacing: .04em; text-transform: uppercase; color: var(--muted-foreground); font-weight: 600; margin-bottom: 8px; }
.tp-machine { padding: 14px; border-width: 1.5px; border-color: color-mix(in oklab, var(--foreground) 17%, transparent); }
.tp-machine[data-state="offline"] { border-color: color-mix(in oklab, var(--danger) 45%, transparent); }
.tp-hw { margin-top: 12px; display: grid; gap: 6px; }
.tp-row { display: flex; align-items: center; gap: 8px; border: 1px solid var(--card-line); border-radius: 9px; padding: 6px 10px; font-size: 12px; background: var(--muted); }
.tp-row b { font-weight: 600; }
.tp-row .tp-meta { margin-left: auto; }
.tp-row svg { width: 15px; height: 15px; color: var(--muted-foreground); flex: none; }
.tp-core { border-color: color-mix(in oklab, var(--brand) 27%, transparent); background: color-mix(in oklab, var(--brand) 4%, var(--card)); }
.tp-bars { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin-top: 10px; font-size: 10.5px; color: var(--muted-foreground); }
.tp-bar { height: 4px; border-radius: 2px; background: var(--muted); overflow: hidden; margin-top: 3px; }
.tp-bar i { display: block; height: 100%; border-radius: 2px; }
.tp-daemon { border-style: dashed; border-color: color-mix(in oklab, var(--brand) 33%, transparent); box-shadow: none; background: color-mix(in oklab, var(--brand) 2%, var(--card)); }
.tp-daemon[data-state="offline"] { border-color: color-mix(in oklab, var(--danger) 45%, transparent); }
.tp-facts { display: grid; grid-template-columns: auto 1fr; gap: 3px 12px; margin-top: 8px; font-size: 12px; }
.tp-facts span:nth-child(odd) { color: var(--muted-foreground); }
.tp-facts span:nth-child(even) { font: 11.5px var(--font-mono); text-align: right; overflow-wrap: anywhere; }
.tp-tunnel { border-color: color-mix(in oklab, var(--color-violet-600) 33%, transparent);
  background: linear-gradient(180deg, color-mix(in oklab, var(--color-violet-600) 4%, var(--card)), var(--card) 60%); }
.tp-periph { border-color: color-mix(in oklab, var(--muted-foreground) 40%, transparent); }
.tp-slots { display: grid; gap: 6px; margin-top: 10px; }
.tp-slot { border: 1px solid var(--card-line); border-radius: 8px; padding: 6px; font-size: 11px; text-align: center; background: var(--card); }
.tp-slot b { display: block; font: 600 11px var(--font-mono); }
.tp-slot.empty { color: var(--muted-foreground);
  background: repeating-linear-gradient(45deg, var(--muted), var(--muted) 4px, var(--card) 4px, var(--card) 8px); }
.tp-lans { grid-column: 1 / -1; display: flex; gap: 40px; justify-content: center; align-items: flex-start; }
.tp-group { border-radius: 14px; padding: 12px; border: 1px solid var(--card-line); background: color-mix(in oklab, var(--card) 80%, transparent); }
.tp-group-head { display: flex; align-items: center; gap: 8px; font-size: 12px; font-weight: 600; margin-bottom: 10px; }
.tp-group-head .tp-meta { margin-left: auto; font-weight: 400; }
.tp-devices { display: grid; gap: 10px; }
.tp-dev { background: var(--card); border: 1px solid var(--card-line); border-radius: 10px; padding: 8px 10px; font-size: 12px; }
.tp-dev b { display: block; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tp-dev .tp-meta { display: flex; flex-wrap: wrap; justify-content: space-between; column-gap: 8px; }
.tp-dev .rate { color: var(--success); }
.tp-dev.vpn { border-color: color-mix(in oklab, var(--color-violet-600) 27%, transparent); } .tp-dev.vpn .rate { color: var(--color-violet-600); }
.tp-dev.idle { background: var(--muted); color: var(--muted-foreground); } .tp-dev.idle .rate { color: var(--muted-foreground); }
.tp-dev.blocked { border-color: color-mix(in oklab, var(--danger) 45%, transparent); } .tp-dev.blocked .rate { color: var(--danger); }
.tp-exit { display: inline-block; margin-top: 4px; font-size: 10px; font-weight: 500; padding: 0 6px; border-radius: 999px; white-space: nowrap; max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
.tp-exit::before { content: ""; display: inline-block; width: 6px; height: 6px; border-radius: 50%; background: currentColor; margin-right: 4px; vertical-align: 1px; }
.tp-exit.wan { color: var(--success); background: color-mix(in oklab, var(--success) 6%, transparent); }
.tp-exit.vpn { color: var(--color-violet-600); background: color-mix(in oklab, var(--color-violet-600) 7%, transparent); }
.tp-pill { position: absolute; background: var(--card); border: 1px solid var(--card-line); z-index: 3; border-radius: 999px; padding: 2px 9px;
  font: 10px var(--font-mono); white-space: nowrap; box-shadow: 0 1px 2px #0000000d; display: flex; gap: 6px; align-items: center; }
.tp-pill svg { width: 11px; height: 11px; flex: none; }
.tp-pill.ok { border-color: color-mix(in oklab, var(--success) 33%, transparent); }
.tp-pill.vpn { border-color: color-mix(in oklab, var(--color-violet-600) 33%, transparent); color: var(--color-violet-600); }
.tp-pill.rpc, .tp-pill.sock { border-color: color-mix(in oklab, var(--brand) 27%, transparent); color: var(--brand); }
.tp-pill.usb { border-color: color-mix(in oklab, var(--muted-foreground) 40%, transparent); color: var(--muted-foreground); }
.tp-pill.manage { color: var(--muted-foreground); }
.tp-pill.down, .tp-pill.blocked { border-color: color-mix(in oklab, var(--danger) 40%, transparent); color: var(--danger); }
.tp-pill .dim { color: var(--muted-foreground); }
.tp-pill.stack { flex-direction: column; gap: 0; line-height: 1.3; padding: 3px 8px; border-radius: 10px; text-align: center; }
.tp-pill-row { display: flex; gap: 5px; align-items: center; }
.tp-port { position: absolute; width: 9px; height: 9px; border-radius: 50%; background: var(--card); border: 2px solid; transform: translate(-50%, -50%); z-index: 2; }
.tp-legend { display: inline-block; width: 22px; height: 0; border-top: 3px solid; vertical-align: middle; margin-right: 6px; }
@keyframes tp-pulse { 0% { r: 3; opacity: .7; } 100% { r: 9; opacity: 0; } }
.tp-halo { animation: tp-pulse 2.4s ease-out infinite; }
@media (prefers-reduced-motion: reduce) { .tp-halo { animation: none; } }
`
