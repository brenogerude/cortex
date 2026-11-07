import { describe, expect, it } from "vitest"

import type { FirewallConfig, FwRule } from "@/lib/types"

import { aliasError, isolationOf, moveRule, ruleError, ruleText, splitMembers, withIsolation } from "./firewall"

const rule = (over: Partial<FwRule>): FwRule => ({ id: "r1", name: "", enabled: true, action: "allow", from: "any", to: "any", proto: "any", hits: 0, ...over })
const empty: FirewallConfig = { aliases: [], rules: [], routes: [] }

describe("withIsolation", () => {
  const testCases = [
    { given: "no rule", when: "the tv is isolated", then: "a block rule for it comes first", c: { ...empty, rules: [rule({ id: "web" })] }, on: true,
      want: ["isolate tv: block 10.42.0.30 -> any", "web: allow any -> any"] },
    { given: "an isolated tv", when: "isolation is switched off", then: "only its rule goes", c: { ...empty, rules: [rule({ id: "x", name: "isolate tv", action: "block", from: "10.42.0.30" }), rule({ id: "web" })] }, on: false,
      want: ["web: allow any -> any"] },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ c, on, want }) => {
    const got = withIsolation(c, "10.42.0.30", "tv", on).rules.map((r) => `${r.name || r.id}: ${ruleText(r)}`)
    expect(got).toEqual(want)
  })
  it("GIVEN a port-limited block: WHEN asked whether the device is isolated -> THEN no", () => {
    expect(isolationOf([rule({ action: "block", from: "10.42.0.30", proto: "tcp", ports: "443" })], "10.42.0.30")).toBeUndefined()
    expect(isolationOf([rule({ action: "block", from: "10.42.0.30" })], "10.42.0.30")).toBeTruthy()
  })
})

describe("moveRule", () => {
  it.each([
    { given: "three rules", when: "the second moves up", by: -1 as const, i: 1, want: ["b", "a", "c"] },
    { given: "three rules", when: "the last moves down", by: 1 as const, i: 2, want: ["a", "b", "c"] },
  ])("GIVEN $given: WHEN $when", ({ i, by, want }) => {
    expect(moveRule([rule({ id: "a" }), rule({ id: "b" }), rule({ id: "c" })], i, by).map((r) => r.id)).toEqual(want)
  })
})

describe("ruleError", () => {
  const testCases = [
    { given: "an alias end", when: "checked", then: "fine", r: rule({ from: "kids" }), want: "" },
    { given: "a subnet end", when: "checked", then: "fine", r: rule({ to: "192.168.1.0/24" }), want: "" },
    { given: "an unknown end", when: "checked", then: "an error", r: rule({ from: "ghosts" }), want: "neither" },
    { given: "lan without a LAN", when: "checked", then: "an error", r: rule({ from: "lan" }), want: "needs a LAN", noLan: true },
    { given: "ports on any protocol", when: "checked", then: "an error", r: rule({ ports: "80" }), want: "tcp or udp" },
    { given: "a bad port list", when: "checked", then: "an error", r: rule({ proto: "tcp", ports: "80;x" }), want: "look like" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ r, want, noLan }) => {
    const got = ruleError(r, ["kids"], !noLan)
    if (want === "") expect(got).toBe("")
    else expect(got).toContain(want)
  })
})

describe("aliasError", () => {
  const testCases = [
    { given: "two hosts", members: "10.42.0.20, 10.42.0.21", name: "kids", want: "" },
    { given: "the name lan", members: "10.42.0.20", name: "lan", want: "Name" },
    { given: "a taken name", members: "10.42.0.20", name: "tv", want: "exists" },
    { given: "a hostname", members: "tv.local", name: "x", want: "not an IPv4" },
    { given: "a /33", members: "10.0.0.0/33", name: "x", want: "not an IPv4" },
    { given: "nothing", members: " ", name: "x", want: "at least one" },
  ]
  it.each(testCases)("GIVEN $given -> THEN '$want'", ({ name, members, want }) => {
    const got = aliasError(name, splitMembers(members), ["tv"])
    if (want === "") expect(got).toBe("")
    else expect(got).toContain(want)
  })
})
