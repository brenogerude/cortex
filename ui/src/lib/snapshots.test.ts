import { describe, expect, it } from "vitest"

import { coverageText, newPolicy, policyOfSnapshot, policyState, scheduleText } from "@/lib/snapshots"
import type { SnapshotPolicy } from "@/lib/types"

const p = (over: Partial<SnapshotPolicy>): SnapshotPolicy => ({ ...newPolicy("/mnt/PROBOX/media"), id: "a1", mount: "/mnt/PROBOX", subvolume: true, ...over })

describe("scheduleText", () => {
  const testCases = [
    { given: "every 1 hour", when: "it is named", then: "no hour is shown", policy: { every: 1, unit: "hours", hour: 3 }, want: "Every hour" },
    { given: "every 6 hours", when: "it is named", then: "the count is plural", policy: { every: 6, unit: "hours", hour: 3 }, want: "Every 6 hours" },
    { given: "every 2 weeks at 03:00", when: "it is named", then: "the hour is shown", policy: { every: 2, unit: "weeks", hour: 3 }, want: "Every 2 weeks at 03:00" },
    { given: "every 1 month at 22:00", when: "it is named", then: "the unit is singular", policy: { every: 1, unit: "months", hour: 22 }, want: "Every month at 22:00" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ policy, want }) => {
    expect(scheduleText(policy)).toBe(want)
  })
})

describe("coverageText", () => {
  const testCases = [
    { given: "daily keep 7", when: "the coverage is named", then: "it reaches a week", policy: { every: 1, unit: "days", keep: 7 }, want: "about 7 days back" },
    { given: "every 2 weeks keep 6", when: "the coverage is named", then: "it reaches 12 weeks", policy: { every: 2, unit: "weeks", keep: 6 }, want: "about 12 weeks back" },
    { given: "monthly keep 1", when: "the coverage is named", then: "the unit is singular", policy: { every: 1, unit: "months", keep: 1 }, want: "about 1 month back" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ policy, want }) => {
    expect(coverageText(policy)).toBe(want)
  })
})

describe("policyState", () => {
  const testCases = [
    { given: "an enabled subvolume policy", when: "its state is read", then: "it is active", policy: p({}), want: { tone: "ok", label: "Active" } },
    { given: "a disabled policy", when: "its state is read", then: "it is off", policy: p({ enabled: false }), want: { tone: "idle", label: "Off" } },
    { given: "a policy on a plain folder", when: "its state is read", then: "it needs a subvolume", policy: p({ subvolume: false }), want: { tone: "warn", label: "Needs subvolume" } },
    { given: "a policy whose folder is gone", when: "its state is read", then: "the folder is missing", policy: p({ subvolume: false, missing: true }), want: { tone: "bad", label: "Folder missing" } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ policy, want }) => {
    expect(policyState(policy)).toEqual(want)
  })
})

describe("policyOfSnapshot", () => {
  const policies = [p({ id: "a1", name: "media" }), p({ id: "b2", name: "whole pool", path: "/mnt/PROBOX" })]
  const testCases = [
    { given: "a snapshot in a policy folder", when: "its policy is looked up", then: "that policy is found", path: "/mnt/PROBOX/.snapshots/b2/2026-12-09_03-00-00", want: "whole pool" },
    { given: "a snapshot made by hand", when: "its policy is looked up", then: "none is found", path: "/mnt/PROBOX/.snapshots/2026-11-13_03-00-00", want: undefined },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ path, want }) => {
    expect(policyOfSnapshot(path, policies)?.name).toBe(want)
  })
})
