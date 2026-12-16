import { render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { firewall, nasDisks, nasFs, nasGw, nodes, routerGw } from "@/lib/topology.fixture"

const api = vi.hoisted(() => ({ getNodes: vi.fn(), getGatewayOf: vi.fn(), getFirewallOf: vi.fn(), getNodeState: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { TopologyPage } from "./topology-page"

beforeEach(() => {
  vi.clearAllMocks()
  api.getGatewayOf.mockImplementation(async (name: string) => (name === "gw-network" ? routerGw : nasGw))
  api.getFirewallOf.mockResolvedValue(firewall)
  api.getNodeState.mockImplementation(async (name: string) => ({
    cards: name === "local" ? { disks: { data: nasDisks }, filesystems: { data: nasFs } } : {},
  }))
})

describe("TopologyPage", () => {
  const testCases = [
    { given: "a master with a storage daemon and a router node", when: "drawn", then: "every machine, daemon and peripheral has its card",
      offline: "", check: () => {
        for (const id of ["machine-nas", "machine-gw", "daemon-nas-storage", "daemon-gw-network", "tunnel-vpn:gw:vpn0", "periph-nic:gw:enx1", "periph-usb:nas:8-1", "lan-lan:gw"]) {
          expect(screen.getByTestId(id)).toBeTruthy()
        }
      } },
    { given: "an isolated device", when: "drawn", then: "it is marked blocked and the drops are counted",
      offline: "", check: () => {
        expect(screen.getByTestId("device-10.42.0.30").getAttribute("data-exit")).toBe("blocked")
        expect(screen.getByTestId("topology-blocked").textContent).toContain("Blocked3packets by the firewall")
      } },
    { given: "a device out by the VPN", when: "drawn", then: "it says so",
      offline: "", check: () => expect(screen.getByTestId("device-10.42.0.20").textContent).toContain("out by Home") },
    { given: "an offline node", when: "drawn", then: "its card and the summary show it",
      offline: "gw", check: () => {
        expect(screen.getByTestId("machine-gw").getAttribute("data-state")).toBe("offline")
        expect(screen.getByTestId("topology-offline").textContent).toContain("Offline1")
      } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ offline, check }) => {
    api.getNodes.mockResolvedValue({ nodes: nodes.map((n) => (n.name === offline ? { ...n, state: "offline" } : n)) })
    render(<TopologyPage />)
    await waitFor(() => expect(screen.getByTestId("lan-lan:gw")).toBeTruthy())
    check()
  })

  it("GIVEN the hosts: WHEN read -> THEN each host's network, firewall and disks come from the node serving them", async () => {
    api.getNodes.mockResolvedValue({ nodes })
    render(<TopologyPage />)
    await waitFor(() => expect(api.getFirewallOf).toHaveBeenCalledWith("gw-network"))
    expect(api.getGatewayOf).toHaveBeenCalledWith("gw-network")
    expect(api.getNodeState).toHaveBeenCalledWith("local")
  })
})
