import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { NodeSummary } from "@/lib/types"

const api = vi.hoisted(() => ({ getNode: vi.fn(), getMembership: vi.fn(), linkAgent: vi.fn(), unlinkNode: vi.fn(), getNodes: vi.fn(), getSyncStatus: vi.fn(), restoreDataset: vi.fn(), updateNode: vi.fn(), removeService: vi.fn(), addService: vi.fn(), renameNode: vi.fn(), refreshSpecs: vi.fn(), powerInstance: vi.fn(), createJoin: vi.fn(), getAgents: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { JoinSteps, NodesPage } from "./nodes-page"

const node = (name: string, over: Partial<NodeSummary> = {}): NodeSummary => ({
  name, host: name, role: "agent", self: false, capabilities: [], baseline: [], simulated: false,
  state: "online", latencyMs: 3, cpuPct: 21, memUsedBytes: 2 << 30, memTotalBytes: 8 << 30, uptimeSec: 60, net: [], ...over,
})
const i3 = { os: "Debian GNU/Linux 13 (trixie)", kernel: "6.12.48+deb13-amd64", arch: "x86_64", board: "Lenovo ThinkCentre M720s", form: "desktop",
  cpu: "Intel(R) Core(TM) i3-8100 CPU @ 3.60GHz", cores: 4, memBytes: 8 * 2 ** 30, gpu: "Intel graphics (i915)", npu: "", vpu: "" }
const self = node("local", { host: "local", self: true, role: "master", hostname: "nas", baseline: ["disks", "net"], specs: i3 })
const networkd = node("networkd", { host: "local", daemon: "cortex-networkd", hostname: "nas", capabilities: ["network"], address: "local" })
const storaged = node("storaged", { host: "local", daemon: "cortex-storaged", hostname: "nas", capabilities: ["storage"], state: "offline", error: "connection refused" })
const sim = node("sim", { host: "sim:sim", node: "sim", simulated: true, capabilities: ["network"], address: "local" })

const page = () =>
  render(
    <MemoryRouter>
      <NodesPage />
    </MemoryRouter>,
  )

// openActions opens an instance's side sheet (the first chevron of its card;
// its services have their own); the sheet renders in a portal.
const openActions = (card: HTMLElement) => fireEvent.click(within(card).getAllByRole("button", { name: /^Show details of / })[0])
// closeSheet closes the open side sheet.
const closeSheet = () => fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" })

beforeEach(() => {
  vi.clearAllMocks()
  api.getSyncStatus.mockResolvedValue({ nodes: [] })
  api.getNode.mockRejectedValue(new Error("not served")) // the master's view
})

const synced = (state: string, daemonVersion: number, copyVersion: number) => ({
  node: "networkd", checkedAt: "2026-11-18T06:00:00Z",
  datasets: [{ module: "network", name: "gateway", state, daemonVersion, copyVersion, syncedAt: "2026-11-18T06:00:00Z" }],
})

describe("NodesPage", () => {
  it("GIVEN the master host with a running and a stopped daemon: WHEN loaded -> THEN one card lists its modules (not the core), its specs, degraded, with no unlink", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storaged] })
    page()
    const card = await screen.findByTestId("host-local")
    expect(within(card).getByRole("heading", { name: "nas" })).toBeTruthy()
    expect(within(card).getByRole("img", { name: "Master" })).toBeTruthy() // a badge on the icon, no role text
    expect(within(card).queryByText(/Master Node/)).toBeNull()
    // The instance serving this page shows no heartbeat (it answers, or no
    // page); its stopped daemon shows in its services below.
    expect(within(card).queryByRole("img", { name: /Online|Degraded|Offline/ })).toBeNull()
    expect(within(card).getByLabelText("2 services")).toBeTruthy()
    expect(within(card).queryByTestId("daemon-local")).toBeNull()
    const specs = within(card).getByLabelText("Specs")
    // A long value is clipped with a tooltip; one that fits has none.
    expect(within(specs).getByText("Intel(R) Core(TM) i3-8100...").getAttribute("data-slot")).toBe("tooltip-trigger")
    expect(within(specs).getByText("Lenovo ThinkCentre M720s").getAttribute("data-slot")).toBeNull()
    expect(within(specs).getByText("Intel graphics (i915)")).toBeTruthy()
    expect(within(specs).getByText("8.0 GiB")).toBeTruthy()
    expect(within(specs).queryByText("None")).toBeNull() // no NPU, no VPU: their slots stay, invisible
    expect(within(specs).getByTestId("spec-npu").className).toContain("invisible")
    expect(within(specs).getByTestId("spec-vpu").className).toContain("invisible")
    expect(within(specs).getByTestId("spec-gpu").className).not.toContain("invisible")
    expect(within(card).queryByText("CPU", { selector: "span" })).toBeNull() // no load meters
    expect(within(within(card).getByTestId("daemon-networkd")).getByText("Online")).toBeTruthy()
    expect(within(within(card).getByTestId("daemon-storaged")).getByText("Offline")).toBeTruthy()
    expect(within(card).getByRole("alert").textContent).toContain("connection refused")
    openActions(card)
    expect(screen.queryByRole("button", { name: /Unlink/ })).toBeNull()
    expect(screen.getByRole("button", { name: "Rename nas" })).toBeTruthy()
    expect(screen.getByRole("link", { name: /Services > Cortex/ }).getAttribute("href")).toBe("/control-panel/services?filter=cortex")
  })

  it("GIVEN the simulated form: WHEN filled and sent -> THEN the request carries it and the list reloads", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self] })
    api.linkAgent.mockResolvedValue({ agents: [] })
    page()
    await screen.findByTestId("host-local")
    fireEvent.click(screen.getByRole("button", { name: /Add node/ }))
    fireEvent.click(screen.getByRole("radio", { name: "Simulated, on this machine" }))
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "gw" } })
    fireEvent.click(screen.getByRole("button", { name: "Add simulated node" }))
    await waitFor(() => expect(api.linkAgent).toHaveBeenCalledWith({ name: "gw", host: "local", port: 9450, capabilities: ["network"], simulated: true }))
    await waitFor(() => expect(api.getNodes.mock.calls.length).toBeGreaterThan(1))
  })

  it("GIVEN the join form: WHEN a command is created and the machine joins -> THEN the command is shown, then joined", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      api.getNodes.mockResolvedValue({ nodes: [self] })
      const ticket = { node: "pi", agents: ["pi"], command: "curl -fsSL http://nas/api/join/tok/install.sh | sudo sh", expiresAt: "2026-12-05T12:30:00Z" }
      api.createJoin.mockResolvedValue(ticket)
      api.getAgents.mockResolvedValueOnce({ agents: [] })
        .mockResolvedValue({ agents: [{ name: "pi", capabilities: [] }, { name: "pi-network", capabilities: ["network"] }] })
      page()
      await screen.findByTestId("host-local")
      fireEvent.click(screen.getByRole("button", { name: /Add node/ }))
      fireEvent.change(screen.getByLabelText("Name"), { target: { value: "pi" } })
      expect(screen.queryByRole("button", { name: "network" })).toBeNull() // modules are detected, not picked
      const create = screen.getByRole("button", { name: "Create join command" }) as HTMLButtonElement
      expect(create.disabled).toBe(false)
      fireEvent.click(create)
      await waitFor(() => expect(api.createJoin).toHaveBeenCalledWith({ name: "pi", port: 9443 }))
      const steps = await screen.findByRole("region", { name: "Join command" })
      expect(within(steps).getByText(ticket.command)).toBeTruthy()
      expect(within(steps).getByRole("status").textContent).toContain("Waiting for pi")
      await vi.advanceTimersByTimeAsync(7000)
      await waitFor(() => expect(within(steps).getByRole("status").textContent).toContain("pi joined. Detected modules: network."))
      await waitFor(() => expect(api.getNodes.mock.calls.length).toBeGreaterThan(1))
    } finally {
      vi.useRealTimers()
    }
  })

  it.each([
    { given: "a master reached over plain HTTP", when: "a join command is created", then: "a tampering warning under the command", insecure: true, warned: true },
    { given: "a master reached over HTTPS", when: "a join command is created", then: "no warning", insecure: undefined, warned: false },
  ])("GIVEN $given: WHEN $when -> THEN $then", async ({ insecure, warned }) => {
    api.getNodes.mockResolvedValue({ nodes: [self] })
    api.getAgents.mockResolvedValue({ agents: [] })
    api.createJoin.mockResolvedValue({ node: "pi", agents: ["pi"], command: "curl -fsSL http://nas/api/join/tok/install.sh | sudo sh", expiresAt: "2026-12-05T12:30:00Z", insecure })
    page()
    await screen.findByTestId("host-local")
    fireEvent.click(screen.getByRole("button", { name: /Add node/ }))
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "pi" } })
    fireEvent.click(screen.getByRole("button", { name: "Create join command" }))
    const steps = await screen.findByRole("region", { name: "Join command" })
    const alert = within(steps).queryByRole("alert")
    expect(alert?.textContent ?? "").toBe(warned
      ? "This master serves plain HTTP: the join command and programs can be tampered with on the network. Turn HTTPS on in Security first."
      : "")
  })

  it("GIVEN a node with no module: WHEN loaded -> THEN it says core only", async () => {
    const bare = node("bare", { host: "10.0.0.9", node: "bare", hostname: "pi", address: "10.0.0.9:9450" })
    api.getNodes.mockResolvedValue({ nodes: [self, bare] })
    page()
    const card = await screen.findByTestId("host-10.0.0.9")
    expect(within(card).getByText(/runs the core only/)).toBeTruthy()
    expect(within(card).getByLabelText("0 services")).toBeTruthy()
  })

  it("GIVEN a linked simulated node: WHEN unlinked and confirmed -> THEN the master is asked to unlink its instance", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, sim] })
    api.unlinkNode.mockResolvedValue({ agents: [] })
    page()
    openActions(await screen.findByTestId("host-sim:sim"))
    fireEvent.click(screen.getByRole("button", { name: "Unlink sim" }))
    fireEvent.click(screen.getByRole("button", { name: "Unlink" }))
    await waitFor(() => expect(api.unlinkNode).toHaveBeenCalledWith("sim"))
  })

  it("GIVEN a machine that joined with a core and a storage daemon: WHEN loaded and unlink is opened -> THEN one card, one Unlink, one uninstall command for both", async () => {
    const uninstall = "sudo systemctl disable --now cortex-agent-pi cortex-agent-pi-storage && sudo rm -rf /srv/cortex-agent"
    const pi = node("pi", { host: "10.42.0.2", node: "pi", hostname: "nas", address: "10.42.0.2:9450", uninstall })
    const piStorage = node("pi-storage", { host: "10.42.0.2", node: "pi", hostname: "nas", capabilities: ["storage"], address: "10.42.0.2:9452", uninstall })
    api.getNodes.mockResolvedValue({ nodes: [self, pi, piStorage] })
    page()
    const card = await screen.findByTestId("host-10.42.0.2")
    expect(within(card).getByRole("heading", { name: "nas" })).toBeTruthy()
    expect(within(card).queryByText(/Storage Node/)).toBeNull() // its services say what it serves
    expect(within(card).queryByRole("img", { name: "Master" })).toBeNull()
    expect(within(card).getByTestId("instance-address").textContent).toBe("10.42.0.2")
    expect(within(card).getByText("cortex-agent-pi-storage")).toBeTruthy()
    expect(within(card).queryByText("cortex-agent-pi")).toBeNull() // the core is not a service
    expect(within(card).getByText(/older Cortex/)).toBeTruthy() // it reported no specs
    openActions(card)
    expect(screen.getAllByRole("button", { name: /Unlink/ })).toHaveLength(1)
    fireEvent.click(screen.getByRole("button", { name: "Unlink pi" }))
    const dialog = screen.getByRole("dialog")
    expect(within(dialog).getByText(/core, storage/)).toBeTruthy()
    expect(within(dialog).getByText(/keep running there until removed/)).toBeTruthy()
    expect(within(dialog).getByText(uninstall)).toBeTruthy()
  })

  const joinedPi = (build: string | undefined, updateAvailable: boolean, state = "online") => {
    const uninstall = "sudo systemctl disable --now cortex-agent-pi cortex-agent-pi-storage"
    return [
      node("pi", { host: "10.42.0.2", node: "pi", hostname: "nas", address: "10.42.0.2:9450", uninstall, build, updateAvailable, state }),
      node("pi-storage", { host: "10.42.0.2", node: "pi", hostname: "nas", capabilities: ["storage"], address: "10.42.0.2:9452", uninstall, build, updateAvailable, state }),
    ]
  }
  const updateCases = [
    { given: "a joined instance behind the master's build", when: "loaded", then: "Update shown and enabled", nodes: joinedPi("abc", true), shown: true, enabled: true, dot: true },
    { given: "a joined instance on the master's build", when: "loaded", then: "no Update", nodes: joinedPi("abc", false), shown: false, enabled: false, dot: false },
    { given: "a joined instance too old to report its build", when: "loaded", then: "Update shown but off: join it again once", nodes: joinedPi(undefined, false), shown: true, enabled: false, dot: false },
    { given: "a joined instance behind and offline", when: "loaded", then: "Update shown but off", nodes: joinedPi("abc", true, "offline"), shown: true, enabled: false, dot: true },
  ]
  it.each(updateCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ nodes, shown, enabled, dot }) => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...nodes] })
    page()
    const card = await screen.findByTestId("host-10.42.0.2")
    // An update waiting shows as a chip on the card.
    expect(within(card).queryByTestId("update-flag") !== null).toBe(dot)
    openActions(card)
    const button = screen.queryByRole("button", { name: "Update pi" }) as HTMLButtonElement | null
    expect(button !== null).toBe(shown)
    if (button) expect(button.disabled).toBe(!enabled)
  })

  it("GIVEN a joined instance behind the master's build: WHEN Update is confirmed and the node comes back on the new build -> THEN the card shows each step, then Updated", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...joinedPi("abc", true)] })
    api.updateNode.mockResolvedValue({ node: "pi", programs: [{ unit: "cortex-core", sha256: "x" }, { unit: "cortex-storaged", sha256: "y" }], units: ["cortex-agent-pi", "cortex-agent-pi-storage"] })
    page()
    openActions(await screen.findByTestId("host-10.42.0.2"))
    fireEvent.click(screen.getByRole("button", { name: "Update pi" }))
    const dialog = screen.getByRole("dialog")
    expect(within(dialog).getByText(/core, storage/)).toBeTruthy()
    fireEvent.click(within(dialog).getByRole("button", { name: "Update" }))
    await waitFor(() => expect(api.updateNode).toHaveBeenCalledWith("pi"))
    const card = screen.getByTestId("host-10.42.0.2")
    const progress = await within(card).findByRole("status", { name: "Update progress" })
    expect(await within(progress).findByText(/Programs downloaded and checked \(cortex-core, cortex-storaged\)/)).toBeTruthy()
    expect(within(progress).getByText(/Restarting pi's services/).closest("li")?.getAttribute("data-state")).toBe("running")
    openActions(card)
    expect((screen.getByRole("button", { name: "Update pi" }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" })
    // The node comes back on the new build.
    const [pi, piStorage] = joinedPi("def", false)
    api.getNodes.mockResolvedValue({ nodes: [self, { ...pi, uptimeSec: 2 }, piStorage] })
    expect(await within(card).findByText("Updated", {}, { timeout: 4000 })).toBeTruthy()
    expect(within(progress).getByText(/Back online on the new build/).closest("li")?.getAttribute("data-state")).toBe("done")
  })

  it("GIVEN a joined instance: WHEN the master refuses the update -> THEN the card says it failed and why", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...joinedPi("abc", true)] })
    api.updateNode.mockRejectedValue(new Error("pi runs a Cortex too old for this: unlink it and join it again once"))
    page()
    openActions(await screen.findByTestId("host-10.42.0.2"))
    fireEvent.click(screen.getByRole("button", { name: "Update pi" }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Update" }))
    const card = screen.getByTestId("host-10.42.0.2")
    expect(await within(card).findByText("Update failed")).toBeTruthy()
    expect(within(card).getByRole("alert").textContent).toMatch(/join it again once/)
    fireEvent.click(within(card).getByRole("button", { name: "Dismiss" }))
    expect(within(card).queryByRole("status", { name: "Update progress" })).toBeNull()
  })

  it("GIVEN a simulated node: WHEN loaded -> THEN no Update (it did not join by itself)", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, sim] })
    page()
    openActions(await screen.findByTestId("host-sim:sim"))
    await screen.findByRole("button", { name: "Unlink sim" })
    expect(screen.queryByRole("button", { name: "Update sim" })).toBeNull()
  })

  it("GIVEN the master's storage daemon: WHEN removed and confirmed -> THEN the master is asked to remove it from its own host", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, { ...storaged, removable: true }] })
    api.removeService.mockResolvedValue({ agents: [] })
    page()
    fireEvent.click(await screen.findByRole("button", { name: "Show details of storaged" }))
    fireEvent.click(screen.getByRole("button", { name: "Remove storaged" }))
    const dialog = screen.getByRole("dialog")
    expect(within(dialog).getByText(/no longer starts at boot/)).toBeTruthy()
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }))
    await waitFor(() => expect(api.removeService).toHaveBeenCalledWith("local", "storaged"))
  })

  it("GIVEN a joined storage node that can take orders: WHEN network is added and confirmed -> THEN the master is asked to add it there", async () => {
    const [pi, piStorage] = joinedPi("abc", false)
    api.getNodes.mockResolvedValue({ nodes: [self, { ...pi, addable: ["network"] }, { ...piStorage, removable: true }] })
    api.addService.mockResolvedValue({ agents: [] })
    page()
    const card = await screen.findByTestId("host-10.42.0.2")
    fireEvent.click(within(card).getByRole("button", { name: "Show details of pi-storage" }))
    expect(screen.getByRole("button", { name: "Remove pi-storage" })).toBeTruthy()
    closeSheet()
    expect(within(card).queryByRole("button", { name: "Show details of pi" })).toBeNull() // the core goes only with the instance
    openActions(card)
    expect(screen.queryByRole("button", { name: "Remove pi" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Add network to nas" }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add" }))
    await waitFor(() => expect(api.addService).toHaveBeenCalledWith("pi", "network"))
  })

  const renameCases = [
    { given: "the master's own host", when: "renamed to Think-Centre", then: "the master renames its own host, lowercased",
      nodes: [self], card: "host-local", typed: " Think-Centre ", key: "local", sent: "think-centre" },
    { given: "a joined instance that can take orders", when: "renamed", then: "the master asks that instance's core",
      nodes: [self, ...joinedPi("abc", false)], card: "host-10.42.0.2", typed: "opi5", key: "pi", sent: "opi5" },
    { given: "a name with a space", when: "typed", then: "Rename stays off and the rule is shown",
      nodes: [self], card: "host-local", typed: "Think Center", key: "local", sent: "" },
  ]
  it.each(renameCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ nodes, card, typed, key, sent }) => {
    api.getNodes.mockResolvedValue({ nodes })
    api.renameNode.mockResolvedValue({ agents: [] })
    page()
    openActions(await screen.findByTestId(card))
    fireEvent.click(screen.getByRole("button", { name: "Rename nas" }))
    const dialog = screen.getByRole("dialog")
    fireEvent.change(within(dialog).getByLabelText("Hostname"), { target: { value: typed } })
    const button = within(dialog).getByRole("button", { name: "Rename" }) as HTMLButtonElement
    if (!sent) {
      expect(button.disabled).toBe(true)
      expect(within(dialog).getByRole("alert").textContent).toMatch(/no spaces/)
      return
    }
    fireEvent.click(button)
    await waitFor(() => expect(api.renameNode).toHaveBeenCalledWith(key, sent))
  })

  const powerCases = [
    { given: "the master's own host", when: "restarted from its menu and confirmed", then: "this instance restarts itself",
      nodes: [self], card: "host-local", item: "Restart nas", confirm: "Restart", target: null, action: "reboot", says: /This page stops answering/ },
    { given: "the master's own host", when: "shut down and confirmed", then: "this instance shuts itself down, the nodes left unmanaged",
      nodes: [self], card: "host-local", item: "Shut down nas", confirm: "Shut down", target: null, action: "poweroff", says: /unmanaged/ },
    { given: "a joined instance that can take orders", when: "restarted and confirmed", then: "the master asks that instance",
      nodes: [self, ...joinedPi("abc", false)], card: "host-10.42.0.2", item: "Restart nas", confirm: "Restart", target: "pi", action: "reboot", says: /restarts, with every service/ },
    { given: "a joined instance that can take orders", when: "shut down and confirmed", then: "the master asks that instance, power button to come back",
      nodes: [self, ...joinedPi("abc", false)], card: "host-10.42.0.2", item: "Shut down nas", confirm: "Shut down", target: "pi", action: "poweroff", says: /power button/ },
  ]
  it.each(powerCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ nodes, card, item, confirm, target, action, says }) => {
    api.getNodes.mockResolvedValue({ nodes })
    api.powerInstance.mockResolvedValue(undefined)
    page()
    openActions(await screen.findByTestId(card))
    fireEvent.click(screen.getByRole("button", { name: item }))
    const dialog = screen.getByRole("dialog")
    expect(dialog.textContent).toMatch(says)
    fireEvent.click(within(dialog).getByRole("button", { name: confirm }))
    await waitFor(() => expect(api.powerInstance).toHaveBeenCalledWith(target, action))
  })

  // A node's own web UI: this instance and its master, read only.
  const opi = node("opi5", { host: "local", self: true, hostname: "opi5", capabilities: ["storage"], specs: i3, hostUptimeSec: 3600 })
  const boss = (state: string) => node("cortex-master", { host: "master:10.42.0.1", role: "master", hostname: "thinkcentre", address: "10.42.0.1", state, specs: i3, hostUptimeSec: state === "online" ? 7200 : 0 })
  const nodeViewCases = [
    { given: "a node whose master calls", when: "its Nodes page loads", then: "its card and the master's, read only, the master's beating green",
      master: boss("online"), cards: 2, beat: "Online" },
    { given: "a node whose master went silent", when: "its Nodes page loads", then: "the master's heart beats red",
      master: boss("offline"), cards: 2, beat: "Offline" },
    { given: "a node no master has called yet", when: "its Nodes page loads", then: "its own card only",
      master: undefined, cards: 1, beat: "" },
  ]
  it.each(nodeViewCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ master, cards, beat }) => {
    api.getNode.mockResolvedValue({ role: "agent", hostname: "opi5", capabilities: [], baseline: ["disks", "net"] })
    api.getMembership.mockResolvedValue({ self: opi, master })
    api.getNodes.mockRejectedValue(new Error("404"))
    page()
    const own = await screen.findByTestId("host-local")
    expect(within(own).queryByRole("img", { name: /Online|Offline|Degraded/ })).toBeNull() // it serves this page
    expect(within(own).queryByRole("img", { name: "Master" })).toBeNull()
    expect(screen.getAllByTestId(/^host-/)).toHaveLength(cards)
    expect(screen.queryByRole("button", { name: /Add node/ })).toBeNull()
    // Only its own machine can be restarted or shut down from here.
    openActions(own)
    expect(screen.getByRole("button", { name: "Restart opi5" })).toBeTruthy()
    expect(screen.getByRole("button", { name: "Shut down opi5" })).toBeTruthy()
    expect(screen.queryByRole("button", { name: /^(Rename|Refresh specs|Manage|Update|Unlink)/ })).toBeNull()
    expect(screen.queryByRole("link", { name: /Services > Cortex/ })).toBeNull()
    closeSheet()
    if (!master) return
    // The master's sheet holds its record, no action.
    openActions(screen.getByTestId("host-master:10.42.0.1"))
    expect(screen.queryByTestId("instance-actions")).toBeNull()
    expect(screen.queryByTestId("instance-danger")).toBeNull()
    closeSheet()
    const boss = screen.getByTestId("host-master:10.42.0.1")
    expect(within(boss).getByRole("img", { name: "Master" })).toBeTruthy()
    expect(within(boss).getByRole("img", { name: beat })).toBeTruthy()
    expect(within(boss).getByTestId("instance-address").textContent).toBe("10.42.0.1")
    expect(within(boss).queryByRole("region", { name: /Services on/ })).toBeNull() // the node does not know them
  })

  const moduleCases = [
    { given: "a node serving storage", then: "its card lists the storage service, online",
      modules: [{ ...opi, name: "opi5-storage", node: "opi5", self: false, capabilities: ["storage"], address: "local", latencyMs: 2, uptimeSec: 60 }],
      tiles: ["daemon-opi5-storage"], label: "Online" },
    { given: "a node whose storage module is stopped", then: "the service shows offline with the reason",
      modules: [{ ...opi, name: "opi5-storage", node: "opi5", self: false, capabilities: ["storage"], state: "offline", error: "connection refused", uptimeSec: 0 }],
      tiles: ["daemon-opi5-storage"], label: "Offline" },
    { given: "a node with no module (an older core sends none)", then: "no service tile",
      modules: undefined, tiles: [], label: "" },
  ]
  it.each(moduleCases)("GIVEN $given: WHEN its Nodes page loads -> THEN $then", async ({ modules, tiles, label }) => {
    api.getNode.mockResolvedValue({ role: "agent", hostname: "opi5", capabilities: [], baseline: ["disks", "net"] })
    api.getMembership.mockResolvedValue({ self: opi, modules, master: boss("online") })
    api.getNodes.mockRejectedValue(new Error("404"))
    page()
    const own = await screen.findByTestId("host-local")
    expect(screen.getAllByTestId(/^host-/)).toHaveLength(2) // the modules sit on the node's own card
    expect(within(own).queryAllByTestId(/^daemon-.*-/).map((e) => e.dataset.testid)).toEqual(tiles)
    if (label) expect(within(within(own).getByTestId(tiles[0])).getByText(label)).toBeTruthy()
  })

  const reachCases = [
    { given: "a daemon of the master's host", then: "it is reached locally, no port",
      nodes: [self, networkd], tile: "daemon-networkd", fact: "local", noFact: /^port / },
    { given: "a joined node's module", then: "its port is shown",
      nodes: [self, node("pi", { host: "10.42.0.2", node: "pi", hostname: "pi", address: "10.42.0.2:9450" }),
        node("pi-storage", { host: "10.42.0.2", node: "pi", hostname: "pi", capabilities: ["storage"], address: "10.42.0.2:9452" })],
      tile: "daemon-pi-storage", fact: "port 9452", noFact: /^local$/ },
  ]
  it.each(reachCases)("GIVEN $given: WHEN its tile is listed -> THEN $then", async ({ nodes, tile, fact, noFact }) => {
    api.getNodes.mockResolvedValue({ nodes })
    page()
    const t = await screen.findByTestId(tile)
    expect(within(t).getByText(fact)).toBeTruthy()
    expect(within(t).queryByText(noFact)).toBeNull()
  })

  const beatCases = [
    { given: "a joined instance whose every part answers", when: "loaded", then: "a brisk green heartbeat", state: "online", label: "Online", beat: "1s" },
    { given: "a joined instance that is down", when: "loaded", then: "a slow red heartbeat", state: "offline", label: "Offline", beat: "3s" },
  ]
  it.each(beatCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ state, label, beat }) => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...joinedPi("abc", false, state)] })
    page()
    const card = await screen.findByTestId("host-10.42.0.2")
    expect(within(card).getByRole("img", { name: label }).getAttribute("data-beat")).toBe(beat)
  })

  const uptimeCases = [
    { given: "a node whose daemon restarted a minute ago on a machine up for 5 hours", when: "loaded", then: "the machine's uptime",
      over: { uptimeSec: 60, hostUptimeSec: 5 * 3600 }, want: "5h" },
    { given: "a node too old to report the machine's uptime", when: "loaded", then: "no uptime (not the daemon's)",
      over: { uptimeSec: 60 }, want: "" },
    { given: "an offline node", when: "loaded", then: "no uptime",
      over: { uptimeSec: 0, hostUptimeSec: 5 * 3600, state: "offline" }, want: "" },
  ]
  it.each(uptimeCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ over, want }) => {
    const [pi, piStorage] = joinedPi("abc", false)
    api.getNodes.mockResolvedValue({ nodes: [self, { ...pi, ...over }, piStorage] })
    page()
    const card = await screen.findByTestId("host-10.42.0.2")
    const up = within(card).queryByTestId("instance-uptime")
    expect(up?.textContent ?? "").toContain(want)
    if (!want) expect(up).toBeNull()
  })

  const specsCases = [
    { given: "the master's own host", when: "Refresh specs is clicked", then: "the master reads its own again",
      nodes: [self], card: "host-local", key: "local", enabled: true },
    { given: "a joined instance that can take orders", when: "Refresh specs is clicked", then: "the master asks its core",
      nodes: [self, ...joinedPi("abc", false)], card: "host-10.42.0.2", key: "pi", enabled: true },
    { given: "a joined instance too old to take orders", when: "loaded", then: "Refresh specs is off",
      nodes: [self, ...joinedPi(undefined, false)], card: "host-10.42.0.2", key: "", enabled: false },
  ]
  it.each(specsCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ nodes, card, key, enabled }) => {
    api.getNodes.mockResolvedValue({ nodes })
    api.refreshSpecs.mockResolvedValue({ agents: [] })
    page()
    openActions(await screen.findByTestId(card))
    const button = screen.getByRole("button", { name: "Refresh specs of nas" }) as HTMLButtonElement
    expect(button.disabled).toBe(!enabled)
    if (!enabled) return
    fireEvent.click(button)
    await waitFor(() => expect(api.refreshSpecs).toHaveBeenCalledWith(key))
  })

  it("GIVEN a joined node too old to take orders: WHEN loaded -> THEN Rename is off", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...joinedPi(undefined, false)] })
    page()
    openActions(await screen.findByTestId("host-10.42.0.2"))
    expect((screen.getByRole("button", { name: "Rename nas" }) as HTMLButtonElement).disabled).toBe(true)
  })

  it("GIVEN a joined node too old to take orders: WHEN loaded -> THEN no Remove and no Add on it", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...joinedPi(undefined, false)] })
    page()
    const card = await screen.findByTestId("host-10.42.0.2")
    openActions(card)
    expect(screen.queryByRole("button", { name: /^Add / })).toBeNull()
    closeSheet()
    fireEvent.click(within(card).getByRole("button", { name: "Show details of pi-storage" }))
    expect(screen.queryByRole("button", { name: /^Remove / })).toBeNull()
  })

  const summaryCases = [
    { given: "the master with one module down", when: "loaded", then: "one machine online, the module not answering",
      nodes: () => [self, networkd, storaged], online: "1 / 1", services: "1 not answering", updates: "0" },
    { given: "a joined instance behind and offline", when: "loaded", then: "one machine not answering, one update waiting",
      nodes: () => [self, ...joinedPi("abc", true, "offline")], online: "1 / 2", services: "1 not answering", updates: "1" },
  ]
  it.each(summaryCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ nodes, online, services, updates }) => {
    api.getNodes.mockResolvedValue({ nodes: nodes() })
    page()
    await screen.findByTestId("host-local")
    expect(screen.getByTestId("nodes-online").textContent).toContain(online)
    expect(screen.getByTestId("nodes-services").textContent).toContain(services)
    expect(screen.getByTestId("nodes-updates").textContent).toContain(updates)
  })

  const syncCases = [
    { given: "the router config matches the master's copy", when: "loaded", then: "In sync, no Restore", status: synced("in-sync", 12, 12), text: "In sync", restore: false },
    { given: "the router lost its config", when: "loaded", then: "Out of sync, with Restore", status: synced("behind", 0, 12), text: "Out of sync", restore: true },
  ]
  it.each(syncCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ status, text, restore }) => {
    api.getNodes.mockResolvedValue({ nodes: [self, networkd] })
    api.getSyncStatus.mockResolvedValue({ nodes: [status] })
    page()
    const flag = await screen.findByTestId("sync-networkd")
    expect(within(flag).getByText(text)).toBeTruthy()
    expect(within(flag).queryByText("gateway")).toBeNull() // no dataset chips
    expect(within(flag).queryByRole("button", { name: "Restore networkd" }) !== null).toBe(restore)
  })

  it("GIVEN a router behind the master's copy: WHEN restored and confirmed -> THEN the master is asked and Keep is explained", async () => {
    api.getNodes.mockResolvedValue({ nodes: [self, networkd] })
    api.getSyncStatus.mockResolvedValue({ nodes: [synced("behind", 0, 12)] })
    api.restoreDataset.mockResolvedValue(synced("in-sync", 13, 13))
    page()
    fireEvent.click(await screen.findByRole("button", { name: "Restore networkd" }))
    fireEvent.click(screen.getByRole("button", { name: "Restore" }))
    await waitFor(() => expect(api.restoreDataset).toHaveBeenCalledWith("networkd", "gateway"))
    expect((await screen.findByRole("status")).textContent).toContain("press Keep within 90 s")
  })

  const tileCases = [
    { given: "the master", then: "a black server tile with the crown", card: "host-local", hue: "ink", crown: true },
    { given: "a joined node serving storage", then: "a green server tile, no crown", card: "host-10.42.0.2", hue: "green", crown: false },
  ]
  it.each(tileCases)("GIVEN $given: WHEN listed -> THEN $then", async ({ card, hue, crown }) => {
    api.getNodes.mockResolvedValue({ nodes: [self, ...joinedPi("abc", false)] })
    page()
    const el = await screen.findByTestId(card)
    const tile = el.querySelector("header [aria-hidden=true]") as HTMLElement
    expect(tile.getAttribute("style")).toContain(`--tile-${hue}-a`)
    expect(within(el).queryByLabelText("Master") !== null).toBe(crown)
  })
})

describe("JoinSteps", () => {
  const ticket = { node: "opi5", agents: ["opi5"], command: "curl ... | sudo sh", expiresAt: "2099-01-01T00:00:00Z" }
  const testCases = [
    { given: "a page that re-renders every second with a new callback", when: "the node joins", then: "the dialog still sees it", rerenderMs: 1000 },
    { given: "a page that never re-renders", when: "the node joins", then: "the dialog sees it", rerenderMs: 0 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ rerenderMs }) => {
    vi.useFakeTimers()
    try {
      api.getAgents.mockReset()
      api.getAgents.mockResolvedValue({ agents: [{ name: "opi5", capabilities: [] }, { name: "opi5-storage", capabilities: ["storage"] }] })
      const seen = vi.fn()
      const { rerender } = render(<JoinSteps ticket={ticket} onJoined={(d) => seen(d)} />)
      for (let t = 0; t < 7000; t += 500) {
        if (rerenderMs && t % rerenderMs === 0) rerender(<JoinSteps ticket={ticket} onJoined={(d) => seen(d)} />)
        await vi.advanceTimersByTimeAsync(500)
      }
      expect(seen).toHaveBeenCalledTimes(1)
      expect(screen.getByRole("status").textContent).toContain("opi5 joined. Detected modules: storage.")
    } finally {
      vi.useRealTimers()
    }
  })
})
