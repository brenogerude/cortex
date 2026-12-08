import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { FixedIpDialog, LanDialog, VpnDialog, type FixedDevice } from "@/components/organisms/gateway-dialogs"
import { IfaceDialog, InterfaceCard, MdnsPanel } from "@/components/organisms/interface-cards"
import { DetailList, DetailRow, DetailSheet } from "@/components/molecules/detail-sheet"
import { DeviceRow, DeviceSheet, deviceLabel, type ClientRow } from "@/components/molecules/device-row"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { AutoHealPanel, LanHealth } from "@/components/organisms/lan-health"
import { NetworkPanel } from "@/components/organisms/network-panel"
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
import { useModuleChange } from "@/hooks/modules-context"
import { useTelemetry } from "@/hooks/telemetry-context"
import {
  cleanClients, confirmGateway, dhcpAction, forgetClient, GatewayError, getGateway, revertGateway, setMdns, setVpn, setVpnPolicies, switchUsbNic,
} from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { inSubnet, mdnsUrl, secondsLeft } from "@/lib/gateway"
import { paginate } from "@/lib/health"
import { Icon, AlertIcon, FileTextIcon, InfoIcon, LoadingIcon, NetworkIcon, PlusIcon, RefreshIcon, ShieldIcon } from "@/lib/icons"
import { pendingNote } from "@/lib/lease"
import { toast } from "@/lib/toast"
import type { GatewayData, NetLink, UsbNicIssue, VpnPolicy } from "@/lib/types"

// dhcpLabel names the DHCP engine.
function dhcpLabel(engine: string): string {
  return engine === "dnsmasq" ? "dnsmasq" : "built-in"
}

function clientRows(d: GatewayData, now: Date): ClientRow[] {
  const rows = new Map<string, ClientRow>()
  for (const c of d.clients) {
    const source = c.reserved ? "fixed IP" : c.lease ? "DHCP" : "seen"
    rows.set(c.ip, { ip: c.ip, name: c.hostname, mac: c.mac, source, reachable: c.reachable, seen: true, reserved: c.reserved,
      pending: c.currentIp ? pendingNote(c.currentIp, c.renewAt, now) : "" })
  }
  for (const p of d.policies) {
    const r = rows.get(p.address) ?? { ip: p.address, name: p.name, mac: "", source: "rule only", reachable: false, seen: false, reserved: false, pending: "" }
    rows.set(p.address, { ...r, name: r.name || p.name, policy: p })
  }
  return [...rows.values()].sort((a, b) => a.ip.localeCompare(b.ip, undefined, { numeric: true }))
}

// lanState is the LAN gateway's state as one word, with its badge tone.
function lanState(d: GatewayData): { tone: "ok" | "warn" | "idle"; label: string } {
  if (!d.lan) return { tone: "idle", label: "Off" }
  if (d.lan.isolated) return { tone: d.forwardRules ? "ok" : "warn", label: "Isolated" }
  return d.forwardRules ? { tone: "ok", label: "Routing" } : { tone: "warn", label: "Blocked" }
}

// vpnState is the VPN's state as one phrase, with its badge tone.
function vpnState(d: GatewayData): { tone: "ok" | "bad" | "idle"; label: string } {
  const v = d.vpn
  if (!v.configured) return { tone: "idle", label: "Not set up" }
  if (!v.enabled) return { tone: "idle", label: "Off" }
  return v.linkUp ? { tone: "ok", label: "Tunnel up" } : { tone: "bad", label: "Tunnel down" }
}

// Summary is the page's headline strip: ports with an address, the WAN, and
// on a router the LAN gateway and the VPN.
function Summary({ data, devices }: { data: GatewayData; devices: ClientRow[] }) {
  const online = data.links.filter((l) => l.addresses.length > 0).length
  const wan = data.links.find((l) => l.name === data.wanIface)
  const lan = lanState(data)
  const vpn = vpnState(data)
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="network-summary">
      <FigureStrip>
        <Figure label="Interfaces" value={`${online} of ${data.links.length}`} sub="with an address" tone={online ? "ok" : "warn"} />
        <Figure label="WAN" value={data.wanIface || "-"} sub={wan?.addresses[0]?.split("/")[0] ?? "no default route"} tone={data.wanIface ? "ok" : "warn"} />
        {data.router && (
          <Figure label="LAN gateway" value={lan.label} tone={lan.tone === "warn" ? "warn" : "ok"}
            sub={data.lan ? `${devices.filter((r) => r.seen).length} devices on ${data.lan.iface}` : "not set up"} />
        )}
        {data.router && (
          <Figure label="VPN" value={vpn.label} tone={vpn.tone === "bad" ? "bad" : "ok"}
            sub={`${data.policies.filter((p) => p.enabled).length} devices routed`} />
        )}
      </FigureStrip>
    </div>
  )
}

const DEVICE_PAGE = 10

// NetworkPage is the Control Panel network section: the .local name, every
// port with its live state (editable as DHCP or static, with lease renew and
// release), the LAN gateway (DHCP + NAT), the VPN, and which LAN devices go
// through it. Every setting applies at once and reverts by itself unless
// kept, so a bad setting cannot strand the server.
export function NetworkPage() {
  const [data, setData] = useState<GatewayData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [dialog, setDialog] = useState<"lan" | "vpn" | null>(null)
  const [usb, setUsb] = useState<UsbNicIssue | null>(null)
  const [editing, setEditing] = useState<NetLink | null>(null)
  const [release, setRelease] = useState<NetLink | null>(null)
  const [busy, setBusy] = useState(false)
  const [newIp, setNewIp] = useState("")
  const [fixing, setFixing] = useState<FixedDevice | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const [page, setPage] = useState(0)
  const [detail, setDetail] = useState("")
  const [rulesOpen, setRulesOpen] = useState(false)
  const [confirm, setConfirm] = useState<{ title: string; body: string; label: string; go: () => Promise<unknown> } | null>(null)
  const { snapshot } = useTelemetry()

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getGateway())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])
  // Another tab or the auto-heal saved the config: refetch it quietly.
  useModuleChange("network", () => {
    getGateway().then(setData).catch(() => {})
  })
  useEffect(() => {
    void load()
    const t = setInterval(() => void load(), 15000)
    return () => clearInterval(t)
  }, [load])

  const pending = data?.pending
  const left = pending ? secondsLeft(pending.deadline, now) : 0
  useEffect(() => {
    if (!pending) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [pending])
  useEffect(() => {
    if (pending && left === 0) {
      const t = setTimeout(() => void load(), 1500)
      return () => clearTimeout(t)
    }
  }, [pending, left, load])

  async function run(what: string, fn: () => Promise<GatewayData>, ok?: string) {
    setBusy(true)
    try {
      setData(await fn())
      setNow(Date.now())
      if (ok) toast.success(ok)
      return true
    } catch (e) {
      if (e instanceof GatewayError && e.data) setData(e.data)
      toast.error(what, e instanceof Error ? e.message : String(e))
      return false
    } finally {
      setBusy(false)
    }
  }

  if (error && !data) return <Panel className="text-sm text-danger">Could not load the network: {error}</Panel>
  if (!data) {
    return (
      <Panel className="flex items-center justify-center text-muted-foreground">
        <Icon icon={LoadingIcon} size={22} className="animate-spin" />
      </Panel>
    )
  }

  const locked = busy || !!pending
  const rate = (iface: string) => snapshot?.net.find((n) => n.iface === iface)
  const vpnOn = data.vpn.configured && data.vpn.enabled
  const lan = lanState(data)
  const vpn = vpnState(data)
  const gluetun = data.vpn.backend === "gluetun" ? data.vpn.gluetun : undefined
  const rows = clientRows(data, new Date())
  const view = paginate(rows, page, DEVICE_PAGE)
  const open = rows.find((r) => r.ip === detail)
  const byName = data.mdns.installed && data.mdns.active ? mdnsUrl(data.mdns) : ""
  const lease = (l: NetLink, action: "renew" | "release") => {
    if (action === "release") return setRelease(l)
    void run(`Could not renew the lease on ${l.name}`, () => dhcpAction(l.name, "renew"), `Lease on ${l.name} renewed`)
  }
  const savePolicies = (next: VpnPolicy[], ok: string) => run("Could not change the VPN rules", () => setVpnPolicies(next), ok)
  const togglePolicy = (r: ClientRow, on: boolean) => {
    const rest = data.policies.filter((p) => p.address !== r.ip)
    const label = r.name || r.ip
    return savePolicies([...rest, { name: r.policy?.name || r.name, address: r.ip, enabled: on }],
      on ? `${label} now goes through the VPN` : `${label} now uses the WAN`)
  }
  const forget = (r: ClientRow) => setConfirm({
    title: `Remove ${deviceLabel(r)} from the list?`,
    body: `Drops ${r.ip} from the LAN devices. It comes back by itself if it is still on the LAN.`,
    label: "Remove",
    go: () => run(`Could not remove ${r.ip}`, () => forgetClient(r.ip), `${deviceLabel(r)} removed; it comes back if it is still on the LAN`),
  })
  const removeRule = (r: ClientRow) => setConfirm({
    title: `Remove the VPN rule for ${r.ip}?`,
    body: `${deviceLabel(r)} sends its internet traffic out of the WAN again.`,
    label: "Remove rule",
    go: () => savePolicies(data.policies.filter((p) => p.address !== r.ip), `Rule for ${r.ip} removed`),
  })
  const clean = async () => {
    const before = data.clients.length
    setBusy(true)
    try {
      const d = await cleanClients()
      setData(d)
      const gone = before - d.clients.length
      toast.success(gone > 0 ? `Removed ${gone} duplicate device(s)` : "No duplicate devices")
    } catch (e) {
      if (e instanceof GatewayError && e.data) setData(e.data)
      toast.error("Could not refresh the LAN devices", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const addRule = async () => {
    const ip = newIp.trim()
    if (await savePolicies([...data.policies, { name: "", address: ip, enabled: true }], `${ip} now goes through the VPN`)) setNewIp("")
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh network">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          Refresh
        </Button>
      </HeaderActions>

      {pending && (
        <Panel className="flex flex-wrap items-center gap-3 border border-warning/25 bg-warning/5" data-testid="pending-banner" role="status">
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium text-foreground">Applied: {pending.summary}</p>
            <p className="text-xs text-muted-foreground">
              Reverting in <span className="num">{left}</span>s unless you keep it. If something stopped working, just wait.
              {byName && <> If this page lost the server, open <a href={byName} className="rounded-md font-mono text-brand outline-none focus-visible:ring-3 focus-visible:ring-ring/50">{byName}</a> to keep it.</>}
            </p>
          </div>
          <div className="flex gap-2">
            <Button variant="ghost" className="rounded-lg" disabled={busy} onClick={() => run("Could not revert", revertGateway, "Change reverted")}>Revert now</Button>
            <Button className="rounded-lg" disabled={busy} onClick={() => run("Could not keep the change", confirmGateway, "Change kept")}>Keep</Button>
          </div>
        </Panel>
      )}

      {data.warnings.map((w) => (
        <Panel key={w} className="flex items-start gap-2 border border-warning/25 bg-warning/5 text-sm text-warning" role="alert">
          <Icon icon={AlertIcon} size={16} className="mt-0.5 shrink-0" />
          {w}
        </Panel>
      ))}

      {data.usbIssues.map((u) => (
        <Panel key={u.device} className="flex flex-wrap items-center gap-3 border border-warning/25 bg-warning/5" data-testid="usb-issue">
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium text-foreground">USB network adapter is in CD-ROM mode</p>
            <p className="text-xs text-muted-foreground">
              {u.name} at USB {u.device} ({u.vendor}:{u.product}) shows its driver disk instead of a network port, so it cannot be the LAN yet.
            </p>
          </div>
          <Button className="rounded-lg" disabled={locked} onClick={() => setUsb(u)}>Switch to network mode</Button>
        </Panel>
      ))}

      <Summary data={data} devices={rows} />

      {data.router ? (
        <>
          <MdnsPanel mdns={data.mdns} locked={locked}
            onSave={(r) => run("Could not change the local name", () => setMdns(r), r.enabled ? `Announcing ${r.name}.local` : "Local name off")} />
          <AutoHealPanel data={data} locked={locked} run={run} />
        </>
      ) : (
        // Core only: the host's own ports (view, edit, DHCP renew and
        // release). Everything a router adds needs the network daemon.
        <Panel data-testid="host-only" className="flex items-center gap-2 py-3 text-sm text-muted-foreground sm:py-3">
          <Icon icon={InfoIcon} size={16} className="shrink-0" />
          <p>
            This instance has basic network features only. For the LAN gateway, VPN, DNS redirection and firewall, install the
            network daemon (cortex-networkd).
          </p>
        </Panel>
      )}

      <NetworkPanel />

      <Panel className="flex flex-col gap-4" aria-label="Interfaces">
        <SectionHead icon={NetworkIcon} hue="blue" title="Interfaces"
          sub={data.hiddenLinks > 0 ? `${data.hiddenLinks} container links hidden` : "Every port with its live state"} />
        <div className="grid gap-3 md:grid-cols-2">
          {data.links.map((l) => (
            <InterfaceCard key={l.name} link={l} rate={rate(l.name)} locked={locked} onEdit={() => setEditing(l)} onDhcp={(a) => lease(l, a)} />
          ))}
        </div>
      </Panel>

      {data.router && <div className="grid gap-4 lg:grid-cols-2">
        <Panel className="flex flex-col gap-3" data-testid="lan-panel">
          <SectionHead icon={NetworkIcon} hue="green" title="LAN gateway" sub={data.lan ? `${data.lan.iface} - ${data.lan.address}` : "DHCP and NAT on a second port"}>
            <StatusBadge tone={lan.tone}>{lan.label}</StatusBadge>
          </SectionHead>
          {data.lan ? (
            <DetailList>
              <DetailRow k="WAN" v={data.lan.wan || data.wanIface} />
              <DetailRow k="LAN port" v={data.lan.iface} />
              <DetailRow k="Router" v={data.lan.address} />
              <DetailRow k="DHCP" kind="text" v={data.lan.dhcp ? `${data.lan.poolSize} addresses from host ${data.lan.poolOffset} (${dhcpLabel(data.lan.dhcpServer)})` : "off"} />
              {(data.lan.dhcp || data.lan.localDns) && (
                <DetailRow k="DNS" v={data.lan.localDns ? `${data.lan.address.split("/")[0]} -> ${data.lan.dns.join(", ")}` : data.lan.dns.join(", ")} />
              )}
              <DetailRow k="NAT" kind="text" v={data.lan.isolated ? "off (isolated)" : `out of ${data.lan.wan || data.wanIface}${vpnOn ? " and the VPN" : ""}`} />
            </DetailList>
          ) : (
            <p className="text-sm text-muted-foreground">
              Turn a second Ethernet port into a LAN: Cortex hands out addresses on it and shares {data.wanIface || "the WAN"} with it through NAT.
            </p>
          )}
          <LanHealth data={data} locked={locked} run={run} />
          <div>
            <Button className="rounded-lg" variant={data.lan ? "ghost" : "default"} disabled={locked} onClick={() => setDialog("lan")}>
              {data.lan ? "Change" : "Set up LAN"}
            </Button>
          </div>
        </Panel>

        <Panel className="flex flex-col gap-3" data-testid="vpn-panel">
          <SectionHead icon={ShieldIcon} hue="purple" title="VPN"
            sub={!data.vpn.configured ? "Route chosen LAN devices through a tunnel" : gluetun ? `Gluetun - ${gluetun.container}` : `WireGuard - ${data.vpn.endpoint}`}>
            <StatusBadge tone={vpn.tone}>{vpn.label}</StatusBadge>
          </SectionHead>
          {data.vpn.configured && gluetun ? (
            <>
              <div data-testid="gluetun-info">
                <DetailList>
                  <DetailRow k="Container" v={`${gluetun.container}${gluetun.health ? ` (${gluetun.health})` : ""}${gluetun.running ? "" : " - stopped"}`} />
                  <DetailRow k="Route" v={gluetun.address ? `via ${gluetun.address} on ${gluetun.network} (${gluetun.bridge})` : "no address"} />
                  <DetailRow k="Forwarding" kind="text" v={gluetun.forwardReady ? "ready" : "not ready - Cortex adds its rules within a minute"} />
                  <DetailRow k="Kill switch" kind="text" v={data.vpn.killSwitch ? "on" : "off"} />
                </DetailList>
              </div>
              {gluetun.postRules && (
                <div>
                  <Button variant="ghost" size="sm" className="rounded-lg" onClick={() => setRulesOpen(true)}>
                    <Icon icon={FileTextIcon} size={14} /> Keep the rules across Gluetun restarts
                  </Button>
                </div>
              )}
              {rulesOpen && gluetun.postRules && (
                <DetailSheet title="Gluetun post-rules" subtitle={gluetun.container} mark={<GlyphTile icon={ShieldIcon} hue="purple" size="lg" />}
                  onClose={() => setRulesOpen(false)} testId="post-rules-sheet">
                  <p className="text-xs text-muted-foreground">
                    Gluetun clears these on every restart and Cortex puts them back within a minute. To have Gluetun apply them itself,
                    save this as <span className="font-mono">post-rules.txt</span> in a folder mounted at <span className="font-mono">/iptables</span> in the container:
                  </p>
                  <pre className="whitespace-pre-wrap break-all well p-3 font-mono text-2xs" data-testid="post-rules">{gluetun.postRules}</pre>
                </DetailSheet>
              )}
              <div className="flex items-center justify-between gap-3">
                <label htmlFor="vpn-quick" className="text-sm text-foreground">Route through Gluetun</label>
                <ToggleSwitch id="vpn-quick" checked={data.vpn.enabled} disabled={locked}
                  onChange={(v) => void run("Could not switch the VPN",
                    () => setVpn({ backend: "gluetun", container: gluetun.container, network: gluetun.network, enabled: v,
                      killSwitch: data.vpn.killSwitch, wireGuard: "", remove: false }), v ? "VPN on" : "VPN off")} />
              </div>
            </>
          ) : data.vpn.configured ? (
            <>
              <DetailList>
                <DetailRow k="Server" v={data.vpn.endpoint} />
                <DetailRow k="Tunnel" v={data.vpn.address} />
                <DetailRow k="Kill switch" kind="text" v={data.vpn.killSwitch ? "on" : "off"} />
                {data.vpn.linkUp && <DetailRow k="Traffic" kind="num" v={`down ${formatBytes(data.vpn.rxBytes)} - up ${formatBytes(data.vpn.txBytes)}`} />}
              </DetailList>
              <div className="flex items-center justify-between gap-3">
                <label htmlFor="vpn-quick" className="text-sm text-foreground">Tunnel on</label>
                <ToggleSwitch id="vpn-quick" checked={data.vpn.enabled} disabled={locked}
                  onChange={(v) => void run("Could not switch the VPN",
                    () => setVpn({ backend: "wireguard", container: "", network: "", enabled: v, killSwitch: data.vpn.killSwitch, wireGuard: "", remove: false }),
                    v ? "VPN on" : "VPN off")} />
              </div>
            </>
          ) : (
            <p className="text-sm text-muted-foreground">
              {data.vpn.containers.length
                ? `Route chosen LAN devices through your Gluetun container (${data.vpn.containers.join(", ")}), or paste a WireGuard config.`
                : "Paste a WireGuard config from your VPN provider, then pick which LAN devices use it."}
            </p>
          )}
          <div>
            <Button className="rounded-lg" variant="ghost" disabled={locked} onClick={() => setDialog("vpn")}>
              {data.vpn.configured ? "Change" : "Set up VPN"}
            </Button>
          </div>
        </Panel>
      </div>}

      {data.router && data.lan && (
        <Panel className="flex flex-col gap-3" data-testid="clients-panel">
          <SectionHead icon={NetworkIcon} hue="green" title={`LAN devices${rows.length ? ` (${rows.length})` : ""}`}
            sub={vpnOn ? "Switch a device to send its internet traffic through the VPN" : "Set up and turn on the VPN to route devices through it"}>
            <Button variant="ghost" size="icon-sm" disabled={locked} aria-label="Refresh and remove duplicate devices"
              title="Refresh: keep one entry per device, its fixed IP first" onClick={() => void clean()}>
              <Icon icon={RefreshIcon} size={14} />
            </Button>
          </SectionHead>
          {rows.length === 0 ? (
            <p className="text-sm text-muted-foreground">No device on {data.lan.iface} yet.</p>
          ) : (
            <>
              <ul className="divide-y divide-line well">
                {view.rows.map((r) => (
                  <DeviceRow key={r.ip} r={r} locked={locked} vpnReady={data.vpn.configured}
                    onVpn={(v) => void togglePolicy(r, v)} onOpen={() => setDetail(r.ip)} />
                ))}
              </ul>
              <Pager view={view} total={rows.length} onPage={setPage} testId="devices-pager" />
            </>
          )}
          {data.vpn.configured && (
            <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); void addRule() }}>
              <Input aria-label="Device address for a VPN rule" value={newIp} placeholder={data.lan.address.replace(/\.\d+\/\d+$/, ".20")}
                onChange={(e) => setNewIp(e.target.value)} className="w-44 rounded-lg font-mono text-xs" />
              <Button type="submit" variant="ghost" size="sm" disabled={locked || !inSubnet(newIp.trim(), data.lan.address)}>
                <Icon icon={PlusIcon} size={14} /> Add VPN rule by address
              </Button>
            </form>
          )}
        </Panel>
      )}

      {open && (
        <DeviceSheet r={open} locked={locked} onClose={() => setDetail("")}
          onFix={() => setFixing({ ip: open.ip, name: open.name, mac: open.mac })}
          onForget={() => forget(open)} onRemoveRule={() => removeRule(open)} />
      )}
      {confirm && (
        <Dialog open onOpenChange={(v) => !v && setConfirm(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md">
            <DialogHeader>
              <DialogTitle>{confirm.title}</DialogTitle>
              <DialogDescription>{confirm.body}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" onClick={() => setConfirm(null)} className="rounded-lg">Cancel</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy}
                onClick={async () => { const c = confirm; setConfirm(null); await c.go() }}>
                {confirm.label}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {fixing && <FixedIpDialog data={data} device={fixing} onOpenChange={(v) => !v && setFixing(null)} onSaved={(d) => { setData(d); setNow(Date.now()) }} />}
      {dialog === "lan" && <LanDialog data={data} onOpenChange={(v) => !v && setDialog(null)} onSaved={setData} />}
      {dialog === "vpn" && <VpnDialog data={data} onOpenChange={(v) => !v && setDialog(null)} onSaved={setData} />}
      {editing && <IfaceDialog link={editing} data={data} onOpenChange={(v) => !v && setEditing(null)} onSaved={(d) => { setData(d); setNow(Date.now()) }} />}
      {release && (
        <Dialog open onOpenChange={(v) => !v && setRelease(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Release the lease on {release.name}?</DialogTitle>
              <DialogDescription>
                Gives {release.addresses[0]?.split("/")[0] ?? "the address"} back to the router and asks for a new one; the address may change.
                {release.management && (byName
                  ? ` You are connected through ${release.name}: if this page stops answering, open ${byName}.`
                  : ` You are connected through ${release.name}: if the address changes, find the new one on your router.`)}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" onClick={() => setRelease(null)} className="rounded-lg">Cancel</Button>
              <Button className="rounded-lg" disabled={busy}
                onClick={async () => { const l = release; setRelease(null); await run(`Could not release the lease on ${l.name}`, () => dhcpAction(l.name, "release"), `New lease on ${l.name}`) }}>
                Release
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {usb && (
        <Dialog open onOpenChange={(v) => !v && setUsb(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Switch the adapter to network mode?</DialogTitle>
              <DialogDescription>
                Sends the adapter at USB {usb.device} the command that hides its driver disk; it reconnects as a network port a few seconds
                later. Nothing else on the server is touched. It may come back in CD-ROM mode after a reboot or a replug.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" onClick={() => setUsb(null)} className="rounded-lg">Cancel</Button>
              <Button className="rounded-lg" disabled={busy}
                onClick={async () => { if (await run("Could not switch the adapter", () => switchUsbNic(usb.device), "Adapter switched")) setUsb(null) }}>
                Switch
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}
