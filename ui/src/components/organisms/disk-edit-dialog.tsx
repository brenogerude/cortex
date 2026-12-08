import { useState } from "react"

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { NativeSelect } from "@/components/atoms/native-select"
import { updateDisk } from "@/lib/api"
import { DEFAULT_IDLE, IDLE_CHOICES, idleText, NO_PASS_THROUGH, type PowerPolicy } from "@/lib/power"
import { toast } from "@/lib/toast"
import type { DiskEntry } from "@/lib/types"
import { cn } from "@/lib/utils"

// TIMEOUT_CHOICES are the command timeouts offered (seconds; 0 = leave the
// kernel's own value alone).
const TIMEOUT_CHOICES: [string, string][] = [
  ["0", "Not managed (kernel default, 30 s)"],
  ["30", "30 s"],
  ["60", "60 s"],
  ["120", "120 s"],
  ["180", "180 s (SMR disks)"],
  ["300", "300 s"],
]

// DiskEditDialog names a disk, places it in a bay and sets its power policy. Mounted per disk (keyed)
// so its fields seed from props on open. The new view arrives over SSE, so on
// success it only closes.
export function DiskEditDialog({
  open,
  onOpenChange,
  disk,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  disk: DiskEntry
}) {
  const [alias, setAlias] = useState(disk.alias)
  const [notes, setNotes] = useState(disk.notes)
  const [tags, setTags] = useState(disk.tags.join(", "))
  const [bay, setBay] = useState(disk.bayNo ? String(disk.bayNo) : "")
  const [policy, setPolicy] = useState<PowerPolicy>(
    disk.power.policy === "spindown" || disk.power.policy === "manual" ? disk.power.policy : "always-on",
  )
  const [idle, setIdle] = useState(disk.power.idleMin || DEFAULT_IDLE)
  const [timeout, setTimeoutSec] = useState(String(disk.cmdTimeout?.chosen ?? 0))
  const [saving, setSaving] = useState(false)
  const canBind = disk.present && disk.byPath !== ""

  async function submit() {
    setSaving(true)
    try {
      const patch: Parameters<typeof updateDisk>[1] = {
        alias,
        notes,
        tags: tags.split(",").map((t) => t.trim()).filter(Boolean),
      }
      const bayNo = bay.trim() === "" ? 0 : Number(bay)
      if (canBind && bayNo !== disk.bayNo) patch.bayNo = bayNo
      if (policy !== disk.power.policy || (policy === "spindown" && idle !== disk.power.idleMin)) {
        patch.power = policy
        if (policy === "spindown") patch.idleMin = idle
      }
      if (Number(timeout) !== (disk.cmdTimeout?.chosen ?? 0)) patch.cmdTimeout = Number(timeout)
      await updateDisk(disk.id, patch)
      toast.success(`Saved ${alias}`)
      onOpenChange(false)
    } catch (e) {
      toast.error(`Could not save ${disk.alias}`, e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Edit {disk.alias}</DialogTitle>
          <DialogDescription>
            {disk.model} {disk.serial && `- S/N ${disk.serial}`}
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4 py-2">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="disk-alias">Name</Label>
            <Input id="disk-alias" value={alias} maxLength={40} onChange={(e) => setAlias(e.target.value)} className="rounded-lg" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="disk-bay">Bay slot</Label>
            <Input
              id="disk-bay"
              type="number"
              min={1}
              max={64}
              placeholder={canBind ? "not in the bay" : "attach the disk to set its slot"}
              disabled={!canBind}
              value={bay}
              onChange={(e) => setBay(e.target.value)}
              className="rounded-lg"
            />
            <p className="text-xs text-muted-foreground">
              The slot is tied to the port this disk is plugged into, so a replacement disk in the same slot keeps it.
            </p>
          </div>
          <fieldset className="flex flex-col gap-2" data-testid="power-policy">
            <legend className="mb-1.5 text-sm font-medium text-foreground">Power</legend>
            <PolicyOption
              checked={policy === "always-on"}
              onSelect={() => setPolicy("always-on")}
              title="Always on (24/7)"
              hint="For pool and always-on disks. The disk never spins down: no standby timer, APM at 254. Avoids wear from constant spin-up cycles."
            />
            <PolicyOption
              checked={policy === "spindown"}
              onSelect={() => setPolicy("spindown")}
              title="Spin down when idle"
              hint="For backup or occasional disks. The disk sleeps after the idle time below and wakes on the next access (a few seconds)."
            />
            <PolicyOption
              checked={policy === "manual"}
              onSelect={() => setPolicy("manual")}
              title="Manual / bypass"
              hint="Cortex sends no power command to this disk. For a disk or USB bridge that rejects them (no ATA pass-through), or one whose power is set elsewhere. Spin down by hand still works."
            />
            {disk.power.error.includes(NO_PASS_THROUGH) && policy !== "manual" && (
              <p className="text-xs text-warning" data-testid="bypass-hint">
                This disk rejected the last power command ({disk.power.error}). It is not retried; choose Manual / bypass to stop applying it.
              </p>
            )}
            {policy === "spindown" && (
              <div className="flex flex-wrap items-center gap-1.5 pl-1" role="group" aria-label="Idle time before spin-down">
                <span className="mr-1 text-xs text-muted-foreground">Idle time</span>
                {IDLE_CHOICES.map((m) => (
                  <button
                    key={m}
                    type="button"
                    aria-pressed={idle === m}
                    onClick={() => setIdle(m)}
                    className={cn(
                      "num rounded-lg border px-2.5 py-0.5 text-xs font-medium outline-none focus-visible:ring-3 focus-visible:ring-ring/50",
                      idle === m ? "border-ring bg-muted/60 text-foreground" : "border-input text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {idleText(m)}
                  </button>
                ))}
              </div>
            )}
            {!disk.power.supported && (
              <p className="text-xs text-muted-foreground">
                {disk.present
                  ? "This is not a spinning disk, so there is nothing to spin down; the policy is stored but not applied."
                  : "The disk is detached. The policy is applied as soon as it is attached again."}
              </p>
            )}
          </fieldset>
          <div className="flex flex-col gap-1.5" data-testid="cmd-timeout">
            <Label htmlFor="disk-timeout">Command timeout</Label>
            <NativeSelect id="disk-timeout" value={timeout} onChange={(e) => setTimeoutSec(e.target.value)}>
              {TIMEOUT_CHOICES.map(([v, label]) => (
                <option key={v} value={v}>{label}</option>
              ))}
            </NativeSelect>
            <p className="text-xs text-muted-foreground">
              How long the kernel waits for one command before it aborts and resets the disk. An SMR drive can pause
              longer than the 30 s default while it reorganizes data; behind a USB bridge that reset can hang the bridge
              and drop the disk. 180 s suits an SMR backup disk. Cortex puts it back every time the disk appears.
              {disk.present && disk.cmdTimeout?.current ? ` Now: ${disk.cmdTimeout.current} s.` : ""}
            </p>
            {disk.cmdTimeout?.error && <p className="text-xs text-warning">Could not apply it: {disk.cmdTimeout.error}</p>}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="disk-tags">Tags (comma separated)</Label>
            <Input id="disk-tags" value={tags} placeholder="primary, backup" onChange={(e) => setTags(e.target.value)} className="rounded-lg" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="disk-notes">Notes</Label>
            <textarea
              id="disk-notes"
              value={notes}
              maxLength={500}
              rows={3}
              onChange={(e) => setNotes(e.target.value)}
              className="rounded-lg border border-input bg-transparent px-2.5 py-1.5 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
            />
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">
            Cancel
          </Button>
          <Button onClick={submit} disabled={saving} className="rounded-lg">
            Save
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function PolicyOption({ checked, onSelect, title, hint }: { checked: boolean; onSelect: () => void; title: string; hint: string }) {
  return (
    <label className={cn("flex cursor-pointer gap-2.5 rounded-lg border p-3", checked ? "border-ring bg-muted/40" : "border-input transition-colors hover:bg-muted/40")}>
      <input type="radio" name="disk-power" className="mt-1" checked={checked} onChange={onSelect} aria-label={title} />
      <span>
        <span className="block text-sm font-medium text-foreground">{title}</span>
        <span className="block text-xs text-muted-foreground">{hint}</span>
      </span>
    </label>
  )
}
