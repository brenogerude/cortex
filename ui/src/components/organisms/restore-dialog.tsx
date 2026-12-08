import { useState } from "react"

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
import { BackupError, restoreBackup } from "@/lib/api"
import { originalPlace, pacingSummary } from "@/lib/backup"
import { toast } from "@/lib/toast"
import type { BackupData, BackupJob } from "@/lib/types"

// RestoreDialog browses one job's backup and copies the chosen files and
// folders back: to where the job copied them from, or into another folder.
// A restore never deletes anything; by default it overwrites a file of the
// same name, or with "keep existing" skips it.
export function RestoreDialog({
  job,
  data,
  onClose,
  onStarted,
}: {
  job: BackupJob
  data: BackupData
  onClose: () => void
  onStarted: (d: BackupData) => void
}) {
  const [picked, setPicked] = useState<string[]>([])
  const [toOriginal, setToOriginal] = useState(true)
  const [dest, setDest] = useState("")
  const [keepExisting, setKeepExisting] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  const toggle = (p: string, on: boolean) => setPicked((prev) => (on ? [...prev.filter((x) => x !== p), p] : prev.filter((x) => x !== p)))

  async function start() {
    setBusy(true)
    setError("")
    try {
      onStarted(await restoreBackup({ jobId: job.id, paths: picked, destination: toOriginal ? "" : dest, keepExisting }))
      toast.success("Restore started", `${picked.length} item${picked.length === 1 ? "" : "s"} from ${job.name}`)
      onClose()
    } catch (e) {
      if (e instanceof BackupError && e.data) onStarted(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="max-h-[92vh] overflow-y-auto sm:max-w-2xl" data-testid="restore-dialog">
        <DialogHeader>
          <DialogTitle>Restore from {job.name}</DialogTitle>
          <DialogDescription>
            Browse the backup in <span className="font-mono">{job.target}</span> and pick what to copy back. Nothing is
            ever deleted by a restore.
          </DialogDescription>
        </DialogHeader>

        <div className="flex min-w-0 flex-col gap-4">
          <FolderBrowser roots={data.roots} start={job.target} lockRoot={job.target} selectable="all" selected={picked} onToggle={toggle} />

          {picked.length > 0 && (
            <section className="flex flex-col gap-1" data-testid="restore-picked">
              <h3 className="text-sm font-medium text-foreground">Selected ({picked.length})</h3>
              <ul className="flex max-h-32 flex-col gap-0.5 overflow-y-auto">
                {picked.map((p) => {
                  const back = originalPlace(p, job.target, job.sources)
                  return (
                    <li key={p} className="font-mono text-xs text-foreground">
                      {p.slice(job.target.replace(/\/+$/, "").length + 1)}
                      {toOriginal && (
                        <span className={back ? "text-muted-foreground" : "text-warning"}>
                          {" -> "}{back ?? "no original place; restore it to a folder instead"}
                        </span>
                      )}
                    </li>
                  )
                })}
              </ul>
            </section>
          )}

          <section className="flex flex-col gap-2">
            <h3 className="text-sm font-medium text-foreground">Restore to</h3>
            <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Restore to">
              {([
                [true, "Original place", "Each item returns to the folder it was backed up from."],
                [false, "Another folder", "Everything goes into one folder of your choice, side by side with the originals."],
              ] as const).map(([v, label, hint]) => (
                <button key={label} type="button" role="radio" aria-checked={toOriginal === v} onClick={() => setToOriginal(v)}
                  className={`rounded-lg border p-3 text-left transition-colors outline-none focus-visible:ring-3 focus-visible:ring-ring/50 ${toOriginal === v ? "border-brand bg-brand/5" : "border-input hover:bg-muted"}`}>
                  <p className="text-sm font-medium text-foreground">{label}</p>
                  <p className="text-xs text-muted-foreground">{hint}</p>
                </button>
              ))}
            </div>
            {!toOriginal && (
              <>
                <Input value={dest} onChange={(e) => setDest(e.target.value)} className="rounded-lg font-mono text-xs"
                  aria-label="Destination folder" placeholder="/mnt/PROBOX/restored" />
                <FolderBrowser roots={data.roots} start={job.sources[0]?.replace(/\/[^/]*$/, "") || data.roots[0]?.path || ""}
                  selectable="none" onPath={setDest} />
              </>
            )}
          </section>

          <SettingRow label="Keep existing files" hint="Skip a file that already exists at the destination instead of overwriting it."
            htmlFor="restore-keep">
            <ToggleSwitch id="restore-keep" checked={keepExisting} onChange={setKeepExisting} />
          </SettingRow>
          <p className="text-xs text-muted-foreground">Paced like the job: {pacingSummary(job.pacing)}.</p>
          {error && <p className="text-sm text-danger" role="alert" data-testid="restore-error">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" onClick={start} disabled={busy || picked.length === 0 || (!toOriginal && !dest)}>
            {busy ? "Starting..." : `Restore ${picked.length || ""}`.trim()}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
