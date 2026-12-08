import { useEffect, useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { FormField } from "@/components/molecules/form-field"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { mountCandidates, mountDevice } from "@/lib/api"
import { MOUNT_NAME_RE } from "@/lib/mounts"
import { toast } from "@/lib/toast"
import type { MountCandidate } from "@/lib/types"

function candidateText(c: MountCandidate): string {
  const id = `${c.device} - ${c.fstype}${c.label ? ` "${c.label}"` : ""}`
  return c.eligible ? id : `${id} (unavailable: ${c.reason})`
}

// AddMountDialog mounts a filesystem at /mnt/<name>. The /mnt/ prefix is fixed
// text, only the folder name is typed. Devices the backend refuses (btrfs pool
// members, the system disk, already mounted) are listed but disabled with the
// reason, so the guard is visible before anything is tried.
export function AddMountDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const [cands, setCands] = useState<MountCandidate[] | null>(null)
  const [loadError, setLoadError] = useState("")
  const [device, setDevice] = useState("")
  const [name, setName] = useState("")
  const [persist, setPersist] = useState(true)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (!open) return
    let live = true
    setCands(null)
    setLoadError("")
    mountCandidates()
      .then((r) => {
        if (!live) return
        setCands(r.candidates)
        setDevice((d) => d || r.candidates.find((c) => c.eligible)?.device || "")
      })
      .catch((e) => live && setLoadError(e instanceof Error ? e.message : String(e)))
    return () => {
      live = false
    }
  }, [open])

  const eligible = cands?.filter((c) => c.eligible) ?? []
  const blocked = cands?.filter((c) => !c.eligible) ?? []
  const nameOk = MOUNT_NAME_RE.test(name)
  const valid = nameOk && eligible.some((c) => c.device === device)

  async function submit() {
    setSaving(true)
    try {
      const res = await mountDevice({ name, device, persist })
      if (res.error) throw new Error(res.error)
      toast.success(`Mounted ${device} at /mnt/${name}`)
      onOpenChange(false)
    } catch (e) {
      toast.error(`Could not mount ${device}`, e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Mount a filesystem</DialogTitle>
          <DialogDescription>Mount a standalone disk or partition under /mnt/. Btrfs pools are mounted from the Pools card.</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4 py-2">
          <FormField
            id="mount-device"
            label="Filesystem"
            hint={
              loadError ? (
                <span className="text-danger">{loadError}</span>
              ) : cands && eligible.length === 0 ? (
                "No filesystem can be mounted right now."
              ) : undefined
            }
          >
            <NativeSelect id="mount-device" value={device} disabled={eligible.length === 0} onChange={(e) => setDevice(e.target.value)}>
              {!cands && <option value="">Reading disks...</option>}
              {eligible.map((c) => (
                <option key={c.device} value={c.device}>
                  {candidateText(c)}
                </option>
              ))}
              {blocked.map((c) => (
                <option key={c.device} value={c.device} disabled>
                  {candidateText(c)}
                </option>
              ))}
            </NativeSelect>
          </FormField>

          {blocked.length > 0 && (
            <ul className="flex flex-col gap-1 well px-3 py-2.5 text-xs text-muted-foreground" data-testid="mount-blocked">
              {blocked.map((c) => (
                <li key={c.device}>
                  <span className="font-mono text-foreground">{c.device}</span>: {c.reason}
                </li>
              ))}
            </ul>
          )}

          <FormField
            id="mount-name"
            label="Mount point"
            hint={name !== "" && !nameOk ? <span className="text-danger">Letters, digits, '.', '_' or '-' only; no slashes.</span> : "A folder of this name is created under /mnt/."}
          >
            <div className="flex h-8 w-full items-stretch overflow-hidden rounded-lg border border-input focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/50">
              <span className="flex items-center border-r border-input bg-muted/50 px-2.5 font-mono text-sm text-muted-foreground select-none" data-testid="mount-prefix">
                /mnt/
              </span>
              <input
                id="mount-name"
                value={name}
                maxLength={64}
                placeholder="Backup"
                onChange={(e) => setName(e.target.value.replace(/\//g, ""))}
                className="min-w-0 flex-1 bg-transparent px-2 font-mono text-sm outline-none"
              />
            </div>
          </FormField>

          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={persist} onChange={(e) => setPersist(e.target.checked)} />
            Mount again after a reboot (adds a nofail line to /etc/fstab)
          </label>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">
            Cancel
          </Button>
          <Button onClick={submit} disabled={!valid || saving} className="rounded-lg">
            Mount
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
