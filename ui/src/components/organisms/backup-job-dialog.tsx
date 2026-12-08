import { useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { SettingRow } from "@/components/molecules/setting-row"
import { FolderBrowser } from "@/components/organisms/folder-browser"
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
import { BackupError, saveBackupJob } from "@/lib/api"
import { baseName, formatRate, newJob, pacingWarnings, pad, suggestTarget, WEEKDAYS } from "@/lib/backup"
import { Icon, DeleteIcon, PacingIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { BackupData, BackupJob, BackupJobRequest, BackupPacing } from "@/lib/types"

// BackupJobDialog adds or edits a backup job: what to copy, where to, how
// (incremental or mirror), when, and how gently. The pacing section starts
// at the server's protective defaults and warns about anything turned off.
export function BackupJobDialog({
  job,
  data,
  onClose,
  onSaved,
}: {
  job?: BackupJob
  data: BackupData
  onClose: () => void
  onSaved: (d: BackupData) => void
}) {
  const [r, setR] = useState<BackupJobRequest>(() =>
    job
      ? { id: job.id, name: job.name, sources: job.sources, target: job.target, mode: job.mode, pacing: job.pacing, schedule: job.schedule, enabled: job.enabled }
      : newJob(data),
  )
  const [picking, setPicking] = useState<"sources" | "target" | null>(job ? null : "sources")
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const set = <K extends keyof BackupJobRequest>(k: K, v: BackupJobRequest[K]) => setR((p) => ({ ...p, [k]: v }))
  const setPace = <K extends keyof BackupPacing>(k: K, v: BackupPacing[K]) => setR((p) => ({ ...p, pacing: { ...p.pacing, [k]: v } }))
  const setSched = (patch: Partial<BackupJobRequest["schedule"]>) => setR((p) => ({ ...p, schedule: { ...p.schedule, ...patch } }))
  const warnings = pacingWarnings(r.pacing, data.defaults)
  const sourceRoot = data.roots.find((x) => !/backup/i.test(x.name))?.path ?? data.roots[0]?.path ?? ""

  function toggleSource(p: string, on: boolean) {
    setR((prev) => {
      const sources = on ? [...prev.sources.filter((s) => s !== p), p] : prev.sources.filter((s) => s !== p)
      const name = prev.name || (on && sources.length === 1 ? baseName(p) : prev.name)
      return { ...prev, sources, name }
    })
  }

  async function save() {
    setSaving(true)
    setError("")
    try {
      onSaved(await saveBackupJob(r))
      toast.success(job ? "Backup job saved" : "Backup job added")
      onClose()
    } catch (e) {
      if (e instanceof BackupError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  const time = `${pad(r.schedule.hour)}:${pad(r.schedule.minute)}`
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="max-h-[92vh] overflow-y-auto sm:max-w-2xl" data-testid="backup-dialog">
        <DialogHeader>
          <DialogTitle>{job ? "Edit backup job" : "New backup job"}</DialogTitle>
          <DialogDescription>
            Copies folders from a pool onto the backup disk with rsync. Each source lands in target/its name, so a restore
            knows where every file came from.
          </DialogDescription>
        </DialogHeader>

        <div className="flex min-w-0 flex-col gap-4">
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Name
            <Input value={r.name} onChange={(e) => set("name", e.target.value)} className="rounded-lg" aria-label="Job name"
              placeholder="Photos and documents" maxLength={60} />
          </label>

          <section className="flex min-w-0 flex-col gap-2">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-medium text-foreground">Sources ({r.sources.length})</h3>
              <Button type="button" size="sm" variant="outline" className="h-7 rounded-lg text-xs"
                onClick={() => setPicking(picking === "sources" ? null : "sources")}>
                {picking === "sources" ? "Done picking" : "Pick folders"}
              </Button>
            </div>
            {r.sources.length === 0 && picking !== "sources" && (
              <p className="text-xs text-warning">Pick at least one folder or file to back up.</p>
            )}
            <ul className="flex flex-col gap-1" data-testid="source-list">
              {r.sources.map((s) => (
                <li key={s} className="flex items-center gap-2 well px-3 py-1.5">
                  <span className="min-w-0 flex-1 truncate text-xs" title={s}>
                    <span className="font-medium text-foreground">{baseName(s)}</span>
                    <span className="font-mono text-muted-foreground"> {s}</span>
                  </span>
                  <Button type="button" variant="ghost" size="icon-sm" aria-label={`Remove source ${s}`} onClick={() => toggleSource(s, false)}>
                    <Icon icon={DeleteIcon} size={13} />
                  </Button>
                </li>
              ))}
            </ul>
            {picking === "sources" && (
              <FolderBrowser roots={data.roots} start={sourceRoot} selectable="all" selected={r.sources} onToggle={toggleSource} />
            )}
          </section>

          <section className="flex min-w-0 flex-col gap-2">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-medium text-foreground">Target folder</h3>
              <Button type="button" size="sm" variant="outline" className="h-7 rounded-lg text-xs"
                onClick={() => setPicking(picking === "target" ? null : "target")}>
                {picking === "target" ? "Done" : "Browse"}
              </Button>
            </div>
            <Input value={r.target} onChange={(e) => set("target", e.target.value)} className="rounded-lg font-mono text-xs"
              aria-label="Target folder" placeholder="/mnt/BACKUP/cortex-backup" />
            <p className="text-xs text-muted-foreground">Created on the first run if it does not exist.</p>
            {picking === "target" && (
              <FolderBrowser roots={data.roots} start={suggestTarget(data.roots)} selectable="none"
                onPath={(p) => set("target", p)} />
            )}
          </section>

          <section className="flex min-w-0 flex-col gap-2">
            <h3 className="text-sm font-medium text-foreground">Sync mode</h3>
            <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Sync mode">
              {([
                ["incremental", "Incremental", "Copies new and changed files. Nothing in the backup is ever deleted."],
                ["mirror", "Mirror", "Also deletes from the backup what was deleted from the source (only inside target/<source name>)."],
              ] as const).map(([v, label, hint]) => (
                <button key={v} type="button" role="radio" aria-checked={r.mode === v} onClick={() => set("mode", v)}
                  className={`rounded-lg border p-3 text-left transition-colors ${r.mode === v ? "border-brand bg-brand/5" : "border-input hover:bg-muted"}`}>
                  <p className="text-sm font-medium text-foreground">{label}</p>
                  <p className="text-xs text-muted-foreground">{hint}</p>
                </button>
              ))}
            </div>
            {r.mode === "mirror" && (
              <p className="text-xs text-warning">A file deleted by mistake disappears from the backup on the next run too.</p>
            )}
          </section>

          <section className="flex min-w-0 flex-col gap-2">
            <h3 className="text-sm font-medium text-foreground">Schedule</h3>
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                Repeat
                <NativeSelect value={r.schedule.frequency} aria-label="Repeat" onChange={(e) => setSched({ frequency: e.target.value })}>
                  <option value="manual">Manual only</option>
                  <option value="weekly">Weekly</option>
                  <option value="biweekly">Every 2 weeks</option>
                  <option value="monthly">Monthly</option>
                </NativeSelect>
              </label>
              {(r.schedule.frequency === "weekly" || r.schedule.frequency === "biweekly") && (
                <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                  On
                  <NativeSelect value={r.schedule.weekday} aria-label="Weekday" onChange={(e) => setSched({ weekday: Number(e.target.value) })}>
                    {WEEKDAYS.map((d, i) => <option key={d} value={i}>{d}</option>)}
                  </NativeSelect>
                </label>
              )}
              {r.schedule.frequency === "monthly" && (
                <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                  Day
                  <NativeSelect value={r.schedule.day} aria-label="Day of month" onChange={(e) => setSched({ day: Number(e.target.value) })}>
                    {Array.from({ length: 28 }, (_, i) => i + 1).map((d) => <option key={d} value={d}>{d}</option>)}
                  </NativeSelect>
                </label>
              )}
              {r.schedule.frequency !== "manual" && (
                <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                  At ({data.timeZone})
                  <Input type="time" value={time} aria-label="Time" className="h-8 rounded-lg"
                    onChange={(e) => {
                      const [h, m] = e.target.value.split(":").map(Number)
                      if (!Number.isNaN(h) && !Number.isNaN(m)) setSched({ hour: h, minute: m })
                    }} />
                </label>
              )}
            </div>
            <SettingRow label="Schedule on" hint="Off keeps the job for manual runs only." htmlFor="backup-enabled">
              <ToggleSwitch id="backup-enabled" checked={r.enabled} onChange={(v) => set("enabled", v)} />
            </SettingRow>
          </section>

          <section className="flex flex-col gap-3 well p-3" data-testid="pacing">
            <div className="flex items-center gap-2">
              <Icon icon={PacingIcon} size={16} className="text-brand" />
              <h3 className="text-sm font-medium text-foreground">Disk and USB protection</h3>
              <Button type="button" size="sm" variant="outline" className="ml-auto h-7 rounded-lg text-xs"
                onClick={() => set("pacing", { ...data.defaults })}>
                Reset to safe defaults
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">
              The backup disk is SMR: it absorbs writes in a small cache zone and stalls once a long copy fills it, and
              heavy USB traffic has knocked devices off the bus. These limits keep writes gradual.
            </p>
            <SettingRow label="Bandwidth cap" hint={`rsync --bwlimit. Safe default ${formatRate(data.defaults.bwLimitKBps)}; 0 is no cap.`} htmlFor="pace-bw">
              <div className="flex items-center gap-1.5">
                <Input id="pace-bw" type="number" min={0} step={1} className="num h-8 w-24 rounded-lg text-right"
                  value={Math.round(r.pacing.bwLimitKBps / 1024)} aria-label="Bandwidth cap in MB/s"
                  onChange={(e) => setPace("bwLimitKBps", Math.max(0, Math.round(Number(e.target.value) || 0)) * 1024)} />
                <span className="text-xs text-muted-foreground">MB/s</span>
              </div>
            </SettingRow>
            <SettingRow label="Idle I/O priority"
              hint={data.idleIO ? "ionice -c3: the disks serve everything else first." : "ionice is not installed on the server; this has no effect."}
              htmlFor="pace-idle">
              <ToggleSwitch id="pace-idle" checked={r.pacing.idleIO} onChange={(v) => setPace("idleIO", v)} />
            </SettingRow>
            <SettingRow label="Rest periods" hint="Pause the copy so the SMR disk drains its cache. 0 turns rests off." htmlFor="pace-run">
              <div className="flex shrink-0 items-center gap-1.5 text-xs whitespace-nowrap text-muted-foreground">
                rest
                <Input type="number" min={0} max={1440} className="num h-8 w-16 rounded-lg text-right" aria-label="Rest minutes"
                  value={r.pacing.restMinutes} onChange={(e) => setPace("restMinutes", Math.max(0, Math.round(Number(e.target.value) || 0)))} />
                min every
                <Input id="pace-run" type="number" min={0} max={1440} className="num h-8 w-16 rounded-lg text-right" aria-label="Copy minutes between rests"
                  value={r.pacing.runMinutes} onChange={(e) => setPace("runMinutes", Math.max(0, Math.round(Number(e.target.value) || 0)))} />
                min
              </div>
            </SettingRow>
            <SettingRow label="Flush each file" hint="rsync --fsync: smoother writes, slower with many small files." htmlFor="pace-fsync">
              <ToggleSwitch id="pace-fsync" checked={r.pacing.fsync} onChange={(v) => setPace("fsync", v)} />
            </SettingRow>
            <p className="text-xs text-muted-foreground">Always on: lowest CPU priority (nice 19), one copy at a time.</p>
            {warnings.length > 0 && (
              <ul className="flex flex-col gap-1" data-testid="pacing-warnings">
                {warnings.map((w) => <li key={w} className="text-xs text-warning">{w}</li>)}
              </ul>
            )}
          </section>

          {error && <p className="text-sm text-danger" role="alert" data-testid="backup-error">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" onClick={save} disabled={saving || !r.name.trim() || r.sources.length === 0 || !r.target}>
            {saving ? "Saving..." : job ? "Save" : "Add job"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
