import { describe, expect, it } from "vitest"

import { formatNextRun, scheduleShape, unescapedPercent } from "./scheduler"

describe("scheduler helpers", () => {
  const shapeCases = [
    { given: "five fields", s: "*/5 * * * *", want: "" },
    { given: "a known macro", s: "@daily", want: "" },
    { given: "an unknown macro", s: "@often", want: "Unknown shorthand" },
    { given: "four fields", s: "0 1 * *", want: "A schedule has 5 fields (minute hour day month weekday), this has 4" },
    { given: "nothing", s: "  ", want: "Enter a schedule" },
  ]
  it.each(shapeCases)("GIVEN $given: WHEN checked -> THEN '$want'", ({ s, want }) => {
    expect(scheduleShape(s)).toBe(want)
  })

  const percentCases = [
    { given: "a bare percent", cmd: "date +%F", want: true },
    { given: "an escaped percent", cmd: "date +\\%F", want: false },
    { given: "no percent", cmd: "/bin/true", want: false },
  ]
  it.each(percentCases)("GIVEN $given: WHEN checked -> THEN $want", ({ cmd, want }) => {
    expect(unescapedPercent(cmd)).toBe(want)
  })

  const now = new Date("2026-11-15T23:52:00Z")
  const nextCases = [
    { given: "no next run", iso: "", want: "-" },
    { given: "8 minutes out", iso: "2026-11-16T00:00:00Z", want: "in 8 min" },
    { given: "2 h 8 min out", iso: "2026-11-16T02:00:00Z", want: "in 2 h 8 min" },
  ]
  it.each(nextCases)("GIVEN $given: WHEN formatted -> THEN $want", ({ iso, want }) => {
    expect(formatNextRun(iso, now)).toBe(want)
  })
})
