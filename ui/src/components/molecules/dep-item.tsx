import { Chip } from "@/components/atoms/chip"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { depState, GROUPS, packageFor, usedBy, type DepsAction } from "@/lib/deps"
import { ChevronRightIcon, Icon, PackageIcon, RestartIcon } from "@/lib/icons"
import type { Dependency } from "@/lib/types"

function hueOf(d: Dependency): TileHue {
  const tone = depState(d).tone
  return tone === "ok" ? "green" : tone === "bad" ? "orange" : tone === "warn" ? "blue" : "ink"
}

function DepMark({ d, size }: { d: Dependency; size: "md" | "lg" }) {
  const hue = hueOf(d)
  return <GlyphTile icon={PackageIcon} hue={hue} size={size} className={hue === "ink" ? "opacity-50" : undefined} />
}

// DepRow is one OS package in its block: its name, whether Cortex needs it,
// the package and version apt has, what it is for, and its state. Install,
// reinstall and uninstall open with its record in the side sheet.
export function DepRow({ d, leftover, onOpen }: { d: Dependency; leftover: boolean; onOpen: () => void }) {
  const st = depState(d)
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="dep-row">
      <DepMark d={d} size="md" />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground">{d.name}</span>
          {!leftover && (d.required ? <Chip tone="brand">Required</Chip> : <Chip>Optional</Chip>)}
          <Chip mono>{d.state === "installed" ? `${d.package} ${d.version}` : packageFor(d)}</Chip>
        </div>
        {leftover && <p className="truncate text-xs text-foreground" data-testid="used-by">{usedBy(d)}</p>}
        <p className="truncate text-xs text-muted-foreground">{d.note || d.role}</p>
      </div>
      <StatusBadge tone={st.tone} className="shrink-0" compact>{st.label}</StatusBadge>
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of ${d.name}`} title="Package, binary, install, uninstall">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// DepSheet is one package's record: what it is for, what apt has, where its
// binary is; Install (or Repair) and Reinstall on top, Uninstall (a purge)
// in the danger zone. Each button closes the sheet and opens the apt
// confirmation, which shows the command.
export function DepSheet({ d, busy, onAction, onClose }: {
  d: Dependency
  busy: boolean
  onAction: (a: DepsAction) => void
  onClose: () => void
}) {
  const st = depState(d)
  const leftover = d.group === "leftover"
  const group = GROUPS.find((g) => g.key === d.group)?.label ?? d.group
  const go = (a: DepsAction) => () => {
    onClose()
    onAction(a)
  }
  const canReinstall = d.canReinstall && !leftover
  return (
    <DetailSheet title={d.name} subtitle={group} mark={<DepMark d={d} size="lg" />} badge={<StatusBadge tone={st.tone}>{st.label}</StatusBadge>}
      onClose={onClose} testId="dep-details">
      {(d.canInstall || canReinstall) && (
        <div className="flex flex-wrap gap-2" data-testid="dep-actions">
          {d.canInstall && (
            <Button variant="outline" size="sm" className="rounded-lg" disabled={busy} onClick={go("install")} aria-label={`Install ${d.name}`}>
              <Icon icon={PackageIcon} size={14} /> {d.state === "broken" ? "Repair" : "Install"}
            </Button>
          )}
          {canReinstall && (
            <Button variant="outline" size="sm" className="rounded-lg" disabled={busy} onClick={go("reinstall")} aria-label={`Reinstall ${d.name}`}>
              <Icon icon={RestartIcon} size={14} /> Reinstall
            </Button>
          )}
        </div>
      )}
      <DetailSection title="What it is for">
        <p className="well px-3.5 py-3 text-xs text-foreground">{d.role}</p>
        {d.note && <p className="well px-3.5 py-3 text-xs text-muted-foreground">{d.note}</p>}
      </DetailSection>
      <DetailSection title="Package">
        <DetailList>
          <DetailRow k="Package" v={d.package || packageFor(d)} />
          <DetailRow k="Version" v={d.version} />
          <DetailRow k="Candidates" v={d.packages.length > 1 ? d.packages.join(", ") : ""} />
          <DetailRow k="Needed" v={leftover ? "" : d.required ? "required" : "optional"} kind="text" />
        </DetailList>
      </DetailSection>
      <DetailSection title="On this machine">
        <DetailList>
          <DetailRow k="Binary" v={d.binary} />
          <DetailRow k="Found at" v={d.binaryPath || "not found"} />
          <DetailRow k="Used by" v={leftover ? usedBy(d) : ""} kind="text" />
        </DetailList>
      </DetailSection>
      <DangerZone testId="dep-danger"
        actions={d.canUninstall ? [{ label: "Uninstall (purge)", aria: `Uninstall ${d.name}`, onClick: go("uninstall"), disabled: busy }] : []}>
        Purges the package, its config files and what apt pulled in only for it. Installing again starts from fresh config.
      </DangerZone>
    </DetailSheet>
  )
}
