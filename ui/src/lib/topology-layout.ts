import type { Exit, TopoModel } from "@/lib/topology"

// Where the Topology page puts each card and how it routes the lines between
// them. Cards sit on one grid: each machine with its daemons beside it (the
// master's on its outer left, every node's on its right), what hangs off them
// in the row below, the LANs under everything. Lines are straight segments
// with rounded corners, routed through the gaps between columns so none
// crosses another. Pure over measured boxes, so it is tested without a DOM.

export type Box = { l: number; t: number; r: number; b: number; w: number; h: number }
export type Pt = [number, number]
export type LineKind = "ok" | "vpn" | "rpc" | "sock" | "usb" | "manage" | "idle" | "blocked" | "down"

export interface Line {
  id: string
  pts: Pt[]
  kind: LineKind
  bps: number
  both: boolean
  overlay?: boolean // packets only, over another line (traffic on a USB cable)
  tube?: boolean // the VPN tunnel's wide halo
}

export interface Label {
  id: string
  at: Pt
  side: "right" | "above" | "center"
  kind: LineKind
  icon?: "sock" | "lock" | "usb"
  text: string
  dim?: string
  stack?: boolean
}

export interface Col { type: "daemon" | "machine"; machine: string; daemons: string[] }
// Cell is one grid cell of the row under the machines.
export interface Cell { col: number; span: number; tunnels: string[]; peripherals: string[] }

export const ids = {
  globe: "globe",
  machine: (k: string) => `m:${k}`,
  core: (k: string) => `core:${k}`,
  port: (k: string, p: string) => `port:${k}:${p}`,
  daemon: (k: string) => `d:${k}`,
  periph: (id: string) => `p:${id}`,
  tunnel: (id: string) => `t:${id}`,
  col: (i: number) => `col:${i}`,
  cell: (i: number) => `cell:${i}`,
  lan: (id: string) => `g:${id}`,
  device: (lan: string, i: number) => `dev:${lan}:${i}`,
}

export function columns(m: TopoModel): Col[] {
  const out: Col[] = []
  m.machines.forEach((x, i) => {
    const ds = m.daemons.filter((d) => d.machine === x.key).map((d) => d.key)
    const mc: Col = { type: "machine", machine: x.key, daemons: [] }
    const dc: Col | null = ds.length ? { type: "daemon", machine: x.key, daemons: ds } : null
    if (i === 0) out.push(...(dc ? [dc, mc] : [mc]))
    else out.push(...(dc ? [mc, dc] : [mc]))
  })
  return out
}

// cells: tunnels under the daemon that manages them, peripherals under their
// machine; a multi-bay enclosure widens into its daemon's column when that
// column has nothing of its own there.
export function cells(m: TopoModel, cols: Col[]): Cell[] {
  const out: Cell[] = []
  const taken = new Set<number>()
  cols.forEach((c, i) => {
    if (c.type !== "daemon") return
    const ts = m.tunnels.filter((t) => m.daemons.some((d) => c.daemons.includes(d.key) && d.manages.includes(t.id))).map((t) => t.id)
    if (ts.length) { taken.add(i); out.push({ col: i, span: 1, tunnels: ts, peripherals: [] }) }
  })
  cols.forEach((c, i) => {
    if (c.type !== "machine") return
    const ps = m.peripherals.filter((p) => p.machine === c.machine)
    if (!ps.length) return
    const side = cols.findIndex((o, j) => o.type === "daemon" && o.machine === c.machine && Math.abs(j - i) === 1)
    const wide = side >= 0 && !taken.has(side) && ps.some((p) => p.type === "disks" && p.slots.length > 2)
    if (wide) taken.add(side)
    out.push({ col: wide ? Math.min(i, side) : i, span: wide ? 2 : 1, tunnels: [], peripherals: ps.map((p) => p.id) })
  })
  return out
}

const mid = (b: Box): Pt => [b.l + b.w / 2, b.t + b.h / 2]
const clampY = (y: number, b: Box, pad = 14) => Math.min(b.b - pad, Math.max(b.t + pad, y))
// hv crosses a vertical gap: straight when level, else one jog at x = mx.
const hv = (a: Pt, b: Pt, mx: number): Pt[] => (Math.abs(a[1] - b[1]) < 1 ? [a, b] : [a, [mx, a[1]], [mx, b[1]], b])

// pointAt is the point a fraction f along a polyline.
export function pointAt(pts: Pt[], f: number): Pt {
  const seg = pts.slice(1).map((p, i) => Math.hypot(p[0] - pts[i][0], p[1] - pts[i][1]))
  let left = seg.reduce((a, b) => a + b, 0) * f
  for (let i = 0; i < seg.length; i++) {
    if (left <= seg[i] || i === seg.length - 1) {
      const k = seg[i] ? Math.min(1, left / seg[i]) : 0
      return [pts[i][0] + (pts[i + 1][0] - pts[i][0]) * k, pts[i][1] + (pts[i + 1][1] - pts[i][1]) * k]
    }
    left -= seg[i]
  }
  return pts[0]
}

// pathOf draws a polyline as straight segments with rounded corners.
export function pathOf(input: Pt[], R = 10): string {
  const pts = input.filter((p, i) => i === 0 || Math.abs(p[0] - input[i - 1][0]) + Math.abs(p[1] - input[i - 1][1]) > 0.5)
  let d = `M${pts[0][0]} ${pts[0][1]}`
  for (let i = 1; i < pts.length - 1; i++) {
    const [px, py] = pts[i - 1], [x, y] = pts[i], [nx, ny] = pts[i + 1]
    const r = Math.min(R, Math.hypot(x - px, y - py) / 2, Math.hypot(nx - x, ny - y) / 2)
    const ux = Math.sign(x - px), uy = Math.sign(y - py), vx = Math.sign(nx - x), vy = Math.sign(ny - y)
    d += ` L${x - ux * r} ${y - uy * r} Q${x} ${y} ${x + vx * r} ${y + vy * r}`
  }
  const l = pts[pts.length - 1]
  return `${d} L${l[0]} ${l[1]}`
}

const EXIT_LINE: Record<Exit, LineKind> = { wan: "ok", vpn: "vpn", idle: "idle", blocked: "blocked" }
export const rate = (b: number) => (b >= 1e6 ? `${(b / 1e6).toFixed(1)} MB/s` : b >= 1e3 ? `${Math.round(b / 1e3)} kB/s` : "idle")
export const speed = (m: number) => (m >= 1000 ? `${+(m / 1000).toFixed(1)} Gb/s` : m > 0 ? `${m} Mb/s` : "")

// route lays every line and label over the measured boxes (stage
// coordinates). A box the page has not measured yet is skipped.
export function route(m: TopoModel, cols: Col[], box: (id: string) => Box | undefined): { lines: Line[]; labels: Label[]; ports: { at: Pt; kind: LineKind }[] } {
  const lines: Line[] = [], labels: Label[] = [], ports: { at: Pt; kind: LineKind }[] = []
  const col = (type: Col["type"], k: string) => cols.findIndex((c) => c.type === type && c.machine === k)
  const colBox = cols.map((_, i) => box(ids.col(i)))
  if (colBox.some((b) => !b)) return { lines, labels, ports }
  const cb = colBox as Box[]
  const gap = (i: number, j: number) => (Math.min(cb[i].r, cb[j].r) + Math.max(cb[i].l, cb[j].l)) / 2
  const row2Top = Math.min(...cb.map((c) => c.t))
  const below = m.peripherals.map((p) => box(ids.periph(p.id))).concat(m.tunnels.map((t) => box(ids.tunnel(t.id)))).filter((b): b is Box => !!b)
  const row3Bottom = below.length ? Math.max(...below.map((b) => b.b)) : Math.max(...cb.map((c) => c.b))
  const peri = new Map(m.peripherals.map((p) => [p.id, p]))
  const lanAnchor = (on: string) => (peri.has(on) ? box(ids.periph(on)) : box(ids.machine(on.split(":")[0])))
  const lanMachine = (on: string) => peri.get(on)?.machine ?? on.split(":")[0]

  // The WAN: straight down from the internet into its machine.
  const g = box(ids.globe)
  if (g && m.wan) {
    const M = box(ids.machine(m.wan.machine))
    if (M) {
      const x = g.l + g.w / 2, pts: Pt[] = [[x, g.b], [x, M.t]]
      const kind = m.wan.up ? "ok" : "down"
      lines.push({ id: "wan", pts, kind, bps: m.wan.up ? m.wan.rxBps + m.wan.txBps : 0, both: true })
      labels.push({ id: "wan", at: pointAt(pts, 0.5), side: "right", kind, text: `WAN ${m.wan.ip || m.wan.port}`,
        dim: m.wan.up ? `down ${rate(m.wan.rxBps)} - up ${rate(m.wan.txBps)}` : "down" })
      ports.push({ at: [x, M.t], kind })
    }
  }

  // Tunnels: round the nearest outer edge of the board into the internet,
  // each in a lane of its own (a lower card outside the one above it).
  m.tunnels.forEach((t, i) => {
    const T = box(ids.tunnel(t.id)), n = m.tunnels.length
    if (!T || !g) return
    const left = T.l + T.w / 2 < g.l, x = left ? T.l - 28 - 14 * i : T.r + 28 + 14 * i, y0 = T.t + 34
    const gy = g.t + g.h / 2 + ((n - 1) / 2 - i) * Math.min(14, 40 / n)
    const pts: Pt[] = [[left ? T.l : T.r, y0], [x, y0], [x, gy], [left ? g.l : g.r, gy]]
    const kind = t.up ? "vpn" : "down"
    lines.push({ id: `tunnel:${t.id}`, pts, kind, bps: t.up ? t.bps : 0, both: true, tube: t.up })
    labels.push({ id: `tunnel:${t.id}`, at: [x + (((left ? g.l : g.r) - x) * (n - i)) / (n + 1), gy], side: "above", kind,
      text: n > 1 ? t.name : t.endpoint ? `tunnel to ${t.endpoint}` : "tunnel", dim: !t.up ? "down" : n > 1 ? "" : `encrypted, out by ${t.out}` })
  })

  // Daemons: a unix socket into their machine's core, and a dotted line to
  // everything they manage.
  cols.forEach((c, ci) => {
    if (c.type !== "daemon") return
    const mi = col("machine", c.machine), dir = mi > ci ? 1 : -1, gx = gap(ci, mi)
    const M = box(ids.machine(c.machine)), core = box(ids.core(c.machine))
    if (!M || !core) return
    const cy = mid(core)[1], Me = dir > 0 ? M.l : M.r
    let lane = 0
    c.daemons.forEach((key, k) => {
      const D = box(ids.daemon(key)), d = m.daemons.find((x) => x.key === key)
      if (!D || !d) return
      const De = dir > 0 ? D.r : D.l, ok = d.state === "online"
      const pts = hv([De, clampY(cy + k * 6, D)], [Me, cy + k * 6], gx - dir * 8 * k)
      lines.push({ id: `sock:${key}`, pts, kind: ok ? "sock" : "down", bps: ok ? 1e3 : 0, both: true })
      labels.push({ id: `sock:${key}`, at: pointAt(pts, 0.5), side: "above", kind: ok ? "sock" : "down", icon: "sock", text: "unix", dim: "socket", stack: true })
      for (const ref of d.manages) {
        const id = `manage:${key}:${ref}`
        if (ref.includes(":") && !peri.has(ref) && !ref.startsWith("vpn:")) { // a port of its own machine
          const P = box(ids.port(c.machine, ref.slice(c.machine.length + 1)))
          if (P) lines.push({ id, pts: hv([De, clampY(mid(P)[1], D)], [Me, mid(P)[1]], gx - dir * 8), kind: "manage", bps: 0, both: false })
          continue
        }
        const T = box(peri.has(ref) ? ids.periph(ref) : ids.tunnel(ref))
        if (!T) continue
        const x = D.l + D.w / 2
        if (T.l < x && T.r > x) { // right under the daemon, or under the tunnel above
          const above = d.manages.filter((r) => r.startsWith("vpn:")).map((r) => box(ids.tunnel(r))).filter((b): b is Box => !!b && b.b < T.t)
          const pts2: Pt[] = [[x, Math.max(D.b, ...above.map((b) => b.b))], [x, T.t]]
          lines.push({ id, pts: pts2, kind: "manage", bps: 0, both: false })
          if (!above.length) labels.push({ id, at: pointAt(pts2, 0.5), side: "right", kind: "manage", text: "manages" })
        } else { // through the gap, into its side
          const y0 = D.b - 14 - 10 * lane, xg = gx - dir * (10 + 10 * lane), yIn = T.t + 26 + 10 * lane
          lines.push({ id, pts: [[De, y0], [xg, y0], [xg, yIn], [dir > 0 ? T.l : T.r, yIn]], kind: "manage", bps: 0, both: false })
          lane++
        }
      }
    })
  })

  // USB cables: straight down from the machine into each peripheral; a LAN
  // adapter's cable also carries its LAN's traffic, by exit.
  for (const p of m.peripherals) {
    const M = box(ids.machine(p.machine)), P = box(ids.periph(p.id))
    if (!M || !P) continue
    const x = (Math.max(M.l + 24, P.l + 24) + Math.min(M.r - 24, P.r - 24)) / 2, pts: Pt[] = [[x, M.b], [x, P.t]]
    lines.push({ id: `usb:${p.id}`, pts, kind: "usb", bps: 0, both: false })
    const ver = p.usb.version ? `USB ${p.usb.version.replace(/0$/, "").replace(/\.$/, "")}` : "USB"
    labels.push({ id: `usb:${p.id}`, at: pointAt(pts, 0.28), side: "right", kind: "usb", icon: "usb", text: ver,
      dim: [speed(p.usb.mbps), p.usb.driver.toUpperCase()].filter(Boolean).join(" - ") })
    const lan = m.lans.find((l) => l.on === p.id)
    if (!lan) continue
    for (const exit of ["wan", "vpn"] as const) {
      const bps = lan.devices.filter((d) => d.exit === exit).reduce((s, d) => s + d.bps, 0)
      if (bps) lines.push({ id: `usb:${p.id}:${exit}`, pts, kind: EXIT_LINE[exit], bps, both: exit === "wan", overlay: true })
    }
  }

  // Policy route: the tunnel to the LAN whose devices it carries, level, or
  // up the gap between them when its card sits lower.
  for (const l of m.lans) for (const [i, t] of m.tunnels.filter((v) => l.devices.some((d) => d.tunnel === v.id)).entries()) {
    const n = l.devices.filter((d) => d.tunnel === t.id)
    const T = box(ids.tunnel(t.id)), A = lanAnchor(l.on)
    if (!n.length || !T || !A) continue
    const left = T.r < A.l, y = Math.max(T.t, A.t) + 0.65 * Math.min(T.h, A.h)
    const ax = left ? A.l : A.r, tx = left ? T.r : T.l, ya = Math.min(A.b - 8, A.t + 0.65 * A.h + 12 * i)
    const xg = (ax + tx) / 2 + (left ? 8 : -8) * i
    const pts: Pt[] = T.t < A.b ? [[ax, y], [tx, y]] : [[ax, ya], [xg, ya], [xg, T.t + 0.65 * T.h], [tx, T.t + 0.65 * T.h]]
    lines.push({ id: `policy:${t.id}:${l.id}`, pts, kind: t.up ? "vpn" : "down",
      bps: n.reduce((s, d) => s + d.bps, 0), both: false })
  }

  // RPC: the master's core to every node's; beside it straight across, else
  // over the top of the cards in a lane of its own.
  const master = m.machines.find((x) => x.master)
  const Mm = master && box(ids.machine(master.key)), mc = master && box(ids.core(master.key))
  let over = 0
  if (master && Mm && mc) for (const x of m.machines) {
    if (x === master) continue
    const N = box(ids.machine(x.key)), nc = box(ids.core(x.key))
    if (!N || !nc) continue
    const mi = col("machine", master.key), ni = col("machine", x.key), right = ni > mi, ok = x.state === "online"
    const kind = ok ? "rpc" : "down"
    const dim = ok ? `${x.latencyMs} ms` : x.state
    if (Math.abs(ni - mi) === 1) {
      const pts = hv([right ? Mm.r : Mm.l, mid(mc)[1]], [right ? N.l : N.r, mid(nc)[1]], gap(mi, ni))
      lines.push({ id: `rpc:${x.key}`, pts, kind, bps: ok ? 2e3 : 0, both: true })
      labels.push({ id: `rpc:${x.key}`, at: pointAt(pts, 0.5), side: "above", kind, icon: "lock", text: "RPC mTLS", dim, stack: true })
    } else {
      const y = row2Top - 22 - 14 * over, x0 = right ? Mm.r - 40 - 14 * over : Mm.l + 40 + 14 * over, x1 = right ? N.l + 40 : N.r - 40
      lines.push({ id: `rpc:${x.key}`, pts: [[x0, Mm.t], [x0, y], [x1, y], [x1, N.t]], kind, bps: ok ? 2e3 : 0, both: true })
      labels.push({ id: `rpc:${x.key}`, at: [(x0 + x1) / 2, y], side: "center", kind, icon: "lock", text: "RPC mTLS", dim })
      over++
    }
  }

  // Uplinks: a node's port into the LAN it sits on. Next to the LAN's
  // machine it goes down the gap into the adapter's side; further away down
  // its own gap and along a lane under the peripherals.
  let lanes = 0
  for (const x of m.machines) for (const p of x.ports) {
    const l = p.lan ? m.lans.find((v) => v.id === p.lan) : undefined
    const N = box(ids.machine(x.key)), P = box(ids.port(x.key, p.id)), A = l && lanAnchor(l.on)
    if (!l || !N || !P || !A) continue
    const ai = col("machine", lanMachine(l.on)), ni = col("machine", x.key), right = ni > ai, y0 = mid(P)[1], edge = right ? N.l : N.r
    const kind = x.state === "online" ? "ok" : "down"
    const host = m.machines.find((v) => v.key === lanMachine(l.on))?.name ?? ""
    const label = { kind, text: `ethernet ${speed(p.speedMbps)}`.trim(), dim: `${p.address} - via ${host}`, stack: true } as const
    if (Math.abs(ni - ai) === 1) {
      const gx = gap(ni, ai), yA = A.t + 0.4 * A.h, top = Math.max(N.b, cb[ai].b)
      lines.push({ id: `uplink:${x.key}:${p.id}`, pts: [[edge, y0], [gx, y0], [gx, yA], [right ? A.r : A.l, yA]], kind, bps: p.bps, both: true })
      labels.push({ id: `uplink:${x.key}:${p.id}`, at: [gx, top + 0.6 * (A.t - top)], side: "center", ...label })
    } else {
      const gx = gap(ni, ni + (right ? -1 : 1)), yL = row3Bottom + 20 + 12 * lanes, xA = right ? A.r - 18 - 12 * lanes : A.l + 18 + 12 * lanes
      lines.push({ id: `uplink:${x.key}:${p.id}`, pts: [[edge, y0], [gx, y0], [gx, yL], [xA, yL], [xA, A.b]], kind, bps: p.bps, both: true })
      labels.push({ id: `uplink:${x.key}:${p.id}`, at: [(gx + xA) / 2, yL], side: "center", ...label })
      lanes++
    }
  }

  // Devices: one trunk per exit (VPN, WAN, idle, blocked) at its own height,
  // snapped onto a device below it when one is close.
  for (const l of m.lans) {
    const A = lanAnchor(l.on), G = box(ids.lan(l.id))
    if (!A || !G) continue
    const bus = G.t - 22, pad = 18 + 12 * lanes, span = A.w - 2 * pad
    const drops = l.devices.map((d, i) => ({ kind: EXIT_LINE[d.exit], x: (() => { const b = box(ids.device(l.id, i)); return b ? b.l + b.w / 2 : NaN })() }))
    const kinds = [...new Set(drops.map((d) => d.kind))]
    const xs = new Map<LineKind, number>()
    kinds.forEach((k, i) => {
      const x0 = A.l + pad + span * (kinds.length === 1 ? 0.5 : 0.15 + (0.7 * i) / (kinds.length - 1))
      const own = drops.filter((d) => d.kind === k && Math.abs(d.x - x0) < 44 && d.x > A.l + 16 && d.x < A.r - pad)
      let x = own.length ? own.sort((a, b) => Math.abs(a.x - x0) - Math.abs(b.x - x0))[0].x : x0
      if (drops.some((d) => d.kind !== k && Math.abs(d.x - x) < 12)) x += x < x0 ? -14 : 14
      xs.set(k, x)
    })
    // Heights nest: of the exits whose devices sit to one side of their
    // trunk, the one reaching farthest runs highest, so its run passes over
    // the nearer exits' drops instead of through them.
    const centre = (k: LineKind) => { const d = drops.filter((v) => v.kind === k); return d.reduce((s, v) => s + v.x, 0) / d.length }
    const left = kinds.filter((k) => centre(k) < (xs.get(k) ?? 0)).sort((a, b) => centre(a) - centre(b))
    const right = kinds.filter((k) => !left.includes(k)).sort((a, b) => centre(b) - centre(a))
    const trunk = new Map<LineKind, Pt>()
    for (const side of [left, right]) side.forEach((k, i) => trunk.set(k, [xs.get(k) ?? 0, bus - 16 * (side.length - 1 - i)]))
    l.devices.forEach((d, i) => {
      const D = box(ids.device(l.id, i)), k = EXIT_LINE[d.exit], t = trunk.get(k)
      if (!D || !t) return
      const dx = D.l + D.w / 2
      lines.push({ id: `dev:${l.id}:${d.ip}`, pts: [[t[0], A.b], [t[0], t[1]], [dx, t[1]], [dx, D.t]], kind: k, bps: d.bps, both: true })
    })
    for (const [k, t] of trunk) ports.push({ at: [t[0], A.b], kind: k })
  }
  return { lines, labels, ports }
}
