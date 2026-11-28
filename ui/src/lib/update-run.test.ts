import { describe, expect, it } from "vitest"

import { advanceRun, elapsed, startRun, UPDATE_TIMEOUT_MS, type UpdateRun } from "@/lib/update-run"
import type { NodeSummary } from "@/lib/types"

const core = (over: Partial<NodeSummary> = {}): NodeSummary => ({
  name: "opi5", host: "10.42.0.2", role: "agent", self: false, capabilities: [], baseline: [], simulated: false,
  state: "online", latencyMs: 1, cpuPct: 0, memUsedBytes: 0, memTotalBytes: 0, uptimeSec: 3600, net: [], build: "old", ...over,
})
const storage = (over: Partial<NodeSummary> = {}): NodeSummary => core({ name: "opi5-storage", node: "opi5", capabilities: ["storage"], ...over })
const restarting = (): UpdateRun => ({ ...startRun("opi5", core(), 0), phase: "restarting", programs: ["cortex-core"] })

describe("advanceRun", () => {
  const cases = [
    { given: "the core still on the old build, not restarted", when: "read 5s in", then: "still restarting",
      read: core(), at: 5_000, phase: "restarting" },
    { given: "the core offline while it restarts", when: "read 5s in", then: "still restarting",
      read: core({ state: "offline" }), at: 5_000, phase: "restarting" },
    { given: "the core back on a new build", when: "read", then: "done",
      read: core({ build: "new", uptimeSec: 3 }), at: 8_000, phase: "done" },
    { given: "the core restarted on the same build (a re-update)", when: "read", then: "done",
      read: core({ uptimeSec: 3 }), at: 8_000, phase: "done" },
    { given: "the core back but the master still holds another build", when: "read", then: "not done yet",
      read: core({ build: "new", uptimeSec: 3, updateAvailable: true }), at: 8_000, phase: "restarting" },
    { given: "the core never back", when: "the timeout passes", then: "failed: not back",
      read: core({ state: "offline" }), at: UPDATE_TIMEOUT_MS + 1, phase: "failed", error: /not back/ },
    { given: "the core online on the old build", when: "the timeout passes", then: "failed: old build",
      read: core(), at: UPDATE_TIMEOUT_MS + 1, phase: "failed", error: /old build/ },
    { given: "the core back but its storage module still behind", when: "read", then: "not done yet",
      read: core({ build: "new", uptimeSec: 3 }), parts: [storage({ updateAvailable: true })], at: 8_000, phase: "restarting" },
    { given: "the core and its storage module both back on the new build", when: "read", then: "done",
      read: core({ build: "new", uptimeSec: 3 }), parts: [storage({ build: "new" })], at: 8_000, phase: "done" },
    { given: "the core back, its storage module never restarted", when: "the timeout passes", then: "failed, naming the module",
      read: core({ build: "new", uptimeSec: 3 }), parts: [storage({ updateAvailable: true })], at: UPDATE_TIMEOUT_MS + 1, phase: "failed", error: /opi5-storage still runs the old build/ },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ read, parts, at, phase, error }) => {
    const next = advanceRun(restarting(), read, at, parts ?? [read])
    expect(next.phase).toBe(phase)
    if (error) expect(next.error).toMatch(error)
  })
})

describe("elapsed", () => {
  const cases = [
    { given: "a run 12s in", when: "shown", then: "12s", run: startRun("opi5", core(), 0), now: 12_000, want: "12s" },
    { given: "a run that ended after 65s", when: "shown later", then: "1m 05s",
      run: { ...startRun("opi5", core(), 0), endedAt: 65_000 }, now: 999_000, want: "1m 05s" },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ run, now, want }) => {
    expect(elapsed(run, now)).toBe(want)
  })
})
