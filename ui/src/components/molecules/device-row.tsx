import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet, type DangerAction } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/select"
import { CancelCircleIcon, ChevronRightIcon, EditIcon, Icon, LockIcon, NetworkIcon, ShieldIcon } from "@/lib/icons"
import type { VpnInfo, VpnPolicy } from "@/lib/types"

// ClientRow is one LAN device: a seen client, one with a route of its own, or
// both (matched by address).
export interface ClientRow {
  ip: string
  name: string
  mac: string
  source: string
  reachable: boolean
  seen: boolean // a device the router knows (lease, fixed IP or neighbour), not a route only
  reserved: boolean
  pending: string // a fixed IP the device has not taken yet: where it still is
  policy?: VpnPolicy // its own route, whatever the LAN does
  exit?: VpnInfo // the VPN it goes out by; none: the WAN
}

export function deviceLabel(r: ClientRow): string {
  return r.name || r.ip
}

function DeviceMark({ r, size }: { r: ClientRow; size: "md" | "lg" }) {
  const hue = r.reachable ? (r.exit ? "purple" : "green") : "ink"
  return <GlyphTile icon={NetworkIcon} hue={hue} size={size} className={r.reachable ? undefined : "opacity-50"} />
}

function stateBadge(r: ClientRow) {
  if (!r.seen) return <StatusBadge tone="idle">Route only</StatusBadge>
  return <StatusBadge tone={r.reachable ? "ok" : "idle"}>{r.reachable ? "Online" : "Offline"}</StatusBadge>
}

// DeviceRow is one LAN device in the list: its name and address, how it got
// that address, and which way it goes out. Fixed IP and removal open with its
// record in the side sheet.
export function DeviceRow({
  r,
  locked,
  routes,
  onRoute,
  onOpen,
}: {
  r: ClientRow
  locked: boolean
  routes: { value: string; label: string }[] // empty: no VPN to pick
  onRoute: (vpn: string) => void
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
          {r.exit && <Chip icon={ShieldIcon} tone="ok">Via {r.exit.name}</Chip>}
        </div>
        <p className="truncate font-mono text-xs text-muted-foreground">
          {r.ip}<span className="max-sm:hidden"> - {r.source}{r.reachable ? ", online" : ""}</span>
        </p>
        {r.pending && <p className="text-xs text-warning" data-testid="client-pending">{r.pending}</p>}
      </div>
      <span className="hidden font-mono text-xs text-muted-foreground md:inline">{r.mac}</span>
      <span className="hidden sm:inline">{stateBadge(r)}</span>
      {routes.length > 0 && (
        <Select value={r.policy?.vpn ?? ""} options={routes} disabled={locked} aria-label={`Internet route of ${label}`} title="Goes out by"
          onChange={onRoute} className="w-28 shrink-0 text-xs sm:w-44" />
      )}
      <Button variant="ghost" size="icon" onClick={onOpen} aria-label={`Show details of ${label}`} title="Address, fixed IP, route">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// DeviceSheet is one device's record: its address and how it got it, its
// route, its name, the fixed-IP action and, in the danger zone, removal from the list
// and of its own route. Each button closes the sheet; the page confirms.
export function DeviceSheet({
  r,
  locked,
  onRename,
  onFix,
  onForget,
  onRemoveRule,
  onClose,
}: {
  r: ClientRow
  locked: boolean
  onRename: () => void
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
  if (r.policy) danger.push({ label: "Remove its own route", aria: `Remove the route of ${r.ip}`, onClick: then(onRemoveRule), disabled: locked })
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
          <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={then(onRename)} aria-label={`Rename ${label}`}>
            <Icon icon={EditIcon} size={14} /> Rename
          </Button>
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
      <DetailSection title="Internet">
        <DetailList>
          <DetailRow k="Goes out by" v={r.exit ? `the VPN ${r.exit.name}` : "the WAN"} kind="text" />
          <DetailRow k="Set by" v={r.policy ? "its own route" : "the LAN"} kind="text" />
        </DetailList>
      </DetailSection>
      <DangerZone actions={danger} testId="device-danger">
        {r.seen && !r.reserved && "Removing the device only drops it from this list; it comes back if it is still on the LAN. "}
        {r.policy && "Without its own route it goes out the way the rest of the LAN does."}
      </DangerZone>
    </DetailSheet>
  )
}
