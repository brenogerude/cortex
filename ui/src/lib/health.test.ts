import { describe, expect, it } from "vitest"

import { activeFilters, filterProcesses, NO_FILTER, paginate, pushWindow, type ProcFilter } from "./health"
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
    { given: "a name sort", filter: { sort: "name" }, then: [902, 41, 412, 1322] },
    { given: "a PID sort", filter: { sort: "pid" }, then: [41, 412, 902, 1322] },
  ]
  it.each(testCases)("GIVEN $given: WHEN filtered -> THEN matching rows in order", ({ filter, then }) => {
    expect(filterProcesses(procs, { ...NO_FILTER, ...filter }).map((x) => x.pid)).toEqual(then)
  })
})

describe("activeFilters", () => {
  const testCases: { given: string; filter: Partial<ProcFilter>; then: number }[] = [
    { given: "no filter", filter: {}, then: 0 },
    { given: "only a sort", filter: { sort: "mem" }, then: 0 },
    { given: "a blank search", filter: { query: "  " }, then: 0 },
    { given: "search and both floors", filter: { query: "smb", minCpu: 1, minMem: 2 }, then: 3 },
  ]
  it.each(testCases)("GIVEN $given: WHEN counted -> THEN $then", ({ filter, then }) => {
    expect(activeFilters({ ...NO_FILTER, ...filter })).toBe(then)
  })
})

describe("paginate", () => {
  const rows = Array.from({ length: 23 }, (_, i) => i)
  const testCases = [
    { given: "23 rows", when: "page 0 of 10", page: 0, then: { page: 0, pages: 3, from: 1, to: 10, first: 0 } },
    { given: "23 rows", when: "the last page", page: 2, then: { page: 2, pages: 3, from: 21, to: 23, first: 20 } },
    { given: "23 rows", when: "a page past the end", page: 9, then: { page: 2, pages: 3, from: 21, to: 23, first: 20 } },
    { given: "no rows", when: "page 0", page: 0, then: { page: 0, pages: 1, from: 0, to: 0, first: undefined } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN the page is clamped and counted", ({ page, then }) => {
    const r = paginate(page === 0 && then.pages === 1 ? [] : rows, page, 10)
    expect({ page: r.page, pages: r.pages, from: r.from, to: r.to, first: r.rows[0] }).toEqual(then)
  })
})
