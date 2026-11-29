import { describe, expect, it } from "vitest"

import type { FirewallData, GatewayData, NodeSummary } from "@/lib/types"

import { buildTopology, flowSeconds, MAX_DEVICES } from "./topology"

const node = (name: string, over: Partial<NodeSummary> = {}): NodeSummary => ({
  name, host: name, role: "agent", self: false, capabilities: [], baseline: ["disks", "net"], simulated: false,
  state: "online", latencyMs: 3, cpuPct: 10, memUsedBytes: 1, memTotalBytes: 4, uptimeSec: 9, net: [], ...over,
})
const master = node("local", { self: true, role: "master", hostname: "nas", capabilities: ["storage"] })
const gw = node("gw", { capabilities: ["network"], net: [{ iface: "end1", rxBps: 900_000, txBps: 100_000 }] })
const down = node("nas2", { capabilities: ["storage"], state: "offline" })

const gateway = (over: Partial<GatewayData> = {}): GatewayData => ({
  router: true, links: [{ name: "end1", state: "up" } as GatewayData["links"][number]], hiddenLinks: 0, defaultGateway: "", wanIface: "end1",
  dnsmasq: true, mdns: { installed: true, active: true, enabled: false, name: "", hostname: "" }, autoHeal: { enabled: true, events: [] },
  vpn: { backend: "", containers: [], configured: true, enabled: true, killSwitch: false, address: "", endpoint: "", publicKey: "", linkUp: true, rxBytes: 0, txBytes: 0 },
  policies: [{ name: "phone", address: "10.42.0.20", enabled: true }],
  clients: [
    { ip: "10.42.0.20", mac: "", hostname: "phone", lease: true, reserved: false, reachable: true, via: "" },
    { ip: "10.42.0.30", mac: "", hostname: "tv", lease: true, reserved: false, reachable: true, via: "" },
    { ip: "10.42.0.40", mac: "", hostname: "", lease: false, reserved: false, reachable: false, via: "" },
  ],
  usbIssues: [], forwardRules: true, warnings: [], ...over,
}) as GatewayData
const firewall = { aliases: [], routes: [], builtins: [], applied: true, dropped: 3,
  rules: [{ id: "r1", name: "isolate tv", enabled: true, action: "block", from: "10.42.0.30", to: "any", proto: "any", hits: 3 }] } as unknown as FirewallData

describe("buildTopology", () => {
  const t = buildTopology([master, gw, down], { gw: { gw: gateway(), fw: firewall } })
  const link = (id: string) => t.links.find((l) => l.id === id)
  const testCases = [
    { given: "an online agent", when: "drawn", then: "its gRPC link is ok and shows its latency", check: () => expect(link("grpc:gw")).toMatchObject({ state: "ok", label: "3 ms" }) },
    { given: "an offline agent", when: "drawn", then: "its gRPC link is red", check: () => expect(link("grpc:nas2")).toMatchObject({ state: "bad", label: "offline" }) },
    { given: "a router with traffic on its WAN", when: "drawn", then: "the WAN link flows with that rate", check: () => expect(link("wan:gw")).toMatchObject({ state: "ok", bps: 1_000_000 }) },
    { given: "a device routed through the VPN", when: "drawn", then: "a VPN link", check: () => expect(link("lan:dev:gw:10.42.0.20")).toMatchObject({ kind: "vpn", state: "ok" }) },
    { given: "an isolated device", when: "drawn", then: "a blocked link and a red device", check: () => {
      expect(link("lan:dev:gw:10.42.0.30")).toMatchObject({ state: "blocked", label: "isolated" })
      expect(t.nodes.find((n) => n.id === "dev:gw:10.42.0.30")?.state).toBe("bad")
    } },
    { given: "a device not answering", when: "drawn", then: "an idle link", check: () => expect(link("lan:dev:gw:10.42.0.40")).toMatchObject({ state: "idle" }) },
    { given: "the master", when: "drawn", then: "it sits between the agents", check: () => {
      const xs = ["node:gw", "node:local", "node:nas2"].map((id) => t.nodes.find((n) => n.id === id)!.x)
      expect(xs[0] < xs[1] && xs[1] < xs[2]).toBe(true)
    } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())

  it("GIVEN two routers: WHEN their devices are placed -> THEN each device sits on its router's side", () => {
    const gw2 = node("gw2", { capabilities: ["network"] })
    const d = buildTopology([master, gw, gw2], { gw: { gw: gateway(), fw: null }, gw2: { gw: gateway(), fw: null } })
    const x = (id: string) => d.nodes.find((n) => n.id === id)!.x
    for (const ip of ["10.42.0.20", "10.42.0.30"]) {
      expect(Math.abs(x(`dev:gw:${ip}`) - x("node:gw"))).toBeLessThan(Math.abs(x(`dev:gw:${ip}`) - x("node:gw2")))
      expect(Math.abs(x(`dev:gw2:${ip}`) - x("node:gw2"))).toBeLessThan(Math.abs(x(`dev:gw2:${ip}`) - x("node:gw")))
    }
  })
  it("GIVEN a router whose WAN is down: WHEN drawn -> THEN its WAN link is red and still", () => {
    const d = buildTopology([master, gw], { gw: { gw: gateway({ links: [{ name: "end1", state: "down" } as GatewayData["links"][number]] }), fw: null } })
    expect(d.links.find((l) => l.id === "wan:gw")).toMatchObject({ state: "bad", bps: 0 })
  })
  it("GIVEN more devices than fit: WHEN drawn -> THEN the rest are counted", () => {
    const many = Array.from({ length: MAX_DEVICES + 4 }, (_, i) => ({ ip: `10.42.0.${i + 2}`, mac: "", hostname: "", lease: true, reserved: false, reachable: true, via: "" }))
    const d = buildTopology([master, gw], { gw: { gw: gateway({ clients: many }), fw: null } })
    expect(d.hidden).toBe(4)
    expect(d.nodes.filter((n) => n.kind === "device")).toHaveLength(MAX_DEVICES)
  })
})

describe("flowSeconds", () => {
  it.each([
    { bps: 0, want: 0 },
    { bps: 1_000, want: 2.5 },
    { bps: 1_000_000, want: 1 },
    { bps: 1e12, want: 0.3 },
  ])("GIVEN $bps B/s -> THEN a $want s cycle", ({ bps, want }) => {
    expect(flowSeconds(bps)).toBeCloseTo(want)
  })
})
