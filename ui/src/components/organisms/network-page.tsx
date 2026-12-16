import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { FixedIpDialog, LanDialog, type FixedDevice } from "@/components/organisms/gateway-dialogs"
import { IfaceDialog, InterfaceCard, MdnsPanel } from "@/components/organisms/interface-cards"
import { DetailList, DetailRow } from "@/components/molecules/detail-sheet"
import { DeviceRow, DeviceSheet, deviceLabel, type ClientRow } from "@/components/molecules/device-row"
import { ActionButton } from "@/components/molecules/action-button"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { SettingRow } from "@/components/molecules/setting-row"
import { AutoHealPanel, LanHealth } from "@/components/organisms/lan-health"
import { NetworkPanel } from "@/components/organisms/network-panel"
import { VpnPanel, type Confirmation } from "@/components/organisms/vpn-panel"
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
  cleanClients, confirmGateway, dhcpAction, forgetClient, GatewayError, getGateway, revertGateway, setMdns, setVpnPolicies, switchUsbNic,
} from "@/lib/api"
import { dnsPath, exitOf, inSubnet, mdnsUrl, routeChoices, secondsLeft, SELECT_CLASS } from "@/lib/gateway"
import { paginate } from "@/lib/health"
import { Icon, AlertIcon, InfoIcon, LoadingIcon, NetworkIcon, PlusIcon, RefreshIcon } from "@/lib/icons"
import { pendingNote } from "@/lib/lease"
import { toast } from "@/lib/toast"
import type { GatewayData, NetLink, PoliciesRequest, UsbNicIssue } from "@/lib/types"

// dhcpLabel names the DHCP engine.
function dhcpLabel(engine: string): string {
  return engine === "dnsmasq" ? "dnsmasq" : "built-in"
}

// clientRows are the LAN devices in the order they are listed: through a VPN
// first, then online, then with a fixed IP, then by address.
function clientRows(d: GatewayData, now: Date): ClientRow[] {
  const rows = new Map<string, ClientRow>()
  for (const c of d.clients) {
    const source = c.reserved ? "fixed IP" : c.lease ? "DHCP" : "seen"
    rows.set(c.ip, { ip: c.ip, name: c.hostname, mac: c.mac, source, reachable: c.reachable, seen: true, reserved: c.reserved,
      pending: c.currentIp ? pendingNote(c.currentIp, c.renewAt, now) : "" })
  }
  for (const p of d.policies) {
    const r = rows.get(p.address) ?? { ip: p.address, name: p.name, mac: "", source: "route only", reachable: false, seen: false, reserved: false, pending: "" }
    rows.set(p.address, { ...r, name: r.name || p.name, policy: p })
  }
  const rank = (r: ClientRow) => (r.exit ? 0 : 4) + (r.reachable ? 0 : 2) + (r.reserved ? 0 : 1)
  return [...rows.values()].map((r) => ({ ...r, exit: exitOf(d, r.ip) }))
    .sort((a, b) => rank(a) - rank(b) || a.ip.localeCompare(b.ip, undefined, { numeric: true }))
}

// lanState is the LAN gateway's state as one word, with its badge tone.
function lanState(d: GatewayData): { tone: "ok" | "warn" | "idle"; label: string } {
  if (!d.lan) return { tone: "idle", label: "Off" }
  if (d.lan.isolated) return { tone: d.forwardRules ? "ok" : "warn", label: "Isolated" }
  return d.forwardRules ? { tone: "ok", label: "Routing" } : { tone: "warn", label: "Blocked" }
}

// Summary is the page's headline strip: ports with an address, the WAN, and
// on a router the LAN gateway and the VPNs.
function Summary({ data, devices }: { data: GatewayData; devices: ClientRow[] }) {
  const online = data.links.filter((l) => l.addresses.length > 0).length
  const wan = data.links.find((l) => l.name === data.wanIface)
  const lan = lanState(data)
  const on = data.vpns.filter((v) => v.enabled)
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
          <Figure label="VPN" value={on.length ? `${on.length} on` : data.vpns.length ? "Off" : "Not set up"} tone={on.some((v) => !v.linkUp) ? "bad" : "ok"}
            sub={`${devices.filter((r) => r.exit).length} devices routed`} />
        )}
      </FigureStrip>
    </div>
  )
}

const DEVICE_PAGE = 10

// NetworkPage is the Control Panel network section: the .local name, every
// port with its live state (editable as DHCP or static, with lease renew and
// release), the LAN gateway (DHCP + NAT), the VPNs, and which way the LAN
// and each of its devices go out. Every setting applies at once and reverts by itself unless
// kept, so a bad setting cannot strand the server.
export function NetworkPage() {
  const [data, setData] = useState<GatewayData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [dialog, setDialog] = useState<"lan" | null>(null)
  const [usb, setUsb] = useState<UsbNicIssue | null>(null)
  const [editing, setEditing] = useState<NetLink | null>(null)
  const [release, setRelease] = useState<NetLink | null>(null)
  const [busy, setBusy] = useState(false)
  const [newIp, setNewIp] = useState("")
  const [newVia, setNewVia] = useState("")
  const [fixing, setFixing] = useState<FixedDevice | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const [page, setPage] = useState(0)
  const [detail, setDetail] = useState("")
  const [confirm, setConfirm] = useState<Confirmation | null>(null)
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
  const vpnOn = data.vpns.some((v) => v.enabled)
  const lan = lanState(data)
  const lanVpn = data.vpns.find((v) => v.id === data.lanVpn)
  const rows = clientRows(data, new Date())
  const view = paginate(rows, page, DEVICE_PAGE)
  const open = rows.find((r) => r.ip === detail)
  const byName = data.mdns.installed && data.mdns.active ? mdnsUrl(data.mdns) : ""
  const lease = (l: NetLink, action: "renew" | "release") => {
    if (action === "release") return setRelease(l)
    void run(`Could not renew the lease on ${l.name}`, () => dhcpAction(l.name, "renew"), `Lease on ${l.name} renewed`)
  }
  const saveRoutes = (next: Partial<PoliciesRequest>, ok: string) =>
    run("Could not change the route", () => setVpnPolicies({ lanVpn: data.lanVpn, policies: data.policies, ...next }), ok)
  const routeName = (vpn: string) => data.vpns.find((v) => v.id === vpn)?.name ?? "the WAN"
  const routeDevice = (ip: string, name: string, vpn: string) => {
    const rest = data.policies.filter((p) => p.address !== ip)
    return saveRoutes({ policies: vpn ? [...rest, { name, address: ip, vpn }] : rest },
      vpn ? `${name || ip} goes out by ${routeName(vpn)}` : `${name || ip} follows the LAN`)
  }
  const forget = (r: ClientRow) => setConfirm({
    title: `Remove ${deviceLabel(r)} from the list?`,
    body: `Drops ${r.ip} from the LAN devices. It comes back by itself if it is still on the LAN.`,
    label: "Remove",
    go: () => run(`Could not remove ${r.ip}`, () => forgetClient(r.ip), `${deviceLabel(r)} removed; it comes back if it is still on the LAN`),
  })
  const removeRoute = (r: ClientRow) => setConfirm({
    title: `Remove the route of ${deviceLabel(r)}?`,
    body: `${r.ip} goes out by ${lanVpn?.name ?? "the WAN"} again, like the rest of the LAN.`,
    label: "Remove route",
    go: () => routeDevice(r.ip, r.name, ""),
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
  const addVia = newVia || data.vpns.find((v) => v.enabled)?.id || data.vpns[0]?.id || ""
  const addRoute = async () => {
    if (await routeDevice(newIp.trim(), "", addVia)) setNewIp("")
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <ActionButton icon={RefreshIcon} label="Refresh" aria-label="Refresh network" onClick={load} disabled={loading} spin={loading} />
      </HeaderActions>

      {pending && (
        <Panel className="flex flex-wrap items-center gap-3 border border-warning/25 bg-warning/5" data-testid="pending-banner" role="status">
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium text-foreground">Applied: {pending.summary}</p>
            <p className="text-xs text-muted-foreground">
              Reverting in <span className="num">{left}</span>s unless you keep it. If something stopped working, just wait.
              {byName && <> If this page lost the server, open <a href={byName} className="rounded-md font-mono text-brand underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">{byName}</a> to keep it.</>}
            </p>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" className="rounded-lg" disabled={busy} onClick={() => run("Could not revert", revertGateway, "Change reverted")}>Revert now</Button>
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
                <DetailRow k="DNS" v={dnsPath(data.lan)} />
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

        <VpnPanel data={data} locked={locked} run={run} ask={setConfirm} onSaved={(d) => { setData(d); setNow(Date.now()) }} />
      </div>}

      {data.router && data.lan && (
        <Panel className="flex flex-col gap-3" data-testid="clients-panel">
          <SectionHead icon={NetworkIcon} hue="green" title={`LAN devices${rows.length ? ` (${rows.length})` : ""}`}
            sub={data.vpns.length ? "Which way the LAN and each device go out" : "Add a VPN to route devices through it"}>
            <ActionButton icon={RefreshIcon} label="Refresh" aria-label="Refresh and remove duplicate devices"
              title="Refresh: keep one entry per device, its fixed IP first" disabled={locked} onClick={() => void clean()} />
          </SectionHead>
          {data.vpns.length > 0 && (
            <div className="well px-3 py-2.5">
              <SettingRow label="Whole LAN goes out by" htmlFor="lan-route"
                hint={!lanVpn ? "Every device without a route of its own." : lanVpn.enabled
                  ? `Every device without a route of its own. Names are still looked up by ${data.lan.localDns ? "this server's DNS" : "the LAN's DNS"}, outside the VPN.`
                  : `${lanVpn.name} is off, so the LAN uses the WAN until it is turned on.`}>
                <select id="lan-route" value={data.lanVpn} disabled={locked} className={`${SELECT_CLASS} w-40`}
                  onChange={(e) => void saveRoutes({ lanVpn: e.target.value }, `The LAN goes out by ${routeName(e.target.value)}`)}>
                  <option value="">WAN</option>
                  {data.vpns.map((v) => <option key={v.id} value={v.id}>{v.enabled ? v.name : `${v.name} (off)`}</option>)}
                </select>
              </SettingRow>
            </div>
          )}
          {rows.length === 0 ? (
            <p className="text-sm text-muted-foreground">No device on {data.lan.iface} yet.</p>
          ) : (
            <>
              <ul className="divide-y divide-line well">
                {view.rows.map((r) => (
                  <DeviceRow key={r.ip} r={r} locked={locked} routes={data.vpns.length ? routeChoices(data, r.policy?.vpn) : []}
                    onRoute={(v) => void routeDevice(r.ip, r.policy?.name || r.name, v)} onOpen={() => setDetail(r.ip)} />
                ))}
              </ul>
              <Pager view={view} total={rows.length} onPage={setPage} testId="devices-pager" />
            </>
          )}
          {data.vpns.length > 0 && (
            <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); void addRoute() }}>
              <Input aria-label="Device address for a route" value={newIp} placeholder={data.lan.address.replace(/\.\d+\/\d+$/, ".20")}
                onChange={(e) => setNewIp(e.target.value)} className="w-44 rounded-lg font-mono text-xs" />
              <select aria-label="Route of the added device" value={addVia} onChange={(e) => setNewVia(e.target.value)} className={`${SELECT_CLASS} w-40 text-xs`}>
                {data.vpns.map((v) => <option key={v.id} value={v.id}>{v.enabled ? v.name : `${v.name} (off)`}</option>)}
              </select>
              <Button type="submit" variant="outline" size="sm" disabled={locked || !inSubnet(newIp.trim(), data.lan.address)}>
                <Icon icon={PlusIcon} size={14} /> Add by address
              </Button>
            </form>
          )}
        </Panel>
      )}

      {open && (
        <DeviceSheet r={open} locked={locked} onClose={() => setDetail("")}
          onFix={() => setFixing({ ip: open.ip, name: open.name, mac: open.mac })}
          onForget={() => forget(open)} onRemoveRule={() => removeRoute(open)} />
      )}
      {confirm && (
        <Dialog open onOpenChange={(v) => !v && setConfirm(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md">
            <DialogHeader>
              <DialogTitle>{confirm.title}</DialogTitle>
              <DialogDescription>{confirm.body}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" onClick={() => setConfirm(null)} className="rounded-lg">Cancel</Button>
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
              <Button variant="outline" onClick={() => setRelease(null)} className="rounded-lg">Cancel</Button>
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
              <Button variant="outline" onClick={() => setUsb(null)} className="rounded-lg">Cancel</Button>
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
