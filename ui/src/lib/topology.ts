import { isolationOf } from "@/lib/firewall"
import { inSubnet } from "@/lib/gateway"
import { groupHosts, type Host } from "@/lib/node"
import type { DisksData, FilesystemsData, FirewallData, GatewayData, NetLink, NodeSummary } from "@/lib/types"

// The topology model: what the Topology page draws, built only from what the
// cluster reports - its machines (hosts), the daemons beside each core, the
// hardware on cables (USB network adapters, USB disks grouped by the hub
// they hang off), the VPN tunnels and each LAN with its devices. Pure, so the
// page only measures and draws it.

export type MachineState = "online" | "starting" | "offline"
// Exit is how a LAN device reaches the internet, or why it does not.
export type Exit = "wan" | "vpn" | "idle" | "blocked"

export interface Port {
  id: string // interface name
  role: "wan" | "lan" | "uplink" | ""
  speedMbps: number
  address: string // first address, without its prefix
  lan: string // the LAN it sits on ("" when none), for an uplink
  bps: number
}

export interface Machine {
  key: string
  name: string
  master: boolean
  form: string // HostSpecs.form: board, desktop, laptop, server or ""
  model: string // board - CPU - RAM, from the host's specs
  state: MachineState
  cpuPct: number
  memPct: number
  core: string // where its core answers
  latencyMs: number
  ports: Port[]
  usb: { id: string; version: string; mbps: number }[] // one row per USB peripheral's link
}

export interface Daemon {
  key: string
  machine: string
  unit: string
  module: string
  state: MachineState
  uptimeSec: number
  manages: string[] // refs: "<machine>:<port>", a peripheral id or a tunnel id
}

export interface NicPeripheral {
  id: string
  type: "nic"
  machine: string
  name: string
  role: string
  product: string
  speedMbps: number
  address: string
  leases: number
  up: boolean
  usb: { version: string; mbps: number; driver: string }
}

export interface DiskSlot { label: string; dev: string; size: number; pool: string }

export interface DisksPeripheral {
  id: string
  type: "disks"
  machine: string
  product: string
  usb: { version: string; mbps: number; driver: string }
  slots: DiskSlot[]
}

export type Peripheral = NicPeripheral | DisksPeripheral

const tunnelId = (machine: string, vpn: string) => `vpn:${machine}:${vpn}`

// Tunnel is a VPN that is on.
export interface Tunnel {
  id: string
  machine: string
  name: string
  backend: string
  container: string
  up: boolean
  address: string
  endpoint: string
  killSwitch: boolean
  out: string
  bps: number
}

export interface Device {
  name: string
  ip: string
  bps: number
  exit: Exit
  tunnel: string // the tunnel of exit "vpn"
}

export interface Lan {
  id: string
  machine: string
  on: string // a peripheral id, or "<machine>:<port>" for an onboard port
  port: string
  subnet: string
  devices: Device[]
}

export interface Wan {
  machine: string
  port: string
  ip: string
  up: boolean
  rxBps: number
  txBps: number
}

export interface TopoModel {
  wan: Wan | null
  machines: Machine[]
  daemons: Daemon[]
  peripherals: Peripheral[]
  tunnels: Tunnel[]
  lans: Lan[]
  blocked: number
}

// HostView is what the page read from one host: its network (any host
// answers /api/gateway; a router with its LAN, VPN and clients), its firewall
// (routers) and its disk cards.
export interface HostView {
  gw: GatewayData | null
  fw: FirewallData | null
  disks: DisksData | null
  filesystems: FilesystemsData | null
}

// Counters carries the VPN byte counters of the previous read, so the tunnel
// rate is the difference over the elapsed time.
export type Counters = Record<string, { bytes: number; at: number }>

const PHYSICAL = new Set(["ethernet", "usb-ethernet"])
const EXIT_ORDER: Record<Exit, number> = { vpn: 0, wan: 1, idle: 2, blocked: 3 }

const stateOf = (s: string): MachineState => (s === "online" ? "online" : s === "starting" ? "starting" : "offline")
const bare = (cidr: string) => cidr.split("/")[0]

// primary is a host's own Cortex: the master on its host, else its core.
function primary(h: Host): NodeSummary | undefined {
  return h.members.find((m) => m.self) ?? h.members.find((m) => !m.daemon && m.capabilities.length === 0) ?? h.members.find((m) => !m.daemon) ?? h.members[0]
}

// hostModel is "board - CPU - RAM", each part only when the host reports it.
function hostModel(n: NodeSummary | undefined): string {
  const s = n?.specs
  if (!s) return ""
  const gib = s.memBytes > 0 ? `${(s.memBytes / 2 ** 30).toFixed(1)} GiB` : ""
  return [s.board, s.cpu, gib].filter(Boolean).join(" - ")
}

// hubOf is the USB hub a device hangs off ("8-1.4" -> "8-1"); a device on a
// root port is its own group.
export function hubOf(port: string): string {
  const i = port.lastIndexOf(".")
  return i > 0 ? port.slice(0, i) : port
}

// usbMbps reads a DiskLink speed ("5000 Mbps") as a number.
const usbMbps = (speed: string) => parseInt(speed, 10) || 0

// diskGroups groups a host's attached USB disks by the hub they hang off: a
// multi-bay enclosure is one group, a lone USB drive its own. Pool labels
// come from the filesystems card; bays with no disk are kept as empty slots
// of the host's only enclosure.
function diskGroups(machine: string, d: DisksData | null, fs: FilesystemsData | null): DisksPeripheral[] {
  if (!d) return []
  const pool = new Map<string, string>()
  for (const f of fs?.filesystems ?? []) for (const x of f.disks ?? []) pool.set(x.parent, f.label || f.mount)
  const groups = new Map<string, DisksPeripheral>()
  for (const e of d.disks) {
    if (!e.present || e.link.transport !== "USB" || !e.link.usbPort) continue
    const id = `usb:${machine}:${hubOf(e.link.usbPort)}`
    let g = groups.get(id)
    if (!g) {
      g = { id, type: "disks", machine, product: e.link.bridge, slots: [],
        usb: { version: e.link.usbVersion, mbps: usbMbps(e.link.speed), driver: e.link.driver } }
      groups.set(id, g)
    }
    const dev = e.device.replace("/dev/", "")
    g.slots.push({ label: e.bayLabel || e.alias || dev, dev, size: e.sizeBytes, pool: pool.get(dev) ?? "" })
  }
  const out = [...groups.values()]
  const enclosures = out.filter((g) => g.slots.length > 1)
  if (enclosures.length === 1) {
    for (const b of d.bays) if (!b.diskId) enclosures[0].slots.push({ label: b.label || `Bay ${b.no}`, dev: "", size: 0, pool: "" })
  }
  for (const g of out) g.slots.sort((a, b) => Number(!a.dev) - Number(!b.dev) || a.label.localeCompare(b.label))
  return out
}

function deviceExit(blocked: boolean, vpn: boolean, bps: number, reachable: boolean, counted: boolean): Exit {
  if (blocked) return "blocked"
  // Without traffic counters (an older router) a reachable device counts as
  // active, so the page still shows who is on the LAN.
  if (counted ? bps > 0 : reachable) return vpn ? "vpn" : "wan"
  return "idle"
}

// buildTopology turns the cluster's nodes and what each host reported into
// the model the page draws. views is keyed by host key; prev holds the VPN
// counters of the last read (updated in place) and now is the read time.
export function buildTopology(nodes: NodeSummary[], views: Record<string, HostView>, prev: Counters = {}, now = Date.now()): TopoModel {
  const model: TopoModel = { wan: null, machines: [], daemons: [], peripherals: [], tunnels: [], lans: [], blocked: 0 }
  const lanOf = (addr: string) => model.lans.find((l) => l.subnet && inSubnet(addr, l.subnet))

  for (const h of groupHosts(nodes)) {
    const p = primary(h)
    const v = views[h.key] ?? { gw: null, fw: null, disks: null, filesystems: null }
    const gw = v.gw
    const rate = (iface: string) => {
      const r = (p?.net ?? []).find((x) => x.iface === iface)
      return r ? r.rxBps + r.txBps : 0
    }
    const m: Machine = {
      key: h.key, name: h.hostname || p?.name || h.key, master: !!p?.self || p?.role === "master",
      form: p?.specs?.form ?? "", model: hostModel(p), state: stateOf(p?.state ?? "offline"), cpuPct: p?.cpuPct ?? 0,
      memPct: p && p.memTotalBytes > 0 ? Math.round((p.memUsedBytes / p.memTotalBytes) * 100) : 0,
      core: p?.self ? (typeof window === "undefined" ? "" : window.location.host) : p?.address ?? "",
      latencyMs: p?.latencyMs ?? 0, ports: [], usb: [],
    }
    model.machines.push(m)

    const router = !!gw?.router
    const links: NetLink[] = (gw?.links ?? []).filter((l) => PHYSICAL.has(l.kind))
    const netd = h.members.find((x) => x.capabilities.includes("network"))
    const managed: string[] = []

    for (const l of links) {
      const role = router && (l.role === "wan" || l.role === "lan") ? l.role : l.addresses.length && l.carrier ? "uplink" : ""
      if (l.kind === "usb-ethernet") {
        const id = `nic:${h.key}:${l.name}`
        model.peripherals.push({ id, type: "nic", machine: h.key, name: l.name, role, product: l.usb?.product ?? "",
          speedMbps: l.speedMbps, address: l.addresses[0] ?? "", up: l.state === "up" && l.carrier,
          leases: role === "lan" ? (gw?.clients ?? []).filter((c) => c.lease).length : 0,
          usb: { version: l.usb?.version ?? "", mbps: l.usb?.speedMbps ?? 0, driver: "" } })
        if (router) managed.push(id)
      } else {
        m.ports.push({ id: l.name, role, speedMbps: l.speedMbps, address: bare(l.addresses[0] ?? ""), lan: "", bps: rate(l.name) })
        if (router && role) managed.push(`${h.key}:${l.name}`)
      }
    }

    if (router && gw) {
      const wan = gw.links.find((l) => l.name === gw.wanIface)
      if (wan && !model.wan) {
        const r = (p?.net ?? []).find((x) => x.iface === wan.name)
        model.wan = { machine: h.key, port: wan.name, ip: bare(wan.addresses[0] ?? ""), up: m.state === "online" && wan.state === "up",
          rxBps: r?.rxBps ?? 0, txBps: r?.txBps ?? 0 }
      }
      for (const v of gw.vpns) {
        if (!v.enabled) continue
        const id = tunnelId(h.key, v.id)
        const bytes = v.rxBytes + v.txBytes
        const last = prev[id]
        const bps = last && now > last.at && bytes >= last.bytes ? ((bytes - last.bytes) * 1000) / (now - last.at) : 0
        prev[id] = { bytes, at: now }
        model.tunnels.push({ id, machine: h.key, name: v.name, backend: v.backend, container: v.container?.name ?? "",
          up: v.linkUp, address: v.address, endpoint: v.endpoint, killSwitch: v.killSwitch, out: gw.wanIface, bps: Math.round(bps) })
        managed.push(id)
      }
      if (gw.lan) {
        const lanIface = gw.lan.iface
        const lanLink = links.find((l) => l.name === lanIface)
        const on = lanLink?.kind === "usb-ethernet" ? `nic:${h.key}:${lanIface}` : `${h.key}:${lanIface}`
        const rules = v.fw?.rules ?? []
        const counted = gw.clients.some((c) => c.upBps !== undefined)
        const devices = gw.clients.map((c): Device => {
          const bps = (c.upBps ?? 0) + (c.downBps ?? 0)
          const exit = deviceExit(!!isolationOf(rules, c.ip), c.via === "vpn", bps, c.reachable, counted)
          return { name: c.hostname || c.ip, ip: c.ip, bps, exit, tunnel: exit === "vpn" && c.vpn ? tunnelId(h.key, c.vpn) : "" }
        })
        devices.sort((a, b) => EXIT_ORDER[a.exit] - EXIT_ORDER[b.exit] || b.bps - a.bps || a.name.localeCompare(b.name))
        model.lans.push({ id: `lan:${h.key}`, machine: h.key, on, port: lanIface, subnet: gw.lan.address, devices })
      }
      model.blocked += v.fw?.dropped ?? 0
    }

    for (const g of diskGroups(h.key, v.disks, v.filesystems)) model.peripherals.push(g)
    for (const per of model.peripherals) {
      if (per.machine === h.key) m.usb.push({ id: per.id, version: per.usb.version, mbps: per.usb.mbps })
    }

    // Daemons: every process on the host beside its core.
    for (const d of h.members) {
      if (d === p || d.capabilities.length === 0) continue
      const module = d.capabilities[0]
      const manages = module === "network" && d === netd ? managed
        : module === "storage" ? model.peripherals.filter((x) => x.machine === h.key && x.type === "disks").map((x) => x.id) : []
      model.daemons.push({ key: d.name, machine: h.key, unit: d.daemon || d.name, module, state: stateOf(d.state), uptimeSec: d.uptimeSec, manages })
    }
  }

  // Uplinks: a port whose address sits in a LAN of another machine.
  for (const m of model.machines) for (const port of m.ports) {
    if (port.role !== "uplink" || !port.address) continue
    const l = lanOf(port.address)
    if (l && l.machine !== m.key) port.lan = l.id
  }
  // The master first, then the others in the order the cluster lists them.
  model.machines.sort((a, b) => Number(b.master) - Number(a.master))
  return model
}
