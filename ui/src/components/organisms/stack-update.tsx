import { useEffect, useState } from "react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { checkStack, getStackFiles, goBackStack, updateStack } from "@/lib/api"
import type { StackView } from "@/lib/containers"
import { Icon, UpdateIcon } from "@/lib/icons"
import { updatable } from "@/lib/stacks"
import { toast } from "@/lib/toast"
import type { StackSubvolume } from "@/lib/types"

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

// SnapshotPicker offers a snapshot of each btrfs subvolume a stack writes
// to, before it changes. skip lists the ones the user left out.
export function SnapshotPicker({ list, skip, onSkip }: { list: StackSubvolume[]; skip: string[]; onSkip: (v: string[]) => void }) {
  if (list.length === 0) return null
  return (
    <fieldset className="flex flex-col gap-2 well px-3.5 py-3 text-sm" data-testid="snapshot-picker">
      <legend className="sr-only">Snapshot first</legend>
      <p className="text-xs text-muted-foreground">Snapshot first, to restore from in Storage, Snapshots. Files deleted later keep their space until it goes. The newest 5 stay.</p>
      {list.map((v) => (
        <label key={v.path} className="flex items-start gap-2.5">
          <input type="checkbox" checked={!skip.includes(v.path)} onChange={(e) => onSkip(e.target.checked ? skip.filter((p) => p !== v.path) : [...skip, v.path])} className="mt-0.5 size-4 accent-brand" />
          <span className="min-w-0 break-all">{v.path}{v.path === v.pool && <span className="text-xs text-warning"> the whole pool</span>}<span className="block text-xs text-muted-foreground">holds {v.folders.join(", ")}</span></span>
        </label>
      ))}
    </fieldset>
  )
}

function Confirm({ name, typed, onType }: { name: string; typed: string; onType: (v: string) => void }) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor="update-confirm">This replaces a protected container. Type <span className="font-mono">{name}</span> to go on.</Label>
      <Input id="update-confirm" value={typed} autoComplete="off" onChange={(e) => onType(e.target.value)} className="rounded-lg font-mono" />
    </div>
  )
}

// UpdateDialog picks what to update, or with back confirms going back to the
// images from before the last update.
function UpdateDialog({ s, back, onStarted, onClose }: { s: StackView; back: boolean; onStarted: () => void; onClose: () => void }) {
  const can = back ? (s.back ?? []) : updatable(s.containers)
  const [off, setOff] = useState<string[]>([])
  const [volumes, setVolumes] = useState<StackSubvolume[]>([])
  const [skip, setSkip] = useState<string[]>([])
  const [typed, setTyped] = useState("")
  const [busy, setBusy] = useState(!back)
  useEffect(() => {
    if (back) return
    let live = true
    getStackFiles(s.name).then((f) => checkStack({ name: s.name, ...f }))
      .then((c) => live && setVolumes(c.subvolumes ?? []))
      .catch((e: unknown) => live && toast.error(`Could not read the folders of ${s.name}`, said(e)))
      .finally(() => live && setBusy(false))
    return () => {
      live = false
    }
  }, [back, s.name])
  const picked = can.filter((n) => !off.includes(n))
  const guarded = s.containers.some((c) => c.protected && picked.includes(c.service ?? ""))
  async function go() {
    setBusy(true)
    try {
      const confirm = typed || undefined
      if (back) await goBackStack(s.name, confirm)
      else await updateStack(s.name, { services: picked, snapshots: volumes.map((v) => v.path).filter((p) => !skip.includes(p)), confirm })
      toast.success(back ? `Taking ${s.name} back` : `Updating ${s.name}`)
      onStarted()
    } catch (e) {
      toast.error(`Could not ${back ? "take back" : "update"} ${s.name}`, said(e))
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="update-stack">
        <DialogHeader>
          <DialogTitle>{back ? `Take ${s.name} back?` : `Update ${s.name}?`}</DialogTitle>
          <DialogDescription>
            {back ? `${can.join(", ")} will run the image from before the last update. Data the newer one changed stays changed: restore a snapshot if the old one cannot read it.`
              : "Each one picked restarts on its newer image. The old image is kept, so you can go back."}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          {!back && can.map((n) => (
            <label key={n} className="flex items-start gap-2.5 text-sm">
              <input type="checkbox" checked={!off.includes(n)} onChange={(e) => setOff(e.target.checked ? off.filter((o) => o !== n) : [...off, n])} className="mt-0.5 size-4 accent-brand" />
              <span className="min-w-0">{n}<span className="block truncate font-mono text-xs text-muted-foreground">{s.containers.find((c) => c.service === n)?.image}</span></span>
            </label>
          ))}
          <SnapshotPicker list={volumes} skip={skip} onSkip={setSkip} />
          {guarded && <Confirm name={s.name} typed={typed} onType={setTyped} />}
        </div>
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" disabled={busy || picked.length === 0 || (guarded && typed !== s.name)} onClick={() => void go()}>{back ? "Go back" : "Update"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// StackUpdates says which services have a newer image, and what can go back
// to the one before. Only a stack Cortex deployed can be updated from here.
export function StackUpdates({ s, onStarted }: { s: StackView; onStarted: () => void }) {
  const [asking, setAsking] = useState<"" | "update" | "back">("")
  const can = updatable(s.containers)
  const back = s.back ?? []
  if (can.length === 0 && back.length === 0) return null
  const ours = s.managed && !s.portainer && !s.outside
  const busy = s.job?.state === "running"
  return (
    <div className="flex flex-col gap-2 well px-3.5 py-3 text-sm" data-testid="stack-updates">
      {can.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <Icon icon={UpdateIcon} size={16} className="shrink-0 text-brand" />
          <p className="min-w-0 flex-1">A newer image is there for {can.join(", ")}.{!ours && <span className="block text-xs text-muted-foreground">{s.managed ? "Deploy the stack from here once to update it here." : "Bring the stack to Cortex to update it here."}</span>}</p>
          {ours && <Button size="sm" className="rounded-lg" disabled={busy} onClick={() => setAsking("update")}>Update</Button>}
        </div>
      )}
      {ours && back.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <p className="min-w-0 flex-1 text-xs text-muted-foreground">The image from before the last update is kept for {back.join(", ")}.</p>
          <Button size="sm" variant="outline" className="rounded-lg" disabled={busy} onClick={() => setAsking("back")}>Go back</Button>
        </div>
      )}
      {asking && (
        <UpdateDialog
          s={s} back={asking === "back"} onClose={() => setAsking("")}
          onStarted={() => {
            setAsking("")
            onStarted()
          }}
        />
      )}
    </div>
  )
}
