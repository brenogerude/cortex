import { useEffect, useState } from "react"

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
import { DiskPowerError } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { DiskPowerRequest, DiskPowerResult } from "@/lib/types"

// DiskPowerDialog spins one disk, or every disk in the bays, down. It asks the
// backend for a dry run first: when a target is a member of a mounted pool the
// whole pool must be unmounted, and that needs the pool name typed. Wake does
// not go through here (it is harmless and immediate).
export function DiskPowerDialog({
  open,
  onOpenChange,
  title,
  call,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  title: string
  call: (req: DiskPowerRequest) => Promise<DiskPowerResult>
}) {
  const [plan, setPlan] = useState<DiskPowerResult | null>(null)
  const [loadError, setLoadError] = useState("")
  const [confirm, setConfirm] = useState("")
  const [running, setRunning] = useState(false)
  const [runError, setRunError] = useState("")

  useEffect(() => {
    if (!open) return
    let live = true
    call({ action: "standby", dryRun: true, confirm: "" })
      .then((p) => live && setPlan(p))
      .catch((e) => live && setLoadError(e instanceof Error ? e.message : String(e)))
    return () => {
      live = false
    }
  }, [open, call])

  const held = (plan?.pools.length ?? 0) > 0
  const ready = plan !== null && (!held || confirm === plan.confirm)

  async function run() {
    if (!plan) return
    setRunning(true)
    setRunError("")
    try {
      const res = await call({ action: "standby", dryRun: false, confirm: held ? confirm : "" })
      const names = res.disks.map((d) => d.alias).join(", ")
      toast.success(
        `Spun down ${names}`,
        res.unmounted.length ? `Unmounted ${res.unmounted.join(", ")}. Mount it again from Storage when done.` : "The next access spins it up again.",
      )
      onOpenChange(false)
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      if (e instanceof DiskPowerError && e.result.disks.length) {
        const failed = e.result.disks.filter((d) => d.error).map((d) => `${d.alias}: ${d.error}`)
        setRunError([msg, ...failed].join(" - "))
      } else {
        setRunError(msg)
      }
    } finally {
      setRunning(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg" data-testid="disk-power-dialog">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            The platters stop and the disk stays attached. Any access spins it up again, so data is never at risk.
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3 py-1 text-sm">
          {loadError && <p className="text-danger">{loadError}</p>}
          {!plan && !loadError && <p className="text-muted-foreground">Checking pool membership...</p>}
          {plan && (
            <ul className="flex flex-col gap-1" data-testid="power-targets">
              {plan.disks.map((d) => (
                <li key={d.id} className="font-mono text-xs">
                  {d.alias} ({d.device})
                </li>
              ))}
            </ul>
          )}
          {plan && held && (
            <>
              <Banner
                tone="danger"
                title="Pool member: the entire storage pool must be unmounted first"
                items={[
                  ...plan.pools.map(
                    (p) => `${p.name} at ${p.mount} (${p.members.length} member${p.members.length === 1 ? "" : "s"}: ${p.members.join(", ")})`,
                  ),
                  "Stopping one member under a mounted pool degrades or stalls the array. The pool is unmounted (nothing is erased, fstab is kept) and its shares stop until it is mounted again.",
                ]}
              />
              <ConfirmField name={plan.confirm} value={confirm} onChange={setConfirm} />
            </>
          )}
          {runError && <p className="text-danger" data-testid="power-error">{runError}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">
            Cancel
          </Button>
          <Button variant={held ? "destructive" : "default"} onClick={run} disabled={!ready || running} className="rounded-lg">
            {held ? "Unmount pool and spin down" : "Spin down"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
