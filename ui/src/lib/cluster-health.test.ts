import { describe, expect, it } from "vitest"

import { clusterHealth } from "./cluster-health"
import type { NodeSummary, SystemStatus } from "./types"

const n = (name: string, state: string, over: Partial<NodeSummary> = {}) => ({ name, state, self: false, simulated: false, ...over }) as NodeSummary

describe("clusterHealth", () => {
  const cases: { given: string; when: string; then: string; resources: SystemStatus; nodes: NodeSummary[]; want: string }[] = [
    { given: "a calm machine and every service up", when: "judged", then: "Healthy", resources: "healthy", nodes: [n("local", "online", { self: true }), n("networkd", "online")], want: "Healthy" },
    { given: "a calm machine and one service down", when: "judged", then: "Degraded", resources: "healthy", nodes: [n("networkd", "online"), n("opi5-storage", "offline")], want: "Degraded" },
    { given: "a calm machine and two services down", when: "judged", then: "Unhealthy", resources: "healthy", nodes: [n("opi5", "offline"), n("opi5-storage", "offline")], want: "Unhealthy" },
    { given: "a busy machine and every service up", when: "judged", then: "Degraded", resources: "warning", nodes: [n("networkd", "online")], want: "Degraded" },
    { given: "an overloaded machine", when: "judged", then: "Unhealthy", resources: "critical", nodes: [], want: "Unhealthy" },
    { given: "a simulated node offline", when: "judged", then: "it does not count", resources: "healthy", nodes: [n("sim", "offline", { simulated: true })], want: "Healthy" },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ resources, nodes, want }) => {
    expect(clusterHealth(resources, nodes).label).toBe(want)
  })
})
