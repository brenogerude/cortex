import { useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { LinkPort } from "@/components/atoms/link-port"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Chip } from "@/components/atoms/chip"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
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
import { toast } from "@/lib/toast"
import { formatBps, formatDuration } from "@/lib/format"
import { busLabel, busSlowerText, formatSpeed, KIND_LABEL, mdnsUrl, ROLE_LABEL } from "@/lib/gateway"
import { ChevronRightIcon, EditIcon, GlobalIcon, Icon, NetworkIcon, RefreshIcon, ShieldIcon, UnlinkIcon } from "@/lib/icons"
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

// InterfaceCard is one port with its live state: how it got its address, the
// address, gateway, DNS and lease, and its link (its jack, by speed) and
// traffic as chips. Edit, renew and release open with its full record in the
// side sheet.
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
  const [open, setOpen] = useState(false)
  const dhcp = l.mode === "dhcp"
  const leased = dhcp && l.role !== "lan"
  const v4 = l.addresses.map((a) => a.split("/")[0])
  const hue: TileHue = !l.carrier ? "ink" : l.role === "lan" ? "green" : l.role === "vpn" || l.kind === "wireguard" ? "purple" : "blue"
  const mark = (size: "lg") => (
    <GlyphTile icon={l.kind === "wireguard" ? ShieldIcon : NetworkIcon} hue={hue} size={size} className={l.carrier ? undefined : "opacity-60"} />
  )
  const state: [Parameters<typeof StatusBadge>[0]["tone"], string] = v4.length
    ? ["ok", "Online"]
    : l.carrier ? ["warn", "No address"] : ["idle", "No cable"]
  const badge = <StatusBadge tone={state[0]}>{state[1]}</StatusBadge>
  const summary = `${KIND_LABEL[l.kind] ?? l.kind}${l.management ? " - you are connected here" : ""}`
  const traffic = rate ? `down ${formatBps(rate.rxBps)} - up ${formatBps(rate.txBps)}` : ""
  const then = (fn: () => void) => () => {
    setOpen(false)
    fn()
  }
  return (
    <article className="flex min-w-0 flex-col gap-3 well p-4" data-testid="link-row">
      <header className="flex items-start gap-3">
        {mark("lg")}
        <div className="min-w-0 flex-1">
          <p className="truncate font-mono text-[15px] leading-5 font-semibold text-foreground">{l.name}</p>
          <p className="mt-0.5 truncate text-xs text-muted-foreground">{summary}</p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <span className="mr-1"><StatusBadge tone={state[0]} compact>{state[1]}</StatusBadge></span>
          <Button variant="ghost" size="icon" onClick={() => setOpen(true)} aria-label={`Show details of ${l.name}`} title="Address, link, lease, actions">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>

      <div className="flex flex-wrap gap-1.5" data-testid="link-chips">
        {/* The WAN is the port this page is reached through: only other
            roles (a LAN port) are worth a tag. */}
        {l.role && l.role !== "wan" && l.mode !== l.role && <Chip tone="brand">{ROLE_LABEL[l.role]}</Chip>}
        <Chip>{modeText(l)}</Chip>
        <span data-testid="link-speed" className="inline-flex h-6 items-center gap-1.5 rounded-md bg-muted px-2 text-2xs font-medium whitespace-nowrap text-muted-foreground">
          <LinkPort up={l.carrier} speedMbps={l.speedMbps} className="size-3.5" />
          {l.carrier ? formatSpeed(l.speedMbps) || "Link up" : "No cable"}
        </span>
        {l.bus && (
          <Chip testId="link-bus" tone={l.bus.slower ? "warn" : "neutral"} title={busSlowerText(l.bus) || [l.bus.standard, l.bus.speed].filter(Boolean).join(", ")}>
            {busLabel(l.bus)}
          </Chip>
        )}
        {traffic && <Chip className="num">{traffic}</Chip>}
      </div>

      <dl className="grid grid-cols-[minmax(5.5rem,auto)_1fr] gap-x-4 gap-y-1.5 rounded-lg bg-card px-3.5 py-3 text-xs ring-1 ring-line" data-testid="link-telemetry">
        <dt className="text-muted-foreground">IP address</dt>
        <dd className="min-w-0 truncate font-mono font-medium text-foreground">{v4.join(", ") || "none"}</dd>
        <dt className="text-muted-foreground">Gateway</dt>
        <dd className="font-mono font-medium text-foreground" data-testid="link-gateway">{l.gateway ? `${l.gateway}${l.mode === "lan" ? " (this server)" : ""}` : "-"}</dd>
        <dt className="text-muted-foreground">DNS</dt>
        <dd className="min-w-0 truncate font-mono font-medium text-foreground" data-testid="link-dns" title={dnsText(l)}>{dnsText(l)}</dd>
        {dhcp && (<><dt className="text-muted-foreground">Lease</dt><dd className="font-medium text-foreground" data-testid="lease">{leaseText(l)}</dd></>)}
      </dl>

      {open && (
        <DetailSheet title={l.name} subtitle={summary} mark={mark("lg")} badge={badge} onClose={() => setOpen(false)} testId="iface-details">
          {(!l.editBlocked || leased) && (
            <div className="flex flex-wrap gap-2" data-testid="iface-actions">
              {!l.editBlocked && (
                <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={then(onEdit)} aria-label={`Edit ${l.name}`}>
                  <Icon icon={EditIcon} size={14} /> Edit
                </Button>
              )}
              {leased && (
                <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={then(() => onDhcp("renew"))} aria-label={`Renew the lease on ${l.name}`}>
                  <Icon icon={RefreshIcon} size={14} /> Renew lease
                </Button>
              )}
            </div>
          )}
          {l.editBlocked && <p className="well px-3.5 py-3 text-xs text-muted-foreground">{l.editBlocked}</p>}
          <DetailSection title="Address">
            <DetailList>
              <DetailRow k="Mode" v={modeText(l)} kind="text" />
              {l.addresses.map((a, i) => <DetailRow key={a} k={i === 0 ? "IP address" : ""} v={a} />)}
              <DetailRow k="Netmask" v={l.netmask} />
              <DetailRow k="Gateway" v={l.gateway ? `${l.gateway}${l.mode === "lan" ? " (this server)" : ""}` : ""} />
              <DetailRow k="DNS" v={dnsText(l) === "-" ? "" : dnsText(l)} />
              <DetailRow k="Config file" v={l.configFile} />
            </DetailList>
          </DetailSection>
          {dhcp && l.lease && (
            <DetailSection title="DHCP lease">
              <DetailList>
                <DetailRow k="Server" v={l.lease.server} />
                <DetailRow k="Renews in" v={l.lease.renewIn >= 0 ? formatDuration(l.lease.renewIn) : ""} kind="num" />
                <DetailRow k="Expires in" v={l.lease.expiresIn >= 0 ? formatDuration(l.lease.expiresIn) : ""} kind="num" />
              </DetailList>
            </DetailSection>
          )}
          <DetailSection title="Link">
            <DetailList>
              <DetailRow k="Kind" v={KIND_LABEL[l.kind] ?? l.kind} kind="text" />
              <DetailRow k="MAC" v={l.mac} />
              <DetailRow k="State" v={l.state} kind="text" />
              <DetailRow k="Speed" v={l.carrier ? formatSpeed(l.speedMbps) || "Link up" : "No cable"} kind="text" />
              <DetailRow k="Traffic" v={traffic} kind="num" />
              <DetailRow k="USB adapter" v={l.usb ? `${l.usb.product} (${l.usb.id})` : ""} kind="text" />
            </DetailList>
          </DetailSection>
          {l.bus && (
            <DetailSection title="Bus">
              {l.bus.slower && <p className="well px-3.5 py-3 text-xs text-warning" data-testid="bus-slower">{busSlowerText(l.bus)}</p>}
              <DetailList>
                <DetailRow k="Connected over" v={l.bus.standard} kind="text" />
                <DetailRow k="Link rate" v={l.bus.speed} kind="num" />
                <DetailRow k="Device supports" v={l.bus.max} kind="text" />
                <DetailRow k="Driver" v={l.bus.driver} />
                <DetailRow k={l.bus.bus === "USB" ? "USB port" : "PCI address"} v={l.bus.slot} />
              </DetailList>
            </DetailSection>
          )}
          <DangerZone
            testId="iface-danger"
            actions={leased ? [{ label: "Release lease", aria: `Release the lease on ${l.name}`, icon: UnlinkIcon, onClick: then(() => onDhcp("release")), disabled: locked }] : []}
          >
            Gives the address back to the router and asks for a new one; the address may change.
          </DangerZone>
        </DetailSheet>
      )}
    </article>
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
      toast.success(cfg ? `Saved ${l.name}` : `Reset ${l.name}`)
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
            <div id="if-mode" role="radiogroup" aria-label="Address mode" className="flex h-control gap-0.5 well p-0.5">
              {(["dhcp", "static"] as const).map((m) => (
                <button key={m} type="button" role="radio" aria-checked={mode === m} onClick={() => switchMode(m)}
                  className={`flex-1 rounded-md border px-2 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50 ${mode === m ? "border-card-line bg-card font-medium text-foreground shadow-lift-drop" : "border-transparent text-muted-foreground hover:bg-muted hover:text-foreground"}`}>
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
              {named ? <span className="font-mono">{byName}</span> : "the new address (your router lists it)"} soon and the change
              stays. If nothing can open it, the old settings come back by themselves.
              {mode === "dhcp" && " Tip: reserve an address for MAC " + l.mac + " on your router so it never moves."}
            </p>
          )}
          {error && <p className="text-sm text-danger" role="alert" data-testid="iface-error">{error}</p>}
        </div>
        <DialogFooter className="gap-2">
          {l.config && (
            <Button variant="outline" className="mr-auto rounded-lg" disabled={saving} onClick={() => save(null)}>
              Use system settings
            </Button>
          )}
          <Button variant="outline" className="rounded-lg" onClick={() => onOpenChange(false)}>Cancel</Button>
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
        <div className="flex h-control items-center rounded-lg border border-input bg-card pr-2 focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/50">
          <Input aria-label="Local name" value={name} onChange={(e) => setName(e.target.value)} className="h-full w-32 border-0 bg-transparent font-mono text-xs focus-visible:ring-0" />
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
