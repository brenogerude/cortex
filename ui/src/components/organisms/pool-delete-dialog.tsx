import { useEffect, useState } from "react"

import { Banner, ConfirmField, PlanView } from "@/components/molecules/pool-plan"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { usePoolFlow } from "@/hooks/use-pool-flow"
import { deletePool } from "@/lib/api"
import { poolName } from "@/lib/pools"
import { toast } from "@/lib/toast"
import type { Filesystem } from "@/lib/types"

// PoolDeleteDialog is the only way a disk leaves a pool: the whole pool goes.
// It opens straight on the plan (unmount, erase members, drop the fstab line).
export function PoolDeleteDialog({ fs, open, onOpenChange }: { fs: Filesystem; open: boolean; onOpenChange: (v: boolean) => void }) {
  const [confirm, setConfirm] = useState("")
  const flow = usePoolFlow((dryRun, c) => deletePool(fs.uuid, { dryRun, confirm: c }))
  const { review, stage } = flow

  useEffect(() => {
    if (open && stage === "form") void review()
    // review once per open; the flow object changes every render
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  async function run() {
    if (await flow.execute(confirm)) toast.success(`Pool ${poolName(fs)} deleted`)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Delete pool {poolName(fs)}</DialogTitle>
          <DialogDescription>Destroys the pool and erases all {fs.devices.length} of its disks.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3 py-1">
          {flow.plan && <Banner tone="danger" title="This cannot be undone" items={flow.plan.warnings} />}
          {flow.plan && <PlanView plan={flow.plan} />}
          {!flow.plan && !flow.error && <p className="text-sm text-muted-foreground">Preparing the plan...</p>}
          {flow.stage === "review" && flow.plan && <ConfirmField name={flow.plan.confirm} value={confirm} onChange={setConfirm} />}
          {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
        </div>
        <DialogFooter>
          {flow.stage !== "done" ? (
            <>
              <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
              <Button
                variant="destructive"
                onClick={run}
                disabled={flow.stage !== "review" || flow.busy || confirm !== flow.plan?.confirm}
                className="rounded-lg"
              >
                {flow.busy ? "Deleting..." : "Delete pool"}
              </Button>
            </>
          ) : (
            <Button onClick={() => onOpenChange(false)} className="rounded-lg">Close</Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
