// Pure helpers for the Network page. The server validates everything again;
// these only pick sensible defaults and words.
import { ViaWan, type GatewayData, type LanConfig, type MdnsInfo, type NetBus, type NetLink, type VpnInfo } from "./types"

// ipv4ToInt / overlaps work on "a.b.c.d/n" strings.
function ipv4ToInt(ip: string): number | null {
  const p = ip.split(".").map(Number)
  if (p.length !== 4 || p.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) return null
  return ((p[0] << 24) >>> 0) + (p[1] << 16) + (p[2] << 8) + p[3]
}

function parseCidr(cidr: string): { base: number; bits: number } | null {
  const [ip, b] = cidr.split("/")
  const n = ipv4ToInt(ip ?? "")
  const bits = Number(b)
  if (n === null || !Number.isInteger(bits) || bits < 0 || bits > 32) return null
  const mask = bits === 0 ? 0 : (~0 << (32 - bits)) >>> 0
  return { base: (n & mask) >>> 0, bits }
}

export function cidrOverlaps(a: string, b: string): boolean {
  const x = parseCidr(a)
  const y = parseCidr(b)
  if (!x || !y) return false
  const bits = Math.min(x.bits, y.bits)
  const mask = bits === 0 ? 0 : (~0 << (32 - bits)) >>> 0
  return ((x.base & mask) >>> 0) === ((y.base & mask) >>> 0)
}

// SUBNETS are offered in order; the first that clashes with nothing wins.
const SUBNETS = ["10.42.0.1/24", "10.43.0.1/24", "192.168.50.1/24", "172.31.200.1/24"]

// suggestLanAddress picks a router address whose subnet overlaps no address
// already on the box (WAN, Docker bridges, the tunnel).
export function suggestLanAddress(taken: string[]): string {
  return SUBNETS.find((s) => !taken.some((t) => cidrOverlaps(s, t))) ?? SUBNETS[0]
}

// inSubnet says whether ip is inside the LAN prefix (router address/len).
export function inSubnet(ip: string, cidr: string): boolean {
  return ipv4ToInt(ip) !== null && cidrOverlaps(`${ip}/32`, cidr)
}

export const KIND_LABEL: Record<string, string> = {
  ethernet: "Ethernet",
  "usb-ethernet": "USB Ethernet",
  wireguard: "WireGuard",
  bridge: "Bridge",
  other: "Virtual",
}

export const ROLE_LABEL: Record<string, string> = { wan: "WAN", lan: "LAN", vpn: "VPN" }

// dnsPath reads where the LAN's names are looked up: "10.42.0.1 -> adguard
// (172.18.0.53)", or the servers the devices ask themselves.
export function dnsPath(l: LanConfig): string {
  const dns = l.dns.join(", ")
  if (!l.localDns) return dns
  const to = !l.dnsContainer ? dns : l.dnsOnBackup ? `${dns} (backup of ${l.dnsContainer})` : `${l.dnsContainer} (${dns})`
  return `${l.address.split("/")[0]} -> ${to}`
}

// lanCandidates are the interfaces the server would accept as the LAN.
export function lanCandidates(d: GatewayData): NetLink[] {
  return d.links.filter((l) => !l.lanBlocked || l.role === "lan")
}

// secondsLeft is the whole seconds until an RFC 3339 deadline, never below 0.
export function secondsLeft(deadline: string, now: number = Date.now()): number {
  return Math.max(0, Math.ceil((Date.parse(deadline) - now) / 1000))
}

// formatSpeed renders a link speed: 1000 -> "1 Gb/s", 100 -> "100 Mb/s".
export function formatSpeed(mbps: number): string {
  if (mbps <= 0) return ""
  return mbps >= 1000 ? `${mbps / 1000} Gb/s` : `${mbps} Mb/s`
}

// mdnsUrl is the address the server answers on by name, with this page's port.
export function mdnsUrl(m: MdnsInfo, port = typeof window === "undefined" ? "" : window.location.port): string {
  const name = m.enabled ? m.name : m.hostname || m.name
  return `http://${name}.local${port ? `:${port}` : ""}`
}

// busLabel is the short bus tag of a port: the negotiated link ("PCIe 3.0 x1",
// "USB 3.2 Gen 1"), or where a built-in port sits ("Chipset", "SoC").
export function busLabel(b: NetBus): string {
  if (b.bus === "PCI") return "Chipset"
  if (b.bus === "SoC" || b.bus === "SDIO") return b.bus
  return b.standard || b.bus
}

// busSlowerText says why a port's bus is below what the device supports.
export function busSlowerText(b: NetBus): string {
  if (!b.slower) return ""
  if (b.bus === "USB") return `This USB 3 adapter runs at ${b.standard}. Plug it into a USB 3 port, without a USB 2 hub or cable in between.`
  return `The card supports ${b.max} but runs at ${b.standard}. Move it to a faster slot to get its full bandwidth.`
}

// SELECT_CLASS dresses a native select like the other fields.
export const SELECT_CLASS =
  "h-9 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50 disabled:opacity-50"

// vpnState is one VPN's state as a phrase, with its badge tone.
export function vpnState(v: VpnInfo): { tone: "ok" | "bad" | "idle"; label: string } {
  if (!v.enabled) return { tone: "idle", label: "Off" }
  if (v.container && !v.container.running) return { tone: "bad", label: "Stopped" }
  return v.linkUp ? { tone: "ok", label: "Connected" } : { tone: "bad", label: "No tunnel" }
}

// turnsOff are the VPNs that turning on this one turns off: one that runs
// alone (a WireGuard config, a container on the host's network) is never on
// beside another.
export function turnsOff(d: GatewayData, id: string, exclusive: boolean): VpnInfo[] {
  return d.vpns.filter((v) => v.enabled && v.id !== id && (exclusive || v.exclusive))
}

// exitOf is the VPN a LAN device goes out by, undefined for the WAN: its own
// route, or the whole LAN's while it has none or its VPN is off.
export function exitOf(d: GatewayData, address: string): VpnInfo | undefined {
  const on = (id: string) => d.vpns.find((v) => v.id === id && v.enabled)
  const own = d.policies.find((p) => p.address === address)?.vpn
  return own === ViaWan ? undefined : (own && on(own)) || on(d.lanVpn)
}

// routeChoices are the routes a device can be given, "" first: what the rest
// of the LAN does.
export function routeChoices(d: GatewayData, own = ""): { value: string; label: string }[] {
  const lan = d.vpns.find((v) => v.id === d.lanVpn)
  const out = [{ value: "", label: lan ? `As the LAN (${lan.name})` : "WAN" }]
  if (lan || own === ViaWan) out.push({ value: ViaWan, label: "Always WAN" })
  return [...out, ...d.vpns.map((v) => ({ value: v.id, label: v.enabled ? v.name : `${v.name} (off)` }))]
}
