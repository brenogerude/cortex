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
import { Select } from "@/components/ui/select"
import { GatewayError, renameClient, setLan, setReservations } from "@/lib/api"
import { toast } from "@/lib/toast"
import { lanCandidates, KIND_LABEL, suggestLanAddress } from "@/lib/gateway"
import { leaseChoices } from "@/lib/lease"
import type { DhcpReservation, GatewayData, LanConfig } from "@/lib/types"

const field = "w-56 rounded-lg"

const addresses = (s: string) => s.split(/[\s,]+/).filter(Boolean)

// LanDialog sets up (or changes, or turns off) the LAN gateway: which port,
// the router address and the DHCP server (fixed addresses are set per device
// in the LAN devices list). Every save is
// undone by itself when it puts the server out of reach.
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
            <Select id="lan-wan" value={lan.wan || data.wanIface} onChange={(v) => set("wan", v)} className="w-56"
              options={data.links.filter((l) => l.kind === "ethernet" || l.kind === "usb-ethernet").map((l) => ({
                value: l.name,
                label: `${l.name} (${KIND_LABEL[l.kind] ?? l.kind})${l.name !== data.wanIface ? " - no default route" : ""}`,
                disabled: l.name !== data.wanIface,
              }))} />
          </SettingRow>
          <SettingRow label="LAN port" hint="A second Ethernet port, e.g. the USB adapter." htmlFor="lan-iface">
            <Select id="lan-iface" value={lan.iface} onChange={(v) => set("iface", v)} className="w-56"
              options={candidates.length === 0 ? [{ value: "", label: "No free port" }]
                : candidates.map((l) => ({ value: l.name, label: `${l.name} (${KIND_LABEL[l.kind] ?? l.kind})` }))} />
          </SettingRow>
          <SettingRow label="Router address" hint="Cortex's address on the LAN, with the subnet size." htmlFor="lan-addr">
            <Input id="lan-addr" value={lan.address} onChange={(e) => set("address", e.target.value)} className={`${field} font-mono text-xs`} />
          </SettingRow>

          <fieldset className="flex flex-col gap-3 border-t border-line pt-3">
            <legend className="micro">DHCP server</legend>
            <SettingRow label="Server" hint={data.dnsmasq ? "dnsmasq also answers DNS and names devices; built-in is systemd-networkd's." : "Install dnsmasq on the Dependencies page to use it."} htmlFor="lan-engine">
              <Select id="lan-engine" value={lan.dhcpServer} onChange={(v) => { set("dhcpServer", v); if (v !== "dnsmasq") answerDns(false) }} className="w-56"
                options={[
                  { value: "dnsmasq", label: `dnsmasq${data.dnsmasq ? "" : " (not installed)"}`, disabled: !data.dnsmasq },
                  { value: "networkd", label: "Built-in (systemd-networkd)" },
                ]} />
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
                  <Select id="lan-lease" value={lan.leaseMinutes || 720} onChange={(v) => set("leaseMinutes", v)} className="w-56"
                    options={leaseChoices(lan.leaseMinutes).map(([value, label]) => ({ value, label }))} />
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

// RenameDialog sets the name one LAN device is listed under.
export function RenameDialog({ device, fixed, onOpenChange, onSaved }: {
  device: FixedDevice
  fixed: boolean // it has a fixed IP: the name is also its name on the network
  onOpenChange: (v: boolean) => void
  onSaved: (d: GatewayData) => void
}) {
  const [name, setName] = useState(device.name)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState("")
  const save = async () => {
    setBusy(true)
    setErr("")
    try {
      onSaved(await renameClient(device.mac, name.trim()))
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
          <DialogTitle>Rename {device.name || device.ip}</DialogTitle>
          <DialogDescription>
            {fixed ? "Shown exactly as typed. Other devices also find it by this name, in lowercase." : "Shown exactly as typed, only in Cortex."}
          </DialogDescription>
        </DialogHeader>
        <form id="rename-device" className="flex flex-col gap-3" onSubmit={(e) => { e.preventDefault(); if (!busy) void save() }}>
          <SettingRow label="Name" htmlFor="rename-name" hint="Leave empty to use the name the device gives.">
            <Input id="rename-name" value={name} maxLength={64} autoComplete="off" onChange={(e) => setName(e.target.value)} className={field} />
          </SettingRow>
          {err && <p className="text-xs text-danger" role="alert">{err}</p>}
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button type="submit" form="rename-device" disabled={busy}>{busy ? "Saving..." : "Save"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
