import type { HostView } from "@/lib/topology"
import type { DisksData, FilesystemsData, FirewallData, GatewayClient, GatewayData, NetLink, NodeSummary } from "@/lib/types"

// A two-machine cluster for the topology tests: a master with a storage
// daemon, an uplink into the LAN and a two-bay USB enclosure (one bay
// empty), and a router node with networkd, an onboard WAN port, a USB LAN
// adapter, a VPN and three devices (one out by the VPN, one isolated, one
// idle).

export const node = (name: string, over: Partial<NodeSummary> = {}): NodeSummary => ({
  name, host: name, role: "agent", self: false, capabilities: [], baseline: ["disks", "net"], simulated: false,
  state: "online", latencyMs: 3, cpuPct: 10, memUsedBytes: 1, memTotalBytes: 4, uptimeSec: 9, net: [], ...over,
} as NodeSummary)

export const nodes: NodeSummary[] = [
  node("local", { host: "nas", self: true, role: "master", hostname: "nas", capabilities: [],
    specs: { os: "", kernel: "", arch: "", board: "", form: "desktop", cpu: "i3-8100", cores: 4, memBytes: 8 * 2 ** 30, gpu: "", npu: "", vpu: "" } }),
  node("nas-storage", { host: "nas", capabilities: ["storage"], daemon: "cortex-storaged" }),
  node("gw", { host: "gw", hostname: "gw", address: "10.42.0.1:8080", latencyMs: 2,
    net: [{ iface: "end1", rxBps: 900_000, txBps: 100_000 }] }),
  node("gw-network", { host: "gw", capabilities: ["network"], daemon: "cortex-networkd" }),
]

const link = (over: Partial<NetLink>): NetLink => ({
  name: "", mac: "", kind: "ethernet", state: "up", carrier: true, speedMbps: 1000, addresses: [], role: "", management: false,
  configFile: "", lanBlocked: "", mode: "", netmask: "", gateway: "", dns: [], upstream: [], editBlocked: "", ...over,
} as NetLink)

const client = (ip: string, hostname: string, over: Partial<GatewayClient> = {}): GatewayClient => ({
  ip, mac: "", hostname, lease: true, reserved: false, reachable: true, via: "wan", upBps: 0, downBps: 0, ...over,
} as GatewayClient)

export const routerGw = {
  router: true, wanIface: "end1", hiddenLinks: 0, defaultGateway: "", dnsmasq: true,
  links: [
    link({ name: "end1", role: "wan", addresses: ["203.0.113.7/24"] }),
    link({ name: "enx1", kind: "usb-ethernet", role: "lan", addresses: ["10.42.0.1/24"],
      usb: { product: "Realtek USB 10/100/1000 LAN", id: "0bda:8153", port: "2-1", speedMbps: 5000, version: "3.00" } }),
  ],
  lan: { iface: "enx1", address: "10.42.0.1/24" },
  vpns: [{ id: "vpn0", name: "Home", backend: "wireguard", exclusive: true, enabled: true, linkUp: true, killSwitch: true, address: "10.64.0.2/32",
    endpoint: "vpn.example.net:51820", rxBytes: 1000, txBytes: 0, publicKey: "" }],
  clients: [
    client("10.42.0.20", "phone", { via: "vpn", vpn: "vpn0", upBps: 2000, downBps: 8000 }),
    client("10.42.0.30", "tv", { upBps: 500 }),
    client("10.42.0.40", "laptop"),
  ],
  policies: [], usbIssues: [], warnings: [], forwardRules: true,
} as unknown as GatewayData

export const firewall = { aliases: [], routes: [], builtins: [], applied: true, dropped: 3,
  rules: [{ id: "r1", name: "isolate tv", enabled: true, action: "block", from: "10.42.0.30", to: "any", proto: "any", hits: 3 }],
} as unknown as FirewallData

export const nasGw = {
  router: false, wanIface: "", links: [link({ name: "enp1s0", addresses: ["10.42.0.10/24"] })], clients: [], policies: [],
  vpns: [], usbIssues: [], warnings: [],
} as unknown as GatewayData

const usbDisk = (dev: string, port: string, bay: string) => ({
  present: true, device: `/dev/${dev}`, bayLabel: bay, alias: "", sizeBytes: 2 * 2 ** 40,
  link: { transport: "USB", bridge: "VIA Labs USB3.1 SATA Bridge", usbVersion: "3.10", speed: "5000 Mbps", driver: "uas", usbPort: port },
})

export const nasDisks = {
  disks: [usbDisk("sdb", "8-1.2", "Bay 2"), usbDisk("sda", "8-1.1", "Bay 1")],
  bays: [{ no: 1, label: "Bay 1", diskId: "a" }, { no: 2, label: "Bay 2", diskId: "b" }, { no: 3, label: "Bay 3", diskId: "" }],
} as unknown as DisksData

export const nasFs = {
  filesystems: [{ mount: "/srv/media", label: "MEDIA", disks: [{ parent: "sda" }, { parent: "sdb" }] }],
} as unknown as FilesystemsData

export const views: Record<string, HostView> = {
  nas: { gw: nasGw, fw: null, disks: nasDisks, filesystems: nasFs },
  gw: { gw: routerGw, fw: firewall, disks: null, filesystems: null },
}
