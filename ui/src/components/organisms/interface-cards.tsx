import { useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { LinkPort } from "@/components/atoms/link-port"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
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
import { GatewayError, setIface } from "@/lib/api"
import { formatBps, formatDuration } from "@/lib/format"
import { formatSpeed, KIND_LABEL, mdnsUrl, ROLE_LABEL } from "@/lib/gateway"
import { Icon, EditIcon, GlobalIcon, RefreshIcon, UnlinkIcon } from "@/lib/icons"
import type { GatewayData, IfaceConfig, MdnsInfo, MdnsRequest, NetLink } from "@/lib/types"

const MODE_LABEL: Record<string, string> = { dhcp: "DHCP", static: "Static", lan: "LAN gateway" }

function modeText(l: NetLink): string {
  const mode = MODE_LABEL[l.mode] ?? "not configured"
  if (l.mode === "lan") return mode
  if (l.config) return `${mode} (set by Cortex)`
  return l.mode ? `${mode} (system)` : mode
}

// leaseText reads "from 192.168.1.1, renews in 11h 59m, expires in 23h 59m".
function leaseText(l: NetLink): string {
  const lease = l.lease
  if (!lease) return "-"
  const parts = [lease.server ? `from ${lease.server}` : "active"]
  if (lease.renewIn >= 0) parts.push(`renews in ${formatDuration(lease.renewIn)}`)
  if (lease.expiresIn >= 0) parts.push(`expires in ${formatDuration(lease.expiresIn)}`)
  return parts.join(", ")
}

// dnsText is the port's DNS servers; on the LAN, the one its clients are
// handed, then where Cortex's dnsmasq forwards their queries.
function dnsText(l: NetLink): string {
  const up = l.upstream ?? []
  const own = l.dns.join(", ")
  if (!own) return "-"
  return up.length ? `${own} -> ${up.join(", ")}` : own
}

// InterfaceCard is one port with its live state: address, mask, gateway,
// DNS, MAC, link (its jack, by speed) and traffic; the actions it allows sit
// in its menu.
export function InterfaceCard({
  link: l,
  rate,
  locked,
  onEdit,
  onDhcp,
}: {
  link: NetLink
  rate?: { rxBps: number; txBps: number }
  locked: boolean
  onEdit: () => void
  onDhcp: (action: "renew" | "release") => void
}) {
  const dhcp = l.mode === "dhcp"
  const v4 = l.addresses.map((a) => a.split("/")[0])
  const actions: MenuAction[] = []
  if (!l.editBlocked) actions.push({ label: "Edit", aria: `Edit ${l.name}`, icon: EditIcon, run: onEdit, disabled: locked })
  if (dhcp && l.role !== "lan") {
    actions.push({ label: "Renew lease", aria: `Renew the lease on ${l.name}`, icon: RefreshIcon, run: () => onDhcp("renew"), disabled: locked })
    actions.push({ label: "Release lease", aria: `Release the lease on ${l.name}`, icon: UnlinkIcon, run: () => onDhcp("release"), disabled: locked })
  }
  return (
    <Panel className="flex min-w-0 flex-col gap-3" data-testid="link-row">
      <header className="flex items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <p className="truncate font-mono text-sm font-medium text-foreground">{l.name}</p>
          <p className="mt-0.5 truncate text-xs text-muted-foreground">
            {KIND_LABEL[l.kind] ?? l.kind}{l.management ? " - you are connected here" : ""}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {/* The WAN is the port this page is reached through: only other
              roles (a LAN port) are worth a tag. */}
          {l.role && l.role !== "wan" && <StatusBadge tone="live">{ROLE_LABEL[l.role]}</StatusBadge>}
          <span data-testid="link-speed"
            className="inline-flex items-center gap-1.5 rounded-md bg-card px-2 py-0.5 text-2xs font-medium text-foreground ring-1 ring-line">
            <LinkPort up={l.carrier} speedMbps={l.speedMbps} className="text-muted-foreground" />
            {l.carrier ? formatSpeed(l.speedMbps) || "Link up" : "No cable"}
          </span>
          <ActionsMenu name={l.name} actions={actions} />
        </div>
      </header>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm" data-testid="link-telemetry">
        <dt className="text-muted-foreground">Mode</dt><dd className="font-medium text-foreground">{modeText(l)}</dd>
        <dt className="text-muted-foreground">IP address</dt>
        <dd className="min-w-0 truncate font-mono text-xs font-medium text-foreground">{v4.join(", ") || "none"}</dd>
        <dt className="text-muted-foreground">Netmask</dt><dd className="font-mono text-xs font-medium text-foreground">{l.netmask || "-"}</dd>
        <dt className="text-muted-foreground">Gateway</dt>
        <dd className="font-mono text-xs font-medium text-foreground" data-testid="link-gateway">{l.gateway ? `${l.gateway}${l.mode === "lan" ? " (this server)" : ""}` : "-"}</dd>
        <dt className="text-muted-foreground">DNS</dt>
        <dd className="min-w-0 truncate font-mono text-xs font-medium text-foreground" data-testid="link-dns" title={dnsText(l)}>{dnsText(l)}</dd>
        <dt className="text-muted-foreground">MAC</dt><dd className="font-mono text-xs font-medium text-foreground">{l.mac || "-"}</dd>
        {dhcp && (<><dt className="text-muted-foreground">Lease</dt><dd className="text-xs font-medium text-foreground" data-testid="lease">{leaseText(l)}</dd></>)}
        <dt className="text-muted-foreground">Traffic</dt>
        <dd className="num text-xs font-medium text-foreground">{rate ? `down ${formatBps(rate.rxBps)} - up ${formatBps(rate.txBps)}` : "-"}</dd>
      </dl>
    </Panel>
  )
}

// IfaceDialog edits one port: DHCP or a static address. Applied with the
// same automatic revert as the LAN, so a wrong WAN address undoes itself.
export function IfaceDialog({
  link: l,
  data,
  onOpenChange,
  onSaved,
}: {
  link: NetLink
  data: GatewayData
  onOpenChange: (v: boolean) => void
  onSaved: (d: GatewayData) => void
}) {
  const wan = l.name === data.wanIface
  const [mode, setMode] = useState(() => l.config?.mode ?? (l.mode === "static" ? "static" : "dhcp"))
  const [address, setAddress] = useState(() => l.config?.address || l.addresses[0] || "")
  const [gateway, setGateway] = useState(() => l.config?.gateway || (wan ? l.gateway : ""))
  const [dns, setDns] = useState(() => (l.config?.dns ?? (mode === "static" ? l.dns : [])).join(", "))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  // The DNS field starts from what the port uses now; on DHCP that would pin
  // the old servers, so it is cleared unless Cortex's setting chose them.
  const switchMode = (m: string) => {
    if (m === mode) return
    const own = (l.config?.mode === m ? l.config.dns : []).join(", ")
    setDns(own || (m === "static" ? l.dns.join(", ") : ""))
    setMode(m)
  }
  const byName = mdnsUrl(data.mdns)
  const named = data.mdns.installed && data.mdns.active

  async function save(cfg: IfaceConfig | null) {
    setSaving(true)
    setError("")
    try {
      onSaved(await setIface(l.name, cfg))
      onOpenChange(false)
    } catch (e) {
      if (e instanceof GatewayError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }
  const body = (): IfaceConfig => ({
    mode,
    address: mode === "static" ? address.trim() : "",
    gateway: mode === "static" ? gateway.trim() : "",
    dns: dns.split(/[\s,]+/).filter(Boolean),
  })

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Edit {l.name}</DialogTitle>
          <DialogDescription>
            {wan ? "The WAN: the server reaches the internet and your network through it." : "A second port; it never takes the default route."}
            {" "}Cortex writes its own file for this port; the system's (netplan) file stays as it is.
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-2">
            <div>
              <p className="text-sm font-medium text-foreground">Address</p>
              <p className="text-xs text-muted-foreground">DHCP: the router hands one out. Static: you pick it.</p>
            </div>
            <div id="if-mode" role="radiogroup" aria-label="Address mode" className="flex gap-1 well p-1">
              {(["dhcp", "static"] as const).map((m) => (
                <button key={m} type="button" role="radio" aria-checked={mode === m} onClick={() => switchMode(m)}
                  className={`flex-1 rounded-md border px-2 py-1 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50 ${mode === m ? "border-card-line bg-card font-medium text-foreground shadow-lift-drop" : "border-transparent text-muted-foreground"}`}>
                  {m === "dhcp" ? "DHCP (automatic)" : "Static IP"}
                </button>
              ))}
            </div>
          </div>
          {mode === "static" && (
            <>
              <SettingRow label="IP address" hint={`With the subnet size, e.g. ${l.addresses[0] || "192.168.0.10/24"}.`} htmlFor="if-addr">
                <Input id="if-addr" value={address} onChange={(e) => setAddress(e.target.value)} className="w-40 rounded-lg font-mono text-xs sm:w-56" />
              </SettingRow>
              <SettingRow label="Gateway" hint={wan ? "Your router." : "Only the WAN may have one."} htmlFor="if-gw">
                <Input id="if-gw" value={gateway} disabled={!wan} onChange={(e) => setGateway(e.target.value)} className="w-40 rounded-lg font-mono text-xs sm:w-56" />
              </SettingRow>
            </>
          )}
          <SettingRow label="DNS servers" hint={mode === "dhcp" ? "Optional: replaces the router's. Empty keeps them." : wan ? "At least one, up to 3." : "Optional, up to 3."} htmlFor="if-dns">
            <Input id="if-dns" value={dns} onChange={(e) => setDns(e.target.value)} placeholder={mode === "dhcp" ? "from the router" : "192.168.1.1"} className="w-40 rounded-lg font-mono text-xs sm:w-56" />
          </SettingRow>
          {l.management && (
            <p className="rounded-lg border border-warning/25 bg-warning/5 px-3 py-2.5 text-xs text-warning" role="note" data-testid="mgmt-warning">
              You are connected through {l.name}. If its address changes this page stops answering: open{" "}
              {named ? <span className="font-mono">{byName}</span> : "the new address (your router lists it)"} and press Keep within 90 seconds,
              or wait and the old settings come back by themselves.
              {mode === "dhcp" && " Tip: reserve an address for MAC " + l.mac + " on your router so it never moves."}
            </p>
          )}
          {error && <p className="text-sm text-danger" role="alert" data-testid="iface-error">{error}</p>}
        </div>
        <DialogFooter className="gap-2">
          {l.config && (
            <Button variant="ghost" className="mr-auto rounded-lg" disabled={saving} onClick={() => save(null)}>
              Use system settings
            </Button>
          )}
          <Button variant="ghost" className="rounded-lg" onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button className="rounded-lg" disabled={saving} onClick={() => save(body())}>Apply</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// MdnsPanel shows the name the server answers on (cortex.local) and turns the
// avahi announcement on or off.
export function MdnsPanel({
  mdns: m,
  locked,
  onSave,
}: {
  mdns: MdnsInfo
  locked: boolean
  onSave: (r: MdnsRequest) => Promise<boolean>
}) {
  const [name, setName] = useState(m.name)
  const url = mdnsUrl(m)
  const status: [Parameters<typeof StatusBadge>[0]["tone"], string] = !m.installed
    ? ["idle", "avahi not installed"]
    : !m.active
      ? [m.enabled ? "bad" : "idle", "avahi stopped"]
      : ["ok", m.enabled ? "Announcing" : "Hostname only"]
  return (
    <Panel className="flex flex-col gap-3" data-testid="mdns-panel">
      <header className="flex items-center gap-2">
        <Icon icon={GlobalIcon} size={18} className="shrink-0 text-brand" />
        <h2 className="text-sm font-medium text-foreground">Local name</h2>
        <StatusBadge className="ml-auto" tone={status[0]}>{status[1]}</StatusBadge>
      </header>
      {m.installed && m.active ? (
        <p className="text-sm text-foreground">
          Reach this server at{" "}
          <a href={url} className="rounded-md font-mono font-medium text-brand underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50" data-testid="mdns-url">{url}</a>
          {" "}from any device on your network, whatever address it gets.
        </p>
      ) : (
        <p className="text-sm text-muted-foreground">
          {m.installed
            ? "avahi-daemon is installed but not running; turn the name on to start it."
            : <>Install avahi-daemon on the <a href="/control-panel/dependencies" className="rounded-md text-brand underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">Dependencies page</a> to reach the server as <span className="font-mono">{m.name}.local</span>.</>}
        </p>
      )}
      <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); void onSave({ enabled: true, name }) }}>
        <div className="flex items-center rounded-lg border border-input pr-2">
          <Input aria-label="Local name" value={name} onChange={(e) => setName(e.target.value)} className="w-32 border-0 font-mono text-xs shadow-none" />
          <span className="font-mono text-xs text-muted-foreground">.local</span>
        </div>
        <Button type="submit" size="sm" className="rounded-lg" disabled={locked || !m.installed || (m.enabled && m.active && name === m.name)}>
          {m.enabled ? "Rename" : "Announce"}
        </Button>
        <label className="ml-auto flex items-center gap-2 text-sm text-foreground">
          Announce name
          <ToggleSwitch checked={m.enabled} disabled={locked || !m.installed} aria-label="Announce the local name"
            onChange={(v) => void onSave({ enabled: v, name })} />
        </label>
      </form>
    </Panel>
  )
}
