import { useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { MeterBar } from "@/components/atoms/meter-bar"
import { NativeSelect } from "@/components/atoms/native-select"
import { StatusBadge } from "@/components/atoms/status-badge"
import { StatusDot } from "@/components/atoms/status-dot"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { Icon, SchedulerIcon, ShieldIcon } from "@/lib/icons"
import { formatBytes, formatDuration, relativeTime } from "@/lib/format"
import type { ScrubSchedule, ScrubStatus } from "@/lib/types"

export type ScrubAction = "start" | "cancel" | "resume"

function statusText(s: ScrubStatus): string {
  if (s.running) return "Running"
  if (s.status === "aborted" || s.status === "interrupted") return "Cancelled"
  if (s.status === "finished") return "Finished"
  return "Never run"
}

const HOURS = Array.from({ length: 24 }, (_, h) => h)

// ScrubItem is one pool's scrub: status and progress, the last run as three
// figures, manual start/cancel/resume, and its automatic schedule as a button
// that opens the schedule in a side sheet. usedBytes (the pool's used space) gives
// the running scrub a progress bar; btrfs reads only allocated data.
export function ScrubItem({
  scrub,
  usedBytes,
  schedule,
  busy,
  onAction,
  onSchedule,
}: {
  scrub: ScrubStatus
  usedBytes: number
  schedule?: ScrubSchedule
  busy: boolean
  onAction: (a: ScrubAction) => void
  onSchedule: (s: ScrubSchedule) => Promise<void>
}) {
  const hasErrors = scrub.errorsFound > 0
  const pct = usedBytes > 0 ? Math.min(100, (scrub.bytesScrubbed / usedBytes) * 100) : 0
  const resumable = !scrub.running && (scrub.status === "aborted" || scrub.status === "interrupted")
  const [draft, setDraft] = useState<ScrubSchedule | null>(null)
  const sc = draft ?? schedule
  const dirty = draft !== null
  const [editing, setEditing] = useState(false)

  const tone = scrub.running ? "ok" : hasErrors ? "bad" : scrub.status === "finished" ? "ok" : "idle"
  const scheduleText = !schedule
    ? ""
    : schedule.enabled
      ? `${schedule.frequency === "weekly" ? "Weekly" : "Monthly"} at ${String(schedule.hour).padStart(2, "0")}:00`
      : "Automatic scrub off"

  return (
    <div className="flex flex-col gap-4 well p-4" data-testid="scrub-item">
      <header className="flex items-center gap-3">
        <GlyphTile icon={ShieldIcon} hue={hasErrors ? "orange" : "green"} size="md" />
        <p className="min-w-0 flex-1 truncate font-mono text-sm font-semibold text-foreground">{scrub.mount}</p>
        <StatusBadge tone={tone} pulse={scrub.running} className="shrink-0">
          {statusText(scrub)}
        </StatusBadge>
      </header>

      {scrub.running && (
        <div className="flex flex-col gap-1" data-testid="scrub-progress">
          <MeterBar pct={pct} />
          <p className="num text-2xs text-muted-foreground">
            {formatBytes(scrub.bytesScrubbed)} of ~{formatBytes(usedBytes)} ({pct.toFixed(0)}%) - {formatDuration(scrub.durationSec)}
          </p>
        </div>
      )}

      <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line">
        <FigureStrip className="sm:grid-cols-3 sm:divide-x [&>*]:px-3 [&>*:first-child]:pl-0">
          <Figure label="Last run" value={scrub.lastStart ? relativeTime(scrub.lastStart) : "Never"} />
          <Figure label="Duration" value={!scrub.running && scrub.lastStart ? formatDuration(scrub.durationSec) : "-"} />
          <Figure
            label="Errors"
            value={`${scrub.errorsFound} / ${scrub.errorsCorrected}`}
            sub="found / corrected"
            tone={hasErrors ? "bad" : "ok"}
          />
        </FigureStrip>
      </div>

      <footer className="flex flex-wrap items-center gap-2">
        {schedule && (
          <Button
            size="sm"
            variant="outline"
            onClick={() => setEditing(true)}
            aria-label={`Schedule scrub of ${scrub.mount}`}
            title={schedule.enabled && schedule.nextRun ? `Next run ${new Date(schedule.nextRun).toLocaleString()}` : "Set an automatic scrub"}
            className="rounded-lg"
            data-testid="scrub-schedule-chip"
          >
            <Icon icon={SchedulerIcon} size={14} />
            {scheduleText}
            {schedule.enabled && <StatusDot tone="ok" halo={false} className="size-[5px]" />}
          </Button>
        )}
        <div className="ml-auto flex gap-1.5">
          {scrub.running ? (
            <Button size="sm" variant="outline" disabled={busy} onClick={() => onAction("cancel")} className="rounded-lg">
              Cancel scrub
            </Button>
          ) : (
            <>
              {resumable && (
                <Button size="sm" variant="outline" disabled={busy} onClick={() => onAction("resume")} className="rounded-lg">
                  Resume
                </Button>
              )}
              <Button size="sm" disabled={busy} onClick={() => onAction("start")} className="rounded-lg">
                Start scrub
              </Button>
            </>
          )}
        </div>
      </footer>

      {editing && sc && (
        <DetailSheet
          title="Automatic scrub"
          subtitle={scrub.mount}
          mark={<GlyphTile icon={SchedulerIcon} hue="green" size="lg" />}
          onClose={() => {
            setEditing(false)
            setDraft(null)
          }}
          testId="scrub-schedule"
        >
          <DetailSection title="Schedule">
            <div className="flex flex-col gap-3 well px-3.5 py-3">
              <div className="flex items-center justify-between gap-2">
                <label htmlFor={`sched-${scrub.mount}`} className="text-sm font-medium text-foreground">
                  Run automatically
                </label>
                <ToggleSwitch id={`sched-${scrub.mount}`} checked={sc.enabled} onChange={(v) => setDraft({ ...sc, enabled: v })} />
              </div>
              <div className="grid grid-cols-2 gap-2">
                <NativeSelect
                  aria-label="Scrub frequency"
                  value={sc.frequency}
                  disabled={!sc.enabled}
                  onChange={(e) => setDraft({ ...sc, frequency: e.target.value })}
                >
                  <option value="weekly">Weekly</option>
                  <option value="monthly">Monthly</option>
                </NativeSelect>
                <NativeSelect
                  aria-label="Scrub start hour"
                  value={sc.hour}
                  disabled={!sc.enabled}
                  onChange={(e) => setDraft({ ...sc, hour: Number(e.target.value) })}
                >
                  {HOURS.map((h) => (
                    <option key={h} value={h}>
                      at {String(h).padStart(2, "0")}:00
                    </option>
                  ))}
                </NativeSelect>
              </div>
              <p className="text-xs text-muted-foreground">
                {sc.enabled && !dirty && sc.nextRun ? `Next run ${new Date(sc.nextRun).toLocaleString()}` : sc.enabled ? "A scrub reads every block of the pool and repairs what it can from the other copies." : "Off: scrubs run only when started by hand."}
              </p>
            </div>
          </DetailSection>
          <div className="flex justify-end">
            <Button
              size="sm"
              className="rounded-lg"
              disabled={!dirty}
              onClick={async () => {
                try {
                  await onSchedule(sc)
                  setDraft(null)
                  setEditing(false)
                } catch {
                  // the caller reported it; keep the draft for a retry
                }
              }}
            >
              Save schedule
            </Button>
          </div>
        </DetailSheet>
      )}
    </div>
  )
}
