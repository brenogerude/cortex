import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { BackupJobItem, RunRow, runLook, when } from "@/components/molecules/backup-item"
import { Pager } from "@/components/molecules/pager"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { BackupJobDialog } from "@/components/organisms/backup-job-dialog"
import { LiveLog } from "@/components/organisms/live-log"
import { RestoreDialog } from "@/components/organisms/restore-dialog"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { useModuleChange } from "@/hooks/modules-context"
import { BackupError, cancelBackupRun, clearBackupHistory, deleteBackupJob, deleteBackupRun, getBackups, pauseBackupRun, resumeBackupRun, runBackupJob } from "@/lib/api"
import { paginate } from "@/lib/health"
import { useBackupStream } from "@/hooks/use-backup-stream"
import {
  Icon,
  AlertIcon,
  BackupIcon,
  LoadingIcon,
  PauseIcon,
  PlayIcon,
  PlusIcon,
  RefreshIcon,
  RestoreIcon,
  StopIcon,
} from "@/lib/icons"
import { formatNextRun } from "@/lib/scheduler"
import { toast } from "@/lib/toast"
import type { BackupData, BackupJob, BackupLogLine, BackupRun, ExternalCopy } from "@/lib/types"

const STATUS_LABEL: Record<string, { label: string; tone: string }> = {
  running: { label: "Running", tone: "bg-brand" },
  resting: { label: "Resting", tone: "bg-warning" },
  paused: { label: "Paused", tone: "bg-warning" },
  idle: { label: "Idle", tone: "bg-muted-foreground" },
}

// LiveRun is the run in progress: state, progress, the controls (pause,
// resume, cancel) and the live log. Pause stops the whole rsync process
// group where it is; Resume continues it, and also ends a rest early.
function LiveRun({
  run,
  status,
  lines,
  live,
  busy,
  onPause,
  onResume,
  onCancel,
  onClear,
}: {
  run: BackupRun | null
  status: string
  lines: BackupLogLine[]
  live: boolean
  busy: boolean
  onPause: () => void
  onResume: () => void
  onCancel: () => void
  onClear: () => void
}) {
  const st = STATUS_LABEL[status] ?? STATUS_LABEL.idle
  const pct = run && run.percent >= 0 ? run.percent : null
  return (
    <Panel className="flex flex-col gap-3" data-testid="run-progress">
      <div className="flex flex-wrap items-center gap-2">
        <GlyphTile icon={run?.kind === "restore" ? RestoreIcon : BackupIcon} hue="blue" size="md" />
        <h2 className="text-sm font-medium text-foreground">
          {run ? `${run.kind === "restore" ? "Restoring from" : "Backing up"} ${run.jobName}` : "Last copy"}
        </h2>
        <span className="flex items-center gap-1.5 rounded-md bg-muted px-2 py-0.5 text-2xs font-medium text-foreground" data-testid="run-state">
          <span className={`size-1.5 rounded-full ${st.tone} ${status === "running" ? "animate-pulse" : ""}`} />
          {st.label}
        </span>
        {run && (
          <span className="text-xs text-muted-foreground">{run.trigger === "schedule" ? "scheduled" : "manual"}, since {when(run.started)}</span>
        )}
        {run && (
          <div className="ml-auto flex gap-2">
            {status === "paused" || status === "resting" ? (
              <Button size="sm" variant="secondary" className="rounded-lg" disabled={busy} onClick={onResume}>
                <Icon icon={PlayIcon} size={13} /> {status === "resting" ? "End rest" : "Resume"}
              </Button>
            ) : (
              <Button size="sm" variant="secondary" className="rounded-lg" disabled={busy} onClick={onPause}>
                <Icon icon={PauseIcon} size={13} /> Pause
              </Button>
            )}
            <Button size="sm" variant="destructive" className="rounded-lg" disabled={busy} onClick={onCancel}>
              <Icon icon={StopIcon} size={13} /> Cancel
            </Button>
          </div>
        )}
      </div>
      {run && (
        <>
          <div className="h-2 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuenow={pct ?? undefined} aria-valuemin={0} aria-valuemax={100}>
            <div className={`h-full rounded-full transition-[width] duration-500 ${status === "running" ? "bg-brand" : "bg-warning"} ${pct === null ? "w-1/4 animate-pulse" : ""}`}
              style={pct === null ? undefined : { width: `${pct}%` }} />
          </div>
          <p className="text-xs text-muted-foreground" data-testid="run-status">
            {status === "paused"
              ? `Paused at ${pct ?? 0}% by you. rsync is stopped where it was; Resume continues it.`
              : status === "resting"
                ? `Resting until ${new Date(run.restUntil).toLocaleTimeString()} so the backup disk can drain its cache.`
                : pct === null
                  ? "Counting files..."
                  : `${pct}% - ${run.done} copied at ${run.rate}`}
          </p>
        </>
      )}
      <LiveLog lines={lines} live={live} onClear={onClear} />
    </Panel>
  )
}

// ExternalCopies warns about rsync copies Cortex did not start that touch the
// pools: a second copy on top of one is what saturates the USB bus.
function ExternalCopies({ copies }: { copies: ExternalCopy[] }) {
  return (
    <Panel className="flex flex-col gap-2 border border-warning/25 bg-warning/5" data-testid="external-copies">
      <h2 className="flex items-center gap-2 text-sm font-medium text-foreground">
        <Icon icon={AlertIcon} size={16} className="text-warning" />
        rsync running outside Cortex
      </h2>
      <p className="text-xs text-muted-foreground">
        These copies touch the pools but were not started here, so Cortex cannot pause or tail them. Wait for them to
        finish before starting a backup, or stop them where they were started.
      </p>
      <ul className="flex flex-col gap-1">
        {copies.map((c) => (
          <li key={c.pid} className="well px-3 py-1.5 font-mono text-2xs break-all text-foreground">
            <span className="text-muted-foreground">pid {c.pid}{c.since ? `, since ${when(c.since)}` : ""}: </span>
            {c.command}
          </li>
        ))}
      </ul>
    </Panel>
  )
}

// PAGE_SIZE is how many history entries one page shows.
const PAGE_SIZE = 10

// Summary is the one-line read of the page: what the copier is doing, how
// the last copy ended, and what runs next.
function Summary({ data, status, lastRun }: { data: BackupData; status: string; lastRun?: BackupRun }) {
  const st = STATUS_LABEL[status] ?? STATUS_LABEL.idle
  const look = lastRun ? runLook(lastRun.state) : null
  const scheduled = data.jobs.filter((j) => j.enabled && j.schedule.frequency !== "manual").length
  const next = data.jobs.filter((j) => j.nextRun).sort((a, b) => new Date(a.nextRun).getTime() - new Date(b.nextRun).getTime())[0]
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="backup-status">
      <FigureStrip>
        <Figure label="Copier" value={st.label} sub="one copy at a time" tone={status === "idle" ? "ok" : "warn"} />
        <Figure
          label="Last copy"
          value={look ? look.label : "-"}
          sub={lastRun ? `${lastRun.kind} of ${lastRun.jobName}, ${when(lastRun.finished || lastRun.started)}` : "nothing has run yet"}
          tone={look?.tone === "ok" ? "ok" : look?.tone === "bad" ? "bad" : look?.tone === "warn" ? "warn" : undefined}
        />
        <Figure label="Jobs" value={String(data.jobs.length)} sub={`${scheduled} on a schedule`} />
        <Figure label="Next run" value={next ? formatNextRun(next.nextRun) : "-"} sub={next?.name ?? "nothing scheduled"} />
      </FigureStrip>
    </div>
  )
}

// BackupPage lists the backup jobs with their schedule, pacing and last run,
// the run in progress, and the history; jobs can be added, edited, run,
// restored from and removed from each job's side sheet. One copy runs at a
// time.
export function BackupPage() {
  const [data, setData] = useState<BackupData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [editing, setEditing] = useState<BackupJob | "new" | null>(null)
  const [restoring, setRestoring] = useState<BackupJob | null>(null)
  const [deleting, setDeleting] = useState<BackupJob | null>(null)
  const [busy, setBusy] = useState(false)
  const [confirmCancel, setConfirmCancel] = useState(false)
  const [confirmClear, setConfirmClear] = useState(false)
  const [runPage, setRunPage] = useState(0)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getBackups())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])
  // The live stream carries the run in progress; the page data (jobs,
  // history, outside copies) refreshes every 10 s while a copy runs, every
  // 30 s otherwise, and at once when a run ends.
  const stream = useBackupStream(() => void load())
  const running = stream.run ?? data?.running ?? null
  const status = stream.run ? (stream.run.paused ? "paused" : stream.run.resting ? "resting" : "running") : (data?.status ?? "idle")
  // Jobs or history changed (here, in another tab, or by the scheduler).
  useModuleChange("backups", () => {
    getBackups().then(setData).catch(() => {})
  })
  useEffect(() => {
    const t = setInterval(() => {
      getBackups().then(setData).catch(() => {})
    }, running ? 10000 : 30000)
    return () => clearInterval(t)
  }, [running])
  const lastRun = data?.runs.find((r) => r.state !== "running")
  const history = paginate(data?.runs ?? [], runPage, PAGE_SIZE)
  // A run that ends while its cancel question is open takes the question
  // with it, so it never pops up again over the next run.
  useEffect(() => {
    if (!running) setConfirmCancel(false)
  }, [running])

  async function act(label: string, f: () => Promise<BackupData>, ok?: string) {
    setBusy(true)
    try {
      setData(await f())
      if (ok) toast.success(ok)
      return true
    } catch (e) {
      if (e instanceof BackupError && e.data) setData(e.data)
      toast.error(label, e instanceof Error ? e.message : String(e))
      return false
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh backups">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
        <Button className="rounded-lg" onClick={() => setEditing("new")} disabled={!data || data.roots.length === 0}>
          <Icon icon={PlusIcon} size={17} />
          New job
        </Button>
      </HeaderActions>

      {error && !data ? (
        <Panel className="text-sm text-danger">Could not load backups: {error}</Panel>
      ) : data === null ? (
        <Panel className="flex items-center justify-center text-muted-foreground">
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        </Panel>
      ) : (
        <>
          {data.roots.length === 0 && (
            <Panel className="text-sm text-warning">No pool or volume is mounted under /mnt, so there is nothing to back up or to back up onto.</Panel>
          )}
          <Summary data={data} status={status} lastRun={running ? undefined : lastRun} />
          {data.external.length > 0 && <ExternalCopies copies={data.external} />}
          {(running || stream.lines.length > 0) && (
            <LiveRun run={running} status={status} lines={stream.lines} live={stream.live} busy={busy}
              onPause={() => void act("Could not pause", pauseBackupRun, "Paused")}
              onResume={() => void act("Could not resume", resumeBackupRun, "Resumed")}
              onCancel={() => setConfirmCancel(true)}
              onClear={stream.clear} />
          )}

          <Panel className="flex flex-col gap-4">
            <header className="flex items-center gap-2.5">
              <div className="min-w-0 flex-1">
                <h2 className="truncate text-sm leading-5 font-medium text-foreground">Backup jobs</h2>
                <p className="micro truncate">one copy runs at a time - times in {data.timeZone}</p>
              </div>
            </header>
            {data.jobs.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">
                No backup jobs yet. A new job starts with the disk and USB protections on.
              </p>
            ) : (
              <div className="flex flex-col gap-3">
                {data.jobs.map((j) => (
                  <BackupJobItem
                    key={j.id}
                    j={j}
                    defaults={data.defaults}
                    running={running?.jobId === j.id}
                    anyRunning={!!running}
                    busy={busy}
                    onRun={() => void act("Could not start the backup", () => runBackupJob(j.id), `Backup of ${j.name} started`)}
                    onRestore={() => setRestoring(j)}
                    onEdit={() => setEditing(j)}
                    onRemove={() => setDeleting(j)}
                  />
                ))}
              </div>
            )}
          </Panel>

          <Panel className="flex flex-col gap-4">
            <header className="flex items-center gap-2.5">
              <div className="min-w-0 flex-1">
                <h2 className="truncate text-sm leading-5 font-medium text-foreground">History</h2>
                <p className="micro truncate">{data.runs.length} run{data.runs.length === 1 ? "" : "s"}, newest first</p>
              </div>
              {data.runs.some((r) => r.state !== "running") && (
                <Button variant="ghost" size="sm" className="rounded-lg text-muted-foreground" disabled={busy}
                  onClick={() => setConfirmClear(true)}>
                  Clear history
                </Button>
              )}
            </header>
            {data.runs.length === 0 ? (
              <p className="py-4 text-center text-sm text-muted-foreground">Nothing has run yet.</p>
            ) : (
              <ul className="divide-y divide-line well p-0">
                {history.rows.map((r) => (
                  <RunRow key={r.id} r={r} busy={busy}
                    onRemove={() => void act("Could not remove the entry", () => deleteBackupRun(r.id), "Removed from the history")} />
                ))}
              </ul>
            )}
            <Pager view={history} total={data.runs.length} onPage={setRunPage} testId="run-pager" />
          </Panel>
        </>
      )}

      {editing && data && (
        <BackupJobDialog key={editing === "new" ? "new" : editing.id} job={editing === "new" ? undefined : editing} data={data}
          onClose={() => setEditing(null)} onSaved={setData} />
      )}
      {restoring && data && (
        <RestoreDialog job={restoring} data={data} onClose={() => setRestoring(null)} onStarted={setData} />
      )}
      {confirmCancel && running && (
        <Dialog open onOpenChange={(v) => !v && setConfirmCancel(false)}>
          <DialogContent className="sm:max-w-md" data-testid="cancel-confirm">
            <DialogHeader>
              <DialogTitle>Cancel this {running.kind}?</DialogTitle>
              <DialogDescription>
                rsync stops now. Files already copied stay; a half-copied file is kept as partial and finished on the
                next run, so nothing on the source is touched. Pause instead to continue later from where it is.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setConfirmCancel(false)}>Keep copying</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy}
                onClick={async () => {
                  if (await act("Could not cancel", cancelBackupRun, "Cancelling...")) setConfirmCancel(false)
                }}>
                Cancel {running.kind}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {confirmClear && (
        <Dialog open onOpenChange={(v) => !v && setConfirmClear(false)}>
          <DialogContent className="sm:max-w-md" data-testid="clear-history">
            <DialogHeader>
              <DialogTitle>Clear the backup history?</DialogTitle>
              <DialogDescription>
                Every finished run and its log is removed from this list for good. Backed-up files and jobs are not
                touched; a run in progress stays.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setConfirmClear(false)}>Keep it</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy}
                onClick={async () => {
                  if (await act("Could not clear the history", clearBackupHistory, "History cleared")) setConfirmClear(false)
                }}>
                Clear history
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {deleting && (
        <Dialog open onOpenChange={(v) => !v && setDeleting(null)}>
          <DialogContent className="sm:max-w-md" data-testid="backup-delete">
            <DialogHeader>
              <DialogTitle>Remove this job?</DialogTitle>
              <DialogDescription>
                {deleting.name} stops running. What it already copied stays in <span className="font-mono">{deleting.target}</span>;
                delete that by hand if you no longer need it.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setDeleting(null)}>Cancel</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy}
                onClick={async () => {
                  if (await act("Could not remove the job", () => deleteBackupJob(deleting.id), "Job removed")) setDeleting(null)
                }}>
                Remove job
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}
