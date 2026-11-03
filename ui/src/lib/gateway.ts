// Pure helpers for the Network page. The server validates everything again;
// these only pick sensible defaults and words.
import type { GatewayData, MdnsInfo, NetLink } from "./types"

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
