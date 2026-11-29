import { describe, expect, it } from "vitest"

import { buildField, edges, falloff, fire, MAX_NODES, MAX_SIGNALS, nearest, type Node, seeded, type Signal, step } from "./synapse"

// line builds a chain 0-1-2-3 on the x axis, 10 px apart.
const line = (): Node[] => [0, 1, 2, 3].map((i) => ({
  x: i * 10, y: 0, ox: i * 10, oy: 0, phase: 0, glow: 0, links: [i - 1, i + 1].filter((j) => j >= 0 && j <= 3),
}))

describe("buildField", () => {
  const testCases = [
    { given: "a 1440x900 screen", when: "built at the default spacing", then: "it stays under the node cap", check: () => {
      const n = buildField(1440, 900, seeded(1))
      expect(n.length).toBeGreaterThan(0)
      expect(n.length).toBeLessThanOrEqual(MAX_NODES)
    } },
    { given: "a 4K screen", when: "built", then: "the spacing grows until the cap holds", check: () => {
      expect(buildField(3840, 2160, seeded(1)).length).toBeLessThanOrEqual(MAX_NODES)
    } },
    { given: "one seed", when: "built twice", then: "both fields are identical", check: () => {
      expect(buildField(800, 600, seeded(7))).toEqual(buildField(800, 600, seeded(7)))
    } },
    { given: "two seeds", when: "built", then: "the fields differ", check: () => {
      expect(buildField(800, 600, seeded(7))).not.toEqual(buildField(800, 600, seeded(8)))
    } },
    { given: "a zero-size box", when: "built", then: "the field is empty", check: () => {
      expect(buildField(0, 600, seeded(1))).toEqual([])
    } },
    { given: "a built field", when: "its edges are listed", then: "no pair repeats and every link is within 1.9 cells and mirrored", check: () => {
      const n = buildField(1200, 800, seeded(3))
      const e = edges(n)
      expect(e.length).toBeGreaterThan(0)
      expect(new Set(e.map(([a, b]) => `${a}-${b}`)).size).toBe(e.length)
      for (const [a, b] of e) {
        expect(a).toBeLessThan(b)
        expect(n[b].links).toContain(a)
        expect(Math.hypot(n[a].ox - n[b].ox, n[a].oy - n[b].oy)).toBeLessThanOrEqual(64 * 1.9)
      }
    } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())
})

describe("falloff", () => {
  const testCases = [
    { given: "distance 0", when: "evaluated", then: "it is 1", check: () => expect(falloff(0, 180)).toBe(1) },
    { given: "growing distances", when: "evaluated", then: "it never increases", check: () => {
      let prev = Infinity
      for (let d = 0; d <= 200; d += 5) {
        const v = falloff(d, 180)
        expect(v).toBeLessThanOrEqual(prev)
        prev = v
      }
    } },
    { given: "the radius and beyond", when: "evaluated", then: "it is 0", check: () => {
      expect(falloff(180, 180)).toBe(0)
      expect(falloff(500, 180)).toBe(0)
    } },
    { given: "just inside the radius", when: "evaluated", then: "it is near 0, with no step at the edge", check: () => {
      expect(falloff(179, 180)).toBeLessThan(0.01)
    } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())
})

describe("fire", () => {
  const testCases = [
    { given: "a point near node 2", when: "fired", then: "every signal starts at node 2, which lights", check: () => {
      const n = line()
      const s = fire(n, { x: 21, y: 3 }, seeded(1))
      expect(nearest(n, 21, 3)).toBe(2)
      expect(s.length).toBe(2)
      expect(s.every((x) => x.from === 2 && x.hops === 3 && x.t === 0)).toBe(true)
      expect(s.map((x) => x.to).sort()).toEqual([1, 3])
      expect(n[2].glow).toBe(1)
    } },
    { given: "a dense field", when: "fired", then: "at most 3 signals, speed 1.6..2.4", check: () => {
      const n = buildField(800, 600, seeded(2))
      const s = fire(n, { x: 400, y: 300 }, seeded(5))
      expect(s.length).toBeLessThanOrEqual(3)
      for (const x of s) expect(x.speed >= 1.6 && x.speed <= 2.4).toBe(true)
    } },
    { given: "an empty field", when: "fired", then: "no signals", check: () => expect(fire([], { x: 0, y: 0 }, seeded(1))).toEqual([]) },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())
})

describe("step", () => {
  const testCases = [
    { given: "a signal about to arrive", when: "stepped", then: "the target lights and branches away from the source with one hop less", check: () => {
      const n = line()
      const s = step(n, [{ from: 1, to: 2, t: 0.95, hops: 3, speed: 2 }], 0.05, seeded(1))
      expect(n[2].glow).toBe(1)
      expect(s.length).toBe(1)
      expect(s[0]).toMatchObject({ from: 2, to: 3, hops: 2, t: 0 })
    } },
    { given: "a last-hop signal", when: "it arrives", then: "it lights the target and is dropped", check: () => {
      const n = line()
      const s = step(n, [{ from: 0, to: 1, t: 0.99, hops: 1, speed: 2 }], 0.05, seeded(1))
      expect(n[1].glow).toBe(1)
      expect(s).toEqual([])
    } },
    { given: "a signal mid-link", when: "stepped", then: "it advances by speed times dt", check: () => {
      const s = step(line(), [{ from: 0, to: 1, t: 0.2, hops: 3, speed: 2 }], 0.1, seeded(1))
      expect(s[0].t).toBeCloseTo(0.4)
    } },
    { given: "far more signals than the cap", when: "stepped", then: "never more than 90 live, oldest dropped", check: () => {
      const n = buildField(1200, 800, seeded(4))
      const rand = seeded(9)
      let s: Signal[] = []
      for (let f = 0; f < 120; f++) {
        s.push(...fire(n, n[Math.floor(rand() * n.length)], rand))
        s = step(n, s, 0.05, rand)
        expect(s.length).toBeLessThanOrEqual(MAX_SIGNALS)
      }
    } },
    { given: "a lit node and no signals", when: "stepped for 3 s", then: "its glow decays toward 0", check: () => {
      const n = line()
      n[0].glow = 1
      let prev = 1
      for (let f = 0; f < 60; f++) {
        step(n, [], 0.05, seeded(1))
        expect(n[0].glow).toBeLessThan(prev)
        prev = n[0].glow
      }
      expect(prev).toBeLessThan(0.001)
    } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ check }) => check())
})
