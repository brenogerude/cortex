import { useState } from "react"

import { Banner, ConfirmField } from "@/components/molecules/pool-plan"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { unmountPath } from "@/lib/api"
import { toast } from "@/lib/toast"

// UnmountDialog confirms an unmount. A btrfs pool needs its name typed (the
// pool manager's guard); a standalone filesystem needs one click.
export function UnmountDialog({ path, pool, onClose }: { path: string; pool?: string; onClose: () => void }) {
  const [confirm, setConfirm] = useState("")
  const [running, setRunning] = useState(false)
  const ready = !pool || confirm === pool

  async function run() {
    setRunning(true)
    try {
      const res = await unmountPath(path, pool ? confirm : "")
      if (res.error) throw new Error(res.error)
      toast.success(`Unmounted ${path}`, "Mount it again from the same card.")
      onClose()
    } catch (e) {
      toast.error(`Could not unmount ${path}`, e instanceof Error ? e.message : String(e))
    } finally {
      setRunning(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Unmount {path}</DialogTitle>
          <DialogDescription>Nothing is erased and the fstab line is kept. Shares and apps using this path stop until it is mounted again.</DialogDescription>
        </DialogHeader>
        {pool && (
          <div className="flex flex-col gap-3 text-sm">
            <Banner tone="warn" title={`${path} is btrfs pool ${pool}`} items={["The whole pool goes offline, on every member disk."]} />
            <ConfirmField name={pool} value={confirm} onChange={setConfirm} />
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} className="rounded-lg">
            Cancel
          </Button>
          <Button variant="destructive" onClick={run} disabled={!ready || running} className="rounded-lg">
            Unmount
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
