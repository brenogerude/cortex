import { afterEach, describe, expect, it, vi } from "vitest"

import { getFirewall, getFirewallOf } from "./api"

const empty = { aliases: null, rules: null, routes: null, builtins: [{ name: "any", members: ["0.0.0.0/0"], note: "" }], applied: true, dropped: 0, pending: null }

afterEach(() => vi.unstubAllGlobals())

describe("firewall reads", () => {
  const testCases = [
    { given: "a daemon that sends null lists", when: "the page reads its firewall", then: "empty lists", read: () => getFirewall() },
    { given: "a daemon that sends null lists", when: "the topology reads a router's firewall", then: "empty lists", read: () => getFirewallOf("networkd") },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ read }) => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ firewall: empty }), { status: 200 })))
    const f = await read()
    expect([f.aliases, f.rules, f.routes]).toEqual([[], [], []])
  })
})
