import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { FirewallData, GatewayData } from "@/lib/types"

const api = vi.hoisted(() => ({ getFirewall: vi.fn(), setFirewall: vi.fn(), getGateway: vi.fn(), confirmGateway: vi.fn(), revertGateway: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { FirewallPage } from "./firewall-page"

const fw = (over: Partial<FirewallData> = {}): FirewallData => ({
  aliases: [{ name: "kids", members: ["10.42.0.20", "10.42.0.21"] }],
  rules: [{ id: "r1", name: "kids web", enabled: true, action: "allow", from: "kids", to: "any", proto: "tcp", ports: "80,443", hits: 12 }],
  routes: [{ dst: "10.9.0.0/24", via: "192.168.1.5", active: true }],
  builtins: [{ name: "any", members: ["0.0.0.0/0"] }, { name: "lan", members: ["10.42.0.0/24"] }],
  applied: true, dropped: 0, ...over,
})
const gw = { links: [{ name: "end1" }], clients: [{ ip: "10.42.0.30", hostname: "tv", mac: "", lease: true, reserved: false, reachable: true, via: "" }] } as unknown as GatewayData

beforeEach(() => {
  vi.clearAllMocks()
  api.getGateway.mockResolvedValue(gw)
})

describe("FirewallPage", () => {
  const testCases = [
    { given: "one rule in force", when: "loaded", then: "its line, hits and status show", data: fw(), check: () => {
      const row = screen.getByTestId("rule-row")
      expect(row.textContent).toContain("allow kids -> any tcp 80,443")
      expect(row.textContent).toContain("12")
      expect(screen.getByText("In force")).toBeTruthy()
      expect(screen.getByTestId("route-row").textContent).toContain("Active")
    } },
    { given: "blocked traffic", when: "loaded", then: "the count is shown", data: fw({ dropped: 9 }), check: () => expect(screen.getByTestId("dropped").textContent).toContain("9") },
    { given: "a pending change", when: "loaded", then: "the keep banner shows", data: fw({ pending: { summary: "firewall: 1 rules", deadline: new Date(Date.now() + 60000).toISOString() } }),
      check: () => expect(screen.getByTestId("pending-banner").textContent).toContain("firewall: 1 rules") },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ data, check }) => {
    api.getFirewall.mockResolvedValue(data)
    render(<FirewallPage />)
    await screen.findByTestId("rules-panel")
    check()
  })

  it("GIVEN the tv on the LAN: WHEN it is isolated -> THEN a block rule for it goes first in the saved config", async () => {
    api.getFirewall.mockResolvedValue(fw())
    api.setFirewall.mockResolvedValue(fw())
    render(<FirewallPage />)
    fireEvent.click(await screen.findByLabelText("Isolate tv"))
    await waitFor(() => expect(api.setFirewall).toHaveBeenCalled())
    const sent = api.setFirewall.mock.calls[0][0]
    expect(sent.rules.map((r: { name: string; action: string; from: string }) => `${r.name}|${r.action}|${r.from}`)).toEqual(["isolate tv|block|10.42.0.30", "kids web|allow|kids"])
    expect(sent.aliases).toHaveLength(1)
    expect(sent.routes).toHaveLength(1)
  })

  it("GIVEN two rules: WHEN the second is moved up -> THEN the order is sent swapped", async () => {
    const two = fw({ rules: [...fw().rules, { id: "r2", name: "tv off", enabled: true, action: "block", from: "10.42.0.30", to: "any", proto: "any", hits: 0 }] })
    api.getFirewall.mockResolvedValue(two)
    api.setFirewall.mockResolvedValue(two)
    render(<FirewallPage />)
    fireEvent.click(await screen.findByLabelText("Move tv off up"))
    await waitFor(() => expect(api.setFirewall).toHaveBeenCalled())
    expect(api.setFirewall.mock.calls[0][0].rules.map((r: { id: string }) => r.id)).toEqual(["r2", "r1"])
  })

  const removalCases = [
    { given: "the kids web rule", when: "Remove rule is confirmed in its sheet", then: "the config is sent without it",
      open: "Show details of kids web", button: "Remove kids web", confirm: "Remove rule", sent: (c: { rules: unknown[] }) => expect(c.rules).toEqual([]) },
    { given: "the route to 10.9.0.0/24", when: "Remove route is confirmed in its sheet", then: "the config is sent without it",
      open: "Show details of route 10.9.0.0/24", button: "Remove route 10.9.0.0/24", confirm: "Remove route", sent: (c: { routes: unknown[] }) => expect(c.routes).toEqual([]) },
  ]
  it.each(removalCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ open, button, confirm, sent }) => {
    api.getFirewall.mockResolvedValue(fw())
    api.setFirewall.mockResolvedValue(fw())
    render(<FirewallPage />)
    fireEvent.click(await screen.findByLabelText(open))
    fireEvent.click(screen.getByLabelText(button))
    const dialog = await screen.findByRole("dialog")
    expect(api.setFirewall).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByText(confirm))
    await waitFor(() => expect(api.setFirewall).toHaveBeenCalledOnce())
    sent(api.setFirewall.mock.calls[0][0])
  })

  it("GIVEN the kids alias named by a rule: WHEN its sheet opens -> THEN Remove alias is off", async () => {
    api.getFirewall.mockResolvedValue(fw())
    render(<FirewallPage />)
    fireEvent.click(await screen.findByLabelText("Show details of alias kids"))
    expect((screen.getByLabelText("Remove alias kids") as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByTestId("alias-details").textContent).toContain("kids web")
  })

  it("GIVEN the rule form: WHEN an unknown alias is typed -> THEN Apply stays off", async () => {
    api.getFirewall.mockResolvedValue(fw())
    render(<FirewallPage />)
    fireEvent.click(await screen.findByRole("button", { name: /Add rule/ }))
    fireEvent.change(screen.getByLabelText("From"), { target: { value: "ghosts" } })
    const dialog = screen.getByRole("dialog")
    expect(within(dialog).getByRole("alert").textContent).toContain("neither an alias")
    expect((within(dialog).getByRole("button", { name: "Apply" }) as HTMLButtonElement).disabled).toBe(true)
  })
})
