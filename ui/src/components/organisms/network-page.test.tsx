import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { GatewayData, NetLink } from "@/lib/types"

const getGateway = vi.fn()
const setLan = vi.fn()
const getDnsServers = vi.fn()
const setVpn = vi.fn()
const setVpnPolicies = vi.fn()
const confirmGateway = vi.fn()
const revertGateway = vi.fn()
const switchUsbNic = vi.fn()
const setIface = vi.fn()
const dhcpAction = vi.fn()
const setMdns = vi.fn()
const dnsmasqAction = vi.fn()
const repairRouting = vi.fn()
const setAutoHeal = vi.fn()
const setReservations = vi.fn()
const forgetClient = vi.fn()
const cleanClients = vi.fn()
vi.mock("@/lib/api", () => ({
  setAutoHeal: (...a: unknown[]) => setAutoHeal(...a),
  setReservations: (...a: unknown[]) => setReservations(...a),
  forgetClient: (...a: unknown[]) => forgetClient(...a),
  cleanClients: () => cleanClients(),
  dnsmasqAction: (...a: unknown[]) => dnsmasqAction(...a),
  repairRouting: () => repairRouting(),
  setIface: (...a: unknown[]) => setIface(...a),
  dhcpAction: (...a: unknown[]) => dhcpAction(...a),
  setMdns: (...a: unknown[]) => setMdns(...a),
  getGateway: () => getGateway(),
  setLan: (...a: unknown[]) => setLan(...a),
  getDnsServers: () => getDnsServers(),
  setVpn: (...a: unknown[]) => setVpn(...a),
  setVpnPolicies: (...a: unknown[]) => setVpnPolicies(...a),
  confirmGateway: () => confirmGateway(),
  revertGateway: () => revertGateway(),
  switchUsbNic: (...a: unknown[]) => switchUsbNic(...a),
  GatewayError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock("@/hooks/telemetry-context", () => ({
  useTelemetry: () => ({ snapshot: { net: [{ iface: "end1", rxBps: 2048, txBps: 1024 }] }, histories: null }),
}))

import { leaseChoices, pendingNote } from "@/lib/lease"

import { NetworkPage } from "./network-page"

function link(over: Partial<NetLink>): NetLink {
  return {
    name: "x", mac: "", kind: "ethernet", state: "up", carrier: true, speedMbps: 1000, addresses: [], role: "",
    management: false, configFile: "", lanBlocked: "", mode: "", netmask: "", gateway: "", dns: [], upstream: [], editBlocked: "", ...over,
  }
}

const base: GatewayData = {
  router: true,
  links: [
    link({ name: "end1", role: "wan", management: true, addresses: ["192.168.1.100/24"], lanBlocked: "it holds the default route (WAN)",
      mac: "02:00:00:00:00:01", mode: "static", netmask: "255.255.255.0", gateway: "192.168.1.1", dns: ["8.8.8.8", "8.8.4.4"] }),
    link({ name: "enx020000000006", kind: "usb-ethernet" }),
  ],
  hiddenLinks: 4, defaultGateway: "192.168.1.1", wanIface: "end1", lan: undefined,
  dnsmasq: true,
  mdns: { installed: true, active: true, enabled: true, name: "cortex", hostname: "nas" },
  autoHeal: { enabled: true, events: [] },
  vpn: { backend: "", containers: ["gluetun"], configured: false, enabled: false, killSwitch: false, address: "", endpoint: "", publicKey: "", linkUp: false, rxBytes: 0, txBytes: 0 },
  policies: [], clients: [], usbIssues: [], pending: undefined, forwardRules: true, warnings: [],
}

const withLan: GatewayData = {
  ...base,
  routing: { ipForward: true, persisted: true, nat: true, forward: true, sharing: true },
  dhcpServer: { unit: "cortex-dnsmasq.service", state: "active", error: "", conflict: "", leases: 2 },
  lan: { iface: "enx020000000006", wan: "end1", isolated: false, dhcpServer: "dnsmasq", localDns: true, address: "10.42.0.1/24", dhcp: true, poolOffset: 100, poolSize: 100, dns: ["192.168.1.100"], reservations: [] },
  vpn: { ...base.vpn, backend: "wireguard", configured: true, enabled: true, killSwitch: true, address: "10.64.1.2/32", endpoint: "vpn.example.net:51820", linkUp: true },
  clients: [
    { ip: "10.42.0.101", mac: "02:00:00:00:00:07", hostname: "pixel-8", lease: true, reserved: false, reachable: true, via: "wan", upBps: 0, downBps: 0 },
    { ip: "10.42.0.102", mac: "02:00:00:00:00:0a", hostname: "living-room-tv", lease: true, reserved: false, reachable: false, via: "wan", upBps: 0, downBps: 0 },
  ],
  policies: [{ name: "laptop", address: "10.42.0.30", enabled: true }],
}

// menuItem opens the side sheet of a port card and finds one action in it.
async function menuItem(port: string, label: string): Promise<HTMLElement> {
  fireEvent.click(await screen.findByLabelText(`Show details of ${port}`))
  return screen.findByLabelText(label)
}

describe("NetworkPage", () => {
  beforeEach(() => {
    for (const f of [getGateway, setLan, setVpn, setVpnPolicies, confirmGateway, revertGateway, switchUsbNic, setIface, dhcpAction, setMdns, dnsmasqAction, repairRouting, setAutoHeal, setReservations, forgetClient, cleanClients]) f.mockReset()
  })

  const loadCases = [
    { given: "no gateway yet", when: "loaded", then: "both ports are listed, end1 marked as where you are connected", data: base,
      check: () => {
        expect(screen.getAllByTestId("link-row")).toHaveLength(2)
        expect(screen.getByText(/you are connected here/)).toBeTruthy()
        expect(screen.getByText("Set up LAN")).toBeTruthy()
        expect(screen.queryByTestId("clients-panel")).toBeNull()
      } },
    { given: "the adapter in CD-ROM mode", when: "loaded", then: "the switch offer is shown",
      data: { ...base, usbIssues: [{ device: "2-1", vendor: "0bda", product: "8151", name: "Realtek RTL8153 (driver CD mode)" }] },
      check: () => expect(screen.getByTestId("usb-issue").textContent).toContain("CD-ROM mode") },
    { given: "a LAN, VPN and a rule for an offline laptop", when: "loaded", then: "devices and rule-only rows are merged and sorted", data: withLan,
      check: () => {
        const rows = screen.getAllByTestId("client-row").map((r) => r.textContent ?? "")
        expect(rows).toHaveLength(3)
        expect(rows[0]).toContain("laptop")
        expect(rows[0]).toContain("rule only")
        expect(rows[1]).toContain("pixel-8")
      } },
    { given: "a pending change", when: "loaded", then: "the keep banner counts down",
      data: { ...withLan, pending: { summary: "LAN 10.42.0.1/24 on enx020000000006", deadline: new Date(Date.now() + 60000).toISOString() } },
      check: () => {
        expect(screen.getByTestId("pending-banner").textContent).toMatch(/Reverting in (59|60)s/)
        expect(screen.getAllByText("Change").every((b) => (b as HTMLButtonElement).disabled)).toBe(true)
      } },
    { given: "a node without the network module", when: "loaded", then: "its ports only, a thin basic-features notice instead of the router panels",
      data: { ...withLan, router: false },
      check: () => {
        expect(screen.getAllByTestId("link-row")).toHaveLength(2)
        expect(screen.getByTestId("host-only")).toBeTruthy()
        expect(screen.getByTestId("host-only").textContent).toContain("basic network features only")
        expect(screen.getByTestId("host-only").textContent).toContain("install the network daemon")
        for (const id of ["lan-panel", "vpn-panel", "clients-panel"]) expect(screen.queryByTestId(id)).toBeNull()
        expect(screen.queryByText(/Auto-heal/)).toBeNull()
        expect(screen.queryByText(/Local name/)).toBeNull()
      } },
  ]
  it.each(loadCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ data, check }) => {
    getGateway.mockResolvedValue(data)
    render(<NetworkPage />)
    await waitFor(() => expect(screen.getAllByTestId("link-row").length).toBeGreaterThan(0))
    check()
  })

  it("GIVEN pixel-8 on the WAN: WHEN its VPN switch is turned on -> THEN a rule for its address is added to the list", async () => {
    getGateway.mockResolvedValue(withLan)
    setVpnPolicies.mockResolvedValue(withLan)
    render(<NetworkPage />)
    const row = await screen.findByText("pixel-8").then((el) => el.closest("li")!)
    fireEvent.click(within(row).getByRole("switch"))
    await waitFor(() => expect(setVpnPolicies).toHaveBeenCalled())
    expect(setVpnPolicies.mock.calls[0][0]).toEqual([
      { name: "laptop", address: "10.42.0.30", enabled: true },
      { name: "pixel-8", address: "10.42.0.101", enabled: true },
    ])
  })

  const removalCases = [
    { given: "pixel-8 seen by DHCP", when: "Remove from the list is confirmed in its sheet", then: "it is forgotten only after the confirmation",
      device: "pixel-8", button: "Remove pixel-8 from the list", confirm: "Remove", call: () => expect(forgetClient).toHaveBeenCalledWith("10.42.0.101") },
    { given: "the laptop's VPN rule", when: "Remove the VPN rule is confirmed in its sheet", then: "the rule list is saved without it",
      device: "laptop", button: "Remove VPN rule for 10.42.0.30", confirm: "Remove rule", call: () => expect(setVpnPolicies).toHaveBeenCalledWith([]) },
  ]
  it.each(removalCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ device, button, confirm, call }) => {
    getGateway.mockResolvedValue(withLan)
    forgetClient.mockResolvedValue(withLan)
    setVpnPolicies.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByLabelText(`Show details of ${device}`))
    fireEvent.click(within(screen.getByTestId("device-danger")).getByLabelText(button))
    const dialog = await screen.findByRole("dialog")
    expect(forgetClient).not.toHaveBeenCalled()
    expect(setVpnPolicies).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByText(confirm))
    await waitFor(call)
  })

  const pageCases = [
    { given: "23 LAN devices", when: "loaded", then: "the first 10 show with a pager", next: false, rows: 10, label: "1-10 of 23" },
    { given: "23 LAN devices", when: "Next page is pressed twice", then: "the last 3 show", next: true, rows: 3, label: "21-23 of 23" },
  ]
  it.each(pageCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ next, rows, label }) => {
    const clients = Array.from({ length: 23 }, (_, i) => ({ ...withLan.clients[0], ip: `10.42.0.${110 + i}`, hostname: `dev-${i}`, mac: `02:00:00:00:01:${String(i).padStart(2, "0")}` }))
    getGateway.mockResolvedValue({ ...withLan, clients, policies: [] })
    render(<NetworkPage />)
    await screen.findByTestId("devices-pager")
    if (next) {
      fireEvent.click(screen.getByLabelText("Next page"))
      fireEvent.click(screen.getByLabelText("Next page"))
    }
    expect(screen.getAllByTestId("client-row")).toHaveLength(rows)
    expect(screen.getByTestId("devices-pager").textContent).toContain(label)
  })

  it("GIVEN a pending change: WHEN Keep is pressed -> THEN it is confirmed and the banner goes", async () => {
    getGateway.mockResolvedValue({ ...withLan, pending: { summary: "x", deadline: new Date(Date.now() + 60000).toISOString() } })
    confirmGateway.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByText("Keep"))
    await waitFor(() => expect(screen.queryByTestId("pending-banner")).toBeNull())
    expect(confirmGateway).toHaveBeenCalledOnce()
  })

  it("GIVEN no gateway: WHEN the LAN is set up -> THEN the free port and a non-clashing subnet are sent", async () => {
    getGateway.mockResolvedValue(base)
    setLan.mockResolvedValue({ ...withLan, pending: { summary: "x", deadline: new Date(Date.now() + 60000).toISOString() } })
    render(<NetworkPage />)
    fireEvent.click(await screen.findByText("Set up LAN"))
    fireEvent.click(await screen.findByText("Apply"))
    await waitFor(() => expect(setLan).toHaveBeenCalled())
    expect(setLan.mock.calls[0][0]).toMatchObject({ iface: "enx020000000006", wan: "end1", dhcpServer: "dnsmasq", localDns: true,
      address: "10.42.0.1/24", dhcp: true, dns: ["8.8.8.8", "8.8.4.4"], isolated: false })
  })

  const servers = [
    { name: "adguard", container: true, address: "172.18.0.53", problem: "" },
    { name: "pihole", container: true, address: "172.18.0.54", problem: "does not answer DNS" },
    { name: "systemd-resolved", container: false, address: "127.0.0.53", problem: "" },
  ]
  const lanWith = (over: Partial<NonNullable<GatewayData["lan"]>>): GatewayData => ({ ...withLan, lan: { ...withLan.lan!, ...over } })
  async function lanDialog(d: GatewayData) {
    getGateway.mockResolvedValue(d)
    getDnsServers.mockResolvedValue(servers)
    setLan.mockResolvedValue(d)
    render(<NetworkPage />)
    fireEvent.click(within(await screen.findByTestId("lan-panel")).getByText("Change"))
    await screen.findByText("Apply")
  }
  async function pickDns(name: RegExp) {
    fireEvent.click(screen.getByLabelText("Choose a DNS server"))
    fireEvent.click(await screen.findByRole("button", { name }))
  }
  async function applied() {
    fireEvent.click(screen.getByText("Apply"))
    await waitFor(() => expect(setLan).toHaveBeenCalled())
    return setLan.mock.calls[0][0]
  }

  it.each([
    { when: "its container is picked", pick: /^adguard/, want: { dns: [], dnsContainer: "adguard", dnsBackup: ["192.168.1.100"] } },
    { when: "a service of the host is picked", pick: /^systemd-resolved/, want: { dns: ["127.0.0.53"], dnsContainer: "", dnsBackup: [] } },
    { when: "a public server is picked", pick: /^Cloudflare/, want: { dns: ["1.1.1.1"], dnsContainer: "", dnsBackup: [] } },
  ])("GIVEN a LAN with a typed DNS: WHEN $when -> THEN that is what is saved", async ({ pick, want }) => {
    await lanDialog(withLan)
    await pickDns(pick)
    expect(await applied()).toMatchObject(want)
  })

  it("GIVEN a container that does not answer: WHEN the list opens -> THEN it says why and cannot be picked", async () => {
    await lanDialog(withLan)
    fireEvent.click(screen.getByLabelText("Choose a DNS server"))
    const b = await screen.findByRole("button", { name: /^pihole/ })
    expect(b.textContent).toContain("Cannot be used: does not answer DNS")
    expect((b as HTMLButtonElement).disabled).toBe(true)
  })

  it("GIVEN the LAN asks a container: WHEN the router stops answering DNS -> THEN the devices get the backup", async () => {
    await lanDialog(lanWith({ dns: ["172.18.0.53"], dnsContainer: "adguard", dnsBackup: ["9.9.9.9"] }))
    expect(screen.getByTestId("dns-container").textContent).toBe("adguard")
    fireEvent.click(screen.getByLabelText("Answer DNS on the router"))
    expect(await applied()).toMatchObject({ localDns: false, dns: ["9.9.9.9"], dnsContainer: "", dnsBackup: [] })
  })

  it("GIVEN a refused LAN: WHEN applied -> THEN the server message stays in the dialog", async () => {
    getGateway.mockResolvedValue(base)
    setLan.mockRejectedValue(new Error("10.42.0.0/24 overlaps 10.42.0.0/16 on wg9; pick another subnet"))
    render(<NetworkPage />)
    fireEvent.click(await screen.findByText("Set up LAN"))
    fireEvent.click(await screen.findByText("Apply"))
    expect((await screen.findByTestId("lan-error")).textContent).toContain("pick another subnet")
  })

  const withGluetun: GatewayData = {
    ...withLan,
    vpn: { ...withLan.vpn, backend: "gluetun", address: "172.20.0.2", endpoint: "gluetun",
      gluetun: { container: "gluetun", running: true, health: "healthy", network: "vpn", networks: ["proxy", "vpn"], address: "172.20.0.2",
        bridge: "br-000000000002", tunnelUp: true, forwardReady: true, postRules: "iptables -A FORWARD -s 172.20.0.1/32 -o tun0 -j ACCEPT\n" } },
  }

  it("GIVEN Gluetun as the VPN: WHEN loaded -> THEN the container, its route and the post-rules are shown", async () => {
    getGateway.mockResolvedValue(withGluetun)
    render(<NetworkPage />)
    const info = await screen.findByTestId("gluetun-info")
    expect(info.textContent).toContain("via 172.20.0.2 on vpn (br-000000000002)")
    expect(info.textContent).toContain("ready")
    expect(screen.queryByTestId("post-rules")).toBeNull()
    fireEvent.click(screen.getByText("Keep the rules across Gluetun restarts"))
    expect(screen.getByTestId("post-rules").textContent).toContain("-o tun0 -j ACCEPT")
  })

  it("GIVEN a Gluetun container on the host: WHEN the VPN is set up -> THEN Gluetun is preselected and sent as the backend", async () => {
    getGateway.mockResolvedValue({ ...withLan, vpn: { ...base.vpn } })
    setVpn.mockResolvedValue(withGluetun)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByText("Set up VPN"))
    expect(await screen.findByTestId("gluetun-fields")).toBeTruthy()
    fireEvent.click(screen.getByText("Apply"))
    await waitFor(() => expect(setVpn).toHaveBeenCalled())
    expect(setVpn.mock.calls[0][0]).toMatchObject({ backend: "gluetun", container: "gluetun", enabled: true, killSwitch: true, wireGuard: "" })
  })

  const dhcpWan: GatewayData = {
    ...base,
    links: [
      link({ name: "end1", role: "wan", management: true, addresses: ["192.168.1.57/24"], mac: "02:00:00:00:00:01", mode: "dhcp",
        netmask: "255.255.255.0", gateway: "192.168.1.1", dns: ["192.168.1.1"], config: { mode: "dhcp", address: "", gateway: "", dns: [] },
        lease: { server: "192.168.1.1", renewIn: 43140, expiresIn: 86340 } }),
      base.links[1],
    ],
  }

  const portCases = [
    { given: "netplan's static WAN", then: "its card shows address, gateway and DNS, its sheet mask and MAC, and no lease actions", data: base,
      check: () => {
        const card = screen.getAllByTestId("link-row")[0]
        for (const t of ["192.168.1.100", "192.168.1.1", "8.8.8.8, 8.8.4.4", "Static (system)"]) expect(card.textContent).toContain(t)
        fireEvent.click(within(card).getByLabelText("Show details of end1"))
        const sheet = screen.getByTestId("iface-details")
        for (const t of ["255.255.255.0", "02:00:00:00:00:01"]) expect(sheet.textContent).toContain(t)
        expect(within(sheet).queryByLabelText("Renew the lease on end1")).toBeNull()
        expect(screen.queryByTestId("iface-danger")).toBeNull()
      } },
    { given: "a WAN on DHCP", then: "the lease and its timers are shown, Renew in its sheet and Release in its danger zone", data: dhcpWan,
      check: () => {
        expect(screen.getByTestId("lease").textContent).toBe("from 192.168.1.1, renews in 11h 59m, expires in 23h 59m")
        expect(screen.getAllByTestId("link-row")[0].textContent).toContain("DHCP (set by Cortex)")
        fireEvent.click(screen.getByLabelText("Show details of end1"))
        expect(within(screen.getByTestId("iface-actions")).getByLabelText("Renew the lease on end1")).toBeTruthy()
        expect(within(screen.getByTestId("iface-danger")).getByLabelText("Release the lease on end1")).toBeTruthy()
      } },
    { given: "the LAN served by Cortex's dnsmasq", then: "its card shows this server as gateway and DNS with the upstream it forwards to",
      data: { ...withLan, links: [base.links[0], link({ name: "enx020000000006", kind: "usb-ethernet", role: "lan", mode: "lan", addresses: ["10.42.0.1/24"],
        netmask: "255.255.255.0", gateway: "10.42.0.1", dns: ["10.42.0.1"], upstream: ["94.140.15.15"] })] },
      check: () => {
        const card = screen.getAllByTestId("link-row")[1]
        expect(within(card).getByTestId("link-gateway").textContent).toBe("10.42.0.1 (this server)")
        expect(within(card).getByTestId("link-dns").textContent).toBe("10.42.0.1 -> 94.140.15.15")
      } },
    { given: "avahi announcing cortex", then: "the cortex.local address is highlighted", data: base,
      check: () => expect(screen.getByTestId("mdns-url").textContent).toMatch(/^http:\/\/cortex\.local/) },
    { given: "no avahi", then: "the page points to the Dependencies page", data: { ...base, mdns: { ...base.mdns, installed: false, active: false, enabled: false } },
      check: () => {
        expect(screen.getByTestId("mdns-panel").textContent).toContain("avahi not installed")
        expect(screen.getByText("Dependencies page").getAttribute("href")).toBe("/control-panel/dependencies")
      } },
  ]
  it.each(portCases)("GIVEN $given: WHEN loaded -> THEN $then", async ({ data, check }) => {
    getGateway.mockResolvedValue(data)
    render(<NetworkPage />)
    await waitFor(() => expect(screen.getAllByTestId("link-row").length).toBeGreaterThan(0))
    check()
  })

  it("GIVEN the static WAN you are connected through: WHEN switched to DHCP -> THEN the warning names cortex.local and DHCP is sent", async () => {
    getGateway.mockResolvedValue(base)
    setIface.mockResolvedValue({ ...dhcpWan, pending: { summary: "end1: address from DHCP", deadline: new Date(Date.now() + 90000).toISOString() } })
    render(<NetworkPage />)
    fireEvent.click(await menuItem("end1", "Edit end1"))
    expect(screen.getByTestId("mgmt-warning").textContent).toContain("http://cortex.local")
    fireEvent.click(screen.getByRole("radio", { name: "DHCP (automatic)" }))
    fireEvent.click(screen.getByText("Apply"))
    await waitFor(() => expect(setIface).toHaveBeenCalled())
    expect(setIface.mock.calls[0]).toEqual(["end1", { mode: "dhcp", address: "", gateway: "", dns: [] }])
    expect((await screen.findByTestId("pending-banner")).textContent).toContain("end1: address from DHCP")
  })

  it("GIVEN the WAN: WHEN set to a static address -> THEN address, gateway and DNS are sent", async () => {
    getGateway.mockResolvedValue(dhcpWan)
    setIface.mockResolvedValue(base)
    render(<NetworkPage />)
    fireEvent.click(await menuItem("end1", "Edit end1"))
    fireEvent.click(screen.getByRole("radio", { name: "Static IP" }))
    fireEvent.change(screen.getByLabelText("IP address"), { target: { value: "192.168.1.100/24" } })
    fireEvent.change(screen.getByLabelText("DNS servers"), { target: { value: "192.168.1.100, 1.1.1.1" } })
    fireEvent.click(screen.getByText("Apply"))
    await waitFor(() => expect(setIface).toHaveBeenCalled())
    expect(setIface.mock.calls[0]).toEqual(["end1", { mode: "static", address: "192.168.1.100/24", gateway: "192.168.1.1", dns: ["192.168.1.100", "1.1.1.1"] }])
  })

  it("GIVEN Cortex's setting on the WAN: WHEN reset -> THEN null hands it back to the system", async () => {
    getGateway.mockResolvedValue(dhcpWan)
    setIface.mockResolvedValue(base)
    render(<NetworkPage />)
    fireEvent.click(await menuItem("end1", "Edit end1"))
    fireEvent.click(screen.getByText("Use system settings"))
    await waitFor(() => expect(setIface).toHaveBeenCalledWith("end1", null))
  })

  const leaseCases = [
    { given: "a DHCP WAN", when: "Renew is pressed", then: "the lease is renewed at once", button: "Renew the lease on end1", confirm: false, action: "renew" },
    { given: "a DHCP WAN", when: "Release is confirmed", then: "the lease is released after the warning", button: "Release the lease on end1", confirm: true, action: "release" },
  ]
  it.each(leaseCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ button, confirm, action }) => {
    getGateway.mockResolvedValue(dhcpWan)
    dhcpAction.mockResolvedValue(dhcpWan)
    render(<NetworkPage />)
    fireEvent.click(await menuItem("end1", button))
    if (confirm) {
      const dialog = await screen.findByRole("dialog")
      expect(dialog.textContent).toContain("open http://cortex.local")
      expect(dhcpAction).not.toHaveBeenCalled()
      fireEvent.click(within(dialog).getByText("Release"))
    }
    await waitFor(() => expect(dhcpAction).toHaveBeenCalledWith("end1", action))
  })

  it("GIVEN the name announced: WHEN turned off -> THEN the request keeps the name", async () => {
    getGateway.mockResolvedValue(base)
    setMdns.mockResolvedValue({ ...base, mdns: { ...base.mdns, enabled: false } })
    render(<NetworkPage />)
    fireEvent.click(await screen.findByLabelText("Announce the local name"))
    await waitFor(() => expect(setMdns).toHaveBeenCalledWith({ enabled: false, name: "cortex" }))
  })

  const nasNow: GatewayData = {
    ...withLan,
    dhcpServer: { unit: "cortex-dnsmasq.service", state: "inactive", error: "dnsmasq: failed to create listening socket for port 53: Address already in use",
      conflict: "dnsmasq.service (from the dnsmasq package) is running and holds port 53 on every interface, so Cortex's DHCP server cannot start.", leases: 0 },
  }

  const healthCases = [
    { given: "a healthy LAN", then: "forwarding, NAT, forward rules and the DHCP server read as on", data: withLan,
      check: () => {
        const h = screen.getByTestId("lan-health").textContent ?? ""
        for (const t of ["On, kept at boot", "NAT out of end1", "active", "In place", "2 leases"]) expect(h).toContain(t)
        expect(screen.queryByText("Repair routing")).toBeNull()
        expect(screen.queryByTestId("dhcp-conflict")).toBeNull()
      } },
    { given: "the NAS's state (package dnsmasq on port 53)", then: "the unit's real error and the conflict with its fix are shown", data: nasNow,
      check: () => {
        expect(screen.getByTestId("dhcp-error").textContent).toContain("Address already in use")
        expect(screen.getByTestId("dhcp-conflict").textContent).toContain("Stop the system dnsmasq")
      } },
    { given: "NAT missing", then: "it shows as missing with a Repair button", data: { ...withLan, routing: { ...withLan.routing!, nat: false } },
      check: () => {
        expect(screen.getByTestId("lan-health").textContent).toContain("Missing")
        expect(screen.getByText("Repair routing")).toBeTruthy()
      } },
  ]
  it.each(healthCases)("GIVEN $given: WHEN loaded -> THEN $then", async ({ data, check }) => {
    getGateway.mockResolvedValue(data)
    render(<NetworkPage />)
    await screen.findByTestId("lan-health")
    check()
  })

  it("GIVEN the package's dnsmasq holding port 53: WHEN Stop the system dnsmasq is confirmed -> THEN take-over is sent", async () => {
    getGateway.mockResolvedValue(nasNow)
    dnsmasqAction.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByText("Stop the system dnsmasq"))
    const dialog = await screen.findByRole("dialog")
    expect(dialog.textContent).toContain("systemctl unmask dnsmasq.service")
    expect(dnsmasqAction).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByText("Stop it and start Cortex's"))
    await waitFor(() => expect(dnsmasqAction).toHaveBeenCalledWith("take-over"))
  })

  it("GIVEN NAT missing: WHEN Repair routing is pressed -> THEN the repair is requested", async () => {
    getGateway.mockResolvedValue({ ...withLan, routing: { ...withLan.routing!, nat: false } })
    repairRouting.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByText("Repair routing"))
    await waitFor(() => expect(repairRouting).toHaveBeenCalledOnce())
  })

  it("GIVEN internet sharing on: WHEN switched off -> THEN the LAN is saved isolated", async () => {
    getGateway.mockResolvedValue(withLan)
    setLan.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByLabelText(/Share the internet with the LAN/))
    await waitFor(() => expect(setLan).toHaveBeenCalled())
    expect(setLan.mock.calls[0][0]).toMatchObject({ iface: "enx020000000006", isolated: true })
  })

  it("GIVEN repairs made: WHEN loaded -> THEN the newest show, a failed one marked", async () => {
    getGateway.mockResolvedValue({ ...withLan, autoHeal: { enabled: true, events: [
      { at: new Date().toISOString(), action: "stopped, disabled and masked dnsmasq.service", ok: true },
      { at: new Date().toISOString(), action: "cortex-dnsmasq.service did not start: port 53 in use", ok: false },
    ] } })
    render(<NetworkPage />)
    const list = await screen.findByTestId("autoheal-events")
    expect(list.textContent).toContain("masked dnsmasq.service")
    expect(list.textContent).toContain("failed: cortex-dnsmasq.service did not start")
  })

  it("GIVEN auto-heal on: WHEN switched off -> THEN it is saved off", async () => {
    getGateway.mockResolvedValue(withLan)
    setAutoHeal.mockResolvedValue({ ...withLan, autoHeal: { enabled: false, events: [] } })
    render(<NetworkPage />)
    fireEvent.click(await screen.findByLabelText("Auto-heal the gateway"))
    await waitFor(() => expect(setAutoHeal).toHaveBeenCalledWith(false))
  })

  const deviceCases = [
    { given: "pixel-8 on a DHCP lease", when: "it gets a fixed IP of 10.42.0.20", then: "the reservation list carries it",
      act: async () => {
        fireEvent.click(await screen.findByLabelText("Show details of pixel-8"))
        fireEvent.click(screen.getByRole("button", { name: "Give pixel-8 a fixed IP" }))
        fireEvent.change(screen.getByLabelText("Address"), { target: { value: "10.42.0.20" } })
        fireEvent.click(screen.getByRole("button", { name: "Save" }))
      },
      check: () => expect(setReservations).toHaveBeenCalledWith([{ name: "pixel-8", mac: "02:00:00:00:00:07", ip: "10.42.0.20" }]) },
    { given: "an old entry for living-room-tv", when: "it is removed and confirmed", then: "the router forgets that address",
      act: async () => {
        fireEvent.click(await screen.findByLabelText("Show details of living-room-tv"))
        fireEvent.click(screen.getByRole("button", { name: "Remove living-room-tv from the list" }))
        fireEvent.click(within(await screen.findByRole("dialog")).getByText("Remove"))
      },
      check: () => expect(forgetClient).toHaveBeenCalledWith("10.42.0.102") },
    { given: "duplicate entries", when: "refresh is pressed", then: "the router cleans them up",
      act: async () => fireEvent.click(await screen.findByRole("button", { name: "Refresh and remove duplicate devices" })),
      check: () => expect(cleanClients).toHaveBeenCalled() },
  ]
  it.each(deviceCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ act, check }) => {
    getGateway.mockResolvedValue(withLan)
    for (const f of [setReservations, forgetClient, cleanClients]) f.mockResolvedValue(withLan)
    render(<NetworkPage />)
    await act()
    await waitFor(check)
  })

  it("GIVEN a device with a fixed IP: WHEN its fixed IP is removed -> THEN the list is sent without it and its sheet has no remove button", async () => {
    const fixed = { ...withLan, lan: { ...withLan.lan!, reservations: [{ name: "pixel-8", mac: "02:00:00:00:00:07", ip: "10.42.0.101" }] },
      clients: withLan.clients.map((c) => (c.ip === "10.42.0.101" ? { ...c, reserved: true } : c)) }
    getGateway.mockResolvedValue(fixed)
    setReservations.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click(await screen.findByLabelText("Show details of pixel-8"))
    expect(screen.queryByRole("button", { name: "Remove pixel-8 from the list" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Change the fixed IP of pixel-8" }))
    fireEvent.click(screen.getByRole("button", { name: "Remove fixed IP" }))
    await waitFor(() => expect(setReservations).toHaveBeenCalledWith([]))
  })

  const now = new Date(2026, 11, 5, 14, 0)
  const pendingCases = [
    { given: "a renewal at 14:30", when: "noted", then: "the time is named", renewAt: new Date(2026, 11, 5, 14, 30).toISOString(), want: "still on 10.42.0.101, moves around 14:30" },
    { given: "a renewal already due", when: "noted", then: "it moves any moment", renewAt: new Date(2026, 11, 5, 13, 0).toISOString(), want: "moves any moment" },
    { given: "no lease end known", when: "noted", then: "it moves when it renews", renewAt: undefined, want: "moves when it renews" },
  ]
  it.each(pendingCases)("GIVEN $given: WHEN $when -> THEN $then", ({ renewAt, want }) => {
    const note = pendingNote("10.42.0.101", renewAt, now)
    expect(note).toContain(want)
    expect(note).toContain("reconnect it")
  })

  const choiceCases = [
    { given: "the default lease", when: "offered", then: "five choices", current: undefined, want: [15, 60, 240, 720, 1440] },
    { given: "a stored 90-minute lease", when: "offered", then: "it is kept in order", current: 90, want: [15, 60, 90, 240, 720, 1440] },
  ]
  it.each(choiceCases)("GIVEN $given: WHEN $when -> THEN $then", ({ current, want }) => {
    expect(leaseChoices(current).map(([m]) => m)).toEqual(want)
  })

  it("GIVEN pixel-8 given 10.42.0.20 but still on 10.42.0.101: WHEN loaded -> THEN one row says where it still is", async () => {
    getGateway.mockResolvedValue({ ...withLan, clients: [
      { ip: "10.42.0.20", mac: "02:00:00:00:00:07", hostname: "pixel-8", lease: true, reserved: true, reachable: true, via: "wan", currentIp: "10.42.0.101" },
    ] })
    render(<NetworkPage />)
    expect((await screen.findByTestId("client-pending")).textContent).toContain("still on 10.42.0.101")
    expect(screen.getAllByTestId("client-row")).toHaveLength(2) // pixel-8 and the laptop rule
  })

  it("GIVEN the LAN on a 12h lease: WHEN set to 1 hour -> THEN leaseMinutes 60 is sent", async () => {
    getGateway.mockResolvedValue(withLan)
    setLan.mockResolvedValue(withLan)
    render(<NetworkPage />)
    fireEvent.click((await screen.findAllByRole("button", { name: "Change" }))[0]) // LAN, then VPN
    fireEvent.change(screen.getByLabelText("Lease time"), { target: { value: "60" } })
    fireEvent.click(screen.getByText("Apply"))
    await waitFor(() => expect(setLan).toHaveBeenCalled())
    expect(setLan.mock.calls[0][0]).toMatchObject({ leaseMinutes: 60 })
  })
})
