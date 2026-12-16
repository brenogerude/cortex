import { describe, expect, it } from "vitest"

import { buildTopology, type TopoModel } from "@/lib/topology"
import { nodes, views } from "@/lib/topology.fixture"
import type { GatewayData } from "@/lib/types"

import { type Box, cells, type Col, columns, ids, pathOf, pointAt, type Pt, route } from "./topology-layout"

const box = (l: number, t: number, w: number, h: number): Box => ({ l, t, r: l + w, b: t + h, w, h })

// board lays the model out the way the page's grid does (columns of 248 and
// 324 px, 88 px apart, rows 96 px apart, daemons level with their machine's
// core row), so route() can be checked without a browser.
function board(m: TopoModel, cols: Col[]): Map<string, Box> {
  const out = new Map<string, Box>()
  const xs: number[] = []
  let x = 64
  for (const c of cols) { xs.push(x); x += (c.type === "daemon" ? 248 : 324) + 88 }
  const width = (i: number) => (cols[i].type === "daemon" ? 248 : 324)
  const wan = m.wan ? cols.findIndex((c) => c.type === "machine" && c.machine === m.wan?.machine) : -1
  if (wan >= 0) out.set(ids.globe, box(xs[wan] + width(wan) / 2 - 32, 36, 64, 64))
  const top = 230
  const bottoms: number[] = []
  cols.forEach((c, i) => {
    if (c.type === "machine") {
      const mm = m.machines.find((v) => v.key === c.machine)!
      const rows = [ids.core(mm.key), ...mm.ports.map((p) => ids.port(mm.key, p.id)), ...mm.usb.map((u) => `usb-row:${u.id}`)]
      const h = 130 + rows.length * 34
      out.set(ids.machine(mm.key), box(xs[i], top, width(i), h))
      rows.forEach((id, k) => out.set(id, box(xs[i] + 14, top + 120 + k * 34, width(i) - 28, 28)))
      out.set(ids.col(i), box(xs[i], top, width(i), h))
      bottoms.push(top + h)
    } else {
      const core = out.get(ids.core(c.machine)) ?? box(0, top + 120, 0, 28)
      const t0 = Math.max(top, core.t + core.h / 2 - 66)
      c.daemons.forEach((d, k) => out.set(ids.daemon(d), box(xs[i], t0 + k * 170, width(i), 130)))
      const h = t0 - top + c.daemons.length * 170 - 40
      out.set(ids.col(i), box(xs[i], top, width(i), h))
      bottoms.push(top + h)
    }
  })
  const r3 = Math.max(...bottoms) + 96
  let r3b = r3
  for (const c of cells(m, cols)) {
    const l = xs[c.col], r = xs[c.col + c.span - 1] + width(c.col + c.span - 1)
    c.tunnels.forEach((id, k) => out.set(ids.tunnel(id), box(l, r3 + k * 190, r - l, 150)))
    const n = c.peripherals.length
    c.peripherals.forEach((id, k) => out.set(ids.periph(id), box(l + ((r - l + 16) / n) * k, r3, (r - l + 16) / n - 16, 150)))
    r3b = Math.max(r3b, r3 + 150 + Math.max(0, c.tunnels.length - 1) * 190)
  }
  const r4 = r3b + 96
  const groups = m.lans.map((l) => Math.max(200, l.devices.length * 146 + 14))
  let gx = 64 + (x - 88 - 64 - (groups.reduce((a, b) => a + b, 0) + 40 * (groups.length - 1))) / 2
  m.lans.forEach((l, i) => {
    out.set(ids.lan(l.id), box(gx, r4, groups[i], 120))
    l.devices.forEach((_, k) => out.set(ids.device(l.id, k), box(gx + 12 + k * 146, r4 + 40, 136, 70)))
    gx += groups[i] + 40
  })
  return out
}

type Seg = { id: string; a: Pt; b: Pt }
const segs = (lines: { id: string; pts: Pt[]; overlay?: boolean }[]): Seg[] =>
  lines.filter((l) => !l.overlay).flatMap((l) => l.pts.slice(1).map((p, i) => ({ id: l.id, a: l.pts[i], b: p })))
// crosses: a horizontal and a vertical segment meet strictly inside both.
function crosses(s: Seg, t: Seg): boolean {
  const h = s.a[1] === s.b[1] ? s : t, v = h === s ? t : s
  if (h.a[1] !== h.b[1] || v.a[0] !== v.b[0] || h === v) return false
  const [x0, x1] = [Math.min(h.a[0], h.b[0]), Math.max(h.a[0], h.b[0])], [y0, y1] = [Math.min(v.a[1], v.b[1]), Math.max(v.a[1], v.b[1])]
  return v.a[0] > x0 + 1 && v.a[0] < x1 - 1 && h.a[1] > y0 + 1 && h.a[1] < y1 - 1
}

describe("route", () => {
  const m = buildTopology(nodes, views)
  const cols = columns(m)
  const boxes = board(m, cols)
  const { lines, labels, ports } = route(m, cols, (id) => boxes.get(id))
  const line = (id: string) => lines.find((l) => l.id === id)
  const testCases = [
    { given: "the master and a node with daemons", when: "laid out", then: "master's daemons left of it, the node's right of it",
      check: () => expect(cols.map((c) => `${c.type}:${c.machine}`)).toEqual(["daemon:nas", "machine:nas", "machine:gw", "daemon:gw"]) },
    { given: "a tunnel and an enclosure", when: "placed in the row below", then: "the tunnel under networkd, the enclosure widened into its daemon's column",
      check: () => expect(cells(m, cols)).toEqual([
        { col: 3, span: 1, tunnels: ["vpn:gw:vpn0"], peripherals: [] },
        { col: 0, span: 2, tunnels: [], peripherals: ["usb:nas:8-1"] },
        { col: 2, span: 1, tunnels: [], peripherals: ["nic:gw:enx1"] },
      ]) },
    { given: "every link of the cluster", when: "routed", then: "each one is drawn",
      check: () => expect(lines.filter((l) => !l.overlay).map((l) => l.id).sort()).toEqual([
        "dev:lan:gw:10.42.0.20", "dev:lan:gw:10.42.0.30", "dev:lan:gw:10.42.0.40",
        "manage:gw-network:gw:end1", "manage:gw-network:nic:gw:enx1", "manage:gw-network:vpn:gw:vpn0", "manage:nas-storage:usb:nas:8-1",
        "policy:vpn:gw:vpn0:lan:gw", "rpc:gw", "sock:gw-network", "sock:nas-storage", "tunnel:vpn:gw:vpn0",
        "uplink:nas:enp1s0", "usb:nic:gw:enx1", "usb:usb:nas:8-1", "wan",
      ]) },
    { given: "every line", when: "routed", then: "each segment is horizontal or vertical",
      check: () => {
        for (const s of segs(lines)) expect(s.a[0] === s.b[0] || s.a[1] === s.b[1], s.id).toBe(true)
      } },
    { given: "every pair of lines", when: "routed", then: "none crosses another",
      check: () => {
        const all = segs(lines)
        const hits = all.flatMap((s, i) => all.slice(i + 1).filter((t) => t.id !== s.id && crosses(s, t)).map((t) => `${s.id} x ${t.id}`))
        expect(hits).toEqual([])
      } },
    { given: "devices by exit", when: "routed", then: "each line takes its exit's color",
      check: () => expect(["10.42.0.20", "10.42.0.40", "10.42.0.30"].map((ip) => line(`dev:lan:gw:${ip}`)?.kind)).toEqual(["vpn", "idle", "blocked"]) },
    { given: "traffic out of the LAN", when: "routed", then: "it rides the adapter's USB cable by exit",
      check: () => expect(line("usb:nic:gw:enx1:vpn")).toMatchObject({ overlay: true, bps: 10_000 }) },
    { given: "the WAN and the RPC link", when: "labeled", then: "the WAN IP and the mTLS latency show",
      check: () => {
        expect(labels.find((l) => l.id === "wan")).toMatchObject({ text: "WAN 203.0.113.7" })
        expect(labels.find((l) => l.id === "rpc:gw")).toMatchObject({ icon: "lock", text: "RPC mTLS", dim: "2 ms" })
      } },
    { given: "the LAN", when: "routed", then: "one port per exit under the adapter",
      check: () => expect(ports.filter((p) => p.kind !== "ok").map((p) => p.kind).sort()).toEqual(["blocked", "idle", "vpn"]) },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())

  it("GIVEN three VPNs with a device each: WHEN routed -> THEN each has its own tunnel and policy line and none crosses another", () => {
    const gw = views.gw.gw as GatewayData
    const three = { ...gw, vpns: [0, 1, 2].map((i) => ({ ...gw.vpns[0], id: `vpn${i}`, name: `VPN ${i}`, backend: "container" })),
      clients: [0, 1, 2].map((i) => ({ ...gw.clients[0], ip: `10.42.0.${20 + i}`, hostname: `d${i}`, vpn: `vpn${i}` })) } as GatewayData
    const m3 = buildTopology(nodes, { ...views, gw: { ...views.gw, gw: three } })
    const c3 = columns(m3), b3 = board(m3, c3), r3 = route(m3, c3, (id) => b3.get(id))
    expect(r3.lines.filter((l) => /^(tunnel|policy):/.test(l.id)).map((l) => l.id).sort()).toEqual(
      ["policy", "tunnel"].flatMap((k) => [0, 1, 2].map((i) => `${k}:vpn:gw:vpn${i}${k === "policy" ? ":lan:gw" : ""}`)))
    const all = segs(r3.lines)
    expect(all.flatMap((s, i) => all.slice(i + 1).filter((t) => t.id !== s.id && crosses(s, t)).map((t) => `${s.id} x ${t.id}`))).toEqual([])
  })

  it("GIVEN a board not measured yet: WHEN routed -> THEN nothing is drawn", () => {
    expect(route(m, cols, () => undefined)).toEqual({ lines: [], labels: [], ports: [] })
  })
})

describe("pathOf and pointAt", () => {
  it.each([
    { given: "a straight line", pts: [[0, 0], [0, 40]] as Pt[], want: "M0 0 L0 40" },
    { given: "one corner", pts: [[0, 0], [40, 0], [40, 40]] as Pt[], want: "M0 0 L30 0 Q40 0 40 10 L40 40" },
    { given: "a repeated point", pts: [[0, 0], [0, 0], [0, 40]] as Pt[], want: "M0 0 L0 40" },
  ])("GIVEN $given: WHEN drawn -> THEN $want", ({ pts, want }) => expect(pathOf(pts)).toBe(want))

  it.each([
    { given: "half way along an L", f: 0.5, want: [40, 0] },
    { given: "a quarter along an L", f: 0.25, want: [20, 0] },
    { given: "the end", f: 1, want: [40, 40] },
  ])("GIVEN $given: WHEN measured -> THEN $want", ({ f, want }) => expect(pointAt([[0, 0], [40, 0], [40, 40]], f)).toEqual(want))
})
