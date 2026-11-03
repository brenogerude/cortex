import { describe, expect, it } from "vitest"

import { cidrOverlaps, formatSpeed, inSubnet, secondsLeft, suggestLanAddress } from "./gateway"

describe("gateway helpers", () => {
  const cases = [
    { given: "the NAS (WAN 192.168.1.0/24, Docker 172.17/16)", when: "a LAN is suggested", then: "10.42.0.1/24 is offered",
      run: () => suggestLanAddress(["192.168.1.100/24", "172.17.0.1/16"]), want: "10.42.0.1/24" },
    { given: "10.42.0.0/24 already used", when: "a LAN is suggested", then: "the next free subnet is offered",
      run: () => suggestLanAddress(["10.42.0.9/24"]), want: "10.43.0.1/24" },
    { given: "a /24 inside a /16", when: "compared", then: "they overlap",
      run: () => cidrOverlaps("172.17.5.1/24", "172.17.0.1/16"), want: true },
    { given: "two different /24s", when: "compared", then: "they do not overlap",
      run: () => cidrOverlaps("10.42.0.1/24", "10.43.0.1/24"), want: false },
    { given: "a client on the LAN", when: "checked", then: "it is inside",
      run: () => inSubnet("10.42.0.20", "10.42.0.1/24"), want: true },
    { given: "a WAN address", when: "checked against the LAN", then: "it is outside",
      run: () => inSubnet("192.168.1.50", "10.42.0.1/24"), want: false },
    { given: "a deadline 30.2s away", when: "counted", then: "31 seconds are left",
      run: () => secondsLeft("2026-11-15T12:00:30.200Z", Date.parse("2026-11-15T12:00:00Z")), want: 31 },
    { given: "a past deadline", when: "counted", then: "0 is shown",
      run: () => secondsLeft("2026-11-15T11:00:00Z", Date.parse("2026-11-15T12:00:00Z")), want: 0 },
    { given: "a gigabit link", when: "formatted", then: "1 Gb/s", run: () => formatSpeed(1000), want: "1 Gb/s" },
    { given: "an unknown speed", when: "formatted", then: "nothing is shown", run: () => formatSpeed(-1), want: "" },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ run, want }) => {
    expect(run()).toEqual(want)
  })
})
