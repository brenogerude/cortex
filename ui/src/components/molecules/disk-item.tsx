import { useState } from "react"

import { InlineEdit } from "@/components/atoms/inline-edit"
import { PowerIndicator } from "@/components/atoms/power-indicator"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { formatBytes, formatTemp, relativeTime } from "@/lib/format"
import { isAsleep, policyText, powerTone, stateText } from "@/lib/power"
import { diskSummary, hintFor, KIND_LABEL } from "@/lib/kernel-events"
import { Icon, ActivityIcon, ChevronDownIcon, DeleteIcon, EditIcon, PowerIcon } from "@/lib/icons"
import type { DiskEntry, DiskHealth } from "@/lib/types"
import { SataCap } from "@/components/molecules/sata-cap"
import { linkSeverity } from "@/lib/link-health"
import { cn } from "@/lib/utils"

// linkText names the connection the way a person checks it on the hardware:
// the outer link first, then what sits behind a USB bridge.
function linkText(d: DiskEntry): string {
  const l = d.link
  const outer = l.standard || l.transport || (d.bus ? d.bus.toUpperCase() : "unknown bus")
  const speed = l.speed && !outer.includes(l.speed) ? ` (${l.speed})` : ""
  const inner = l.interface && l.transport !== "SATA" ? ` -> ${l.interface}${l.ifSpeed ? ` ${l.ifSpeed}` : ""}` : ""
  return `${outer}${speed}${inner}`
}

function mediaText(d: DiskEntry): string {
  if (d.link.transport === "eMMC" || d.link.transport === "SD") return d.link.transport
  if (d.rotational) return d.health.rotationRpm ? `HDD ${d.health.rotationRpm} rpm` : "HDD"
  return d.link.transport === "PCIe" ? "NVMe SSD" : "SSD"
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

type Tone = "ok" | "warn" | "bad" | "muted"

const toneText: Record<Tone, string> = {
  ok: "text-foreground",
  warn: "text-warning",
  bad: "text-danger",
  muted: "text-muted-foreground",
}

// Stat is one always-visible SMART figure. Thresholds follow common practice:
// any pending sector or media error is bad (data at risk now), any reallocated
// sector is a warning (the disk is consuming spares), heat by drive class.
function Stat({ label, value, tone }: { label: string; value: string; tone: Tone }) {
  return (
    <div className="min-w-0 rounded-lg bg-card px-3 py-2.5 ring-1 ring-line" data-testid="disk-stat">
      <p className="micro">{label}</p>
      <p className={cn("truncate num text-sm font-medium", toneText[tone])}>{value}</p>
    </div>
  )
}

function tempTone(c: number, nvme: boolean): Tone {
  if (!c) return "muted"
  const [warn, bad] = nvme ? [65, 75] : [50, 60]
  return c >= bad ? "bad" : c >= warn ? "warn" : "ok"
}

function SmartStats({ disk }: { disk: DiskEntry }) {
  const h = disk.health
  if (h.status === "UNKNOWN") {
    return <p className="text-xs text-warning">{h.error || "SMART not available"}</p>
  }
  const nvme = disk.link.transport === "PCIe"
  const count = (n: number, badAt: "any" | "warn"): Tone => (n === 0 ? "ok" : badAt === "any" ? "bad" : "warn")
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <Stat label="Temp" value={h.tempC ? formatTemp(h.tempC) : "-"} tone={tempTone(h.tempC, nvme)} />
      {nvme ? (
        <>
          <Stat label="Media err" value={String(h.mediaErrors)} tone={count(h.mediaErrors, "any")} />
          <Stat
            label="Wear"
            value={h.percentUsed != null ? `${h.percentUsed}%` : "-"}
            tone={h.percentUsed == null ? "muted" : h.percentUsed >= 90 ? "bad" : h.percentUsed >= 70 ? "warn" : "ok"}
          />
        </>
      ) : (
        <>
          <Stat label="Realloc" value={String(h.reallocated)} tone={count(h.reallocated, "warn")} />
          <Stat label="Pending" value={String(h.pending)} tone={count(h.pending, "any")} />
        </>
      )}
      <Stat label="Power-on" value={h.powerOnHours ? hours(h.powerOnHours) : "-"} tone={h.powerOnHours ? "ok" : "muted"} />
    </div>
  )
}

// Row is one label/value pair of the detail panel; empty values are skipped so
// the panel only lists what the hardware actually reported. kind picks the
// face: mono for machine strings (ids, paths), num for figures, text for words.
type RowKind = "mono" | "num" | "text"

const rowFace: Record<RowKind, string> = { mono: "font-mono", num: "num", text: "" }

function Row({ k, v, kind = "mono" }: { k: string; v: string | number | undefined | null; kind?: RowKind }) {
  if (v === undefined || v === null || v === "") return null
  return (
    <>
      <dt className="text-muted-foreground">{k}</dt>
      <dd className={cn("min-w-0 break-all font-medium text-foreground", rowFace[kind])}>{v}</dd>
    </>
  )
}

function Details({ disk }: { disk: DiskEntry }) {
  const l = disk.link
  const h = disk.health
  const isNvme = l.transport === "PCIe"
  const known = h.status !== "UNKNOWN"
  const wwn = disk.wwn.length > 28 ? `${disk.wwn.slice(0, 28)}...` : disk.wwn
  return (
    <div className="grid gap-4 border-t border-line pt-3 text-xs sm:grid-cols-3">
      <section>
        <p className="micro mb-1.5">Link</p>
        <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
          <Row k="Transport" v={l.transport} kind="text" />
          <Row k="Standard" v={l.standard} kind="text" />
          <Row k="Negotiated" v={l.speed} kind="num" />
          <Row k="Maximum" v={l.maxSpeed} kind="num" />
          <Row k="Bridge" v={l.bridge} kind="text" />
          <Row k="Bridge ID" v={l.bridgeId} />
          <Row k="bcdUSB" v={l.usbVersion} kind="num" />
          <Row k="Driver" v={l.driver} />
          <Row k="Disk link" v={l.interface} kind="text" />
          <Row k="Disk speed" v={l.ifSpeed} kind="num" />
          <Row k="Disk max" v={l.ifMaxSpeed} kind="num" />
          <Row k="Bus mode" v={l.mode} kind="text" />
        </dl>
      </section>
      <section>
        <p className="micro mb-1.5">Identity</p>
        <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
          <Row k="Device" v={disk.device} />
          <Row k="Serial" v={disk.serial} />
          <Row k="WWN" v={wwn} />
          <Row k="Disk ID" v={disk.id} />
          <Row k="Firmware" v={h.firmware} />
          <Row k="Port" v={disk.byPath} />
          {disk.byId.map((n) => (
            <Row key={n} k="by-id" v={n} />
          ))}
          <Row k="Mounts" v={disk.mounts.length ? disk.mounts.join(", ") : "Not mounted"} />
        </dl>
      </section>
      <section>
        <p className="micro mb-1.5">SMART</p>
        {h.error && <p className="mb-1.5 text-warning">{h.error}</p>}
        <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
          <Row k="Verdict" v={h.status} kind="text" />
          <Row k="Temperature" v={h.tempC ? formatTemp(h.tempC) : ""} kind="num" />
          <Row k="Power-on" v={h.powerOnHours ? hours(h.powerOnHours) : ""} kind="num" />
          {known && !isNvme && <Row k="Reallocated" v={h.reallocated} kind="num" />}
          {known && !isNvme && <Row k="Pending" v={h.pending} kind="num" />}
          {known && h.crcTracked && <Row k="Link CRC errors" v={h.crcErrors} kind="num" />}
          {known && isNvme && <Row k="Media errors" v={h.mediaErrors} kind="num" />}
          <Row k="Wear used" v={h.percentUsed != null ? `${h.percentUsed}%` : ""} kind="num" />
          <Row k="Spare" v={h.availableSpare != null ? `${h.availableSpare}%` : ""} kind="num" />
          <Row k="Checked" v={h.checkedAt ? relativeTime(h.checkedAt) : ""} kind="num" />
        </dl>
        {disk.power.supported && (
          <>
            <p className="micro mb-1.5 mt-3">Power</p>
            <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
              <Row k="Policy" v={policyText(disk.power)} kind="text" />
              <Row k="Drive" v={stateText(disk.power.state)} kind="text" />
              <Row k="Applied" v={disk.power.applied} kind="text" />
              <Row k="At" v={disk.power.appliedAt ? relativeTime(disk.power.appliedAt) : ""} kind="num" />
            </dl>
          </>
        )}
      </section>
    </div>
  )
}

// PowerLine says how the disk is kept powered and whether that took effect.
// Only spinning disks get a policy applied; others show nothing.
function PowerLine({ disk }: { disk: DiskEntry }) {
  const p = disk.power
  if (!disk.present) {
    return p.policy !== "always-on" ? <p data-testid="disk-power">{policyText(p)}</p> : null
  }
  if (!p.supported) return null
  if (p.policy === "manual") {
    return (
      <p className="truncate" data-testid="disk-power">
        <span className="text-foreground">{policyText(p)}</span>
        {" - "}
        {stateText(p.state)} - no power command sent
      </p>
    )
  }
  return (
    <p className="truncate" data-testid="disk-power">
      <span className="text-foreground">{policyText(p)}</span>
      {" - "}
      {stateText(p.state)}
      {p.error ? (
        <span className="text-warning" title={p.applied}>{` - not applied: ${p.error}`}</span>
      ) : p.applied ? null : (
        " - applying..."
      )}
    </p>
  )
}

// DiskItem is one physical disk from the registry, read top to bottom in the
// order you need it when something is wrong: the name you gave it and its bay,
// how it is attached and its verdict; then the four SMART figures; last the
// identifiers you match against the sticker. Details expand in place.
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
  const ids = [
    disk.present ? disk.device : "",
    disk.model || "unknown model",
    disk.serial ? `S/N ${disk.serial}` : "",
    disk.sizeBytes > 0 ? formatBytes(disk.sizeBytes) : "",
  ].filter(Boolean)

  return (
    <article className="flex flex-col gap-3 well p-4" data-testid="disk-item">
      <header className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex min-w-0 items-center gap-2">
            <PowerIndicator tone={powerTone(disk)} />
            <span className="min-w-0 text-sm font-medium text-foreground">
              {onRename ? <InlineEdit value={disk.alias} label={disk.alias} onSave={onRename} /> : <span className="block truncate">{disk.alias}</span>}
            </span>
            {disk.bayLabel && (
              <span className="shrink-0 rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground" data-testid="disk-bay">
                {disk.bayLabel}
              </span>
            )}
          </div>
          <p className="mt-0.5 truncate text-xs text-muted-foreground">
            {disk.present ? `${linkText(disk)} - ${mediaText(disk)}` : `last seen ${disk.lastSeen ? relativeTime(disk.lastSeen) : "never"}`}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <StatusBadge tone={status.tone}>{status.label}</StatusBadge>
          {disk.present && disk.power.supported && (isAsleep(disk) ? onWake : onPowerOff) && (
            <Button
              variant="ghost"
              size="icon-sm"
              onClick={isAsleep(disk) ? onWake : onPowerOff}
              aria-label={`${isAsleep(disk) ? "Wake" : "Spin down"} ${disk.alias}`}
              title={isAsleep(disk) ? "Spin the disk up" : "Spin the disk down"}
              className={isAsleep(disk) ? "text-success" : undefined}
            >
              <Icon icon={PowerIcon} size={14} />
            </Button>
          )}
          {onLocate && (
            <Button variant="ghost" size="icon-sm" onClick={onLocate} aria-label={`Locate ${disk.alias}`} title="Blink the drive LED">
              <Icon icon={ActivityIcon} size={14} />
            </Button>
          )}
          {onEdit && (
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
              onClick={() => setOpen((v) => !v)}
              aria-expanded={open}
              aria-label={`${open ? "Hide" : "Show"} details of ${disk.alias}`}
            >
              <Icon icon={ChevronDownIcon} size={14} className={cn("transition-transform", open && "rotate-180")} />
            </Button>
          )}
        </div>
      </header>

      {disk.present && !disk.duplicate && <SmartStats disk={disk} />}
      {disk.linkErrors && linkSeverity(disk.linkErrors) && (
        <div className={`flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2.5 text-xs ${linkSeverity(disk.linkErrors) === "bad" ? "border-danger/25 bg-danger/5 text-danger" : "border-warning/25 bg-warning/5 text-warning"}`}
          data-testid="link-errors">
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
        <div className={`flex flex-col gap-0.5 rounded-lg border px-3 py-2.5 text-xs ${kernel.severity === "bad" ? "border-danger/25 bg-danger/5 text-danger" : "border-warning/25 bg-warning/5 text-warning"}`}
          data-testid="kernel-summary">
          <span>
            Kernel: {kernel.count} {kernel.severity === "bad" ? (kernel.count === 1 ? "error" : "errors") : (kernel.count === 1 ? "warning" : "warnings")} in the last 24 h, latest {relativeTime(kernel.latest.lastAt)} ({KIND_LABEL[kernel.latest.kind] ?? kernel.latest.kind}).
          </span>
          <span className="break-all font-mono text-2xs">{kernel.latest.message}</span>
          {hintFor(kernel.latest.message) && <span className="text-foreground">{hintFor(kernel.latest.message)}</span>}
        </div>
      )}

      <footer className="flex flex-col gap-1 border-t border-line pt-2.5 text-xs text-muted-foreground">
        <p className="truncate font-mono text-2xs">{ids.join("  /  ")}</p>
        {disk.present && (
          <p className="truncate">{disk.mounts.length ? `mounted at ${disk.mounts.join(", ")}` : "not mounted"}</p>
        )}
        <PowerLine disk={disk} />
        {disk.tags.length > 0 && (
          <div className="flex flex-wrap gap-1">
            {disk.tags.map((t) => (
              <span key={t} className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">
                {t}
              </span>
            ))}
          </div>
        )}
        {disk.notes && <p className="whitespace-pre-line">{disk.notes}</p>}
      </footer>

      {open && disk.present && <Details disk={disk} />}
      {open && disk.present && disk.sataCap && <SataCap disk={disk} />}
    </article>
  )
}
