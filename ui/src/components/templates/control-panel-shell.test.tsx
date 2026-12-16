import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { SECTIONS } from "@/lib/sections"
import type { NodeInfo, NodeSummary, ResourceSnapshot } from "@/lib/types"

const api = vi.hoisted(() => ({ getNode: vi.fn(), getNodes: vi.fn(), getNodeState: vi.fn(), setTargetNode: vi.fn(), setCoreNode: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { HeaderActions } from "@/components/molecules/header-actions"
import { GlobalPalette } from "@/components/organisms/global-palette"
import { TelemetryProvider } from "@/hooks/use-telemetry"

import { ControlPanelShell } from "./control-panel-shell"

const local = (name: string) => ({ name, location: "local", available: true })
const remote = (name: string, available: boolean, nodes: string[]) => ({ name, location: "remote", available, nodes, node: nodes[0] })

// Search shows the URL's query, so a test can read ?instance=.
function Search() {
  return <output data-testid="search">{useLocation().search}</output>
}

function renderAt(path: string, snapshot: ResourceSnapshot | null = null) {
  render(
    <TelemetryProvider snapshot={snapshot}>
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/control-panel" element={<ControlPanelShell state={null} onRefresh={async () => {}} onLogout={async () => {}} />}>
          <Route path="network" element={<p>network page</p>} />
          <Route path="disks" element={<p>disks page</p>} />
          <Route path="backup" element={<p>backup page</p>} />
          <Route path="storage" element={<p>storage page</p>} />
          <Route path="file-services" element={<p>file sharing page</p>} />
          <Route path="firewall" element={<p>firewall page</p>} />
          <Route path="services" element={<p>services page</p>} />
          <Route path="topology" element={<p>topology page</p>} />
          <Route path="scheduler" element={<HeaderActions><button type="button">Add job</button></HeaderActions>} />
        </Route>
      </Routes>
      <GlobalPalette />
      <Search />
    </MemoryRouter>
    </TelemetryProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getNodes.mockResolvedValue({ nodes: [] })
  api.getNodeState.mockResolvedValue({ cards: {} })
  // The test environment has no Web Storage: an in-memory one.
  const mem = new Map<string, string>()
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => mem.get(k) ?? null,
    setItem: (k: string, v: string) => void mem.set(k, v),
    removeItem: (k: string) => void mem.delete(k),
    clear: () => mem.clear(),
  })
})

const summary = (name: string, over: Partial<NodeSummary> = {}): NodeSummary => ({
  name, host: name, role: "agent", self: false, capabilities: ["network"], baseline: ["disks"], simulated: false,
  state: "online", latencyMs: 2, cpuPct: 0, memUsedBytes: 0, memTotalBytes: 0, uptimeSec: 0, net: [], ...over,
})
// The master's host: the master and its two daemons.
const self = summary("local", { host: "local", self: true, role: "master", hostname: "nas", capabilities: [], baseline: ["disks", "net"] })
const networkd = summary("networkd", { host: "local", daemon: "cortex-networkd", hostname: "nas", capabilities: ["network"], baseline: ["net"] })
const storaged = summary("storaged", { host: "local", daemon: "cortex-storaged", hostname: "nas", capabilities: ["storage"], baseline: [] })
const off = (n: NodeSummary): NodeSummary => ({ ...n, state: "offline" })
const master = (net: boolean, sto: boolean): NodeInfo => ({
  role: "master", hostname: "nas", baseline: ["disks", "net"],
  capabilities: [remote("network", net, ["networkd"]), remote("storage", sto, ["storaged"])],
})

describe("ControlPanelShell on a node", () => {
  const testCases: { given: string; when: string; then: string; node: NodeInfo; nodes: NodeSummary[]; path: string; show: string; nav: [string, string][] }[] = [
    {
      given: "a master whose daemons run", when: "Connections is open", then: "the page shows, no banner",
      node: master(true, true), nodes: [self, networkd, storaged],
      path: "/control-panel/network", show: "network page", nav: [],
    },
    {
      given: "a master whose network daemon is stopped", when: "Connections is open", then: "the host network shows, a degraded chip in the context bar",
      node: master(false, true), nodes: [self, off(networkd), storaged],
      path: "/control-panel/network", show: "degraded-chip", nav: [["Connections", "basic"]],
    },
    {
      given: "a master whose storage daemon is stopped", when: "Storage Pools is open", then: "a calm stopped notice replaces the page",
      node: master(true, false), nodes: [self, networkd, off(storaged)],
      path: "/control-panel/storage", show: "stopped-notice", nav: [["Storage Pools", "disabled"], ["Backup", "disabled"]],
    },
    {
      given: "a master with no storage module anywhere", when: "Backup is open", then: "the Storage module card, Backup greyed out as missing",
      node: { ...master(true, false), capabilities: [remote("network", true, ["networkd"]), { name: "storage", location: "remote", available: false }] }, nodes: [self, networkd],
      path: "/control-panel/backup", show: "module-required", nav: [["Backup", "missing"], ["Shared Folders", "missing"]],
    },
    {
      given: "a network node's own core UI", when: "Backup is open", then: "storage sections leave the nav, its own Disks stay",
      node: { role: "agent", hostname: "router", capabilities: [local("network")], baseline: ["disks"] }, nodes: [],
      path: "/control-panel/backup", show: "remote-notice", nav: [],
    },
    {
      given: "a simulated network node", when: "Disks is open", then: "it has no real disks: absent",
      node: { role: "agent", hostname: "router", capabilities: [local("network")], baseline: [] }, nodes: [],
      path: "/control-panel/disks", show: "remote-notice", nav: [],
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ node, nodes, path, show, nav }) => {
    api.getNode.mockResolvedValue(node)
    api.getNodes.mockResolvedValue({ nodes })
    renderAt(path)
    await waitFor(() => expect(api.getNode).toHaveBeenCalled())
    if (show.endsWith(" page")) await waitFor(() => expect(screen.getByText(show)).toBeTruthy())
    else await waitFor(() => expect(screen.getByTestId(show)).toBeTruthy())
    if (show === "degraded-chip") expect(screen.getByText("network page")).toBeTruthy()
    if (show === "stopped-notice") expect(screen.getByTestId(show).textContent).toContain("cortex-storaged is stopped on nas")
    expect(screen.queryByTestId("degraded-chip") !== null).toBe(show === "degraded-chip")
    // A node's own UI is its core's, a normal instance: no rescue banner.
    expect(screen.queryByTestId("rescue-banner")).toBeNull()
    const links = within(screen.getByRole("navigation")).getAllByRole("link").map((a) => a.textContent ?? "")
    for (const [section, tag] of nav) expect(links.find((l) => l.startsWith(section))?.toLowerCase()).toContain(tag)
    // A greyed-out section is no link to follow: missing and disabled ones
    // are not clickable, basic ones still are.
    for (const [section, tag] of nav) {
      const el = within(screen.getByRole("navigation")).getAllByRole("link").find((a) => (a.textContent ?? "").startsWith(section))
      expect(el?.getAttribute("aria-disabled") === "true").toBe(tag === "missing" || tag === "disabled")
      expect(el?.getAttribute("href") ?? null).toBe(tag === "missing" || tag === "disabled" ? null : `/control-panel/${SECTIONS.find((s) => s.label === section)?.to}`)
    }
    if (node.role === "agent") {
      expect(links.some((l) => l.startsWith("Backup"))).toBe(false)
      expect(links.some((l) => l.startsWith("Disks"))).toBe((node.baseline ?? []).includes("disks"))
    }
  })
})

const router = summary("gw", { host: "192.168.1.2", hostname: "router", baseline: ["disks", "net"] })

describe("ControlPanelShell node selector", () => {
  const testCases = [
    { given: "the master host and a gateway node", when: "Connections is open", then: "both hosts are offered, the master's picked", path: "/control-panel/network",
      nodes: [self, networkd, storaged, router], want: ["nas (Master Node)", "router (Gateway Node)"], picked: "nas" },
    { given: "the master host and a gateway node", when: "Backup is open", then: "only the master's host stores: the picker is fixed on it", path: "/control-panel/backup",
      nodes: [self, networkd, storaged, router], want: [], picked: "nas (Master Node)", page: "backup page" },
    { given: "a single machine", when: "Connections is open", then: "the picker is fixed on it, its page shows", path: "/control-panel/network",
      nodes: [self, networkd, storaged], want: [], picked: "nas (Master Node)", page: "network page" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ path, nodes, want, picked, page }) => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes })
    renderAt(path)
    await waitFor(() => expect(api.getNodes).toHaveBeenCalled())
    const sel = await screen.findByTestId("node-selector")
    if (want.length === 0) {
      await waitFor(() => expect(screen.getByText(page ?? "")).toBeTruthy())
      expect(sel.textContent).toContain(picked)
      expect(sel.tagName).not.toBe("BUTTON")
      return
    }
    fireEvent.click(sel)
    const radios = within(await screen.findByTestId("node-options")).getAllByRole("radio")
    expect(radios.map((r) => r.textContent ?? "").map((t) => want.find((w) => t.includes(w)))).toEqual(want)
    expect(radios.find((r) => r.getAttribute("aria-checked") === "true")?.textContent).toContain(picked)
  })

  it("GIVEN the master host: WHEN Network is open -> THEN requests name its network daemon", async () => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storaged, router] })
    renderAt("/control-panel/network")
    await screen.findByTestId("node-selector")
    await waitFor(() => expect(api.setTargetNode).toHaveBeenLastCalledWith("networkd"))
  })

  it("GIVEN two hosts: WHEN the gateway is picked -> THEN requests name it and its state is read", async () => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storaged, router] })
    renderAt("/control-panel/network")
    fireEvent.click(await screen.findByTestId("node-selector"))
    fireEvent.click(within(await screen.findByTestId("node-options")).getByText("router (Gateway Node)"))
    await waitFor(() => expect(api.setTargetNode).toHaveBeenLastCalledWith("gw"))
    await waitFor(() => expect(api.getNodeState).toHaveBeenCalledWith("gw"))
    expect(screen.getByTestId("search").textContent).toBe("?instance=router")
  })

  it("GIVEN storage on the router: WHEN File Sharing opens -> THEN its module answers, and its core for the accounts", async () => {
    const core = { ...router, name: "router-core", capabilities: [] }
    const storage = { ...router, name: "router-storage", capabilities: ["storage"], daemon: "cortex-storaged" }
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storage, core] })
    renderAt("/control-panel/file-services?instance=router")
    await screen.findByTestId("node-selector")
    await waitFor(() => expect(api.setTargetNode).toHaveBeenLastCalledWith("router-storage"))
    expect(api.setCoreNode).toHaveBeenLastCalledWith("router-core")
  })

  const urlCases = [
    { given: "two hosts", when: "Network opens with no instance", then: "this instance, the URL left bare",
      path: "/control-panel/network", nodes: [self, networkd, storaged, router], target: "networkd", never: "gw", search: "" },
    { given: "two hosts", when: "Network opens with ?instance=router", then: "the router is shown at once and kept in the URL",
      path: "/control-panel/network?instance=router", nodes: [self, networkd, storaged, router], target: "gw", never: "networkd", search: "?instance=router" },
    { given: "two hosts", when: "?instance= names this instance", then: "this instance, the parameter dropped",
      path: "/control-panel/network?instance=nas", nodes: [self, networkd, storaged, router], target: "networkd", never: "gw", search: "" },
    { given: "storage only on the router", when: "Storage opens with no instance", then: "the router is shown and named in the URL",
      path: "/control-panel/storage", nodes: [self, networkd, { ...router, capabilities: ["storage"] }], target: "gw", never: "local", search: "?instance=router" },
  ]
  it.each(urlCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ path, nodes, target, never, search }) => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes })
    renderAt(path)
    await screen.findByTestId("node-selector")
    await waitFor(() => expect(screen.getByTestId("search").textContent).toBe(search))
    await waitFor(() => expect(api.setTargetNode).toHaveBeenLastCalledWith(target))
    // The page never mounts against another host first.
    expect(api.setTargetNode).not.toHaveBeenCalledWith(never)
  })
})

describe("ControlPanelShell layout", () => {
  const testCases: { given: string; when: string; then: string; path: string; stored: string | null; click: boolean; collapsed: boolean; wide: boolean }[] = [
    { given: "no stored choice", when: "Disks is open", then: "the sidebar is expanded and the content centered",
      path: "/control-panel/disks", stored: null, click: false, collapsed: false, wide: false },
    { given: "no stored choice", when: "the collapse button is pressed", then: "the rail collapses and the choice is stored",
      path: "/control-panel/disks", stored: null, click: true, collapsed: true, wide: false },
    { given: "a stored collapsed rail", when: "the expand button is pressed", then: "the sidebar expands and the choice is stored",
      path: "/control-panel/disks", stored: "collapsed", click: true, collapsed: false, wide: false },
    { given: "a stored collapsed rail", when: "Topology is open", then: "the rail stays collapsed, the canvas spans the width",
      path: "/control-panel/topology", stored: "collapsed", click: false, collapsed: true, wide: true },
    { given: "no stored choice", when: "Firewall is open", then: "its tables stay in the centered column",
      path: "/control-panel/firewall", stored: null, click: false, collapsed: false, wide: false },
    { given: "no stored choice", when: "Services is open", then: "its table stays in the centered column",
      path: "/control-panel/services", stored: null, click: false, collapsed: false, wide: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ path, stored, click, collapsed, wide }) => {
    if (stored) localStorage.setItem("cortex.sidebar", stored)
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storaged] })
    renderAt(path)
    await waitFor(() => expect(api.getNode).toHaveBeenCalled())
    if (click) fireEvent.click(screen.getByRole("button", { name: stored === "collapsed" ? "Expand sidebar" : "Collapse sidebar" }))
    expect(screen.getByTestId("section-rail").getAttribute("data-collapsed")).toBe(String(collapsed))
    expect(screen.getByTestId("section-body").getAttribute("data-wide")).toBe(String(wide))
    if (click) expect(localStorage.getItem("cortex.sidebar")).toBe(collapsed ? "collapsed" : "expanded")
    // Collapsed or not, every section keeps its name for readers.
    const links = within(screen.getByRole("navigation")).getAllByRole("link").map((a) => a.textContent ?? "")
    expect(links.some((l) => l.startsWith("Disks"))).toBe(true)
  })

  const critical = { status: "critical", net: [], cpu: { overallPct: 95, cores: [] }, mem: { usedBytes: 1, totalBytes: 1 } } as unknown as ResourceSnapshot
  const statusCases = [
    { given: "the master alone", then: "it says healthy, green", nodes: [self, networkd, storaged], snapshot: null, detail: "Healthy - master", tone: "bg-success", health: "ok" },
    { given: "the master and an online gateway", then: "it counts one linked host", nodes: [self, networkd, storaged, router], snapshot: null, detail: "Healthy - master, 1 linked", tone: "bg-success", health: "ok" },
    { given: "the master and an offline gateway", then: "it says degraded, orange", nodes: [self, networkd, storaged, off(router)], snapshot: null, detail: "Degraded - master, 1 linked, 1 offline", tone: "bg-warning", health: "warn" },
    { given: "the master past its critical threshold", then: "it says unhealthy, red", nodes: [self, networkd, storaged], snapshot: critical, detail: "Unhealthy - master", tone: "bg-danger", health: "bad" },
  ]
  it.each(statusCases)("GIVEN $given: WHEN the sidebar renders -> THEN $then", async ({ nodes, snapshot, detail, tone, health }) => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes })
    renderAt("/control-panel/disks", snapshot)
    await waitFor(() => expect(screen.getByTestId("master-status").textContent).toBe(`nas${detail}`))
    expect(screen.getByTestId("master-status").getAttribute("href")).toBe("/control-panel/nodes")
    expect(screen.getByTestId("master-status").getAttribute("data-health")).toBe(health)
    expect(screen.getByTestId("master-status").querySelector(`.${tone}`)).not.toBeNull()
  })

  it("GIVEN a section open: WHEN Cmd-K is pressed -> THEN the global palette opens the picked section", async () => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storaged] })
    renderAt("/control-panel/disks")
    await waitFor(() => expect(api.getNode).toHaveBeenCalled())
    expect(screen.queryByTestId("search-trigger")).toBeNull()
    fireEvent.keyDown(document, { key: "k", metaKey: true })
    fireEvent.change(await screen.findByPlaceholderText("Search Cortex..."), { target: { value: "fire" } })
    fireEvent.click(screen.getByRole("button", { name: /Firewall/ }))
    await waitFor(() => expect(screen.getByText("firewall page")).toBeTruthy())
    // The top bar holds only the path; the title lives in the page card.
    expect(screen.getByTestId("crumbs").textContent).toBe("/Control Panel/Network/Firewall")
    expect(within(screen.getByTestId("page-card")).getByRole("heading", { level: 1 }).textContent).toBe("Firewall")
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1)
  })

  it("GIVEN any section: WHEN it renders -> THEN the top bar carries the clock, Refresh and Log out", async () => {
    api.getNode.mockResolvedValue(master(true, true))
    renderAt("/control-panel/disks")
    const bar = screen.getByRole("banner")
    expect(within(bar).getByRole("button", { name: "Refresh" })).toBeTruthy()
    expect(within(bar).getByRole("button", { name: "Log out" })).toBeTruthy()
    expect(within(bar).getByText(/UTC/)).toBeTruthy()
  })

  it("GIVEN a page with its own action: WHEN it renders -> THEN the action sits in the page card", async () => {
    api.getNode.mockResolvedValue(master(true, true))
    api.getNodes.mockResolvedValue({ nodes: [self, networkd, storaged] })
    renderAt("/control-panel/scheduler")
    await waitFor(() => expect(within(screen.getByTestId("page-actions")).getByRole("button", { name: "Add job" })).toBeTruthy())
  })
})
