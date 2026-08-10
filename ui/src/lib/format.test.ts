import { describe, expect, it } from "vitest"

import { clip, formatTemp } from "./format"

describe("formatTemp", () => {
  const testCases = [
    { given: "a whole reading", input: 38, then: "38\u00B0C" },
    { given: "zero", input: 0, then: "0\u00B0C" },
    { given: "a fractional reading", input: 41.5, then: "41.5\u00B0C" },
  ]
  it.each(testCases)("GIVEN $given: WHEN formatted -> THEN $then", ({ input, then }) => {
    expect(formatTemp(input)).toBe(then)
  })
})

describe("clip", () => {
  const testCases = [
    { given: "text within the limit", input: "Orange Pi 5", max: 28, then: "Orange Pi 5" },
    { given: "text exactly at the limit", input: "Debian GNU/Linux 13 (trixie)", max: 28, then: "Debian GNU/Linux 13 (trixie)" },
    { given: "text past the limit", input: "Intel(R) Core(TM) i3-8100 CPU @ 3.60GHz, 4 threads", max: 28, then: "Intel(R) Core(TM) i3-8100..." },
    { given: "a cut that ends on a space", /* the space is dropped */ input: "6.12.118+deb13-amd64 . x86_64", max: 24, then: "6.12.118+deb13-amd64..." },
  ]
  it.each(testCases)("GIVEN $given: WHEN clipped -> THEN $then", ({ input, max, then }) => {
    expect(clip(input, max)).toBe(then)
  })
})
