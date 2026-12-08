import { useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { CronRow, CronSheet, TimerRow } from "@/components/molecules/cron-item"
import { Pager } from "@/components/molecules/pager"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { CronJobDialog } from "@/components/organisms/cron-job-dialog"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { deleteCronJob, getScheduler, saveCronJob, SchedulerError } from "@/lib/api"
import { Icon, LoadingIcon, LockIcon, PlusIcon, RefreshIcon } from "@/lib/icons"
import { paginate } from "@/lib/health"
import { formatNextRun } from "@/lib/scheduler"
import { toast } from "@/lib/toast"
import type { CronJob, SchedulerData } from "@/lib/types"

// PAGE_SIZE is how many jobs or timers one page of a list shows.
const PAGE_SIZE = 10

// soonest is the next thing the server will run, cron job or timer.
function soonest(data: SchedulerData): { at: string; what: string } | null {
  const all = [
    ...data.jobs.filter((j) => j.enabled && j.nextRun).map((j) => ({ at: j.nextRun, what: j.describe || j.schedule })),
    ...data.timers.filter((t) => t.next).map((t) => ({ at: t.next, what: t.unit.replace(/\.timer$/, "") })),
  ]
  return all.sort((a, b) => new Date(a.at).getTime() - new Date(b.at).getTime())[0] ?? null
}

// Summary is the one-line read of the scheduler: how many jobs run, what
// runs next, and the server clock every time on the page is in.
function Summary({ data }: { data: SchedulerData }) {
  const on = data.jobs.filter((j) => j.enabled).length
  const mine = data.jobs.filter((j) => j.editable).length
  const next = soonest(data)
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="scheduler-summary">
      <FigureStrip>
        <Figure label="Cron jobs" value={String(data.jobs.length)} sub={`${on} on, ${mine} editable`} tone="ok" />
        <Figure label="Next run" value={next ? formatNextRun(next.at) : "-"} sub={next?.what} />
        <Figure label="Timers" value={String(data.timers.length)} sub="systemd, read-only" />
        <Figure label="Server clock" value={data.timeZone} sub="every time on this page" />
      </FigureStrip>
    </div>
  )
}

// SchedulerPage lists every cron job on the server (user crontabs, /etc/crontab
// and /etc/cron.d) and the systemd timers. Jobs in user crontabs can be
// added, edited, switched off and removed; system files and timers belong to
// packages and are read-only here. A job's controls open in its side sheet.
export function SchedulerPage() {
  const [data, setData] = useState<SchedulerData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [editing, setEditing] = useState<CronJob | "new" | null>(null)
  const [deleting, setDeleting] = useState<CronJob | null>(null)
  const [busy, setBusy] = useState("")
  const [open, setOpen] = useState("")
  const [jobPage, setJobPage] = useState(0)
  const [timerPage, setTimerPage] = useState(0)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getScheduler())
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

  const rev = (u: string) => data?.sources.find((s) => s.user === u)?.rev ?? ""

  async function toggle(j: CronJob, enabled: boolean) {
    setBusy(j.id)
    try {
      setData(await saveCronJob({ id: j.id, rev: rev(j.user), user: j.user, schedule: j.schedule, command: j.command, enabled }))
      toast.success(enabled ? "Job enabled" : "Job disabled")
    } catch (e) {
      if (e instanceof SchedulerError && e.data) setData(e.data)
      toast.error("Could not change the job", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy("")
    }
  }

  async function remove(j: CronJob) {
    setBusy(j.id)
    try {
      setData(await deleteCronJob(j.id, rev(j.user)))
      toast.success("Job removed", `crontab of ${j.user} updated.`)
      setDeleting(null)
    } catch (e) {
      if (e instanceof SchedulerError && e.data) setData(e.data)
      toast.error("Could not remove the job", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy("")
    }
  }

  const broken = data?.sources.filter((s) => s.error) ?? []
  const jobs = paginate(data?.jobs ?? [], jobPage, PAGE_SIZE)
  const timers = paginate(data?.timers ?? [], timerPage, PAGE_SIZE)
  const opened = data?.jobs.find((j) => j.id === open)
  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh scheduler">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
        <Button className="rounded-lg" onClick={() => setEditing("new")} disabled={!data}>
          <Icon icon={PlusIcon} size={17} />
          Add job
        </Button>
      </HeaderActions>

      {broken.length > 0 && (
        <Panel className="border border-warning/25 bg-warning/5 text-sm" data-testid="source-errors">
          {broken.map((s) => (
            <p key={s.name} className="text-xs text-warning">{s.name}: {s.error}</p>
          ))}
        </Panel>
      )}

      {error && !data ? (
        <Panel className="text-sm text-danger">Could not load the scheduler: {error}</Panel>
      ) : data === null ? (
        <Panel className="flex items-center justify-center text-muted-foreground">
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        </Panel>
      ) : (
        <>
          <Panel className="flex flex-col gap-4">
            <header className="flex items-center gap-2.5">
              <div className="min-w-0 flex-1">
                <h2 className="truncate text-sm leading-5 font-medium text-foreground">Cron jobs</h2>
                <p className="micro truncate">user crontabs, /etc/crontab and /etc/cron.d</p>
              </div>
            </header>
            <Summary data={data} />
            {data.jobs.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">No cron jobs yet.</p>
            ) : (
              <ul className="divide-y divide-line well p-0">
                {jobs.rows.map((j) => (
                  <CronRow key={j.id} j={j} onOpen={() => setOpen(j.id)} />
                ))}
              </ul>
            )}
            <Pager view={jobs} total={data.jobs.length} onPage={setJobPage} testId="cron-pager" />
          </Panel>

          <Panel className="flex flex-col gap-4">
            <header className="flex items-center gap-2.5">
              <div className="min-w-0 flex-1">
                <h2 className="truncate text-sm leading-5 font-medium text-foreground">Systemd timers</h2>
                <p className="micro truncate">started by packages, read-only here</p>
              </div>
              <Chip icon={LockIcon}>Read-only</Chip>
            </header>
            {data.timers.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">No timers.</p>
            ) : (
              <ul className="divide-y divide-line well p-0">
                {timers.rows.map((t) => (
                  <TimerRow key={t.unit} t={t} />
                ))}
              </ul>
            )}
            <Pager view={timers} total={data.timers.length} onPage={setTimerPage} testId="timer-pager" />
          </Panel>
        </>
      )}

      {editing && data && (
        <CronJobDialog
          key={editing === "new" ? "new" : editing.id}
          job={editing === "new" ? undefined : editing}
          data={data}
          onClose={() => setEditing(null)}
          onSaved={setData}
        />
      )}
      {opened && (
        <CronSheet
          j={opened}
          busy={busy === opened.id}
          onToggle={(v) => void toggle(opened, v)}
          onEdit={() => setEditing(opened)}
          onRemove={() => setDeleting(opened)}
          onClose={() => setOpen("")}
        />
      )}
      {deleting && (
        <Dialog open onOpenChange={(v) => !v && setDeleting(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="cron-delete">
            <DialogHeader>
              <DialogTitle>Remove this job?</DialogTitle>
              <DialogDescription>
                <span className="font-mono">{deleting.schedule} {deleting.command}</span> is removed from the crontab of{" "}
                {deleting.user}. To keep it without running it, switch it off instead.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setDeleting(null)}>Cancel</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy !== ""} onClick={() => remove(deleting)}>
                Remove job
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}
