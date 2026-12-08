import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Button } from "@/components/ui/button"
import { forgetDisk } from "@/lib/api"
import { relativeTime } from "@/lib/format"
import { toast } from "@/lib/toast"
import type { DiskEntry } from "@/lib/types"

// DiskForgetDialog confirms dropping a detached disk from the registry. Only
// the saved record goes (name, notes, tags, power policy); nothing on any disk
// is touched, and the disk is listed again as new if it is ever plugged back.
export function DiskForgetDialog({
  open,
  onOpenChange,
  disk,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  disk: DiskEntry
}) {
  async function confirm() {
    try {
      await forgetDisk(disk.id)
      toast.success(`Forgot ${disk.alias}`)
      onOpenChange(false)
    } catch (e) {
      toast.error(`Could not forget ${disk.alias}`, e instanceof Error ? e.message : String(e))
    }
  }

  const seen = disk.lastSeen ? `last seen ${relativeTime(disk.lastSeen)}` : "never seen"
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Forget {disk.alias}?</DialogTitle>
          <DialogDescription>
            {disk.model || "Unknown model"}{disk.serial ? `, S/N ${disk.serial}` : ""}, {seen}. Its name, notes, tags and power
            policy are removed from the disk list. No data on any disk is touched. If it is attached again it shows up as a new disk.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">
            Cancel
          </Button>
          <Button variant="destructive" onClick={confirm} className="rounded-lg">
            Forget
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
