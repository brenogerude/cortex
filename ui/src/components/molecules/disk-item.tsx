import { useState, type ReactNode } from "react"

import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip, type FigureTone } from "@/components/atoms/figure"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { InlineEdit } from "@/components/atoms/inline-edit"
import { PowerIndicator } from "@/components/atoms/power-indicator"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone as DotTone } from "@/components/atoms/status-dot"
import { DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { SataCap } from "@/components/molecules/sata-cap"
import { Button } from "@/components/ui/button"
import { formatBytes, formatTemp, relativeTime } from "@/lib/format"
import { diskSummary, hintFor, KIND_LABEL } from "@/lib/kernel-events"
import { ActivityIcon, ChevronRightIcon, DeleteIcon, EditIcon, FolderIcon, HardDriveIcon, Icon, NetworkIcon, PowerIcon } from "@/lib/icons"
import { slotText } from "@/lib/bay"
import { linkSeverity } from "@/lib/link-health"
import { isAsleep, policyText, powerTone, stateText } from "@/lib/power"
import type { DiskEntry, DiskHealth } from "@/lib/types"
import { cn } from "@/lib/utils"

// outerLink names the connection the way a person checks it on the hardware:
// the port standard and its negotiated speed.
function outerLink(d: DiskEntry): string {
  const l = d.link
  const outer = l.standard || l.transport || (d.bus ? d.bus.toUpperCase() : "unknown bus")
  return l.speed && !outer.includes(l.speed) ? `${outer} - ${l.speed}` : outer
}

// innerLink is what sits behind a USB bridge (the disk's own SATA link).
function innerLink(d: DiskEntry): string {
  const l = d.link
  if (!l.interface || l.transport === "SATA") return ""
  return l.ifSpeed ? `${l.interface} - ${l.ifSpeed}` : l.interface
}

function mediaText(d: DiskEntry): string {
  if (d.link.transport === "eMMC" || d.link.transport === "SD") return d.link.transport
  if (d.rotational) return d.health.rotationRpm ? `HDD ${d.health.rotationRpm} rpm` : "HDD"
  return d.link.transport === "PCIe" ? "NVMe SSD" : "SSD"
}

function mediaHue(d: DiskEntry): TileHue {
  if (!d.present) return "ink"
  if (d.link.transport === "eMMC" || d.link.transport === "SD") return "orange"
  return d.rotational ? "blue" : "purple"
}

function healthTone(h: DiskHealth): "ok" | "warn" | "bad" {
  if (h.status === "FAILED") return "bad"
  if (h.status === "PASSED") return h.reallocated + h.pending + h.mediaErrors > 0 ? "warn" : "ok"
  return "warn"
}

function hours(h: number): string {
  const years = h / 8766
  const n = h.toLocaleString("en-US")
  return years >= 1 ? `${n} h (${years.toFixed(1)} y)` : `${n} h`
}

// age is the power-on time as one short figure: years once past a year, else
// days, else hours.
function age(h: number): string {
  if (h >= 8766) return `${(h / 8766).toFixed(1)} y`
  if (h >= 48) return `${Math.floor(h / 24)} d`
  return `${h} h`
}

// Thresholds follow common practice: any pending sector or media error is bad
// (data at risk now), any reallocated sector is a warning (the disk is using
// its spares), heat by drive class.
function tempTone(c: number, nvme: boolean): FigureTone {
  if (!c) return "muted"
  const [warn, bad] = nvme ? [65, 75] : [50, 60]
  return c >= bad ? "bad" : c >= warn ? "warn" : "ok"
}

function countTone(n: number, badAt: "any" | "warn"): FigureTone {
  return n === 0 ? "ok" : badAt === "any" ? "bad" : "warn"
}

function SmartFigures({ disk }: { disk: DiskEntry }) {
  const h = disk.health
  if (h.status === "UNKNOWN") {
    return <p className="text-xs text-warning">{h.error || "SMART not available"}</p>
  }
  const nvme = disk.link.transport === "PCIe"
  return (
    <FigureStrip>
      <Figure label="Temperature" value={h.tempC ? formatTemp(h.tempC) : "-"} tone={tempTone(h.tempC, nvme)} testId="disk-stat" />
      {nvme ? (
        <>
          <Figure label="Media errors" value={String(h.mediaErrors)} tone={countTone(h.mediaErrors, "any")} testId="disk-stat" />
          <Figure
            label="Wear"
            value={h.percentUsed != null ? `${h.percentUsed}%` : "-"}
            tone={h.percentUsed == null ? "muted" : h.percentUsed >= 90 ? "bad" : h.percentUsed >= 70 ? "warn" : "ok"}
            testId="disk-stat"
          />
        </>
      ) : (
        <>
          <Figure label="Reallocated" value={String(h.reallocated)} tone={countTone(h.reallocated, "warn")} testId="disk-stat" />
          <Figure label="Pending" value={String(h.pending)} tone={countTone(h.pending, "any")} testId="disk-stat" />
        </>
      )}
      <Figure
        label="Power-on"
        value={h.powerOnHours ? age(h.powerOnHours) : "-"}
        sub={h.powerOnHours ? `${h.powerOnHours.toLocaleString("en-US")} h` : undefined}
        tone={h.powerOnHours ? "ok" : "muted"}
        testId="disk-stat"
      />
    </FigureStrip>
  )
}

// PowerChip says how the disk is kept powered and whether that took effect.
// Only spinning disks get a policy applied; others show nothing.
function PowerChip({ disk }: { disk: DiskEntry }) {
  const p = disk.power
  if (!disk.present) {
    return p.policy !== "always-on" ? <Chip icon={PowerIcon} testId="disk-power">{policyText(p)}</Chip> : null
  }
  if (!p.supported) return null
  const state = stateText(p.state)
  const dot: DotTone = isAsleep(disk) ? "idle" : state === "unknown" ? "idle" : "ok"
  if (p.policy === "manual") {
    return (
      <Chip dot={dot} testId="disk-power" title="No power command is sent to this disk">
        {policyText(p)} - {state}
      </Chip>
    )
  }
  if (p.error) {
    return (
      <Chip tone="warn" dot="warn" testId="disk-power" title={`${p.applied}\n${p.error}`}>
        {policyText(p)} - not applied: {p.error}
      </Chip>
    )
  }
  return (
    <Chip dot={dot} testId="disk-power" title={p.applied || undefined}>
      {policyText(p)} - {p.applied ? state : "applying..."}
    </Chip>
  )
}

function DiskMark({ disk, size = "lg" }: { disk: DiskEntry; size?: "md" | "lg" }) {
  return <GlyphTile icon={HardDriveIcon} hue={mediaHue(disk)} size={size} className={cn(!disk.present && "opacity-50")} />
}

function DiskDetails({
  disk,
  status,
  actions,
  onClose,
}: {
  disk: DiskEntry
  status: { tone: "ok" | "warn" | "bad"; label: string }
  actions: ReactNode
  onClose: () => void
}) {
  const l = disk.link
  const h = disk.health
  const isNvme = l.transport === "PCIe"
  const known = h.status !== "UNKNOWN"
  return (
    <DetailSheet
      title={disk.alias}
      subtitle={[disk.model, disk.sizeBytes > 0 ? formatBytes(disk.sizeBytes) : "", disk.bayNo > 0 ? slotText(disk.bayNo) : ""].filter(Boolean).join(" - ")}
      mark={<DiskMark disk={disk} />}
      badge={<StatusBadge tone={status.tone}>{status.label}</StatusBadge>}
      onClose={onClose}
      testId="disk-details"
    >
      {actions}
      {disk.present && !disk.duplicate && known && (
        <DetailSection title="Health">
          <div className="well px-3.5 py-3">
            <SmartFigures disk={disk} />
          </div>
        </DetailSection>
      )}
      <DetailSection title="SMART">
        {h.error && <p className="text-xs text-warning">{h.error}</p>}
        <DetailList>
          <DetailRow k="Verdict" v={h.status} kind="text" />
          <DetailRow k="Temperature" v={h.tempC ? formatTemp(h.tempC) : ""} kind="num" />
          <DetailRow k="Power-on" v={h.powerOnHours ? hours(h.powerOnHours) : ""} kind="num" />
          {known && !isNvme && <DetailRow k="Reallocated" v={h.reallocated} kind="num" />}
          {known && !isNvme && <DetailRow k="Pending" v={h.pending} kind="num" />}
          {known && h.crcTracked && <DetailRow k="Link CRC errors" v={h.crcErrors} kind="num" />}
          {known && isNvme && <DetailRow k="Media errors" v={h.mediaErrors} kind="num" />}
          <DetailRow k="Wear used" v={h.percentUsed != null ? `${h.percentUsed}%` : ""} kind="num" />
          <DetailRow k="Spare" v={h.availableSpare != null ? `${h.availableSpare}%` : ""} kind="num" />
          <DetailRow k="Firmware" v={h.firmware} />
          <DetailRow k="Checked" v={h.checkedAt ? relativeTime(h.checkedAt) : ""} kind="num" />
        </DetailList>
      </DetailSection>
      <DetailSection title="Link">
        <DetailList>
          <DetailRow k="Transport" v={l.transport} kind="text" />
          <DetailRow k="Standard" v={l.standard} kind="text" />
          <DetailRow k="Negotiated" v={l.speed} kind="num" />
          <DetailRow k="Maximum" v={l.maxSpeed} kind="num" />
          <DetailRow k="Bridge" v={l.bridge} kind="text" />
          <DetailRow k="Bridge ID" v={l.bridgeId} />
          <DetailRow k="bcdUSB" v={l.usbVersion} kind="num" />
          <DetailRow k="Driver" v={l.driver} />
          <DetailRow k="Disk link" v={l.interface} kind="text" />
          <DetailRow k="Disk speed" v={l.ifSpeed} kind="num" />
          <DetailRow k="Disk max" v={l.ifMaxSpeed} kind="num" />
          <DetailRow k="Bus mode" v={l.mode} kind="text" />
        </DetailList>
      </DetailSection>
      <DetailSection title="Identity">
        <DetailList>
          <DetailRow k="Device" v={disk.device} />
          <DetailRow k="Model" v={disk.model} kind="text" />
          <DetailRow k="Serial" v={disk.serial} />
          <DetailRow k="WWN" v={disk.wwn} />
          <DetailRow k="Disk ID" v={disk.id} />
          <DetailRow k="Port" v={disk.byPath} />
          {disk.byId.map((n) => (
            <DetailRow key={n} k="by-id" v={n} />
          ))}
          <DetailRow k="Mounts" v={disk.mounts.length ? disk.mounts.join(", ") : "Not mounted"} />
          <DetailRow k="First seen" v={disk.firstSeen ? relativeTime(disk.firstSeen) : ""} kind="num" />
        </DetailList>
      </DetailSection>
      {disk.power.supported && (
        <DetailSection title="Power">
          <DetailList>
            <DetailRow k="Policy" v={policyText(disk.power)} kind="text" />
            <DetailRow k="Drive" v={stateText(disk.power.state)} kind="text" />
            <DetailRow k="Applied" v={disk.power.applied} />
            <DetailRow k="Error" v={disk.power.error} kind="text" className="text-warning" />
            <DetailRow k="At" v={disk.power.appliedAt ? relativeTime(disk.power.appliedAt) : ""} kind="num" />
          </DetailList>
        </DetailSection>
      )}
      {disk.present && disk.sataCap.supported && (
        <DetailSection title="SATA link cap">
          <SataCap disk={disk} />
        </DetailSection>
      )}
    </DetailSheet>
  )
}

// DiskItem is one physical disk from the registry, read top to bottom in the
// order you need it when something is wrong: the name you gave it, its bay and
// its verdict; then how it is attached and powered as chips; then the four
// SMART figures. The full record (link, identity, SMART) and the disk's
// actions (edit, blink, spin down) open in a side sheet.
export function DiskItem({
  disk,
  onEdit,
  onLocate,
  onRename,
  onPowerOff,
  onWake,
  onForget,
  onResetLink,
  kernel,
}: {
  disk: DiskEntry
  onRename?: (alias: string) => Promise<void>
  onEdit?: () => void
  onLocate?: () => void
  onPowerOff?: () => void
  onWake?: () => void
  onForget?: () => void
  onResetLink?: () => void
  kernel?: ReturnType<typeof diskSummary>
}) {
  const [open, setOpen] = useState(false)
  const h = disk.health
  const status = !disk.present
    ? { tone: "bad" as const, label: "Missing" }
    : disk.duplicate
      ? { tone: "warn" as const, label: "Ambiguous id" }
      : { tone: healthTone(h), label: h.status === "UNKNOWN" ? "SMART n/a" : `SMART ${h.status.toLowerCase()}` }
  const summary = [
    disk.model || "unknown model",
    disk.sizeBytes > 0 ? formatBytes(disk.sizeBytes) : "",
    disk.present ? disk.device.replace(/^\/dev\//, "") : `last seen ${disk.lastSeen ? relativeTime(disk.lastSeen) : "never"}`,
  ].filter(Boolean)
  const inner = disk.present ? innerLink(disk) : ""
  const asleep = isAsleep(disk)
  const powerAction = disk.present && disk.power.supported ? (asleep ? onWake : onPowerOff) : undefined
  // then runs a card action from the sheet; actions that open their own
  // dialog close the sheet first so two overlays never stack.
  const then = (fn: (() => void) | undefined, close: boolean) => () => {
    if (close) setOpen(false)
    fn?.()
  }
  const actions = (powerAction || onLocate || onEdit) && (
    <div className="flex flex-wrap gap-2" data-testid="disk-actions">
      {onEdit && (
        <Button variant="outline" size="sm" className="rounded-lg" onClick={then(onEdit, true)} aria-label={`Edit ${disk.alias}`}>
          <Icon icon={EditIcon} size={14} /> Edit
        </Button>
      )}
      {onLocate && (
        <Button variant="outline" size="sm" className="rounded-lg" onClick={then(onLocate, false)} aria-label={`Locate ${disk.alias}`} title="Blink the drive LED">
          <Icon icon={ActivityIcon} size={14} /> Blink LED
        </Button>
      )}
      {powerAction && (
        <Button
          variant="outline"
          size="sm"
          className={cn("rounded-lg", asleep && "text-success")}
          onClick={then(powerAction, !asleep)}
          aria-label={`${asleep ? "Wake" : "Spin down"} ${disk.alias}`}
        >
          <Icon icon={PowerIcon} size={14} /> {asleep ? "Wake" : "Spin down"}
        </Button>
      )}
    </div>
  )
  const sev = disk.linkErrors ? linkSeverity(disk.linkErrors) : null

  return (
    <article className={cn("flex flex-col gap-4 well p-4", !disk.present && "border-dashed")} data-testid="disk-item">
      <header className="flex items-start gap-3">
        <DiskMark disk={disk} />
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <PowerIndicator tone={powerTone(disk)} />
            <span className="min-w-0 text-[15px] leading-5 font-semibold text-foreground">
              {onRename ? <InlineEdit value={disk.alias} label={disk.alias} onSave={onRename} /> : <span className="block truncate">{disk.alias}</span>}
            </span>
            {disk.bayNo > 0 && (
              <span className="shrink-0 rounded-md bg-card px-1.5 py-0.5 text-2xs font-medium text-muted-foreground ring-1 ring-line" data-testid="disk-bay">
                {slotText(disk.bayNo)}
              </span>
            )}
          </div>
          <p className="mt-0.5 truncate text-xs text-muted-foreground">
            {summary.map((s, i) => (
              <span key={s}>
                {i > 0 && <span className="px-1.5 text-muted-foreground/50">/</span>}
                <span className={cn(i === summary.length - 1 && disk.present && "font-mono")}>{s}</span>
              </span>
            ))}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <StatusBadge tone={status.tone} className="mr-1.5">{status.label}</StatusBadge>
          {!disk.present && onEdit && (
            <Button variant="ghost" size="icon-sm" onClick={onEdit} aria-label={`Edit ${disk.alias}`} title="Name, bay, notes">
              <Icon icon={EditIcon} size={14} />
            </Button>
          )}
          {!disk.present && onForget && (
            <Button
              variant="ghost"
              size="icon-sm"
              onClick={onForget}
              aria-label={`Forget ${disk.alias}`}
              title="Remove this detached disk from the list"
              className="text-danger"
            >
              <Icon icon={DeleteIcon} size={14} />
            </Button>
          )}
          {disk.present && (
            <Button
              variant="ghost"
              size="icon-sm"
              onClick={() => setOpen(true)}
              aria-label={`Show details of ${disk.alias}`}
              title="Link, identity, SMART"
            >
              <Icon icon={ChevronRightIcon} size={14} />
            </Button>
          )}
        </div>
      </header>

      {disk.present && (
        <div className="flex flex-wrap gap-1.5" data-testid="disk-chips">
          <Chip icon={HardDriveIcon}>{mediaText(disk)}</Chip>
          <Chip icon={NetworkIcon}>{outerLink(disk)}</Chip>
          {inner && <Chip>{inner}</Chip>}
          <Chip icon={FolderIcon} mono={disk.mounts.length > 0}>
            {disk.mounts.length ? disk.mounts.join(", ") : "Not mounted"}
          </Chip>
          <PowerChip disk={disk} />
        </div>
      )}
      {!disk.present && <PowerChip disk={disk} />}

      {disk.present && !disk.duplicate && (
        <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line">
          <SmartFigures disk={disk} />
        </div>
      )}

      {disk.linkErrors && sev && (
        <div
          className={cn(
            "flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2.5 text-xs",
            sev === "bad" ? "border-danger/25 bg-danger/5 text-danger" : "border-warning/25 bg-warning/5 text-warning",
          )}
          data-testid="link-errors"
        >
          <span className="min-w-0 flex-1">
            SATA link errors: +{disk.linkErrors.since} since {relativeTime(disk.linkErrors.baseAt)} (lifetime {disk.linkErrors.count})
            {disk.linkErrors.lastRiseAt && <>, last rise {relativeTime(disk.linkErrors.lastRiseAt)}</>}. Writes to this disk can fail.
          </span>
          {onResetLink && (
            <button type="button" className="rounded-lg border border-current px-2 py-0.5 font-medium outline-none focus-visible:ring-3 focus-visible:ring-ring/50" onClick={onResetLink}>
              Link fixed, reset
            </button>
          )}
        </div>
      )}

      {kernel && (
        <div
          className={cn(
            "flex flex-col gap-0.5 rounded-lg border px-3 py-2.5 text-xs",
            kernel.severity === "bad" ? "border-danger/25 bg-danger/5 text-danger" : "border-warning/25 bg-warning/5 text-warning",
          )}
          data-testid="kernel-summary"
        >
          <span>
            Kernel: {kernel.count} {kernel.severity === "bad" ? (kernel.count === 1 ? "error" : "errors") : (kernel.count === 1 ? "warning" : "warnings")} in the last 24 h, latest {relativeTime(kernel.latest.lastAt)} ({KIND_LABEL[kernel.latest.kind] ?? kernel.latest.kind}).
          </span>
          <span className="break-all font-mono text-2xs">{kernel.latest.message}</span>
          {hintFor(kernel.latest.message) && <span className="text-foreground">{hintFor(kernel.latest.message)}</span>}
        </div>
      )}

      {(disk.tags.length > 0 || disk.notes) && (
        <footer className="flex flex-col gap-1.5">
          {disk.tags.length > 0 && (
            <div className="flex flex-wrap gap-1">
              {disk.tags.map((t) => (
                <Chip key={t} tone="brand">{t}</Chip>
              ))}
            </div>
          )}
          {disk.notes && <p className="text-xs whitespace-pre-line text-muted-foreground">{disk.notes}</p>}
        </footer>
      )}

      {open && <DiskDetails disk={disk} status={status} actions={actions} onClose={() => setOpen(false)} />}
    </article>
  )
}
