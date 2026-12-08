import { useState } from "react"

import { Banner, ConfirmField, PlanView } from "@/components/molecules/pool-plan"
import { DiskChoice } from "@/components/organisms/pool-create-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { useCandidates, usePoolFlow } from "@/hooks/use-pool-flow"
import { addPoolDevice } from "@/lib/api"
import { poolName } from "@/lib/pools"
import { toast } from "@/lib/toast"
import type { Filesystem } from "@/lib/types"
import { cn } from "@/lib/utils"

// CONVERT_RISKS is shown the moment conversion is picked, before any review,
// so nobody reaches the confirm step without having seen it.
const CONVERT_RISKS = [
  "Every block on every disk is rewritten. Expect many hours to days of continuous heavy I/O; the pool stays usable but slow.",
  "Make sure you have a current backup of what matters before you start.",
  "Keep the server on a UPS: a power cut or a second disk failure during the conversion can lose the pool.",
  "Metadata moves to RAID 1C3 too, so once finished the pool survives 2 failed disks.",
]

// PoolExpandDialog adds one disk to a RAID 5/6 pool and asks what to do with
// the new space: extend (restripe, same profile) or convert RAID 5 to RAID 6.
// There is no way to take a disk out here: only the whole pool can be deleted.
export function PoolExpandDialog({ fs, open, onOpenChange }: { fs: Filesystem; open: boolean; onOpenChange: (v: boolean) => void }) {
  const { list, error: loadError } = useCandidates(open)
  const [diskId, setDiskId] = useState("")
  const [mode, setMode] = useState<"extend" | "convert">("extend")
  const [wipe, setWipe] = useState(false)
  const [confirm, setConfirm] = useState("")
  const flow = usePoolFlow((dryRun, c) => addPoolDevice(fs.uuid, { diskId, mode, eraseExistingData: wipe, dryRun, confirm: c }))

  const profile = fs.raidProfile.toUpperCase()
  const canConvert = profile === "RAID5" && fs.devices.length + 1 >= 4
  const disk = list?.find((c) => c.diskId === diskId)
  const holds = (disk?.existing.length ?? 0) > 0
  const ready = !!disk && (!holds || wipe) && (mode === "extend" || canConvert)

  async function run() {
    if (await flow.execute(confirm)) toast.success(`Disk added to ${poolName(fs)}; the balance runs in the background`)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Add a disk to {poolName(fs)}</DialogTitle>
          <DialogDescription>
            {profile.replace("RAID", "RAID ")} - {fs.devices.length} disks - mounted at {fs.mount}
          </DialogDescription>
        </DialogHeader>

        {flow.stage === "form" && (
          <div className="flex flex-col gap-4 py-1">
            <div className="flex flex-col gap-1.5">
              <p className="text-sm font-medium text-foreground">New disk</p>
              {loadError && <p className="text-xs text-danger">{loadError}</p>}
              {!list && !loadError && <p className="text-xs text-muted-foreground">Reading disks...</p>}
              {list?.map((c) => (
                <DiskChoice key={c.diskId} c={c} type="radio" checked={diskId === c.diskId} onChange={() => setDiskId(c.diskId)} />
              ))}
            </div>
            {holds && disk && (
              <>
                <Banner
                  tone="danger"
                  title="Disk contains existing data/filesystem. Are you sure you want to proceed and erase all contents?"
                  items={[`${disk.alias} (${disk.device}): ${disk.existing.join(", ")}`]} />
                <label className="flex items-center gap-2 text-sm font-medium text-danger">
                  <input type="checkbox" checked={wipe} onChange={(e) => setWipe(e.target.checked)} aria-label="Wipe and overwrite data" />
                  Wipe and overwrite data on this disk
                </label>
              </>
            )}

            <fieldset className="flex flex-col gap-2">
              <legend className="mb-1.5 text-sm font-medium text-foreground">What should the new disk do?</legend>
              <label className={cn("flex cursor-pointer gap-2.5 rounded-lg border p-3", mode === "extend" ? "border-ring bg-muted/40" : "border-input transition-colors hover:bg-muted/40")}>
                <input type="radio" name="pool-mode" className="mt-1" checked={mode === "extend"} onChange={() => setMode("extend")} aria-label="Extend capacity" />
                <span>
                  <span className="block text-sm font-medium text-foreground">Extend capacity</span>
                  <span className="block text-xs text-muted-foreground">
                    Keep {profile.replace("RAID", "RAID ")} and restripe existing data across all disks for more usable space.
                  </span>
                </span>
              </label>
              {profile === "RAID5" && (
                <label
                  className={cn(
                    "flex gap-2.5 rounded-lg border p-3",
                    mode === "convert" ? "border-danger/25 bg-danger/5" : "border-input",
                    canConvert ? "cursor-pointer" : "cursor-not-allowed opacity-50",
                    canConvert && mode !== "convert" && "transition-colors hover:bg-muted/40",
                  )}
                >
                  <input
                    type="radio"
                    name="pool-mode"
                    className="mt-1"
                    disabled={!canConvert}
                    checked={mode === "convert"}
                    onChange={() => setMode("convert")}
                    aria-label="Convert to RAID 6"
                  />
                  <span>
                    <span className="block text-sm font-medium text-foreground">Convert to RAID 6</span>
                    <span className="block text-xs text-muted-foreground">
                      {canConvert ? "Use the new disk for a second parity: survives 2 failed disks." : "RAID 6 needs at least 4 disks in the pool."}
                    </span>
                  </span>
                </label>
              )}
            </fieldset>
            {mode === "convert" && <Banner tone="danger" title="Conversion is long and stressful for every disk" items={CONVERT_RISKS} />}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        {flow.stage !== "form" && flow.plan && (
          <div className="flex flex-col gap-3 py-1">
            <Banner tone={mode === "convert" || holds ? "danger" : "warn"} title="Before you continue" items={flow.plan.warnings} />
            <PlanView plan={flow.plan} />
            {flow.stage === "review" && <ConfirmField name={flow.plan.confirm} value={confirm} onChange={setConfirm} />}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        <DialogFooter>
          {flow.stage === "form" && (
            <>
              <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
              <Button onClick={flow.review} disabled={!ready || flow.busy} className="rounded-lg">Review plan</Button>
            </>
          )}
          {flow.stage === "review" && (
            <>
              <Button variant="outline" onClick={flow.back} className="rounded-lg">Back</Button>
              <Button variant="destructive" onClick={run} disabled={flow.busy || confirm !== flow.plan?.confirm} className="rounded-lg">
                {flow.busy ? "Working..." : mode === "convert" ? "Add disk and convert" : "Add disk and extend"}
              </Button>
            </>
          )}
          {flow.stage === "done" && <Button onClick={() => onOpenChange(false)} className="rounded-lg">Close</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
