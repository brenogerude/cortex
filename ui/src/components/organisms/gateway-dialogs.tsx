import { useState } from "react"

import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DnsField } from "@/components/molecules/dns-field"
import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { GatewayError, setLan, setReservations, setVpn } from "@/lib/api"
import { toast } from "@/lib/toast"
import { lanCandidates, KIND_LABEL, suggestLanAddress } from "@/lib/gateway"
import { leaseChoices } from "@/lib/lease"
import type { DhcpReservation, GatewayData, LanConfig } from "@/lib/types"

const field = "w-56 rounded-lg"

const addresses = (s: string) => s.split(/[\s,]+/).filter(Boolean)

// LanDialog sets up (or changes, or turns off) the LAN gateway: which port,
// the router address and the DHCP server (fixed addresses are set per device
// in the LAN devices list). Every save is
// applied and then reverted unless kept, so a mistake undoes itself.
export function LanDialog({
  data,
  onOpenChange,
  onSaved,
}: {
  data: GatewayData
  onOpenChange: (v: boolean) => void
  onSaved: (d: GatewayData) => void
}) {
  const candidates = lanCandidates(data)
  const taken = data.links.filter((l) => l.role !== "lan").flatMap((l) => l.addresses)
  // Upstream DNS default: what the WAN itself uses (its router's resolver),
  // never an address on this box, which answers no DNS unless a DNS
  // container runs there.
  const own = data.links.flatMap((l) => l.addresses.map((a) => a.split("/")[0]))
  const wanDns = (data.links.find((l) => l.role === "wan")?.dns ?? []).filter((d) => d.includes(".") && !own.includes(d))
  const suggestedDns = wanDns.length ? wanDns.slice(0, 2) : data.defaultGateway ? [data.defaultGateway] : ["1.1.1.1"]
  const [lan, setL] = useState<LanConfig>(
    () =>
      data.lan ?? {
        iface: candidates[0]?.name ?? "",
        wan: data.wanIface,
        isolated: false,
        address: suggestLanAddress(taken),
        dhcp: true,
        dhcpServer: data.dnsmasq ? "dnsmasq" : "networkd",
        localDns: data.dnsmasq,
        poolOffset: 100,
        poolSize: 100,
        dns: suggestedDns,
        reservations: [],
      },
  )
  const [container, setContainer] = useState(lan.dnsContainer ?? "")
  const [backup, setBackup] = useState(() => (lan.dnsContainer ? lan.dnsBackup ?? [] : suggestedDns).join(", "))
  const [dns, setDns] = useState(() => (lan.dnsContainer ? lan.dnsBackup?.length ? lan.dnsBackup : suggestedDns : lan.dns).join(", "))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const set = <K extends keyof LanConfig>(k: K, v: LanConfig[K]) => setL((p) => ({ ...p, [k]: v }))

  // A container is asked by the router, never by the devices themselves.
  function answerDns(on: boolean) {
    set("localDns", on)
    if (!on) setContainer("")
  }

  function choose(name: string) {
    if (name && !container && dns.trim()) setBackup(dns)
    setContainer(name)
  }

  async function save(next: LanConfig | null) {
    setSaving(true)
    setError("")
    try {
      const body = next && {
        ...next, dns: container ? [] : addresses(dns), dnsContainer: container, dnsBackup: container ? addresses(backup) : [],
      }
      onSaved(await setLan(body))
      toast.success(body ? "LAN settings saved" : "LAN settings reset")
      onOpenChange(false)
    } catch (e) {
      if (e instanceof GatewayError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{data.lan ? "LAN gateway" : "Set up the LAN gateway"}</DialogTitle>
          <DialogDescription>
            Devices plugged into this port get an address from Cortex and reach the internet through{" "}
            {data.wanIface || "the WAN"}. The WAN port and its address are never changed from here.
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4">
          <SettingRow label="WAN port" hint="Internet side; LAN traffic is masqueraded out of it. Only the port with the default route qualifies." htmlFor="lan-wan">
            <select id="lan-wan" value={lan.wan || data.wanIface} onChange={(e) => set("wan", e.target.value)}
              className="h-9 w-56 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
              {data.links.filter((l) => l.kind === "ethernet" || l.kind === "usb-ethernet").map((l) => (
                <option key={l.name} value={l.name} disabled={l.name !== data.wanIface}>
                  {l.name} ({KIND_LABEL[l.kind] ?? l.kind}){l.name !== data.wanIface ? " - no default route" : ""}
                </option>
              ))}
            </select>
          </SettingRow>
          <SettingRow label="LAN port" hint="A second Ethernet port, e.g. the USB adapter." htmlFor="lan-iface">
            <select id="lan-iface" value={lan.iface} onChange={(e) => set("iface", e.target.value)}
              className="h-9 w-56 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
              {candidates.length === 0 && <option value="">No free port</option>}
              {candidates.map((l) => (
                <option key={l.name} value={l.name}>{l.name} ({KIND_LABEL[l.kind] ?? l.kind})</option>
              ))}
            </select>
          </SettingRow>
          <SettingRow label="Router address" hint="Cortex's address on the LAN, with the subnet size." htmlFor="lan-addr">
            <Input id="lan-addr" value={lan.address} onChange={(e) => set("address", e.target.value)} className={`${field} font-mono text-xs`} />
          </SettingRow>

          <fieldset className="flex flex-col gap-3 border-t border-line pt-3">
            <legend className="micro">DHCP server</legend>
            <SettingRow label="Server" hint={data.dnsmasq ? "dnsmasq also answers DNS and names devices; built-in is systemd-networkd's." : "Install dnsmasq on the Dependencies page to use it."} htmlFor="lan-engine">
              <select id="lan-engine" value={lan.dhcpServer} onChange={(e) => { set("dhcpServer", e.target.value); if (e.target.value !== "dnsmasq") answerDns(false) }}
                className="h-9 w-56 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
                <option value="dnsmasq" disabled={!data.dnsmasq}>dnsmasq{data.dnsmasq ? "" : " (not installed)"}</option>
                <option value="networkd">Built-in (systemd-networkd)</option>
              </select>
            </SettingRow>
            <SettingRow label="Hand out addresses" hint="Off: clients need a fixed address in the subnet." htmlFor="lan-dhcp">
              <ToggleSwitch id="lan-dhcp" checked={lan.dhcp} onChange={(v) => set("dhcp", v)} />
            </SettingRow>
            {lan.dhcpServer === "dnsmasq" && (
              <SettingRow label="Answer DNS on the router" hint="Clients ask Cortex, which forwards to the servers below and resolves device names under .lan." htmlFor="lan-localdns">
                <ToggleSwitch id="lan-localdns" checked={lan.localDns} onChange={answerDns} />
              </SettingRow>
            )}
            {lan.dhcp && (
              <>
                <SettingRow label="Pool" hint="First host number and how many addresses." htmlFor="lan-pool">
                  <div className="flex w-56 items-center gap-2">
                    <Input id="lan-pool" type="number" min={1} value={lan.poolOffset} aria-label="Pool start"
                      onChange={(e) => set("poolOffset", Number(e.target.value))} className="rounded-lg" />
                    <span className="text-muted-foreground">+</span>
                    <Input type="number" min={1} value={lan.poolSize} aria-label="Pool size"
                      onChange={(e) => set("poolSize", Number(e.target.value))} className="rounded-lg" />
                  </div>
                </SettingRow>
                <SettingRow label="Lease time" hint="How long a device keeps its address. Devices ask again at half of it, so a shorter lease moves them to a new fixed IP sooner." htmlFor="lan-lease">
                  <select id="lan-lease" value={lan.leaseMinutes || 720} onChange={(e) => set("leaseMinutes", Number(e.target.value))}
                    className="h-9 w-56 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
                    {leaseChoices(lan.leaseMinutes).map(([m, label]) => <option key={m} value={m}>{label}</option>)}
                  </select>
                </SettingRow>
              </>
            )}
            {(lan.dhcp || lan.localDns) && (
              <SettingRow label={lan.localDns ? "Upstream DNS" : "DNS servers"} htmlFor="lan-dns"
                hint={container ? "Cortex follows this container's address by itself." : `Up to 3, never the router address itself. The WAN uses ${wanDns.join(", ") || data.defaultGateway || "none"}.`}>
                <DnsField id="lan-dns" value={dns} container={container} containers={lan.localDns} onValue={setDns} onContainer={choose} />
              </SettingRow>
            )}
            {container && (
              <SettingRow label="Backup DNS" hint={`Asked only while ${container} does not answer, within about a minute. It filters nothing. Empty: no DNS until ${container} is back.`} htmlFor="lan-dns-backup">
                <Input id="lan-dns-backup" value={backup} onChange={(e) => setBackup(e.target.value)} className={`${field} font-mono text-xs`} />
              </SettingRow>
            )}
          </fieldset>

          <p className="well px-3 py-2.5 text-xs text-muted-foreground">
            NAT: traffic from the LAN leaves with this server's address. If you plug a home router in, set it to access-point (bridge) mode so
            each device keeps its own address; otherwise VPN rules can only match the router as a whole.
          </p>
          {error && <p className="text-sm text-danger" role="alert" data-testid="lan-error">{error}</p>}
        </div>

        <DialogFooter className="gap-2">
          {data.lan && (
            <Button variant="destructive" className="mr-auto rounded-lg" disabled={saving} onClick={() => save(null)}>
              Turn gateway off
            </Button>
          )}
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
          <Button onClick={() => save(lan)} disabled={saving || !lan.iface || !lan.address.trim()} className="rounded-lg">
            {saving ? "Applying..." : "Apply"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

const TEMPLATE = `[Interface]
PrivateKey = ...
Address = 10.64.0.2/32

[Peer]
PublicKey = ...
Endpoint = vpn.example.net:51820
AllowedIPs = 0.0.0.0/0`

// VpnDialog stores a WireGuard config (the file a VPN provider hands out) and
// switches the tunnel. The private key is kept on the server only; leaving the
// box empty keeps the stored config.
export function VpnDialog({
  data,
  onOpenChange,
  onSaved,
}: {
  data: GatewayData
  onOpenChange: (v: boolean) => void
  onSaved: (d: GatewayData) => void
}) {
  const [backend, setBackend] = useState(
    data.vpn.configured ? data.vpn.backend : data.vpn.containers.length ? "gluetun" : "wireguard")
  const [container, setContainer] = useState(data.vpn.gluetun?.container ?? data.vpn.containers[0] ?? "")
  const [network, setNetwork] = useState(data.vpn.backend === "gluetun" ? data.vpn.gluetun?.network ?? "" : "")
  const networks = data.vpn.gluetun && data.vpn.gluetun.container === container ? data.vpn.gluetun.networks : []
  const [text, setText] = useState("")
  const [enabled, setEnabled] = useState(data.vpn.configured ? data.vpn.enabled : true)
  const [kill, setKill] = useState(data.vpn.configured ? data.vpn.killSwitch : true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")

  async function save(remove = false) {
    setSaving(true)
    setError("")
    try {
      onSaved(await setVpn({ backend, container, network, enabled, killSwitch: kill, wireGuard: backend === "wireguard" ? text : "", remove }))
      toast.success(remove ? "VPN removed" : "VPN settings saved")
      onOpenChange(false)
    } catch (e) {
      if (e instanceof GatewayError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>VPN</DialogTitle>
          <DialogDescription>
            Only the LAN devices you pick go through the tunnel. The server itself and every other device keep using{" "}
            {data.wanIface || "the WAN"}.
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <div className="flex flex-wrap gap-1" role="group" aria-label="VPN type">
            {(["gluetun", "wireguard"] as const).map((b) => (
              <Button key={b} type="button" size="sm" variant={backend === b ? "secondary" : "ghost"} className="rounded-lg"
                aria-pressed={backend === b} disabled={b === "gluetun" && !data.vpn.containers.length} onClick={() => setBackend(b)}>
                {b === "gluetun" ? "Gluetun container" : "WireGuard config"}
              </Button>
            ))}
          </div>
          {backend === "gluetun" ? (
            <div className="flex flex-col gap-3" data-testid="gluetun-fields">
              <SettingRow label="Container" hint="A running Gluetun container on this server." htmlFor="vpn-container">
                <select id="vpn-container" value={container} onChange={(e) => { setContainer(e.target.value); setNetwork("") }}
                  className="h-9 w-56 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
                  {data.vpn.containers.map((c) => <option key={c} value={c}>{c}</option>)}
                </select>
              </SettingRow>
              <SettingRow label="Docker network" hint="The host reaches the container over this network's bridge. Empty picks the first." htmlFor="vpn-network">
                <select id="vpn-network" value={network} onChange={(e) => setNetwork(e.target.value)}
                  className="h-9 w-56 rounded-lg border border-input bg-transparent px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
                  <option value="">Automatic{data.vpn.gluetun?.container === container && data.vpn.gluetun.network ? ` (${data.vpn.gluetun.network})` : ""}</option>
                  {networks.map((n) => <option key={n} value={n}>{n}</option>)}
                </select>
              </SettingRow>
              <p className="well px-3 py-2.5 text-xs text-muted-foreground">
                Chosen devices are routed to the container, which sends them into its tunnel. Cortex adds three firewall rules inside the
                container (forward into tun0, let replies back, masquerade) and re-adds them after Gluetun restarts.
              </p>
            </div>
          ) : (
          <div className="flex flex-col gap-1.5">
            <label htmlFor="vpn-conf" className="text-sm text-foreground">
              {data.vpn.configured && data.vpn.backend === "wireguard" ? "Replace the config (leave empty to keep the current one)" : "Provider config (.conf)"}
            </label>
            <textarea id="vpn-conf" value={text} onChange={(e) => setText(e.target.value)} rows={9} spellCheck={false}
              placeholder={TEMPLATE} autoComplete="off"
              className="w-full rounded-lg border border-input bg-transparent px-3 py-2 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50" />
            {data.vpn.configured && data.vpn.backend === "wireguard" && (
              <p className="text-xs text-muted-foreground">
                Stored: {data.vpn.address} via <span className="font-mono">{data.vpn.endpoint}</span>
              </p>
            )}
          </div>
          )}
          <SettingRow label="VPN on" hint="Off sends every device back to the WAN; the settings and rules stay." htmlFor="vpn-on">
            <ToggleSwitch id="vpn-on" checked={enabled} onChange={setEnabled} />
          </SettingRow>
          <SettingRow label="Kill switch" hint="When the tunnel is down, VPN devices get no internet instead of using the WAN." htmlFor="vpn-kill">
            <ToggleSwitch id="vpn-kill" checked={kill} onChange={setKill} />
          </SettingRow>
          {error && <p className="text-sm text-danger" role="alert" data-testid="vpn-error">{error}</p>}
        </div>
        <DialogFooter className="gap-2">
          {data.vpn.configured && (
            <Button variant="destructive" className="mr-auto rounded-lg" disabled={saving} onClick={() => save(true)}>
              Remove VPN
            </Button>
          )}
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
          <Button onClick={() => save()} disabled={saving || (backend === "gluetun" ? !container
            : (!(data.vpn.configured && data.vpn.backend === "wireguard") && !text.trim()))} className="rounded-lg">
            {saving ? "Applying..." : "Apply"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// FixedDevice is the LAN device a fixed address is set for.
export interface FixedDevice {
  ip: string
  name: string
  mac: string
}

// FixedIpDialog pins one LAN device (by MAC) to an address, or unpins it.
// It sends the whole reservation list: every other device's entry as is.
export function FixedIpDialog({
  data,
  device,
  onOpenChange,
  onSaved,
}: {
  data: GatewayData
  device: FixedDevice
  onOpenChange: (v: boolean) => void
  onSaved: (d: GatewayData) => void
}) {
  const others = (data.lan?.reservations ?? []).filter((r) => r.mac.toLowerCase() !== device.mac.toLowerCase())
  const current = (data.lan?.reservations ?? []).find((r) => r.mac.toLowerCase() === device.mac.toLowerCase())
  const [name, setName] = useState(current?.name ?? device.name)
  const [ip, setIp] = useState(current?.ip ?? device.ip)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState("")
  const save = async (next: DhcpReservation[]) => {
    setBusy(true)
    setErr("")
    try {
      onSaved(await setReservations(next))
      onOpenChange(false)
    } catch (e) {
      if (e instanceof GatewayError && e.data) onSaved(e.data)
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Fixed IP for {device.name || device.mac}</DialogTitle>
          <DialogDescription>
            The DHCP server always gives this device (MAC <span className="font-mono">{device.mac}</span>) the same address. It moves there when it next renews its lease; reconnect it to move now.
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <SettingRow label="Name" htmlFor="fixed-name">
            <Input id="fixed-name" value={name} placeholder="phone" onChange={(e) => setName(e.target.value)} className={field} />
          </SettingRow>
          <SettingRow label="Address" htmlFor="fixed-ip">
            <Input id="fixed-ip" value={ip} onChange={(e) => setIp(e.target.value)} className={`${field} font-mono text-xs`} />
          </SettingRow>
          {err && <p className="text-xs text-danger" role="alert">{err}</p>}
        </div>
        <DialogFooter>
          {current && (
            <Button variant="destructive" className="mr-auto rounded-lg" disabled={busy} onClick={() => void save(others)}>
              Remove fixed IP
            </Button>
          )}
          <Button variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button disabled={busy || ip.trim() === ""} onClick={() => void save([...others, { name: name.trim(), mac: device.mac, ip: ip.trim() }])}>
            {busy ? "Saving..." : "Save"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
