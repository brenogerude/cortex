import { describe, expect, it } from "vitest"

import type { AgentInfo, AgentLinkRequest, JoinRequest } from "@/lib/types"

import { agentTone, joinedModules, joinError, joinPorts, linkError } from "./agents"

const agent = (over: Partial<AgentInfo>): AgentInfo => ({
  name: "gw", host: "local", address: "127.0.0.1:9443", capabilities: ["network"], simulated: false, linkedAt: "", latencyMs: 1,
  state: "online", cpuPct: 0, memUsedBytes: 0, memTotalBytes: 0, uptimeSec: 0, ...over,
})
const req = (over: Partial<AgentLinkRequest>): AgentLinkRequest => ({ name: "gw", host: "local", port: 9443, capabilities: ["network"], simulated: true, ...over })

describe("agentTone", () => {
  it.each([
    { given: "an online agent", state: "online", tone: "ok", pulse: true },
    { given: "an offline agent", state: "offline", tone: "bad", pulse: true },
    { given: "a starting agent", state: "starting", tone: "warn", pulse: false },
  ])("GIVEN $given: WHEN drawn -> THEN $tone", ({ state, tone, pulse }) => {
    expect(agentTone(agent({ state }))).toMatchObject({ tone, pulse })
  })
})

describe("linkError", () => {
  const testCases = [
    { given: "a valid local agent", when: "checked", then: "no error", r: req({}), want: "" },
    { given: "another machine", when: "checked", then: "it is told to join", r: req({ host: "root@192.168.1.2" }), want: "joins by itself" },
    { given: "a name with capitals", when: "checked", then: "a name error", r: req({ name: "GW" }), want: "Name" },
    { given: "a privileged port", when: "checked", then: "a port error", r: req({ port: 22 }), want: "Port" },
    { given: "no capability", when: "checked", then: "an error", r: req({ capabilities: [] }), want: "capability" },
    { given: "a simulated storage agent", when: "checked", then: "an error", r: req({ capabilities: ["storage"] }), want: "Only network" },
    { given: "a real agent on this machine", when: "checked", then: "an error: the master drives its disks", r: req({ simulated: false }), want: "must be simulated" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ r, want }) => {
    const got = linkError(r)
    if (want === "") expect(got).toBe("")
    else expect(got).toContain(want)
  })
})

const jreq = (over: Partial<JoinRequest>): JoinRequest => ({ name: "pi", port: 9443, ...over })

describe("joinError", () => {
  const testCases = [
    { given: "a valid machine", when: "checked", then: "no error", r: jreq({}), want: "" },
    { given: "a name with capitals", when: "checked", then: "a name error", r: jreq({ name: "Pi" }), want: "Name" },
    { given: "a name too long for its module names", when: "checked", then: "a length error", r: jreq({ name: "a".repeat(25) }), want: "too long" },
    { given: "a privileged port", when: "checked", then: "a port error", r: jreq({ port: 22 }), want: "Port" },
    { given: "a port with no room for the module daemons", when: "checked", then: "a port error", r: jreq({ port: 65534 }), want: "Port" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ r, want }) => {
    const got = joinError(r)
    if (want === "") expect(got).toBe("")
    else expect(got).toContain(want)
  })
})

describe("joinPorts", () => {
  it.each([
    { given: "a node", r: jreq({}), want: "9443-9445" },
  ])("GIVEN $given: WHEN named -> THEN its core and module ports, $want", ({ r, want }) => {
    expect(joinPorts(r)).toBe(want)
  })
})

describe("joinedModules", () => {
  const agents = [
    { name: "pi", capabilities: [] },
    { name: "pi-storage", capabilities: ["storage"] },
    { name: "pi-network", capabilities: ["network"] },
    { name: "pine", capabilities: ["network"] },
  ]
  it.each([
    { given: "a node that detected both modules", node: "pi", want: ["network", "storage"] },
    { given: "a node with its core only", node: "gw", want: [] },
  ])("GIVEN $given: WHEN read -> THEN $want", ({ node, want }) => {
    expect(joinedModules(node, node === "gw" ? [{ name: "gw", capabilities: [] }] : agents)).toEqual(want)
  })
})
