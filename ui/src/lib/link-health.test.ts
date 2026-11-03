import { describe, expect, it } from "vitest"

import { linkSeverity } from "./link-health"

const now = Date.parse("2026-11-17T15:00:00Z")
const le = (since: number, lastRiseAt: string) => ({ tracked: true, count: 6249, base: 103, baseAt: "", since, lastRiseAt })

describe("linkSeverity", () => {
  it.each([
    { name: "clean link", v: le(0, ""), want: "" },
    { name: "rising today", v: le(6146, "2026-11-17T14:02:00Z"), want: "bad" },
    { name: "rose last week, not reset", v: le(6146, "2026-11-10T14:02:00Z"), want: "warn" },
    { name: "not tracked", v: { ...le(5, "2026-11-17T14:02:00Z"), tracked: false }, want: "" },
  ])("GIVEN $name -> THEN $want", ({ v, want }) => {
    expect(linkSeverity(v, now)).toBe(want)
  })
})
