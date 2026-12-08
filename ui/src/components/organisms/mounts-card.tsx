import { useState } from "react"

import { AddButton } from "@/components/atoms/add-button"
import { CardShell } from "@/components/molecules/card-shell"
import { MountItem } from "@/components/molecules/mount-item"
import { AddMountDialog } from "@/components/organisms/add-mount-dialog"
import { UnmountDialog } from "@/components/organisms/unmount-dialog"
import type { Tone } from "@/components/atoms/status-dot"
import { remountPath, removeMount } from "@/lib/api"
import { poolName } from "@/lib/pools"
import { toast } from "@/lib/toast"
import type { CardSlot, FilesystemsData, MountsData, MountStatus } from "@/lib/types"

function summarize(mounts: MountsData["mounts"]): { tone: Tone; label: string } {
  const missing = mounts.filter((m) => m.expected && !m.mounted).length
  if (missing > 0) return { tone: "bad", label: `${missing} missing` }
  return { tone: "ok", label: "All mounted" }
}

// MountsCard lists expected mounts and live mounts made by hand, with
// mount/unmount/remove actions and a dialog to mount a standalone filesystem
// under /mnt/.
export function MountsCard({ slot, fsSlot }: { slot?: CardSlot; fsSlot?: CardSlot }) {
  const mounts = (slot?.data as MountsData | undefined)?.mounts ?? []
  const pools = (fsSlot?.data as FilesystemsData | undefined)?.filesystems ?? []
  const [adding, setAdding] = useState(false)
  const [unmounting, setUnmounting] = useState<{ path: string; pool?: string } | null>(null)

  const poolOf = (m: MountStatus) => {
    const fs = pools.find((p) => (m.uuid && p.uuid === m.uuid) || (p.mount !== "" && p.mount === m.path))
    return fs ? poolName(fs) : undefined
  }

  async function act(label: string, fn: () => Promise<{ error: string }>) {
    try {
      const res = await fn()
      if (res.error) throw new Error(res.error)
      toast.success(label)
    } catch (e) {
      toast.error(`${label} failed`, e instanceof Error ? e.message : String(e))
    }
  }

  return (
    <>
      <CardShell
        title="Mounts"
        subtitle={`${mounts.filter((m) => m.expected).length} expected - ${mounts.filter((m) => m.mounted).length} mounted`}
        status={summarize(mounts)}
        action={<AddButton label="Mount a filesystem" text="Mount" onClick={() => setAdding(true)} />}
      >
        {mounts.length === 0 ? (
          <p className="text-sm text-muted-foreground">No mounts configured.</p>
        ) : (
          mounts.map((m) => (
            <MountItem
              key={m.path}
              mount={m}
              pool={poolOf(m)}
              onUnmount={() => setUnmounting({ path: m.path, pool: poolOf(m) })}
              onMount={() => act(`Mounted ${m.path}`, () => remountPath(m.path))}
              onRemove={() => act(`Removed ${m.path}`, () => removeMount(m.path))}
            />
          ))
        )}
      </CardShell>

      <AddMountDialog open={adding} onOpenChange={setAdding} />
      {unmounting && <UnmountDialog path={unmounting.path} pool={unmounting.pool} onClose={() => setUnmounting(null)} />}
    </>
  )
}
