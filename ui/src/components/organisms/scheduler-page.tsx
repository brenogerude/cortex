import { useCallback, useEffect, useState } from "react"

import { ActionsMenu } from "@/components/molecules/actions-menu"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { deleteCronJob, getScheduler, saveCronJob, SchedulerError } from "@/lib/api"
import { Icon, DeleteIcon, EditIcon, LoadingIcon, LockIcon, PlusIcon, RefreshIcon, TimerIcon } from "@/lib/icons"
import { formatNextRun } from "@/lib/scheduler"
import { toast } from "@/lib/toast"
import type { CronJob, SchedulerData } from "@/lib/types"

// SchedulerPage lists every cron job on the server (user crontabs, /etc/crontab
// and /etc/cron.d) and the systemd timers. Jobs in user crontabs can be
// added, edited, switched off and removed; system files and timers belong to
// packages and are read-only here.
export function SchedulerPage() {
  const [data, setData] = useState<SchedulerData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [editing, setEditing] = useState<CronJob | "new" | null>(null)
  const [deleting, setDeleting] = useState<CronJob | null>(null)
  const [busy, setBusy] = useState("")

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
  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        {data && <span className="hidden text-xs text-muted-foreground sm:inline" title="Times are the server's clock">{data.timeZone}</span>}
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
          <Panel className="flex flex-col gap-2 p-2">
            <h2 className="px-2 pt-2 text-sm font-medium text-foreground">Cron jobs</h2>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="hidden sm:table-cell">Schedule</TableHead>
                  <TableHead>Command</TableHead>
                  <TableHead className="hidden sm:table-cell">User</TableHead>
                  <TableHead className="hidden md:table-cell">Next run</TableHead>
                  <TableHead>On</TableHead>
                  <TableHead className="w-20" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.jobs.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={6} className="py-6 text-center text-sm text-muted-foreground">No cron jobs yet.</TableCell>
                  </TableRow>
                )}
                {data.jobs.map((j) => (
                  <TableRow key={j.id} data-testid="cron-row" className={j.enabled ? undefined : "opacity-50"}>
                    <TableCell className="hidden align-top sm:table-cell">
                      <p className="font-mono text-xs whitespace-nowrap text-foreground">{j.schedule}</p>
                      {j.describe && <p className="text-xs text-muted-foreground">{j.describe}</p>}
                    </TableCell>
                    <TableCell className="w-full max-w-0 min-w-32 align-top whitespace-normal">
                      <p className="font-mono text-xs text-foreground sm:hidden">
                        {j.schedule}
                        {j.describe && <span className="font-sans text-muted-foreground"> - {j.describe}</span>}
                      </p>
                      <p className="font-mono text-xs break-all text-foreground">{j.command}</p>
                      {!j.editable && (
                        <p className="flex items-center gap-1 text-xs text-muted-foreground">
                          <Icon icon={LockIcon} size={11} /> {j.source}
                        </p>
                      )}
                      <p className="text-xs text-muted-foreground sm:hidden">as {j.user}</p>
                    </TableCell>
                    <TableCell className="hidden align-top font-mono text-xs sm:table-cell">{j.user}</TableCell>
                    <TableCell className="hidden align-top num text-xs text-muted-foreground md:table-cell">
                      {formatNextRun(j.nextRun)}
                    </TableCell>
                    <TableCell className="align-top">
                      {j.editable ? (
                        <ToggleSwitch checked={j.enabled} disabled={busy === j.id} onChange={(v) => void toggle(j, v)}
                          id={`cron-on-${j.id}`} />
                      ) : (
                        <span className="text-xs text-muted-foreground">{j.enabled ? "On" : "Off"}</span>
                      )}
                    </TableCell>
                    <TableCell className="align-top">
                      {j.editable && (
                        <div className="flex justify-end">
                          <ActionsMenu name={`job ${j.id}`} actions={[
                            { label: "Edit", aria: `Edit job ${j.id}`, icon: EditIcon, run: () => setEditing(j) },
                            { label: "Remove", aria: `Remove job ${j.id}`, icon: DeleteIcon, run: () => setDeleting(j), tone: "danger" },
                          ]} />
                        </div>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Panel>

          <Panel className="flex flex-col gap-2 p-2">
            <h2 className="flex items-center gap-2 px-2 pt-2 text-sm font-medium text-foreground">
              <Icon icon={TimerIcon} size={18} className="text-brand" />
              Systemd timers
              <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">Read-only</span>
            </h2>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Timer</TableHead>
                  <TableHead className="hidden sm:table-cell">Runs</TableHead>
                  <TableHead>Next</TableHead>
                  <TableHead className="hidden md:table-cell">Last</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.timers.map((t) => (
                  <TableRow key={t.unit} data-testid="timer-row">
                    <TableCell className="font-mono text-xs">{t.unit.replace(/\.timer$/, "")}</TableCell>
                    <TableCell className="hidden font-mono text-xs text-muted-foreground sm:table-cell">{t.activates}</TableCell>
                    <TableCell className="num text-xs">{formatNextRun(t.next)}</TableCell>
                    <TableCell className="hidden num text-xs text-muted-foreground md:table-cell">
                      {t.last ? new Date(t.last).toLocaleString() : "never"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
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
