import { useCallback, useEffect, useState } from "react"

import { ActionsMenu } from "@/components/molecules/actions-menu"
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
import { describeSchedule, pacingSummary, pacingWarnings } from "@/lib/backup"
import { useBackupStream } from "@/hooks/use-backup-stream"
import {
  Icon,
  AlertIcon,
  BackupIcon,
  DeleteIcon,
  EditIcon,
  LoadingIcon,
  PacingIcon,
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

const STATE_STYLE: Record<string, string> = {
  ok: "text-success",
  failed: "text-danger",
  cancelled: "text-warning",
  running: "text-brand",
}

function when(iso: string): string {
  return iso ? new Date(iso).toLocaleString() : ""
}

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
        <Icon icon={run?.kind === "restore" ? RestoreIcon : BackupIcon} size={18} className="text-brand" />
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

// BackupPage lists the backup jobs with their schedule, pacing and last run,
// the run in progress, and the history; jobs can be added, edited, run,
// restored from and removed. One copy runs at a time.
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
        {data && <span className="hidden text-xs text-muted-foreground sm:inline" title="Times are the server's clock">{data.timeZone}</span>}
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
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground" data-testid="backup-status">
            <span className={`size-2 rounded-full ${(STATUS_LABEL[status] ?? STATUS_LABEL.idle).tone}`} />
            <span className="font-medium text-foreground">{(STATUS_LABEL[status] ?? STATUS_LABEL.idle).label}</span>
            {!running && lastRun && (
              <span>
                {"- last "}{lastRun.kind} of {lastRun.jobName}{" "}
                <span className={STATE_STYLE[lastRun.state] ?? ""}>{lastRun.state}</span> {when(lastRun.finished || lastRun.started)}
              </span>
            )}
          </div>
          {data.external.length > 0 && <ExternalCopies copies={data.external} />}
          {(running || stream.lines.length > 0) && (
            <LiveRun run={running} status={status} lines={stream.lines} live={stream.live} busy={busy}
              onPause={() => void act("Could not pause", pauseBackupRun, "Paused")}
              onResume={() => void act("Could not resume", resumeBackupRun, "Resumed")}
              onCancel={() => setConfirmCancel(true)}
              onClear={stream.clear} />
          )}

          <Panel className="flex flex-col gap-2 p-2">
            <h2 className="px-2 pt-2 text-sm font-medium text-foreground">Backup jobs</h2>
            {data.jobs.length === 0 && (
              <p className="px-2 py-6 text-center text-sm text-muted-foreground">
                No backup jobs yet. A new job starts with the disk and USB protections on.
              </p>
            )}
            <ul className="flex flex-col">
              {data.jobs.map((j) => {
                const warn = pacingWarnings(j.pacing, data.defaults)
                const last = j.lastRun
                const isRunning = running?.jobId === j.id
                return (
                  <li key={j.id} className="flex flex-col gap-2 border-t border-line px-2 py-2.5 first:border-t-0 sm:flex-row sm:items-start"
                    data-testid="backup-job">
                    <div className="flex min-w-0 flex-1 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <p className="text-sm font-medium text-foreground">{j.name}</p>
                        <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">{j.mode}</span>
                        {!j.enabled && j.schedule.frequency !== "manual" && (
                          <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">Schedule off</span>
                        )}
                      </div>
                      <p className="truncate font-mono text-xs text-muted-foreground" title={j.sources.join(", ")}>
                        {j.sources.join(", ")} {"->"} {j.target}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        {describeSchedule(j.schedule)}
                        {j.nextRun && <> - next {formatNextRun(j.nextRun)}</>}
                      </p>
                      <p className={`flex items-center gap-1.5 text-xs ${warn.length ? "text-warning" : "text-muted-foreground"}`}
                        title={warn.join("\n")} data-testid="job-pacing">
                        <Icon icon={PacingIcon} size={12} /> {pacingSummary(j.pacing)}
                        {warn.length > 0 && ` (${warn.length} protection${warn.length === 1 ? "" : "s"} off)`}
                      </p>
                      {last && (
                        <p className="text-xs">
                          <span className={STATE_STYLE[last.state] ?? ""}>{last.state}</span>
                          <span className="text-muted-foreground"> - {when(last.finished || last.started)}</span>
                          {last.error && <span className="text-danger"> - {last.error}</span>}
                        </p>
                      )}
                    </div>
                    <div className="flex shrink-0 justify-end">
                      <ActionsMenu name={j.name} actions={[
                        { label: "Run now", aria: `Run ${j.name} now`, icon: isRunning ? LoadingIcon : PlayIcon, spin: isRunning, disabled: busy || !!running,
                          run: () => void act("Could not start the backup", () => runBackupJob(j.id), `Backup of ${j.name} started`) },
                        { label: "Restore", aria: `Restore from ${j.name}`, icon: RestoreIcon, disabled: !!running, run: () => setRestoring(j) },
                        { label: "Edit", aria: `Edit job ${j.name}`, icon: EditIcon, run: () => setEditing(j) },
                        { label: "Remove", aria: `Remove job ${j.name}`, icon: DeleteIcon, disabled: isRunning, run: () => setDeleting(j), tone: "danger" },
                      ]} />
                    </div>
                  </li>
                )
              })}
            </ul>
          </Panel>

          <Panel className="flex flex-col gap-2 p-2">
            <div className="flex items-center gap-2 px-2 pt-2">
              <h2 className="flex-1 text-sm font-medium text-foreground">History</h2>
              {data.runs.some((r) => r.state !== "running") && (
                <Button variant="ghost" size="sm" className="rounded-lg text-muted-foreground" disabled={busy}
                  onClick={() => setConfirmClear(true)}>
                  Clear history
                </Button>
              )}
            </div>
            {data.runs.length === 0 && <p className="px-2 py-4 text-center text-sm text-muted-foreground">Nothing has run yet.</p>}
            <ul className="flex flex-col">
              {data.runs.map((r) => (
                <li key={r.id} className="flex items-start gap-1 border-t border-line px-2 py-2.5 first:border-t-0" data-testid="run-row">
                  <details className="min-w-0 flex-1">
                    <summary className="flex cursor-pointer flex-wrap items-center gap-2 rounded-lg text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
                      <span className={`font-medium ${STATE_STYLE[r.state] ?? ""}`}>{r.state}</span>
                      <span className="text-foreground">{r.kind} {r.jobName}</span>
                      <span className="text-muted-foreground">{r.trigger === "schedule" ? "scheduled" : "manual"}, {when(r.started)}</span>
                      {r.error && <span className="w-full text-danger sm:w-auto">{r.error}</span>}
                    </summary>
                    <pre className="mt-2 max-h-48 overflow-auto well p-3 font-mono text-2xs whitespace-pre-wrap text-foreground">
                      {r.command || "(not started)"}
                      {r.log.length > 0 ? "\n\n" + r.log.join("\n") : ""}
                    </pre>
                  </details>
                  {r.state !== "running" && (
                    <Button variant="ghost" size="icon-sm" className="shrink-0 text-muted-foreground hover:text-danger" disabled={busy}
                      aria-label={`Remove ${r.kind} of ${r.jobName} from ${when(r.started)} from the history`}
                      onClick={() => void act("Could not remove the entry", () => deleteBackupRun(r.id), "Removed from the history")}>
                      <Icon icon={DeleteIcon} size={14} />
                    </Button>
                  )}
                </li>
              ))}
            </ul>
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
