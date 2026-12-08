import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet, type DangerAction } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { CancelCircleIcon, ChevronRightIcon, Icon, LockIcon, NetworkIcon, ShieldIcon } from "@/lib/icons"
import type { VpnPolicy } from "@/lib/types"

// ClientRow is one LAN device: a seen client, a VPN rule, or both (matched
// by address).
export interface ClientRow {
  ip: string
  name: string
  mac: string
  source: string
  reachable: boolean
  seen: boolean // a device the router knows (lease, fixed IP or neighbour), not a rule only
  reserved: boolean
  pending: string // a fixed IP the device has not taken yet: where it still is
  policy?: VpnPolicy
}

export function deviceLabel(r: ClientRow): string {
  return r.name || r.ip
}

function DeviceMark({ r, size }: { r: ClientRow; size: "md" | "lg" }) {
  const hue = r.reachable ? (r.policy?.enabled ? "purple" : "green") : "ink"
  return <GlyphTile icon={NetworkIcon} hue={hue} size={size} className={r.reachable ? undefined : "opacity-50"} />
}

function stateBadge(r: ClientRow) {
  if (!r.seen) return <StatusBadge tone="idle">Rule only</StatusBadge>
  return <StatusBadge tone={r.reachable ? "ok" : "idle"}>{r.reachable ? "Online" : "Offline"}</StatusBadge>
}

// DeviceRow is one LAN device in the list: its name and address, how it got
// that address, and its VPN switch. Fixed IP and removal open with its
// record in the side sheet.
export function DeviceRow({
  r,
  locked,
  vpnReady,
  onVpn,
  onOpen,
}: {
  r: ClientRow
  locked: boolean
  vpnReady: boolean
  onVpn: (on: boolean) => void
  onOpen: () => void
}) {
  const label = deviceLabel(r)
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="client-row">
      <DeviceMark r={r} size="md" />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground">{r.name || "unnamed device"}</span>
          {r.reserved && <Chip icon={LockIcon} tone="brand">Fixed IP</Chip>}
          {r.policy && <Chip icon={ShieldIcon} tone={r.policy.enabled ? "ok" : "neutral"}>{r.policy.enabled ? "Via VPN" : "VPN rule off"}</Chip>}
        </div>
        <p className="truncate font-mono text-xs text-muted-foreground">
          {r.ip}<span className="max-sm:hidden"> - {r.source}{r.reachable ? ", online" : ""}</span>
        </p>
        {r.pending && <p className="text-xs text-warning" data-testid="client-pending">{r.pending}</p>}
      </div>
      <span className="hidden font-mono text-xs text-muted-foreground md:inline">{r.mac}</span>
      <span className="hidden sm:inline">{stateBadge(r)}</span>
      <label className="flex shrink-0 items-center gap-1.5 text-2xs font-medium text-muted-foreground">
        <span className="max-sm:sr-only">VPN</span>
        <ToggleSwitch checked={!!r.policy?.enabled} disabled={locked || !vpnReady}
          aria-label={`Route ${label} through the VPN`} onChange={onVpn} />
      </label>
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of ${label}`} title="Address, fixed IP, VPN rule">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// DeviceSheet is one device's record: its address and how it got it, its VPN
// rule, the fixed-IP action and, in the danger zone, removal from the list
// and of its VPN rule. Each button closes the sheet; the page confirms.
export function DeviceSheet({
  r,
  locked,
  onFix,
  onForget,
  onRemoveRule,
  onClose,
}: {
  r: ClientRow
  locked: boolean
  onFix: () => void
  onForget: () => void
  onRemoveRule: () => void
  onClose: () => void
}) {
  const label = deviceLabel(r)
  const then = (fn: () => void) => () => {
    onClose()
    fn()
  }
  const danger: DangerAction[] = []
  if (r.seen && !r.reserved) {
    danger.push({ label: "Remove from the list", aria: `Remove ${label} from the list`, icon: CancelCircleIcon, onClick: then(onForget), disabled: locked })
  }
  if (r.policy) danger.push({ label: "Remove the VPN rule", aria: `Remove VPN rule for ${r.ip}`, onClick: then(onRemoveRule), disabled: locked })
  return (
    <DetailSheet
      title={r.name || "unnamed device"}
      subtitle={`${r.ip} - ${r.source}`}
      mark={<DeviceMark r={r} size="lg" />}
      badge={stateBadge(r)}
      onClose={onClose}
      testId="device-details"
    >
      {r.mac && (
        <div className="flex flex-wrap gap-2" data-testid="device-actions">
          <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={then(onFix)}
            aria-label={r.reserved ? `Change the fixed IP of ${label}` : `Give ${label} a fixed IP`}>
            <Icon icon={LockIcon} size={14} /> {r.reserved ? "Change fixed IP" : "Give a fixed IP"}
          </Button>
        </div>
      )}
      {r.pending && <p className="rounded-lg bg-warning/5 p-3 text-xs text-warning ring-1 ring-warning/25">{r.pending}</p>}
      <DetailSection title="Device">
        <DetailList>
          <DetailRow k="Name" v={r.name} kind="text" />
          <DetailRow k="Address" v={r.ip} />
          <DetailRow k="MAC" v={r.mac} />
          <DetailRow k="Address from" v={r.source} kind="text" />
          <DetailRow k="Reachable" v={r.seen ? (r.reachable ? "yes" : "no") : ""} kind="text" />
        </DetailList>
      </DetailSection>
      <DetailSection title="VPN">
        <DetailList>
          <DetailRow k="Rule" v={r.policy ? (r.policy.enabled ? "on: internet traffic goes through the VPN" : "off: uses the WAN") : "none: uses the WAN"} kind="text" />
          <DetailRow k="Rule name" v={r.policy?.name} kind="text" />
        </DetailList>
      </DetailSection>
      <DangerZone actions={danger} testId="device-danger">
        {r.seen && !r.reserved && "Removing the device only drops it from this list; it comes back if it is still on the LAN. "}
        {r.policy && "Removing its VPN rule sends its traffic out of the WAN again."}
      </DangerZone>
    </DetailSheet>
  )
}
