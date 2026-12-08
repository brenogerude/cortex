import { useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { saveCronJob, SchedulerError } from "@/lib/api"
import { SCHEDULE_PRESETS, scheduleShape, unescapedPercent } from "@/lib/scheduler"
import { toast } from "@/lib/toast"
import type { CronJob, CronJobRequest, SchedulerData } from "@/lib/types"

// CronJobDialog adds a job to a user's crontab, or edits one. The server
// validates every field, refuses a crontab changed since the page loaded it
// (rev), and installs through crontab(1), which keeps the old file on error.
export function CronJobDialog({
  job,
  data,
  onClose,
  onSaved,
}: {
  job?: CronJob // absent: add
  data: SchedulerData
  onClose: () => void
  onSaved: (d: SchedulerData) => void
}) {
  const rev = (u: string) => data.sources.find((s) => s.user === u)?.rev ?? ""
  const [r, setR] = useState<CronJobRequest>(() =>
    job
      ? { id: job.id, rev: rev(job.user), user: job.user, schedule: job.schedule, command: job.command, enabled: job.enabled }
      : { id: "", rev: "", user: data.users.includes("root") ? "root" : (data.users[0] ?? ""), schedule: "0 3 * * *", command: "", enabled: true },
  )
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const set = <K extends keyof CronJobRequest>(k: K, v: CronJobRequest[K]) => setR((p) => ({ ...p, [k]: v }))
  const shape = scheduleShape(r.schedule)
  const percent = unescapedPercent(r.command)

  async function save() {
    setSaving(true)
    setError("")
    try {
      onSaved(await saveCronJob(r))
      toast.success(job ? "Job saved" : "Job added", `crontab of ${r.user} updated.`)
      onClose()
    } catch (e) {
      if (e instanceof SchedulerError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg" data-testid="cron-dialog">
        <DialogHeader>
          <DialogTitle>{job ? "Edit scheduled job" : "Add scheduled job"}</DialogTitle>
          <DialogDescription>
            Runs a command on a schedule from a user's crontab. Times are the server's clock ({data.timeZone}).
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3">
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Run as
            <NativeSelect value={r.user} disabled={!!job} onChange={(e) => set("user", e.target.value)} aria-label="Run as user">
              {data.users.map((u) => (
                <option key={u} value={u}>{u}</option>
              ))}
            </NativeSelect>
          </label>
          <div className="flex flex-col gap-1">
            <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
              Schedule
              <Input value={r.schedule} onChange={(e) => set("schedule", e.target.value)} className="rounded-lg font-mono"
                aria-label="Schedule" placeholder="minute hour day month weekday" />
            </label>
            <div className="flex flex-wrap gap-1">
              {SCHEDULE_PRESETS.map((p) => (
                <Button key={p.value} type="button" size="sm" variant={r.schedule === p.value ? "secondary" : "ghost"}
                  className="h-7 rounded-lg px-2.5 text-xs" onClick={() => set("schedule", p.value)}>
                  {p.label}
                </Button>
              ))}
            </div>
            <p className={shape ? "text-xs text-warning" : "text-xs text-muted-foreground"} data-testid="schedule-hint">
              {shape || "minute (0-59), hour (0-23), day of month (1-31), month (1-12), day of week (0-7, Sunday is 0 or 7)"}
            </p>
          </div>
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Command
            <Input value={r.command} onChange={(e) => set("command", e.target.value)} className="rounded-lg font-mono"
              aria-label="Command" placeholder="/home/manager/bin/backup.sh >> /var/log/backup.log 2>&1" />
            {percent && (
              <span className="text-xs font-normal text-warning">
                cron reads % as a line break: write \% instead (date +\%F).
              </span>
            )}
          </label>
          <SettingRow label="Enabled" hint="Off keeps the job in the crontab, commented out." htmlFor="cron-enabled">
            <ToggleSwitch id="cron-enabled" checked={r.enabled} onChange={(v) => set("enabled", v)} />
          </SettingRow>
          {error && <p className="text-sm text-danger" role="alert" data-testid="cron-error">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" onClick={save} disabled={saving || !!shape || !r.command.trim() || !r.user}>
            {saving ? "Saving..." : job ? "Save" : "Add job"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
