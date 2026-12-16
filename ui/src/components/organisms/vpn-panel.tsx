import { useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { SectionHead } from "@/components/molecules/section-head"
import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { GatewayError, setVpn } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { SELECT_CLASS, turnsOff, vpnState } from "@/lib/gateway"
import { CancelCircleIcon, ChevronRightIcon, ContainerIcon, FileTextIcon, Icon, PlusIcon, SettingsIcon, ShieldIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { GatewayData, VpnInfo, VpnRequest } from "@/lib/types"

export interface Confirmation {
  title: string
  body: string
  label: string
  go: () => Promise<unknown>
}

const typeName = (v: VpnInfo) => (v.backend === "container" ? "Container" : "WireGuard")

// request is a VPN as it is, to send back with something changed.
const request = (v: VpnInfo, over: Partial<VpnRequest>): VpnRequest => ({
  id: v.id, name: v.name, backend: v.backend, container: v.container?.name ?? "", network: v.container?.network ?? "",
  enabled: v.enabled, killSwitch: v.killSwitch, wireGuard: "", remove: false, ...over,
})

// switchNote says what else turning a VPN on or off does, "" when nothing.
function switchNote(d: GatewayData, v: VpnInfo, on: boolean): string {
  if (!on) {
    const f = v.container?.followers ?? []
    return f.length ? `The container ${v.container?.name} stops, and so does what uses its network: ${f.join(", ")}. They start again with the VPN.` : ""
  }
  const off = turnsOff(d, v.id, v.exclusive)
  return off.length
    ? `${off.map((o) => o.name).join(", ")} ${off.length > 1 ? "turn" : "turns"} off first${off.some((o) => o.container) ? ", its container stopped" : ""}: ${
      v.exclusive ? `${v.name} cannot run beside another VPN` : `${off[0].name} cannot run beside another VPN`}.`
    : ""
}

// VpnPanel lists the VPN clients: each with its state and switch, its record
// in a side sheet, and the dialog that adds or changes one. Turning a
// container VPN on starts its container, off stops it.
export function VpnPanel({
  data,
  locked,
  run,
  ask,
  onSaved,
}: {
  data: GatewayData
  locked: boolean
  run: (what: string, fn: () => Promise<GatewayData>, ok?: string) => Promise<boolean>
  ask: (c: Confirmation) => void
  onSaved: (d: GatewayData) => void
}) {
  const [open, setOpen] = useState("")
  const [editing, setEditing] = useState<VpnInfo | "new" | null>(null)
  const shown = data.vpns.find((v) => v.id === open)

  const toggle = (v: VpnInfo, on: boolean) => {
    const go = () => run(`Could not turn ${v.name} ${on ? "on" : "off"}`, () => setVpn(request(v, { enabled: on })), `${v.name} ${on ? "on" : "off"}`)
    const body = switchNote(data, v, on)
    if (!body) return void go()
    ask({ title: `Turn ${v.name} ${on ? "on" : "off"}?`, body, label: on ? "Turn on" : "Turn off", go })
  }
  const remove = (v: VpnInfo) => ask({
    title: `Remove the VPN ${v.name}?`,
    body: `The devices routed through it go back to the WAN.${v.container ? ` The container ${v.container.name} stays as it is.` : " Its stored config is deleted."}`,
    label: "Remove",
    go: () => run(`Could not remove ${v.name}`, () => setVpn(request(v, { remove: true })), `${v.name} removed`),
  })

  return (
    <Panel className="flex flex-col gap-3" data-testid="vpn-panel">
      <SectionHead icon={ShieldIcon} hue="purple" title={`VPN${data.vpns.length ? ` (${data.vpns.length})` : ""}`} sub="Tunnels the LAN devices can go out by">
        <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => setEditing("new")}>
          <Icon icon={PlusIcon} size={14} /> Add VPN
        </Button>
      </SectionHead>
      {data.vpns.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          Add a container that holds a VPN tunnel, or paste a WireGuard config. Then pick in LAN devices who goes through it.
        </p>
      ) : (
        <ul className="divide-y divide-line well">
          {data.vpns.map((v) => {
            const state = vpnState(v)
            return (
              <li key={v.id} className="flex items-center gap-3 px-3 py-2.5" data-testid="vpn-row">
                <GlyphTile icon={v.container ? ContainerIcon : ShieldIcon} hue={v.enabled ? "purple" : "ink"} size="md" className={v.enabled ? undefined : "opacity-50"} />
                <div className="min-w-0 flex-1">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className="truncate text-sm font-medium text-foreground">{v.name}</span>
                    <Chip>{typeName(v)}</Chip>
                    {v.exclusive && <Chip title="It cannot be on together with another VPN">Runs alone</Chip>}
                  </div>
                  <p className="truncate font-mono text-xs text-muted-foreground">
                    {v.container ? [v.container.name, v.container.host ? "host network" : v.container.network].filter(Boolean).join(" - ") : v.endpoint}
                  </p>
                </div>
                <StatusBadge tone={state.tone}>{state.label}</StatusBadge>
                <ToggleSwitch checked={v.enabled} disabled={locked} aria-label={`Turn on the VPN ${v.name}`} onChange={(on) => toggle(v, on)} />
                <Button variant="ghost" size="icon-sm" onClick={() => setOpen(v.id)} aria-label={`Show details of the VPN ${v.name}`} title="Route, kill switch, change, remove">
                  <Icon icon={ChevronRightIcon} size={14} />
                </Button>
              </li>
            )
          })}
        </ul>
      )}
      {shown && (
        <VpnSheet v={shown} locked={locked} onClose={() => setOpen("")}
          onEdit={() => { setOpen(""); setEditing(shown) }} onRemove={() => { setOpen(""); remove(shown) }} />
      )}
      {editing && <VpnDialog data={data} vpn={editing === "new" ? undefined : editing} onOpenChange={(o) => !o && setEditing(null)} onSaved={onSaved} />}
    </Panel>
  )
}

function VpnSheet({ v, locked, onEdit, onRemove, onClose }: {
  v: VpnInfo
  locked: boolean
  onEdit: () => void
  onRemove: () => void
  onClose: () => void
}) {
  const c = v.container
  const state = vpnState(v)
  return (
    <DetailSheet title={v.name} subtitle={c ? `Container ${c.name}` : v.endpoint} onClose={onClose} testId="vpn-details"
      mark={<GlyphTile icon={c ? ContainerIcon : ShieldIcon} hue="purple" size="lg" />} badge={<StatusBadge tone={state.tone}>{state.label}</StatusBadge>}>
      <div>
        <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={onEdit}>
          <Icon icon={SettingsIcon} size={14} /> Change
        </Button>
      </div>
      <DetailSection title={c ? "Container" : "Tunnel"}>
        <DetailList>
          {c ? (
            <>
              <DetailRow k="Container" v={`${c.name}${!c.found ? " - does not exist" : c.running ? (c.health ? ` (${c.health})` : "") : " - stopped"}`} />
              <DetailRow k="Route" v={c.host ? (c.tunnel ? `out by ${c.tunnel} on this server` : "") : c.address ? `via ${c.address} on ${c.network} (${c.bridge})` : ""} />
              <DetailRow k="Tunnel" v={c.tunnel || "none"} />
              {v.enabled && <DetailRow k="Forwarding" kind="text" v={c.forwardReady ? "ready" : "not ready - Cortex adds its rules within a minute"} />}
              <DetailRow k="Stops with it" v={c.followers.join(", ")} />
            </>
          ) : (
            <>
              <DetailRow k="Server" v={v.endpoint} />
              <DetailRow k="Address" v={v.address} />
              {v.linkUp && <DetailRow k="Traffic" kind="num" v={`down ${formatBytes(v.rxBytes)} - up ${formatBytes(v.txBytes)}`} />}
            </>
          )}
          <DetailRow k="Kill switch" kind="text" v={v.killSwitch ? "on" : "off"} />
        </DetailList>
      </DetailSection>
      {c?.postRules && (
        <DetailSection title="Gluetun post-rules">
          <p className="flex items-start gap-2 text-xs text-muted-foreground">
            <Icon icon={FileTextIcon} size={14} className="mt-0.5 shrink-0" />
            <span>
              Gluetun clears the forwarding rules on every restart and Cortex puts them back within a minute. To have Gluetun apply them
              itself, save this as <span className="font-mono">post-rules.txt</span> in a folder mounted at <span className="font-mono">/iptables</span> in the container:
            </span>
          </p>
          <pre className="whitespace-pre-wrap break-all well p-3 font-mono text-2xs" data-testid="post-rules">{c.postRules}</pre>
        </DetailSection>
      )}
      <DangerZone testId="vpn-danger" actions={[{ label: "Remove the VPN", aria: `Remove the VPN ${v.name}`, icon: CancelCircleIcon, onClick: onRemove, disabled: locked }]}>
        The devices routed through it go back to the WAN.{c && " The container stays as it is."}
      </DangerZone>
    </DetailSheet>
  )
}

const TEMPLATE = `[Interface]
PrivateKey = ...
Address = 10.64.0.2/32

[Peer]
PublicKey = ...
Endpoint = vpn.example.net:51820
AllowedIPs = 0.0.0.0/0`

const TYPES = [
  { id: "container", icon: ContainerIcon, title: "Container", text: "A container on this server that holds the tunnel: Gluetun, WireGuard, OpenVPN or another." },
  { id: "wireguard", icon: ShieldIcon, title: "WireGuard config", text: "The .conf file of a VPN provider. Cortex runs the tunnel itself." },
] as const

// VpnDialog adds a VPN (it asks the type first, then that type's settings) or
// changes one, whose type stays. A WireGuard private key is kept on the
// server only; leaving the box empty keeps the stored config.
function VpnDialog({ data, vpn, onOpenChange, onSaved }: {
  data: GatewayData
  vpn?: VpnInfo
  onOpenChange: (v: boolean) => void
  onSaved: (d: GatewayData) => void
}) {
  const used = new Set(data.vpns.filter((v) => v.id !== vpn?.id).map((v) => v.container?.name))
  const containers = data.vpnContainers.filter((c) => !used.has(c.name))
  const [backend, setBackend] = useState(vpn?.backend ?? "")
  const [name, setName] = useState(vpn?.name ?? "")
  const [container, setContainer] = useState(vpn?.container?.name ?? "")
  const [network, setNetwork] = useState(vpn?.container?.network ?? "")
  const [text, setText] = useState("")
  const [enabled, setEnabled] = useState(vpn?.enabled ?? true)
  const [kill, setKill] = useState(vpn?.killSwitch ?? true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const picked = containers.find((c) => c.name === container)
  const alone = backend === "wireguard" || !!picked?.host
  const off = enabled && backend ? turnsOff(data, vpn?.id ?? "", alone) : []
  const stops = !enabled && vpn?.enabled && vpn.container ? [vpn.container.name, ...vpn.container.followers] : []

  async function save() {
    setSaving(true)
    setError("")
    try {
      onSaved(await setVpn({ id: vpn?.id ?? "", name: name.trim(), backend, container: backend === "container" ? container : "",
        network: backend === "container" ? network : "", enabled, killSwitch: kill, wireGuard: backend === "wireguard" ? text : "", remove: false }))
      toast.success(vpn ? "VPN settings saved" : "VPN added")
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
          <DialogTitle>{vpn ? `Change ${vpn.name}` : backend ? `Add a VPN: ${backend === "container" ? "container" : "WireGuard config"}` : "Add a VPN"}</DialogTitle>
          <DialogDescription>
            {backend ? "It carries only the LAN devices you route through it; the server itself keeps using the WAN." : "Where does the tunnel come from?"}
          </DialogDescription>
        </DialogHeader>
        {!backend ? (
          <div className="grid gap-2 sm:grid-cols-2" role="group" aria-label="VPN type">
            {TYPES.map((t) => (
              <button key={t.id} type="button" onClick={() => setBackend(t.id)} aria-label={t.title}
                className="flex flex-col items-start gap-2 rounded-lg p-3.5 text-left ring-1 ring-line outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50">
                <GlyphTile icon={t.icon} hue="purple" size="md" />
                <span className="text-sm font-medium text-foreground">{t.title}</span>
                <span className="text-xs text-muted-foreground">{t.text}</span>
              </button>
            ))}
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {backend === "container" && (
              <div className="flex flex-col gap-3" data-testid="container-fields">
                <SettingRow label="Container" hint={containers.length ? "It is started when the VPN turns on and stopped when it turns off." : "No container on this server can be used."} htmlFor="vpn-container">
                  <select id="vpn-container" value={container} onChange={(e) => { setContainer(e.target.value); setNetwork("") }} className={`${SELECT_CLASS} w-56`}>
                    <option value="" disabled>Choose a container</option>
                    {container && !picked && <option value={container}>{container} (does not exist)</option>}
                    {containers.map((c) => <option key={c.name} value={c.name}>{c.name}{c.running ? "" : " (stopped)"}</option>)}
                  </select>
                </SettingRow>
                {picked && picked.networks.length > 1 && (
                  <SettingRow label="Docker network" hint="The one the server reaches the container by." htmlFor="vpn-network">
                    <select id="vpn-network" value={network} onChange={(e) => setNetwork(e.target.value)} className={`${SELECT_CLASS} w-56`}>
                      <option value="">Automatic</option>
                      {picked.networks.map((n) => <option key={n} value={n}>{n}</option>)}
                    </select>
                  </SettingRow>
                )}
              </div>
            )}
            {backend === "wireguard" && (
              <div className="flex flex-col gap-1.5">
                <label htmlFor="vpn-conf" className="text-sm text-foreground">
                  {vpn ? "Replace the config (leave empty to keep the current one)" : "Provider config (.conf)"}
                </label>
                <textarea id="vpn-conf" value={text} onChange={(e) => setText(e.target.value)} rows={9} spellCheck={false}
                  placeholder={TEMPLATE} autoComplete="off"
                  className="w-full rounded-lg border border-input bg-transparent px-3 py-2 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50" />
              </div>
            )}
            <SettingRow label="Name" hint="As it shows in the lists." htmlFor="vpn-name">
              <Input id="vpn-name" value={name} placeholder={backend === "container" ? container || "VPN" : "WireGuard"} onChange={(e) => setName(e.target.value)} className="w-56 rounded-lg" />
            </SettingRow>
            <SettingRow label="VPN on" hint="Off, its devices follow the rest of the LAN; their routes are kept." htmlFor="vpn-on">
              <ToggleSwitch id="vpn-on" checked={enabled} onChange={setEnabled} />
            </SettingRow>
            <SettingRow label="Kill switch" hint="When the tunnel is down, its devices get no internet instead of using the WAN." htmlFor="vpn-kill">
              <ToggleSwitch id="vpn-kill" checked={kill} onChange={setKill} />
            </SettingRow>
            {(off.length > 0 || stops.length > 0 || alone) && (
              <p className="well px-3 py-2.5 text-xs text-muted-foreground" data-testid="vpn-note">
                {alone && (backend === "wireguard" ? "A WireGuard config runs alone. " : `${container} uses the server's own network, so it runs alone. `)}
                {off.length > 0 && `Turned off when you apply: ${off.map((o) => o.name).join(", ")}. `}
                {stops.length > 0 && `Stopped when you apply: ${stops.join(", ")}.`}
              </p>
            )}
            {error && <p className="text-sm text-danger" role="alert" data-testid="vpn-error">{error}</p>}
          </div>
        )}
        <DialogFooter className="gap-2">
          {!vpn && backend && (
            <Button variant="ghost" className="mr-auto rounded-lg" disabled={saving} onClick={() => { setBackend(""); setError("") }}>Back</Button>
          )}
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
          {backend && (
            <Button onClick={() => void save()} disabled={saving || (backend === "container" ? !container : !vpn && !text.trim())} className="rounded-lg">
              {saving ? "Applying..." : "Apply"}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
