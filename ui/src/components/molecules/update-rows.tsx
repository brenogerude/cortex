import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { relativeTime } from "@/lib/format"
import { ChevronRightIcon, ClockIcon, Icon, PackageIcon, ShieldIcon, TerminalIcon, UpdateIcon } from "@/lib/icons"
import type { StaleService, UpdatePackage, UpdateRun } from "@/lib/types"
import { INTERRUPTS, RUN_BY, runSummary, serviceName } from "@/lib/updates"

// UpdateRow is one package with a newer version; its box picks it for the
// page's Update button.
export function UpdateRow({ p, checked, disabled, onCheck, onOpen }: { p: UpdatePackage; checked: boolean; disabled: boolean; onCheck: (v: boolean) => void; onOpen: () => void }) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="update-row">
      <input type="checkbox" className="size-4 shrink-0 accent-[var(--primary)]" checked={checked} disabled={disabled} aria-label={`Choose ${p.name}`} onChange={(e) => onCheck(e.target.checked)} />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate font-mono text-sm font-medium text-foreground">{p.name}</span>
          {p.security && <Chip icon={ShieldIcon} tone="ok">Security</Chip>}
          {p.interrupts && <Chip tone="warn" title={INTERRUPTS[p.interrupts].text}>{INTERRUPTS[p.interrupts].chip}</Chip>}
        </div>
        <p className="truncate font-mono text-xs text-muted-foreground">{p.from} to {p.to}</p>
      </div>
      <span className="hidden text-xs text-muted-foreground md:inline">{p.source}</span>
      <Button variant="ghost" size="icon" onClick={onOpen} aria-label={`Show details of ${p.name}`} title="Versions, where it comes from">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

export function UpdateSheet({ p, busy, onUpdate, onHold, onClose }: { p: UpdatePackage; busy: boolean; onUpdate: () => void; onHold: () => void; onClose: () => void }) {
  return (
    <DetailSheet title={<span className="font-mono">{p.name}</span>} subtitle={p.source} mark={<GlyphTile icon={PackageIcon} hue="blue" size="lg" />} onClose={onClose} testId="update-details">
      <DetailSection title="Versions">
        <DetailList>
          <DetailRow k="Installed" v={p.from} />
          <DetailRow k="New" v={p.to} />
          <DetailRow k="Comes from" v={p.source} kind="text" />
          <DetailRow k="Security fix" v={p.security ? "Yes" : "No"} kind="text" />
        </DetailList>
      </DetailSection>
      {p.interrupts && <p className="text-sm text-muted-foreground">{INTERRUPTS[p.interrupts].text}</p>}
      <DetailSection title="Actions">
        <div className="flex flex-wrap gap-2">
          <Button className="rounded-lg" disabled={busy} onClick={onUpdate}>
            <Icon icon={UpdateIcon} size={14} />
            Update
          </Button>
          <Button variant="outline" className="rounded-lg" disabled={busy} onClick={onHold}>Hold at this version</Button>
        </div>
        <p className="text-xs text-muted-foreground">A held package is left out of every update, the automatic ones included, until you let it go.</p>
      </DetailSection>
    </DetailSheet>
  )
}

// StaleRow is a service still running files an update replaced.
export function StaleRow({ s, disabled, onRestart }: { s: StaleService; disabled: boolean; onRestart: () => void }) {
  const alone = s.restart === "safe" || s.restart === "careful"
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="stale-row">
      <div className="min-w-0 flex-1">
        <span className="block truncate font-mono text-sm font-medium text-foreground">{serviceName(s.unit)}</span>
        <p className="text-xs text-muted-foreground">{s.why || "Its restart interrupts nobody."}</p>
      </div>
      {alone
        ? <Button size="sm" variant="outline" className="shrink-0 rounded-lg" disabled={disabled} aria-label={`Restart ${serviceName(s.unit)}`} onClick={onRestart}>Restart</Button>
        : <Chip className="shrink-0">{s.restart === "machine" ? "With the machine" : "On sign out"}</Chip>}
    </li>
  )
}

export function RunRow({ r, onOpen }: { r: UpdateRun; onOpen: () => void }) {
  const names = [...r.updated, ...r.added, ...r.removed]
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="run-row">
      <GlyphTile icon={r.by === "automatic" ? ClockIcon : r.by === "cortex" ? UpdateIcon : TerminalIcon} hue={r.by === "automatic" ? "purple" : r.by === "cortex" ? "blue" : "ink"} size="md" />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground">{runSummary(r)}</span>
          {!r.finished && <Chip tone="bad" title="The run has no end in apt's log">Did not finish</Chip>}
        </div>
        <p className="truncate text-xs text-muted-foreground">{RUN_BY[r.by]}, {relativeTime(r.when)} - <span className="font-mono">{names.join(", ")}</span></p>
      </div>
      <Button variant="ghost" size="icon" onClick={onOpen} aria-label={`Show the packages of ${new Date(r.when).toLocaleString()}`}>
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

export function RunSheet({ r, onClose }: { r: UpdateRun; onClose: () => void }) {
  const list = (title: string, names: string[]) => names.length > 0 && (
    <DetailSection title={`${title} (${names.length})`}>
      <ul className="max-h-96 overflow-y-auto well px-3.5 py-3 font-mono text-xs leading-relaxed">{names.map((n) => <li key={n} className="break-all">{n}</li>)}</ul>
    </DetailSection>
  )
  return (
    <DetailSheet title={new Date(r.when).toLocaleString()} subtitle={RUN_BY[r.by]} mark={<GlyphTile icon={ClockIcon} hue="purple" size="lg" />} onClose={onClose} testId="run-details">
      {list("Updated", r.updated)}
      {list("Installed", r.added)}
      {list("Removed", r.removed)}
    </DetailSheet>
  )
}
