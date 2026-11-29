import { render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { NodeSummary } from "@/lib/types"

const api = vi.hoisted(() => ({ getNodes: vi.fn(), getGatewayOf: vi.fn(), getFirewallOf: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { TopologyPage } from "./topology-page"

const node = (name: string, over: Partial<NodeSummary> = {}): NodeSummary => ({
  name, host: name, role: "agent", self: false, capabilities: [], baseline: [], simulated: false,
  state: "online", latencyMs: 4, cpuPct: 20, memUsedBytes: 1, memTotalBytes: 2, uptimeSec: 1, net: [], ...over,
})

beforeEach(() => vi.clearAllMocks())

describe("TopologyPage", () => {
  it("GIVEN a master, a router agent with an isolated device and an offline agent: WHEN drawn -> THEN each link carries its state", async () => {
    api.getNodes.mockResolvedValue({ nodes: [
      node("local", { self: true, role: "master", hostname: "nas", capabilities: ["storage"] }),
      node("gw", { capabilities: ["network"], net: [{ iface: "end1", rxBps: 5000, txBps: 5000 }] }),
      node("nas2", { state: "offline" }),
    ] })
    api.getGatewayOf.mockResolvedValue({ wanIface: "end1", links: [{ name: "end1", state: "up" }], policies: [], vpn: { enabled: false },
      clients: [{ ip: "10.42.0.30", hostname: "tv", reachable: true }] })
    api.getFirewallOf.mockResolvedValue({ dropped: 4, rules: [{ id: "r1", name: "isolate tv", enabled: true, action: "block", from: "10.42.0.30", to: "any", proto: "any", hits: 4 }] })
    render(<TopologyPage />)
    await waitFor(() => expect(screen.getByTestId("link-lan:dev:gw:10.42.0.30").getAttribute("data-state")).toBe("blocked"))
    expect(screen.getByTestId("link-grpc:gw").getAttribute("data-state")).toBe("ok")
    expect(screen.getByTestId("link-grpc:nas2").getAttribute("data-state")).toBe("bad")
    expect(screen.getByTestId("link-wan:gw").getAttribute("data-state")).toBe("ok")
    expect(screen.getByTestId("node-node:nas2").getAttribute("data-state")).toBe("bad")
    expect(screen.getByTestId("topology-summary").textContent).toContain("4 packets blocked")
    expect(api.getGatewayOf).toHaveBeenCalledWith("gw")
  })
})
