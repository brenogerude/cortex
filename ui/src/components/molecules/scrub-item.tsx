import { useState } from "react"

import { MeterBar } from "@/components/atoms/meter-bar"
import { MetricRow } from "@/components/atoms/metric-row"
import { NativeSelect } from "@/components/atoms/native-select"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { Button } from "@/components/ui/button"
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

// ScrubItem is one pool's scrub: status and progress, manual start/cancel/
// resume, and its automatic schedule. usedBytes (the pool's used space) gives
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

  return (
    <div className="flex flex-col gap-3 well p-4" data-testid="scrub-item">
      <div className="flex items-center justify-between gap-2">
        <p className="truncate text-sm font-medium text-foreground">{scrub.mount}</p>
        <StatusBadge tone={scrub.running ? "ok" : hasErrors ? "bad" : "idle"} pulse={scrub.running} className="shrink-0">
          {statusText(scrub)}
        </StatusBadge>
      </div>

      {scrub.running && (
        <div className="flex flex-col gap-1" data-testid="scrub-progress">
          <MeterBar pct={pct} />
          <p className="num text-2xs text-muted-foreground">
            {formatBytes(scrub.bytesScrubbed)} of ~{formatBytes(usedBytes)} ({pct.toFixed(0)}%) - {formatDuration(scrub.durationSec)}
          </p>
        </div>
      )}

      <div className="flex flex-col gap-1.5">
        <MetricRow label="Last run" value={scrub.lastStart ? relativeTime(scrub.lastStart) : "Never"} />
        {!scrub.running && scrub.lastStart && <MetricRow label="Duration" value={formatDuration(scrub.durationSec)} />}
        <MetricRow
          label="Errors found / corrected"
          value={`${scrub.errorsFound} / ${scrub.errorsCorrected}`}
          tone={hasErrors ? "bad" : "ok"}
        />
      </div>

      <div className="flex flex-wrap justify-end gap-1.5">
        {scrub.running ? (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => onAction("cancel")} className="rounded-lg">
            Cancel scrub
          </Button>
        ) : (
          <>
            <Button size="sm" disabled={busy} onClick={() => onAction("start")} className="rounded-lg">
              Start scrub
            </Button>
            {resumable && (
              <Button size="sm" variant="outline" disabled={busy} onClick={() => onAction("resume")} className="rounded-lg">
                Resume
              </Button>
            )}
          </>
        )}
      </div>

      {sc && (
        <div className="flex flex-col gap-2 border-t border-line pt-3" data-testid="scrub-schedule">
          <div className="flex items-center justify-between gap-2">
            <label htmlFor={`sched-${scrub.mount}`} className="text-sm font-medium text-foreground">
              Automatic scrub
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
          <div className="flex items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground">
              {sc.enabled && !dirty && sc.nextRun ? `Next run ${new Date(sc.nextRun).toLocaleString()}` : sc.enabled ? "" : "Off: scrubs run only when started by hand."}
            </p>
            {dirty && (
              <Button
                size="sm"
                variant="outline"
                className="rounded-lg"
                onClick={async () => {
                  try {
                    await onSchedule(sc)
                    setDraft(null)
                  } catch {
                    // the caller reported it; keep the draft for a retry
                  }
                }}
              >
                Save schedule
              </Button>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
