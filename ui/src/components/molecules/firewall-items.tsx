import { Chip } from "@/components/atoms/chip"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { ruleText } from "@/lib/firewall"
import { ArrowDownIcon, ArrowUpIcon, ChevronRightIcon, EditIcon, Icon, LockIcon, NetworkIcon, UserIcon } from "@/lib/icons"
import type { FwAlias, FwRule, StaticRoute } from "@/lib/types"

export function ruleLabel(r: FwRule): string {
  return r.name || r.id
}

function ruleHue(r: FwRule): TileHue {
  if (!r.enabled) return "ink"
  return r.action === "block" ? "orange" : "green"
}

function RuleMark({ r, size }: { r: FwRule; size: "md" | "lg" }) {
  return <GlyphTile icon={LockIcon} hue={ruleHue(r)} size={size} className={r.enabled ? undefined : "opacity-50"} />
}

function ruleBadge(r: FwRule) {
  if (!r.enabled) return <StatusBadge tone="idle">Off</StatusBadge>
  return <StatusBadge tone={r.action === "block" ? "bad" : "ok"}>{r.action === "block" ? "Block" : "Allow"}</StatusBadge>
}

// RuleRow is one forward rule in the ordered list: what it matches, its hit
// count, its place (moved with the arrows) and its switch. Edit and removal
// open with its record in the side sheet.
export function RuleRow({
  r,
  first,
  last,
  locked,
  onMove,
  onToggle,
  onOpen,
}: {
  r: FwRule
  first: boolean
  last: boolean
  locked: boolean
  onMove: (by: -1 | 1) => void
  onToggle: (on: boolean) => void
  onOpen: () => void
}) {
  const label = ruleLabel(r)
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="rule-row">
      <RuleMark r={r} size="md" />
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium text-foreground">{label}</p>
        <p className={`truncate font-mono text-xs ${r.action === "block" && r.enabled ? "text-danger" : "text-muted-foreground"}`}>{ruleText(r)}</p>
      </div>
      <Chip className="num hidden sm:inline-flex" title="Packets matched since the rules were applied">{r.hits} hits</Chip>
      <span className="hidden sm:inline">{ruleBadge(r)}</span>
      <div className="flex shrink-0 items-center">
        <Button variant="ghost" size="icon-sm" aria-label={`Move ${label} up`} disabled={locked || first} onClick={() => onMove(-1)}>
          <Icon icon={ArrowUpIcon} size={14} />
        </Button>
        <Button variant="ghost" size="icon-sm" aria-label={`Move ${label} down`} disabled={locked || last} onClick={() => onMove(1)}>
          <Icon icon={ArrowDownIcon} size={14} />
        </Button>
      </div>
      <ToggleSwitch aria-label={`Rule ${label} on`} checked={r.enabled} disabled={locked} onChange={onToggle} />
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of ${label}`} title="Match, hits, edit, remove">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// RuleSheet is one rule's record: what it matches and where it sits, Edit,
// and Remove in the danger zone. Each button closes the sheet.
export function RuleSheet({ r, position, total, locked, onEdit, onRemove, onClose }: {
  r: FwRule
  position: number
  total: number
  locked: boolean
  onEdit: () => void
  onRemove: () => void
  onClose: () => void
}) {
  const label = ruleLabel(r)
  const then = (fn: () => void) => () => {
    onClose()
    fn()
  }
  return (
    <DetailSheet title={label} subtitle={ruleText(r)} mark={<RuleMark r={r} size="lg" />} badge={ruleBadge(r)} onClose={onClose} testId="rule-details">
      <div className="flex flex-wrap gap-2" data-testid="rule-actions">
        <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={then(onEdit)} aria-label={`Edit rule ${label}`}>
          <Icon icon={EditIcon} size={14} /> Edit
        </Button>
      </div>
      <DetailSection title="Match">
        <DetailList>
          <DetailRow k="Action" v={r.action} kind="text" />
          <DetailRow k="From" v={r.from} />
          <DetailRow k="To" v={r.to} />
          <DetailRow k="Protocol" v={r.proto} />
          <DetailRow k="Ports" v={r.proto === "tcp" || r.proto === "udp" ? r.ports || "every port" : ""} />
        </DetailList>
      </DetailSection>
      <DetailSection title="State">
        <DetailList>
          <DetailRow k="Position" v={`${position} of ${total}`} kind="num" />
          <DetailRow k="Rule" v={r.enabled ? "on" : "off"} kind="text" />
          <DetailRow k="Hits" v={String(r.hits)} kind="num" />
          <DetailRow k="Id" v={r.id} />
        </DetailList>
      </DetailSection>
      <DangerZone testId="rule-danger" actions={[{ label: "Remove rule", aria: `Remove ${label}`, onClick: then(onRemove), disabled: locked }]}>
        The traffic it matched falls through to the rules below it, or passes when none match.
      </DangerZone>
    </DetailSheet>
  )
}

// AliasRow is one named group of addresses; built-in ones (any, lan) have no
// sheet since they cannot change.
export function AliasRow({ a, builtin, onOpen }: { a: FwAlias; builtin: boolean; onOpen?: () => void }) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="alias-row">
      <GlyphTile icon={UserIcon} hue={builtin ? "ink" : "blue"} />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5">
          <span className="truncate font-mono text-sm font-medium text-foreground">{a.name}</span>
          {builtin && <Chip>Built in</Chip>}
        </div>
        <p className="truncate font-mono text-xs text-muted-foreground">{a.members.join(", ")}{a.note ? ` - ${a.note}` : ""}</p>
      </div>
      <Chip className="num">{a.members.length} {a.members.length === 1 ? "address" : "addresses"}</Chip>
      {onOpen && (
        <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of alias ${a.name}`} title="Addresses, change, remove">
          <Icon icon={ChevronRightIcon} size={14} />
        </Button>
      )}
    </li>
  )
}

// AliasSheet is one alias's record: its addresses and note, Change, and
// Remove in the danger zone.
export function AliasSheet({ a, usedBy, locked, onEdit, onRemove, onClose }: {
  a: FwAlias
  usedBy: string[]
  locked: boolean
  onEdit: () => void
  onRemove: () => void
  onClose: () => void
}) {
  const then = (fn: () => void) => () => {
    onClose()
    fn()
  }
  return (
    <DetailSheet title={a.name} subtitle={a.note || `${a.members.length} addresses`} mark={<GlyphTile icon={UserIcon} hue="blue" size="lg" />}
      onClose={onClose} testId="alias-details">
      <div className="flex flex-wrap gap-2" data-testid="alias-actions">
        <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={then(onEdit)} aria-label={`Change alias ${a.name}`}>
          <Icon icon={EditIcon} size={14} /> Change
        </Button>
      </div>
      <DetailSection title="Addresses">
        <DetailList>
          {a.members.map((m, i) => <DetailRow key={m} k={i === 0 ? "Members" : ""} v={m} />)}
          <DetailRow k="Note" v={a.note} kind="text" />
          <DetailRow k="Used by" v={usedBy.join(", ")} kind="text" />
        </DetailList>
      </DetailSection>
      <DangerZone testId="alias-danger" actions={[{ label: "Remove alias", aria: `Remove alias ${a.name}`, onClick: then(onRemove), disabled: locked || usedBy.length > 0,
        title: usedBy.length ? "Rules still name it" : undefined }]}>
        {usedBy.length ? "Rules still name this alias; change or remove them first." : "Rules can no longer name it once removed."}
      </DangerZone>
    </DetailSheet>
  )
}

// RouteRow is one static route with whether the kernel holds it now.
export function RouteRow({ r, onOpen }: { r: StaticRoute; onOpen: () => void }) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="route-row">
      <GlyphTile icon={NetworkIcon} hue={r.active ? "purple" : "ink"} className={r.active ? undefined : "opacity-50"} />
      <div className="min-w-0 flex-1">
        <p className="truncate font-mono text-sm font-medium text-foreground">{r.dst}</p>
        <p className="truncate font-mono text-xs text-muted-foreground">via {r.via}{r.dev ? ` dev ${r.dev}` : ""}{r.note ? ` - ${r.note}` : ""}</p>
      </div>
      <StatusBadge tone={r.active ? "ok" : "warn"}>{r.active ? "Active" : "Missing"}</StatusBadge>
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of route ${r.dst}`} title="Gateway, interface, remove">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// RouteSheet is one route's record with Remove in the danger zone.
export function RouteSheet({ r, locked, onRemove, onClose }: { r: StaticRoute; locked: boolean; onRemove: () => void; onClose: () => void }) {
  return (
    <DetailSheet title={r.dst} subtitle={`via ${r.via}`} mark={<GlyphTile icon={NetworkIcon} hue={r.active ? "purple" : "ink"} size="lg" />}
      badge={<StatusBadge tone={r.active ? "ok" : "warn"}>{r.active ? "Active" : "Missing"}</StatusBadge>} onClose={onClose} testId="route-details">
      <DetailSection title="Route">
        <DetailList>
          <DetailRow k="Subnet" v={r.dst} />
          <DetailRow k="Gateway" v={r.via} />
          <DetailRow k="Interface" v={r.dev || "the one the gateway is reached on"} />
          <DetailRow k="Note" v={r.note} kind="text" />
          <DetailRow k="Kernel" v={r.active ? "holds it" : "does not hold it"} kind="text" />
        </DetailList>
      </DetailSection>
      <DangerZone testId="route-danger" actions={[{ label: "Remove route", aria: `Remove route ${r.dst}`, onClick: () => { onClose(); onRemove() }, disabled: locked }]}>
        Traffic for {r.dst} goes out of the default route again.
      </DangerZone>
    </DetailSheet>
  )
}
