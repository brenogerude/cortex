import { useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { ConfirmField } from "@/components/molecules/pool-plan"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { compareLeftover, leftovers, removeLeftover } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { DeleteIcon, Icon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Leftover, LeftoverCompare } from "@/lib/types"

const POLL_MS = 5000

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function base(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1)
}

// PoolLeftovers lists the original folders conversions kept aside on a pool
// and removes them: the server snapshots the subvolume first, then deletes
// the folder in the background, so the list polls while one is running.
export function PoolLeftovers({ mount, onChanged }: { mount: string; onChanged: () => void }) {
  const [items, setItems] = useState<Leftover[]>([])
  const [removing, setRemoving] = useState<Leftover | null>(null)

  const load = useCallback(() => {
    leftovers(mount).then((d) => setItems(d.leftovers)).catch(() => setItems([]))
  }, [mount])
  useEffect(load, [load])

  const running = items.some((l) => l.removing)
  useEffect(() => {
    if (!running) return
    const t = setInterval(load, POLL_MS)
    return () => clearInterval(t)
  }, [running, load])

  if (items.length === 0) return null
  return (
    <div className="flex flex-col gap-2 rounded-lg p-3 ring-1 ring-line" data-testid="pool-leftovers">
      <div>
        <p className="text-sm font-medium text-foreground">Originals kept from conversions</p>
        <p className="text-xs text-muted-foreground">
          Converting a folder keeps its original beside the new subvolume. They share blocks at first, but the original holds on to
          every file the subvolume later changes or deletes. Check the subvolume, then remove the original.
        </p>
      </div>
      {items.map((l) => (
        <div key={l.path} className="flex flex-wrap items-center gap-2 border-t border-line pt-2" data-testid="leftover-row">
          <div className="min-w-0 flex-1">
            <p className="truncate font-mono text-xs text-foreground" title={l.path}>{base(l.path)}</p>
            <div className="mt-1 flex flex-wrap gap-1">
              {l.subvolumeOk ? <Chip>Replaced by {base(l.subvolume)}</Chip> : <Chip tone="warn">No subvolume {base(l.subvolume)}</Chip>}
              {l.removing && <Chip tone="brand">Removing...</Chip>}
              {l.removeError && <Chip tone="bad" title={l.removeError}>Last removal failed</Chip>}
            </div>
          </div>
          <Button size="sm" variant="outline" className="rounded-lg" aria-label={`Remove ${base(l.path)}`}
            disabled={!l.subvolumeOk || l.removing} title={l.subvolumeOk ? undefined : "Its subvolume is missing, so it is left alone"}
            onClick={() => setRemoving(l)}>
            <Icon icon={DeleteIcon} size={14} /> Remove
          </Button>
        </div>
      ))}
      {removing && (
        <RemoveLeftoverDialog l={removing} onClose={() => setRemoving(null)} onDone={() => { setRemoving(null); load(); onChanged() }} />
      )}
    </div>
  )
}

function RemoveLeftoverDialog({ l, onClose, onDone }: { l: Leftover; onClose: () => void; onDone: () => void }) {
  const name = base(l.path)
  const [cmp, setCmp] = useState<LeftoverCompare | null>(null)
  const [cmpError, setCmpError] = useState("")
  const [confirm, setConfirm] = useState("")
  const [running, setRunning] = useState(false)

  useEffect(() => {
    let live = true
    compareLeftover(l.path).then((c) => live && setCmp(c)).catch((e) => live && setCmpError(errText(e)))
    return () => { live = false }
  }, [l.path])

  async function remove() {
    setRunning(true)
    try {
      const res = await removeLeftover(l.path, confirm)
      if (res.error) throw new Error(res.error)
      toast.success(`Removing ${name}`, `A snapshot of ${base(l.subvolume)} was taken first, under .snapshots/before-cleanup.`)
      onDone()
    } catch (e) {
      toast.error(`Could not remove ${name}`, errText(e))
      setRunning(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Remove {name}</DialogTitle>
          <DialogDescription>
            Deletes the original folder that {base(l.subvolume)} replaced. A read-only snapshot of {base(l.subvolume)} is taken first,
            then the folder is deleted in the background.
          </DialogDescription>
        </DialogHeader>
        <div className="rounded-lg bg-muted/40 p-3 text-xs" data-testid="leftover-compare">
          {cmpError ? (
            <p className="text-warning">Could not compare: {cmpError}</p>
          ) : !cmp ? (
            <p className="text-muted-foreground">Counting files on both sides...</p>
          ) : (
            <>
              <table className="w-full">
                <thead className="text-left text-muted-foreground">
                  <tr><th className="font-medium" /><th className="font-medium">Files and folders</th><th className="font-medium">Size</th></tr>
                </thead>
                <tbody className="num">
                  <tr><td className="pr-2 font-mono">{name}</td><td>{cmp.items}</td><td>{formatBytes(cmp.bytes)}</td></tr>
                  <tr><td className="pr-2 font-mono">{base(l.subvolume)}</td><td>{cmp.subItems}</td><td>{formatBytes(cmp.subBytes)}</td></tr>
                </tbody>
              </table>
              <p className={cmp.match ? "mt-2 text-success" : "mt-2 text-warning"} data-testid="leftover-match">
                {cmp.match
                  ? "Both sides hold the same files."
                  : `The two differ. That is expected if files changed in ${base(l.subvolume)} since the conversion; otherwise check it before removing.`}
              </p>
            </>
          )}
        </div>
        <ConfirmField name={name} value={confirm} onChange={setConfirm} />
        <DialogFooter>
          <Button variant="outline" onClick={onClose} className="rounded-lg">Cancel</Button>
          <Button variant="destructive" className="rounded-lg" disabled={confirm !== name || running} onClick={remove}>
            Remove original
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
