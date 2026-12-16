import { describe, expect, it } from "vitest"

import { firewall, nasDisks, nasFs, nasGw, node, nodes, routerGw, views } from "@/lib/topology.fixture"
import type { GatewayData } from "@/lib/types"

import { buildTopology, type Counters, type DisksPeripheral, hubOf } from "./topology"

describe("buildTopology", () => {
  const t = buildTopology(nodes, views)
  const machine = (k: string) => t.machines.find((m) => m.key === k)
  const device = (ip: string) => t.lans[0]?.devices.find((d) => d.ip === ip)
  const disks = t.peripherals.find((p) => p.type === "disks") as DisksPeripheral | undefined
  const testCases = [
    { given: "a master and a node", when: "built", then: "one machine per host, the master first",
      check: () => expect(t.machines.map((m) => [m.key, m.master])).toEqual([["nas", true], ["gw", false]]) },
    { given: "the master's specs", when: "built", then: "its form and model come from the host",
      check: () => expect(machine("nas")).toMatchObject({ form: "desktop", model: "i3-8100 - 8.0 GiB" }) },
    { given: "a process with a capability beside a core", when: "built", then: "a daemon on its host",
      check: () => expect(t.daemons.map((d) => [d.key, d.machine, d.unit])).toEqual([["nas-storage", "nas", "cortex-storaged"], ["gw-network", "gw", "cortex-networkd"]]) },
    { given: "a router's onboard WAN port", when: "built", then: "the WAN with its IP and the port's traffic",
      check: () => expect(t.wan).toMatchObject({ machine: "gw", port: "end1", ip: "203.0.113.7", up: true, rxBps: 900_000, txBps: 100_000 }) },
    { given: "a USB network adapter", when: "built", then: "a peripheral with its product and USB link, not a port",
      check: () => {
        expect(t.peripherals.find((p) => p.id === "nic:gw:enx1")).toMatchObject({ type: "nic", role: "lan", product: "Realtek USB 10/100/1000 LAN", usb: { version: "3.00", mbps: 5000 } })
        expect(machine("gw")?.ports.map((p) => p.id)).toEqual(["end1"])
        expect(machine("gw")?.usb).toEqual([{ id: "nic:gw:enx1", version: "3.00", mbps: 5000 }])
      } },
    { given: "networkd on the router", when: "built", then: "it manages the WAN port, the adapter and the tunnel",
      check: () => expect(t.daemons.find((d) => d.key === "gw-network")?.manages).toEqual(["gw:end1", "nic:gw:enx1", "vpn:gw:vpn0"]) },
    { given: "the router's LAN on the adapter", when: "built", then: "the LAN hangs off the adapter",
      check: () => expect(t.lans[0]).toMatchObject({ id: "lan:gw", on: "nic:gw:enx1", port: "enx1", subnet: "10.42.0.1/24" }) },
    { given: "a device routed through the VPN with traffic", when: "built", then: "it goes out by the VPN",
      check: () => expect(device("10.42.0.20")).toMatchObject({ exit: "vpn", tunnel: "vpn:gw:vpn0", bps: 10_000 }) },
    { given: "a device a firewall rule isolates", when: "built", then: "it is blocked whatever its traffic",
      check: () => expect(device("10.42.0.30")?.exit).toBe("blocked") },
    { given: "a reachable device with no traffic", when: "built", then: "it is idle",
      check: () => expect(device("10.42.0.40")?.exit).toBe("idle") },
    { given: "devices of every exit", when: "built", then: "sorted VPN, WAN, idle, blocked",
      check: () => expect(t.lans[0].devices.map((d) => d.exit)).toEqual(["vpn", "idle", "blocked"]) },
    { given: "the master's port in the router's subnet", when: "built", then: "an uplink into that LAN",
      check: () => expect(machine("nas")?.ports[0]).toMatchObject({ id: "enp1s0", role: "uplink", address: "10.42.0.10", lan: "lan:gw" }) },
    { given: "two USB disks on one hub and an empty bay", when: "built", then: "one enclosure with its pool and the empty slot",
      check: () => expect(disks?.slots.map((s) => [s.dev, s.pool])).toEqual([["sda", "MEDIA"], ["sdb", "MEDIA"], ["", ""]]) },
    { given: "the storage daemon", when: "built", then: "it manages its host's enclosure",
      check: () => expect(t.daemons.find((d) => d.key === "nas-storage")?.manages).toEqual(["usb:nas:8-1"]) },
    { given: "a firewall with drops", when: "built", then: "the drops are counted",
      check: () => expect(t.blocked).toBe(3) },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())
})

describe("buildTopology edge cases", () => {
  const testCases = [
    { given: "a host that has not answered", when: "built", then: "the machine with no ports",
      check: () => {
        const t = buildTopology(nodes, {})
        expect(t.machines.map((m) => m.ports.length)).toEqual([0, 0])
        expect(t.wan).toBeNull()
      } },
    { given: "an offline node", when: "built", then: "its machine is offline and its WAN down",
      check: () => {
        const t = buildTopology(nodes.map((n) => (n.name === "gw" ? { ...n, state: "offline" } : n)), views)
        expect(t.machines.find((m) => m.key === "gw")?.state).toBe("offline")
        expect(t.wan?.up).toBe(false)
      } },
    { given: "a router without traffic counters", when: "built", then: "a reachable device counts as active",
      check: () => {
        const old = { ...routerGw, clients: routerGw.clients.map((c) => ({ ...c, upBps: undefined, downBps: undefined })) } as unknown as GatewayData
        const t = buildTopology(nodes, { ...views, gw: { gw: old, fw: firewall, disks: null, filesystems: null } })
        expect(t.lans[0].devices.find((d) => d.ip === "10.42.0.40")?.exit).toBe("wan")
      } },
    { given: "two reads of the VPN counters a second apart", when: "built", then: "the tunnel rate is the difference",
      check: () => {
        const prev: Counters = {}
        buildTopology(nodes, views, prev, 1000)
        const more = { ...routerGw, vpns: [{ ...routerGw.vpns[0], rxBytes: 6000 }] } as GatewayData
        const t = buildTopology(nodes, { ...views, gw: { ...views.gw, gw: more } }, prev, 2000)
        expect(t.tunnels[0].bps).toBe(5000)
      } },
    { given: "a VPN that is off", when: "built", then: "it has no tunnel",
      check: () => {
        const off = { ...routerGw, vpns: [{ ...routerGw.vpns[0], enabled: false }] } as GatewayData
        expect(buildTopology(nodes, { ...views, gw: { ...views.gw, gw: off } }).tunnels).toEqual([])
      } },
    { given: "a lone node with no router", when: "built", then: "no WAN, LAN or tunnel",
      check: () => {
        const t = buildTopology([node("solo", { self: true, role: "master" })], { solo: { gw: nasGw, fw: null, disks: nasDisks, filesystems: nasFs } })
        expect([t.wan, t.lans.length, t.tunnels.length]).toEqual([null, 0, 0])
      } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())
})

describe("hubOf", () => {
  it.each([
    { given: "a device behind a hub", port: "8-1.4", want: "8-1" },
    { given: "a device two hubs deep", port: "2-1.3.2", want: "2-1.3" },
    { given: "a device on a root port", port: "2-1", want: "2-1" },
  ])("GIVEN $given: WHEN grouped -> THEN $want", ({ port, want }) => expect(hubOf(port)).toBe(want))
})
