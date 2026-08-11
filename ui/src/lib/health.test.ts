import { describe, expect, it } from "vitest"

import { filterProcesses, NO_FILTER, pushWindow, type ProcFilter } from "./health"
import type { ProcInfo } from "./types"

describe("pushWindow", () => {
  const testCases = [
    { given: "an empty window", when: "a value arrives", buf: [], value: 5, size: 3, then: [5] },
    { given: "a half-full window", when: "a value arrives", buf: [1, 2], value: 3, size: 3, then: [1, 2, 3] },
    { given: "a full window", when: "a value arrives", buf: [1, 2, 3], value: 4, size: 3, then: [2, 3, 4] },
    { given: "an over-full window", when: "the size shrank", buf: [1, 2, 3, 4], value: 5, size: 2, then: [4, 5] },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN oldest drops left, newest appends right", ({ buf, value, size, then }) => {
    const before = [...buf]
    expect(pushWindow(buf, value, size)).toEqual(then)
    expect(buf).toEqual(before)
  })
})

describe("filterProcesses", () => {
  const p = (pid: number, name: string, cpuPct: number, memPct: number): ProcInfo => ({
    pid, name, cpuPct, memPct, rssBytes: 0, kernel: false,
  })
  const procs = [p(412, "smbd", 6.4, 1.1), p(41, "nmbd", 0.1, 0.4), p(902, "cortex", 2, 0.5), p(1322, "sshd", 0, 0.1)]
  const testCases: { given: string; filter: Partial<ProcFilter>; then: number[] }[] = [
    { given: "no filter", filter: {}, then: [412, 902, 41, 1322] },
    { given: "a name substring", filter: { query: "MBD" }, then: [412, 41] },
    { given: "an exact PID", filter: { query: "41" }, then: [41] },
    { given: "a minimum CPU", filter: { minCpu: 2 }, then: [412, 902] },
    { given: "a minimum memory and memory sort", filter: { minMem: 0.4, sort: "mem" }, then: [412, 902, 41] },
    { given: "filters nothing matches", filter: { query: "nginx" }, then: [] },
  ]
  it.each(testCases)("GIVEN $given: WHEN filtered -> THEN matching rows in order", ({ filter, then }) => {
    expect(filterProcesses(procs, { ...NO_FILTER, ...filter }).map((x) => x.pid)).toEqual(then)
  })
})
