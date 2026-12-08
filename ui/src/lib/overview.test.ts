import { describe, expect, it } from "vitest"

import type { Health } from "@/lib/cluster-health"
import type { Instance } from "@/lib/node"
import type { Filesystem, NodeSummary, ResourceSnapshot } from "@/lib/types"

import { fillTone, headline, machineReading, storageTotals, usedPct, volumeErrors } from "./overview"

const health = (over: Partial<Health>): Health => ({ label: "Healthy", tone: "ok", down: [], ...over })
const errs = { read: 0, write: 0, flush: 0, corruption: 0, generation: 0 }
const fs = (over: Partial<Filesystem>): Filesystem => ({
  mount: "/mnt/a", uuid: "u", label: "", raidProfile: "single", totalBytes: 100, usedBytes: 0, freeBytes: 100,
  devices: [], disks: [], devErrors: errs, balanceRunning: false, balanceDetail: "", bootMount: "", bootMountStale: false, ...over,
})

describe("headline", () => {
  const testCases = [
    { given: "no snapshot yet", when: "the hero is drawn", then: "it says it is reading", h: health({}), ready: false, want: "Reading the cluster" },
    { given: "a healthy cluster", when: "the hero is drawn", then: "everything is running", h: health({}), ready: true, want: "Everything is running" },
    { given: "one service down", when: "the hero is drawn", then: "it names the service", h: health({ tone: "warn", down: ["storaged"] }), ready: true, want: "storaged is not answering" },
    { given: "two services down", when: "the hero is drawn", then: "it names both", h: health({ tone: "bad", down: ["a", "b"] }), ready: true, want: "a and b are not answering" },
    { given: "three services down", when: "the hero is drawn", then: "it counts them", h: health({ tone: "bad", down: ["a", "b", "c"] }), ready: true, want: "3 services are not answering" },
    { given: "a warning load and nothing down", when: "the hero is drawn", then: "it says running hot", h: health({ tone: "warn" }), ready: true, want: "This machine is running hot" },
    { given: "a critical load and nothing down", when: "the hero is drawn", then: "it says heavy load", h: health({ tone: "bad" }), ready: true, want: "This machine is under heavy load" },
    { given: "one volume with errors", when: "the hero is drawn", then: "it names the volume", h: health({ tone: "bad" }), ready: true, failing: ["BACKUP"], want: "BACKUP has device errors" },
    { given: "two volumes with errors", when: "the hero is drawn", then: "it counts them", h: health({}), ready: true, failing: ["A", "B"], want: "2 volumes have device errors" },
    { given: "a service down and a volume with errors", when: "the hero is drawn", then: "the service comes first", h: health({ tone: "warn", down: ["storaged"] }), ready: true, failing: ["A"], want: "storaged is not answering" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ h, ready, failing, want }) => {
    expect(headline(h, ready, failing)).toBe(want)
  })
})

describe("usedPct and fillTone", () => {
  const testCases = [
    { given: "an empty-sized volume", when: "measured", then: "0 and ok", used: 5, total: 0, pct: 0, tone: "ok" },
    { given: "a half-full volume", when: "measured", then: "50 and ok", used: 50, total: 100, pct: 50, tone: "ok" },
    { given: "a volume three quarters full", when: "measured", then: "75 and warn", used: 75, total: 100, pct: 75, tone: "warn" },
    { given: "a nearly full volume", when: "measured", then: "95 and bad", used: 95, total: 100, pct: 95, tone: "bad" },
    { given: "used above total", when: "measured", then: "capped at 100", used: 120, total: 100, pct: 100, tone: "bad" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ used, total, pct, tone }) => {
    expect(usedPct({ usedBytes: used, totalBytes: total })).toBe(pct)
    expect(fillTone(pct)).toBe(tone)
  })
})

describe("volumeErrors and storageTotals", () => {
  const testCases = [
    { given: "no volumes", when: "summed", then: "all zero", fss: [], want: { used: 0, total: 0, failing: [] }, first: 0 },
    { given: "two clean volumes", when: "summed", then: "bytes add up, none failing", fss: [fs({ usedBytes: 10 }), fs({ usedBytes: 30 })], want: { used: 40, total: 200, failing: [] }, first: 0 },
    { given: "one volume with write and corruption errors", when: "summed", then: "it is named by its label", fss: [fs({ label: "BACKUP", devErrors: { ...errs, write: 2, corruption: 1 } }), fs({})], want: { used: 0, total: 200, failing: ["BACKUP"] }, first: 3 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ fss, want, first }) => {
    expect(storageTotals(fss)).toEqual(want)
    if (fss[0]) expect(volumeErrors(fss[0])).toBe(first)
  })
})

describe("machineReading", () => {
  const snap = {
    status: "ok", uptimeSec: 100, load1: 0.25, load5: 0, load15: 0, cpuTempC: 41,
    cpu: { overallPct: 12, cores: [1, 2, 3, 4] },
    mem: { usedBytes: 25, cacheBytes: 0, buffersBytes: 0, freeBytes: 75, totalBytes: 100 },
    net: [], processes: [], lan: {} as never,
  } as unknown as ResourceSnapshot
  const node = (over: Partial<NodeSummary>): NodeSummary => ({
    name: "pi", role: "agent", self: false, host: "10.42.0.2", capabilities: [], baseline: [], simulated: false, state: "online",
    latencyMs: 1, cpuPct: 40, memUsedBytes: 50, memTotalBytes: 200, uptimeSec: 9, hostUptimeSec: 900, net: [], specs: { cores: 8 } as never, ...over,
  })
  const self: Instance = { key: "local", name: "tc", online: true, node: null }
  const pi: Instance = { key: "10.42.0.2", name: "opi5", online: true, node: "pi" }
  const testCases = [
    { given: "this instance and a snapshot", when: "read", then: "the snapshot with temperature", inst: self, nodes: [], snap,
      want: { cpuPct: 12, memPct: 25, memUsed: 25, memTotal: 100, cores: 4, uptimeSec: 100, load1: 0.25, tempC: 41 } },
    { given: "this instance before the first snapshot", when: "read", then: "nothing", inst: self, nodes: [], snap: null, want: null },
    { given: "a joined machine in the cluster poll", when: "read", then: "its core row, no temperature (older Cortex)", inst: pi,
      nodes: [node({ daemon: "x", cpuPct: 1 }), node({})], snap,
      want: { cpuPct: 40, memPct: 25, memUsed: 50, memTotal: 200, cores: 8, uptimeSec: 900 } },
    { given: "a joined machine that reports its SoC temperature", when: "read", then: "its temperature too", inst: pi,
      nodes: [node({ cpuTempC: 52 })], snap,
      want: { cpuPct: 40, memPct: 25, memUsed: 50, memTotal: 200, cores: 8, uptimeSec: 900, tempC: 52 } },
    { given: "a joined machine with no row yet", when: "read", then: "nothing", inst: pi, nodes: [], snap, want: null },
    { given: "an offline machine", when: "read", then: "nothing", inst: { ...pi, online: false }, nodes: [node({})], snap, want: null },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ inst, nodes, snap: s, want }) => {
    expect(machineReading(inst, nodes, s)).toEqual(want)
  })
})
