import { describe, expect, it } from "vitest"

import type { NodeInfo, NodeSummary } from "@/lib/types"

import { groupHosts, hostTitle, instances, storageInstance, navEntry, type NavEntry, nodeTitle, pickHost, resolveSection, routeHost, sectionHosts, sectionPlace, type SectionPlace } from "./node"

const local = (name: string) => ({ name, location: "local", available: true })
const master: NodeInfo = { role: "master", hostname: "nas", capabilities: [local("network"), local("storage")], baseline: ["disks"] }
const storageMaster: NodeInfo = {
  role: "master",
  hostname: "nas",
  capabilities: [{ name: "network", location: "remote", available: false }, local("storage")],
  baseline: ["disks"],
}
const linkedMaster: NodeInfo = {
  role: "master",
  hostname: "nas",
  capabilities: [{ name: "network", location: "remote", node: "gw", available: true }, local("storage")],
  baseline: ["disks"],
}
const netAgent: NodeInfo = { role: "agent", hostname: "router", capabilities: [local("network")], baseline: ["disks"] }
const simAgent: NodeInfo = { role: "agent", hostname: "router", capabilities: [local("network")], baseline: [] }

describe("sectionPlace", () => {
  const testCases: { given: string; when: string; then: SectionPlace; node: NodeInfo | null; section: string }[] = [
    { given: "the node is not known yet", when: "Disks is drawn", then: "local", node: null, section: "disks" },
    { given: "a master with every capability", when: "Network is drawn", then: "local", node: master, section: "network" },
    { given: "a storage-only master", when: "Network is drawn", then: "unlinked", node: storageMaster, section: "network" },
    { given: "a master with a linked network agent", when: "Network is drawn", then: "remote", node: linkedMaster, section: "network" },
    { given: "a network agent", when: "Backup is drawn", then: "absent", node: netAgent, section: "backup" },
    { given: "a network agent", when: "a core section is drawn", then: "local", node: netAgent, section: "services" },
    { given: "a network agent", when: "Nodes is drawn", then: "local", node: netAgent, section: "nodes" },
    { given: "a network agent", when: "Topology is drawn", then: "absent", node: netAgent, section: "topology" },
    { given: "a network agent with real disks", when: "Disks is drawn", then: "local", node: { ...netAgent, baseline: ["disks"] }, section: "disks" },
    { given: "a simulated agent (no real disks)", when: "Disks is drawn", then: "absent", node: simAgent, section: "disks" },
    { given: "a storage-only master with its host network", when: "Network is drawn", then: "local", node: { ...storageMaster, baseline: ["disks", "net"] }, section: "network" },
    { given: "a master whose network daemon is stopped", when: "Network is drawn", then: "stopped", node: { ...storageMaster, capabilities: [{ name: "network", location: "remote", nodes: ["networkd"], available: false }, local("storage")] }, section: "network" },
    { given: "a storage agent with its host network", when: "Network is drawn", then: "local", node: { role: "agent", hostname: "nas2", capabilities: [local("storage")], baseline: ["disks", "net"] }, section: "network" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ node, section, then }) => {
    expect(sectionPlace(node, section)).toBe(then)
  })
})

describe("navEntry", () => {
  const stoppedNet = { name: "network", location: "remote", nodes: ["networkd"], available: false }
  const stoppedStore = { name: "storage", location: "remote", nodes: ["storaged"], available: false }
  const testCases: { given: string; when: string; then: string; node: NodeInfo | null; section: string; want: Pick<NavEntry, "tag" | "clickable"> }[] = [
    { given: "the node is not known yet", when: "Backup is drawn", then: "plain, clickable", node: null, section: "backup", want: { tag: "", clickable: true } },
    { given: "a master whose containers daemon is stopped", when: "Containers is drawn", then: "disabled", section: "containers", want: { tag: "disabled", clickable: false },
      node: { ...master, capabilities: [{ name: "containers", location: "remote", nodes: ["containersd"], available: false }] } },
    { given: "a master with every module", when: "Storage is drawn", then: "plain, clickable", node: master, section: "storage", want: { tag: "", clickable: true } },
    { given: "a master no node exports storage to", when: "Backup is drawn", then: "missing, not clickable",
      node: { ...master, capabilities: [local("network"), { name: "storage", location: "remote", available: false }] }, section: "backup", want: { tag: "missing", clickable: false } },
    { given: "a master whose storage daemon is stopped", when: "Shared Folders is drawn", then: "disabled, not clickable",
      node: { ...master, capabilities: [local("network"), stoppedStore] }, section: "shared-folder", want: { tag: "disabled", clickable: false } },
    { given: "a master whose network daemon is stopped, with its host network", when: "Network is drawn", then: "basic, still clickable",
      node: { ...storageMaster, baseline: ["disks", "net"], capabilities: [stoppedNet, local("storage")] }, section: "network", want: { tag: "basic", clickable: true } },
    { given: "a master with no network module, with its host network", when: "Network is drawn", then: "basic (WAN only), clickable",
      node: { ...storageMaster, baseline: ["disks", "net"], capabilities: [local("storage")] }, section: "network", want: { tag: "basic", clickable: true } },
    { given: "a master whose network daemon is stopped", when: "Firewall is drawn", then: "disabled, not clickable",
      node: { ...storageMaster, baseline: ["disks", "net"], capabilities: [stoppedNet, local("storage")] }, section: "firewall", want: { tag: "disabled", clickable: false } },
    { given: "a master", when: "a core section is drawn", then: "plain, clickable", node: storageMaster, section: "scheduler", want: { tag: "", clickable: true } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ node, section, want }) => {
    const got = navEntry(node, section)
    expect({ tag: got.tag, clickable: got.clickable }).toEqual(want)
    expect(got.hint === "").toBe(want.tag === "")
  })
})

const node = (name: string, over: Partial<NodeSummary> = {}): NodeSummary => ({
  name, host: name, role: "agent", self: false, capabilities: [], baseline: [], simulated: false,
  state: "online", latencyMs: 1, cpuPct: 0, memUsedBytes: 0, memTotalBytes: 0, uptimeSec: 0, net: [], ...over,
})
// The master's host: the master (host baseline) and its two daemons.
const self = node("local", { host: "local", self: true, role: "master", hostname: "nas", baseline: ["disks", "net"] })
const networkd = node("networkd", { host: "local", daemon: "cortex-networkd", hostname: "nas", capabilities: ["network"], baseline: ["net"] })
const storaged = node("storaged", { host: "local", daemon: "cortex-storaged", hostname: "nas", capabilities: ["storage"] })
// Another host: a standalone network daemon (its own baseline too).
const router = node("gw", { host: "192.168.1.2", hostname: "router", capabilities: ["network"], baseline: ["disks", "net"] })
const sim = node("sim", { host: "sim:sim", simulated: true, capabilities: ["network"], baseline: ["net"], state: "offline" })
const stopped = (n: NodeSummary): NodeSummary => ({ ...n, state: "offline" })
const all = [self, networkd, storaged, router, sim]

describe("groupHosts", () => {
  it("GIVEN a master with two daemons and two other nodes: WHEN grouped -> THEN one host per machine, the master's first", () => {
    const hosts = groupHosts([router, networkd, self, storaged, sim])
    expect(hosts.map((h) => [h.key, h.members.map((m) => m.name)])).toEqual([
      ["local", ["networkd", "local", "storaged"]],
      ["192.168.1.2", ["gw"]],
      ["sim:sim", ["sim"]],
    ])
    expect(hosts.map(hostTitle)).toEqual(["nas (Master Node)", "router (Gateway Node)", "sim (Gateway Node)"])
  })
})

describe("sectionHosts", () => {
  const testCases = [
    { given: "a master host and two gateways", when: "Network is drawn", then: "every host", section: "network", want: ["local", "192.168.1.2", "sim:sim"] },
    { given: "a master host and two gateways", when: "Storage is drawn", then: "the host with a storage daemon", section: "storage", want: ["local"] },
    { given: "a master host and two gateways", when: "Disks is drawn", then: "the hosts with real disks", section: "disks", want: ["local", "192.168.1.2"] },
    { given: "a master host and two gateways", when: "Services is drawn", then: "every host", section: "services", want: ["local", "192.168.1.2", "sim:sim"] },
    { given: "a master host and two gateways", when: "System Health is drawn", then: "every host (its stream is relayed)", section: "system-health", want: ["local", "192.168.1.2", "sim:sim"] },
    { given: "a master host and two gateways", when: "Topology is drawn", then: "no selector", section: "topology", want: [] },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ section, want }) => {
    expect(sectionHosts(all, section).map((h) => h.key)).toEqual(want)
  })
})

describe("resolveSection", () => {
  const host = (members: NodeSummary[]) => groupHosts(members)[0]
  const testCases = [
    { given: "the master host with its network daemon up", when: "Network is shown", then: "the daemon serves it", members: [self, networkd], section: "network",
      want: { target: "networkd", degraded: false, stopped: "" } },
    { given: "the master host with its network daemon stopped", when: "Network is shown", then: "the master's host network fills in, degraded", members: [self, stopped(networkd)], section: "network",
      want: { target: "local", degraded: true, stopped: "cortex-networkd" } },
    { given: "the master host with its network daemon stopped", when: "Firewall is shown", then: "nothing to fall back to: stopped", members: [self, stopped(networkd)], section: "firewall",
      want: { target: null, degraded: false, stopped: "cortex-networkd" } },
    { given: "the master host with its storage daemon stopped", when: "Storage is shown", then: "stopped, no fallback", members: [self, stopped(storaged)], section: "storage",
      want: { target: null, degraded: false, stopped: "cortex-storaged" } },
    { given: "the master host without a network daemon", when: "Network is shown", then: "the host network, not degraded", members: [self], section: "network",
      want: { target: "local", degraded: false, stopped: "" } },
    { given: "the master host", when: "Disks is shown", then: "the master owns the disks", members: [self, networkd, storaged], section: "disks",
      want: { target: "local", degraded: false, stopped: "" } },
    { given: "the master host", when: "Services is shown", then: "the master answers for its host", members: [self, networkd], section: "services",
      want: { target: "local", degraded: false, stopped: "" } },
    { given: "another host's standalone node", when: "Services is shown", then: "the node answers", members: [router], section: "services",
      want: { target: "gw", degraded: false, stopped: "" } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ members, section, want }) => {
    expect(resolveSection(host(members), section)).toEqual(want)
  })
})

describe("pickHost", () => {
  const hosts = groupHosts(all)
  const testCases = [
    { given: "no candidate", when: "picked", then: "null", candidates: [], stored: null, section: "network", want: null },
    { given: "a stored pick still listed", when: "picked", then: "the stored pick", candidates: hosts, stored: "192.168.1.2", section: "network", want: "192.168.1.2" },
    { given: "a stored pick that was unlinked", when: "Network is picked", then: "the master's host, whose daemon runs", candidates: hosts, stored: "gone", section: "network", want: "local" },
    { given: "the master's network daemon stopped", when: "Network is picked", then: "the host whose router answers", candidates: groupHosts([self, stopped(networkd), router]), stored: null, section: "network", want: "192.168.1.2" },
    { given: "no router answers anywhere", when: "Network is picked", then: "the master's host", candidates: groupHosts([self, stopped(networkd)]), stored: null, section: "network", want: "local" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ candidates, stored, section, want }) => {
    expect(pickHost(candidates, stored, section)).toBe(want)
  })
})

describe("routeHost", () => {
  const hosts = groupHosts(all)
  const nodeOnly = groupHosts([router])
  const testCases = [
    { given: "no host list yet", when: "?instance=router is read", then: "nothing picked, the URL kept", candidates: [], param: "router", want: { key: null, param: "router" } },
    { given: "the master and gateways", when: "no instance is named", then: "this instance, no parameter", candidates: hosts, param: null, want: { key: "local", param: null } },
    { given: "the master and gateways", when: "?instance=router is read", then: "the router host", candidates: hosts, param: "router", want: { key: "192.168.1.2", param: "router" } },
    { given: "the master and gateways", when: "the router is named by its key", then: "the router, renamed in the URL", candidates: hosts, param: "192.168.1.2", want: { key: "192.168.1.2", param: "router" } },
    { given: "the master and gateways", when: "?instance=nas names this instance", then: "this instance, the parameter dropped", candidates: hosts, param: "nas", want: { key: "local", param: null } },
    { given: "the master and gateways", when: "an unknown instance is named", then: "this instance, the parameter dropped", candidates: hosts, param: "gone", want: { key: "local", param: null } },
    { given: "a section only a node serves", when: "no instance is named", then: "the node, named in the URL", candidates: nodeOnly, param: null, want: { key: "192.168.1.2", param: "router" } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ candidates, param, want }) => {
    expect(routeHost(candidates, param, "network")).toEqual(want)
  })
})

describe("nodeTitle", () => {
  it.each([
    { given: "a node on another host", n: router, want: "gw" },
    { given: "a daemon of the master's host", n: networkd, want: "cortex-networkd" },
    { given: "the master", n: self, want: "nas" },
    { given: "a master without a host name", n: { ...self, hostname: "" }, want: "master" },
  ])("GIVEN $given -> THEN '$want'", ({ n, want }) => {
    expect(nodeTitle(n)).toBe(want)
  })
})

// A joined machine: its core and its storage daemon on one host.
const piCore = node("pi", { host: "10.42.0.2", hostname: "opi5", node: "pi", baseline: ["disks", "net"] })
const piStorage = node("pi-storage", { host: "10.42.0.2", hostname: "opi5", node: "pi", capabilities: ["storage"] })

describe("instances", () => {
  const testCases = [
    { given: "no /api/nodes (a node's own UI)", nodes: [] as NodeSummary[], then: "this instance alone", want: [{ name: "here", node: null }] },
    { given: "the master and a joined machine", nodes: [self, networkd, piCore, piStorage], then: "the master first, then the machine by its core",
      want: [{ name: "nas", node: null }, { name: "opi5", node: "pi" }] },
  ]
  it.each(testCases)("GIVEN $given: WHEN listed -> THEN $then", ({ nodes, want }) => {
    expect(instances(nodes, "here").map(({ name, node }) => ({ name, node }))).toEqual(want)
  })
})

describe("storageInstance", () => {
  const testCases = [
    { given: "no /api/nodes (a node's own UI)", nodes: [] as NodeSummary[], then: "this instance", want: "here" },
    { given: "storage only on a joined machine", nodes: [self, networkd, piCore, piStorage], then: "that machine", want: "opi5" },
    { given: "storage beside the master", nodes: [self, storaged], then: "the master", want: "nas" },
    { given: "no machine with storage", nodes: [self, networkd], then: "none", want: null },
  ]
  it.each(testCases)("GIVEN $given: WHEN the storage card is tagged -> THEN $then", ({ nodes, want }) => {
    expect(storageInstance(nodes, "here")?.name ?? null).toBe(want)
  })
})
