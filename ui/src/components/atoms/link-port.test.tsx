import { render } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { LinkPort, portKind } from "@/components/atoms/link-port"

describe("LinkPort", () => {
  const testCases = [
    { given: "no cable", when: "drawn", then: "a dark RJ45", up: false, speed: 1000, kind: "down", lit: 0 },
    { given: "a 100 Mb/s link", when: "drawn", then: "an RJ45 with green LEDs", up: true, speed: 100, kind: "gigabit", lit: 2 },
    { given: "a 1 Gb/s link", when: "drawn", then: "an RJ45 with green LEDs", up: true, speed: 1000, kind: "gigabit", lit: 2 },
    { given: "a 2.5 Gb/s link", when: "drawn", then: "an RJ45 with a green and an amber LED", up: true, speed: 2500, kind: "multigig", lit: 2 },
    { given: "a 10 Gb/s link", when: "drawn", then: "an SFP+ cage", up: true, speed: 10000, kind: "sfp", lit: 1 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ up, speed, kind, lit }) => {
    expect(portKind(up, speed)).toBe(kind)
    const { container } = render(<LinkPort up={up} speedMbps={speed} />)
    expect(container.querySelector("svg")?.dataset.port).toBe(kind)
    expect(container.querySelectorAll(".animate-pulse")).toHaveLength(lit)
    if (kind === "multigig") expect(container.querySelectorAll(".fill-warning")).toHaveLength(1)
  })
})
