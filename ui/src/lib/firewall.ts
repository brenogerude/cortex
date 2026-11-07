import type { FirewallConfig, FirewallData, FwRule } from "@/lib/types"

// The editable part of the firewall page (what PUT replaces as a whole).
export function configOf(d: FirewallData): FirewallConfig {
  return { aliases: d.aliases, rules: d.rules, routes: d.routes }
}

// ISOLATE_PREFIX names the rules the device switch adds, so they read as
// such in the rule list too.
export const ISOLATE_PREFIX = "isolate "

// isolationRule cuts one LAN device off the network: every new connection
// it starts through the router is dropped (replies to others still pass).
export function isolationRule(ip: string, label: string): FwRule {
  return { id: "", name: ISOLATE_PREFIX + (label || ip), enabled: true, action: "block", from: ip, to: "any", proto: "any", hits: 0 }
}

// isolationOf is the enabled rule that isolates ip, if any.
export function isolationOf(rules: FwRule[], ip: string): FwRule | undefined {
  return rules.find((r) => r.enabled && r.action === "block" && r.from === ip && (r.to === "any" || r.to === "") && (r.proto === "any" || r.proto === ""))
}

// withIsolation switches a device's isolation on or off in a config.
export function withIsolation(c: FirewallConfig, ip: string, label: string, on: boolean): FirewallConfig {
  const rest = c.rules.filter((r) => !(r.action === "block" && r.from === ip && (r.to === "any" || r.to === "") && (r.proto === "any" || r.proto === "")))
  // Isolation goes first: an allow rule above it must not let the device out.
  return { ...c, rules: on ? [isolationRule(ip, label), ...rest] : rest }
}

// moveRule moves rule i up (-1) or down (+1); first match wins, so order is
// meaning.
export function moveRule(rules: FwRule[], i: number, by: -1 | 1): FwRule[] {
  const j = i + by
  if (j < 0 || j >= rules.length) return rules
  const out = rules.slice()
  ;[out[i], out[j]] = [out[j], out[i]]
  return out
}

// ruleText reads a rule as one line: "block kids -> any tcp 80,443".
export function ruleText(r: FwRule): string {
  const what = r.proto && r.proto !== "any" ? ` ${r.proto}${r.ports ? " " + r.ports : ""}` : ""
  return `${r.action} ${r.from || "any"} -> ${r.to || "any"}${what}`
}

const IP = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/
const NAME = /^[a-z][a-z0-9-]{0,31}$/
const PORTS = /^\d{1,5}(:\d{1,5})?(,\d{1,5}(:\d{1,5})?)*$/

// isAddress is an IPv4 address or subnet.
export function isAddress(v: string): boolean {
  const [ip, bits, extra] = v.split("/")
  if (extra !== undefined || !IP.test(ip)) return false
  return bits === undefined || (/^\d{1,2}$/.test(bits) && Number(bits) <= 32)
}

// endError checks a rule end against the aliases (the server checks again).
export function endError(end: string, aliases: string[], hasLan: boolean): string {
  if (end === "" || end === "any") return ""
  if (end === "lan") return hasLan ? "" : "\"lan\" needs a LAN set up"
  if (aliases.includes(end) || isAddress(end)) return ""
  return `${end} is neither an alias nor an address`
}

// ruleError checks a rule form before it is sent.
export function ruleError(r: FwRule, aliases: string[], hasLan: boolean): string {
  const e = endError(r.from, aliases, hasLan) || endError(r.to, aliases, hasLan)
  if (e) return e
  if (r.ports && r.proto !== "tcp" && r.proto !== "udp") return "Ports need tcp or udp."
  if (r.ports && !PORTS.test(r.ports)) return "Ports look like 80,443 or 8000:8100."
  return ""
}

// aliasError checks an alias form; members come as typed (comma or newline).
export function aliasError(name: string, members: string[], taken: string[]): string {
  if (!NAME.test(name) || name === "any" || name === "lan") return "Name: lowercase letters, digits and dashes (not any or lan)."
  if (taken.includes(name)) return `An alias named ${name} exists.`
  if (members.length === 0) return "Add at least one address."
  const bad = members.find((m) => !isAddress(m))
  return bad ? `${bad} is not an IPv4 address or subnet.` : ""
}

// splitMembers turns a typed list into members.
export function splitMembers(text: string): string[] {
  return text.split(/[\s,]+/).map((m) => m.trim()).filter(Boolean)
}
