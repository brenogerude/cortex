import { useState } from "react"

import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Panel } from "@/components/atoms/panel"
import { dnsmasqAction, repairRouting, setAutoHeal, setLan } from "@/lib/api"
import { relativeTime } from "@/lib/format"
import type { GatewayData } from "@/lib/types"

type Run = (what: string, fn: () => Promise<GatewayData>, ok?: string) => Promise<boolean>

function Check({ ok, label, on, off }: { ok: boolean; label: string; on: string; off: string }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd><StatusBadge tone={ok ? "ok" : "bad"}>{ok ? on : off}</StatusBadge></dd>
    </>
  )
}

// LanHealth is the LAN's live plumbing: kernel forwarding, NAT out of the
// WAN, the forward rules, Cortex's DHCP server, and the controls that put
// them right without SSH.
export function LanHealth({ data, locked, run }: { data: GatewayData; locked: boolean; run: Run }) {
  const [takeOver, setTakeOver] = useState(false)
  const lan = data.lan
  const r = data.routing
  const d = data.dhcpServer
  if (!lan || !r) return null
  const wan = lan.wan || data.wanIface
  const broken = r.sharing && (!r.ipForward || !r.nat || !r.forward)
  return (
    <div className="flex flex-col gap-3 border-t border-line pt-3" data-testid="lan-health">
      <div className="flex items-center justify-between gap-3">
        <label htmlFor="lan-sharing" className="text-sm text-foreground">
          Share the internet with the LAN
          <span className="block text-xs text-muted-foreground">Off: devices on {lan.iface} reach only this server.</span>
        </label>
        <ToggleSwitch id="lan-sharing" checked={r.sharing} disabled={locked}
          onChange={(v) => void run("Could not change internet sharing", () => setLan({ ...lan, isolated: !v }),
            v ? "Internet sharing on" : "Internet sharing off")} />
      </div>
      {r.sharing && (
        <dl className="grid grid-cols-[auto_1fr] items-center gap-x-4 gap-y-1 text-sm">
          <Check ok={r.ipForward} label="IP forwarding" on={r.persisted ? "On, kept at boot" : "On"} off="Off" />
          <Check ok={r.nat} label={`NAT out of ${wan}`} on="Active" off="Missing" />
          <Check ok={r.forward} label="Forward rules" on="In place" off="Missing" />
        </dl>
      )}
      {broken && (
        <div>
          <Button size="sm" className="rounded-lg" disabled={locked}
            onClick={() => void run("Could not repair routing", repairRouting, "Routing repaired")}>
            Repair routing
          </Button>
        </div>
      )}
      {d && (
        <div className="flex flex-col gap-2" data-testid="dhcp-server">
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">DHCP server</span>
            <span className="font-mono text-xs font-medium text-foreground">{d.unit}</span>
            <StatusBadge tone={d.state === "active" ? "ok" : "bad"}>{d.state}</StatusBadge>
            {d.state === "active" && <span className="text-xs text-muted-foreground">{d.leases} lease{d.leases === 1 ? "" : "s"}</span>}
            <Button variant="outline" size="sm" className="ml-auto rounded-lg" disabled={locked}
              onClick={() => void run("Could not restart the DHCP server", () => dnsmasqAction("restart"), "DHCP server restarted")}>
              Restart
            </Button>
          </div>
          {d.state !== "active" && d.error && (
            <p className="font-mono text-2xs break-all text-danger" data-testid="dhcp-error">{d.error}</p>
          )}
          {d.conflict && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-warning/25 bg-warning/5 px-3 py-2.5 text-xs text-warning" data-testid="dhcp-conflict">
              <span className="min-w-0 flex-1">{d.conflict}</span>
              <Button size="sm" className="rounded-lg" disabled={locked} onClick={() => setTakeOver(true)}>Stop the system dnsmasq</Button>
            </div>
          )}
        </div>
      )}
      {takeOver && (
        <Dialog open onOpenChange={(v) => !v && setTakeOver(false)}>
          <DialogContent className="surface rounded-xl sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Stop the system dnsmasq?</DialogTitle>
              <DialogDescription>
                Stops dnsmasq.service (installed with the dnsmasq package), disables and masks it so updates do not start it again, then
                starts Cortex's DHCP server on {lan.iface}. Anything that used dnsmasq.service for DNS on this server stops getting answers from it.
                Undo with: systemctl unmask dnsmasq.service.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" className="rounded-lg" onClick={() => setTakeOver(false)}>Cancel</Button>
              <Button className="rounded-lg" disabled={locked}
                onClick={async () => { setTakeOver(false); await run("Could not take over DHCP", () => dnsmasqAction("take-over"), "Cortex's DHCP server is running") }}>
                Stop it and start Cortex's
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}

// AutoHealPanel switches the minute loop that puts the gateway back the way
// Cortex set it up, and lists what it repaired lately.
export function AutoHealPanel({ data, locked, run }: { data: GatewayData; locked: boolean; run: Run }) {
  const h = data.autoHeal
  return (
    <Panel className="flex flex-col gap-3" data-testid="autoheal-panel">
      <header className="flex items-center gap-2">
        <h2 className="text-sm font-medium text-foreground">Auto-heal</h2>
        <StatusBadge tone={h.enabled ? "ok" : "idle"}>{h.enabled ? "Watching" : "Off"}</StatusBadge>
        <span className="ml-auto" />
        <ToggleSwitch checked={h.enabled} disabled={locked} aria-label="Auto-heal the gateway"
          onChange={(v) => void run("Could not change auto-heal", () => setAutoHeal(v), v ? "Auto-heal on" : "Auto-heal off")} />
      </header>
      <p className="text-xs text-muted-foreground">
        Every minute Cortex checks its own files, its DHCP server (taking port 53 back from the dnsmasq package's service), the LAN address,
        forwarding and NAT, a DNS setting that points at the router itself, the hostname line sudo needs, and the power saving that makes a USB
        LAN adapter reset (USB3 link power management, autosuspend, a slow memory clock), and puts back whatever changed.
        It waits while a change is pending.
      </p>
      {h.events.length > 0 ? (
        <ul className="flex flex-col gap-1 text-xs" data-testid="autoheal-events">
          {h.events.slice(0, 6).map((e) => (
            <li key={e.at + e.action} className="flex gap-2">
              <span className="shrink-0 text-muted-foreground num">{relativeTime(e.at)}</span>
              <span className={e.ok ? "text-foreground" : "text-danger"}>{e.ok ? "" : "failed: "}{e.action}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-xs text-muted-foreground">Nothing needed repair since Cortex started.</p>
      )}
    </Panel>
  )
}
