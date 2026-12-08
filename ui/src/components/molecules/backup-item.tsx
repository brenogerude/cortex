import { useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { describeSchedule, pacingSummary, pacingWarnings } from "@/lib/backup"
import { BackupIcon, ChevronRightIcon, ClockIcon, EditIcon, Icon, LoadingIcon, PacingIcon, PlayIcon, RestoreIcon } from "@/lib/icons"
import { formatNextRun } from "@/lib/scheduler"
import type { BackupJob, BackupPacing, BackupRun } from "@/lib/types"

export function when(iso: string): string {
  return iso ? new Date(iso).toLocaleString() : ""
}

// runLook is how a run's outcome reads everywhere on the page.
export function runLook(state: string): { tone: Tone; hue: TileHue; label: string } {
  switch (state) {
    case "ok":
      return { tone: "ok", hue: "green", label: "OK" }
    case "failed":
      return { tone: "bad", hue: "orange", label: "Failed" }
    case "cancelled":
      return { tone: "warn", hue: "orange", label: "Cancelled" }
    case "running":
      return { tone: "warn", hue: "blue", label: "Running" }
  }
  return { tone: "idle", hue: "ink", label: state || "Never run" }
}

// BackupJobItem is one backup job: what it copies where, when, how gently,
// and how its last run ended. Run now, Restore, Edit and Remove open with its
// record in the side sheet.
export function BackupJobItem({
  j,
  defaults,
  running,
  anyRunning,
  busy,
  onRun,
  onRestore,
  onEdit,
  onRemove,
}: {
  j: BackupJob
  defaults: BackupPacing
  running: boolean
  anyRunning: boolean
  busy: boolean
  onRun: () => void
  onRestore: () => void
  onEdit: () => void
  onRemove: () => void
}) {
  const [open, setOpen] = useState(false)
  const warn = pacingWarnings(j.pacing, defaults)
  const last = j.lastRun
  const look = running ? runLook("running") : last ? { ...runLook(last.state), label: `Last run ${runLook(last.state).label.toLowerCase()}` } : runLook("")
  const mark = <GlyphTile icon={BackupIcon} hue={look.hue} size="lg" className={look.hue === "ink" ? "opacity-60" : undefined} />
  const then = (fn: () => void) => () => {
    setOpen(false)
    fn()
  }
  const scheduled = j.schedule.frequency !== "manual"
  return (
    <article className="flex flex-col gap-3 well p-4" data-testid="backup-job">
      <header className="flex items-start gap-3">
        {mark}
        <div className="min-w-0 flex-1">
          <p className="truncate text-[15px] leading-5 font-semibold text-foreground">{j.name}</p>
          <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground" title={j.sources.join(", ")}>
            {j.sources.join(", ")} {"->"} {j.target}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <StatusBadge tone={look.tone} pulse={running} className="mr-1" compact>{look.label}</StatusBadge>
          <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${j.name}`} title="Sources, schedule, pacing, actions">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>

      <div className="flex flex-wrap gap-1.5" data-testid="job-chips">
        <Chip>{j.mode}</Chip>
        <Chip icon={ClockIcon} tone={scheduled && j.enabled ? "ok" : "neutral"}>
          {describeSchedule(j.schedule)}
          {j.nextRun && ` - next ${formatNextRun(j.nextRun)}`}
        </Chip>
        {!j.enabled && scheduled && <Chip tone="warn">Schedule off</Chip>}
        <Chip icon={PacingIcon} tone={warn.length ? "warn" : "neutral"} title={warn.join("\n")} testId="job-pacing">
          {pacingSummary(j.pacing)}
          {warn.length > 0 && ` (${warn.length} protection${warn.length === 1 ? "" : "s"} off)`}
        </Chip>
      </div>

      {last?.error && <p className="rounded-lg bg-attention-soft p-2.5 text-xs text-danger">{when(last.finished || last.started)}: {last.error}</p>}

      {open && (
        <DetailSheet
          title={j.name}
          subtitle={`${j.mode} - ${describeSchedule(j.schedule)}`}
          mark={mark}
          badge={<StatusBadge tone={look.tone} pulse={running}>{look.label}</StatusBadge>}
          onClose={() => setOpen(false)}
          testId="job-details"
        >
          <div className="flex flex-wrap gap-2" data-testid="job-actions">
            <Button variant="outline" size="sm" className="rounded-lg" disabled={busy || anyRunning} onClick={then(onRun)} aria-label={`Run ${j.name} now`}>
              <Icon icon={running ? LoadingIcon : PlayIcon} size={14} className={running ? "animate-spin" : undefined} /> Run now
            </Button>
            <Button variant="outline" size="sm" className="rounded-lg" disabled={anyRunning} onClick={then(onRestore)} aria-label={`Restore from ${j.name}`}>
              <Icon icon={RestoreIcon} size={14} /> Restore
            </Button>
            <Button variant="outline" size="sm" className="rounded-lg" onClick={then(onEdit)} aria-label={`Edit job ${j.name}`}>
              <Icon icon={EditIcon} size={14} /> Edit
            </Button>
          </div>
          <DetailSection title="What">
            <DetailList>
              {j.sources.map((s, i) => <DetailRow key={s} k={i === 0 ? "Sources" : ""} v={s} />)}
              <DetailRow k="Target" v={j.target} />
              <DetailRow k="Mode" v={j.mode} kind="text" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Schedule">
            <DetailList>
              <DetailRow k="When" v={describeSchedule(j.schedule)} kind="text" />
              <DetailRow k="Next run" v={j.nextRun ? formatNextRun(j.nextRun) : ""} kind="text" />
              <DetailRow k="Schedule" v={scheduled ? (j.enabled ? "on" : "off") : ""} kind="text" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Pacing">
            <p className="well px-3.5 py-3 text-xs text-muted-foreground">{pacingSummary(j.pacing)}</p>
            {warn.length > 0 && (
              <ul className="flex flex-col gap-1 rounded-lg bg-warning/5 p-3 text-xs text-warning ring-1 ring-warning/25">
                {warn.map((w) => <li key={w}>{w}</li>)}
              </ul>
            )}
          </DetailSection>
          {last && (
            <DetailSection title="Last run">
              <DetailList>
                <DetailRow k="Outcome" v={runLook(last.state).label} kind="text" />
                <DetailRow k="Kind" v={`${last.kind}, ${last.trigger === "schedule" ? "scheduled" : "manual"}`} kind="text" />
                <DetailRow k="Started" v={when(last.started)} kind="text" />
                <DetailRow k="Finished" v={when(last.finished)} kind="text" />
                <DetailRow k="Error" v={last.error} kind="text" />
              </DetailList>
            </DetailSection>
          )}
          <DangerZone actions={[{ label: "Remove job", aria: `Remove job ${j.name}`, disabled: running, onClick: then(onRemove) }]} testId="job-danger">
            The job stops running. What it already copied stays in {j.target}.
          </DangerZone>
        </DetailSheet>
      )}
    </article>
  )
}

// RunRow is one entry of the history: kind, job, outcome and when. Its
// command and log open in the side sheet, with removal from the history.
export function RunRow({ r, busy, onRemove }: { r: BackupRun; busy: boolean; onRemove: () => void }) {
  const [open, setOpen] = useState(false)
  const look = runLook(r.state)
  const mark = <GlyphTile icon={r.kind === "restore" ? RestoreIcon : BackupIcon} hue={look.hue} size="md" />
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="run-row">
      {mark}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium text-foreground">
          {r.kind === "restore" ? "Restore" : "Backup"} of {r.jobName}
        </p>
        <p className="truncate text-xs text-muted-foreground">
          {r.trigger === "schedule" ? "scheduled" : "manual"}, {when(r.started)}
          {r.error && <span className="text-danger"> - {r.error}</span>}
        </p>
      </div>
      <StatusBadge tone={look.tone} pulse={r.state === "running"} className="shrink-0" compact>{look.label}</StatusBadge>
      <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${r.kind} of ${r.jobName} from ${when(r.started)}`} title="Command and log">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
      {open && (
        <DetailSheet
          title={`${r.kind === "restore" ? "Restore" : "Backup"} of ${r.jobName}`}
          subtitle={`${r.trigger === "schedule" ? "scheduled" : "manual"}, ${when(r.started)}`}
          mark={<GlyphTile icon={r.kind === "restore" ? RestoreIcon : BackupIcon} hue={look.hue} size="lg" />}
          badge={<StatusBadge tone={look.tone}>{look.label}</StatusBadge>}
          onClose={() => setOpen(false)}
          testId="run-details"
        >
          <DetailSection title="Run">
            <DetailList>
              <DetailRow k="Started" v={when(r.started)} kind="text" />
              <DetailRow k="Finished" v={when(r.finished)} kind="text" />
              <DetailRow k="Copied" v={r.done} kind="text" />
              <DetailRow k="Rate" v={r.rate} kind="text" />
              <DetailRow k="Error" v={r.error} kind="text" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Command">
            <pre className="overflow-auto well p-3 font-mono text-2xs whitespace-pre-wrap break-all text-foreground">{r.command || "(not started)"}</pre>
          </DetailSection>
          {r.log.length > 0 && (
            <DetailSection title="Log">
              <pre className="max-h-80 overflow-auto well p-3 font-mono text-2xs whitespace-pre-wrap text-foreground">{r.log.join("\n")}</pre>
            </DetailSection>
          )}
          {r.state !== "running" && (
            <DangerZone
              actions={[{
                label: "Remove from history",
                aria: `Remove ${r.kind} of ${r.jobName} from ${when(r.started)} from the history`,
                disabled: busy,
                onClick: () => {
                  setOpen(false)
                  onRemove()
                },
              }]}
              testId="run-danger"
            >
              Removes this entry and its log from the list. Backed-up files are not touched.
            </DangerZone>
          )}
        </DetailSheet>
      )}
    </li>
  )
}
