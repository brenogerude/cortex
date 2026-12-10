import { useCallback, useEffect, useState } from "react"

import { AddButton } from "@/components/atoms/add-button"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { type MenuAction } from "@/components/molecules/actions-menu"
import { CardShell } from "@/components/molecules/card-shell"
import { PoolItem } from "@/components/molecules/pool-item"
import { PoolCreateDialog } from "@/components/organisms/pool-create-dialog"
import { PoolDeleteDialog } from "@/components/organisms/pool-delete-dialog"
import { PoolExpandDialog } from "@/components/organisms/pool-expand-dialog"
import { Button } from "@/components/ui/button"
import { formatBytes } from "@/lib/format"
import { fixBootMount, getPoolLocks, mountPool, setPoolLock } from "@/lib/api"
import { poolName } from "@/lib/pools"
import { toast } from "@/lib/toast"
import { HardDriveIcon, PlusIcon } from "@/lib/icons"
import type { CardSlot, DisksData, Filesystem, FilesystemsData } from "@/lib/types"

function expandable(fs: Filesystem): boolean {
  const p = fs.raidProfile.toUpperCase()
  return fs.mount !== "" && !fs.balanceRunning && (p === "RAID1" || p === "RAID5" || p === "RAID6")
}

// Totals is the one-line read of every pool: how many are mounted, and the
// space they hold together.
function Totals({ pools }: { pools: Filesystem[] }) {
  const mounted = pools.filter((p) => p.mount).length
  const total = pools.reduce((n, p) => n + p.totalBytes, 0)
  const used = pools.reduce((n, p) => n + p.usedBytes, 0)
  const free = pools.reduce((n, p) => n + p.freeBytes, 0)
  const pct = total > 0 ? Math.round((used / total) * 100) : 0
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="pool-totals">
      <FigureStrip>
        <Figure label="Pools" value={String(pools.length)} sub={mounted === pools.length ? "all mounted" : `${pools.length - mounted} offline`} tone={mounted === pools.length ? "ok" : "warn"} />
        <Figure label="Capacity" value={total > 0 ? formatBytes(total) : "-"} sub="usable, after RAID" />
        <Figure label="Used" value={total > 0 ? formatBytes(used) : "-"} sub={total > 0 ? `${pct}% of capacity` : undefined} tone={pct >= 90 ? "bad" : pct >= 75 ? "warn" : "ok"} />
        <Figure label="Free" value={total > 0 ? formatBytes(free) : "-"} />
      </FigureStrip>
    </div>
  )
}

// PoolsCard lists btrfs pools and is where pools are created, grown and
// deleted. A pool's disks are listed but never removable one by one.
export function PoolsCard({ slot, disksSlot }: { slot?: CardSlot; disksSlot?: CardSlot }) {
  // mounting names the pool whose mount is in flight: spinning sleeping disks
  // up can take a while, so the button shows progress instead of nothing.
  const [mounting, setMounting] = useState<string | null>(null)
  // stray: the pool whose mount was refused because apps wrote files into
  // its empty mount point while it was missing, with the server's reason.
  const [stray, setStray] = useState<{ uuid: string; reason: string } | null>(null)
  const [fixing, setFixing] = useState<string | null>(null)
  // locks: the pools whose mount point lock is on; null until loaded.
  const [locks, setLocks] = useState<Record<string, boolean> | null>(null)
  const [locking, setLocking] = useState<string | null>(null)
  const loadLocks = useCallback(() => {
    getPoolLocks().then(setLocks).catch(() => setLocks(null))
  }, [])
  useEffect(() => loadLocks(), [loadLocks])
  // toggleLock locks (or unlocks) the pool's mount point folder, so apps
  // cannot write to the system disk while the pool is missing.
  async function toggleLock(fs: Filesystem, on: boolean) {
    setLocking(fs.uuid)
    try {
      const res = await setPoolLock(fs.uuid, on)
      if (res.error) throw new Error(res.error)
      toast.success(`Mount point of ${poolName(fs)} ${on ? "locked" : "unlocked"}`)
    } catch (e) {
      toast.error(`Could not ${on ? "lock" : "unlock"} the mount point of ${poolName(fs)}`, e instanceof Error ? e.message : String(e))
    } finally {
      setLocking(null)
      loadLocks()
    }
  }
  // mount brings back an unmounted pool at its fstab mount point, or at
  // /mnt/<name> when it has no fstab line. The server locks the emptied mount
  // point; recover moves stray files into the pool instead of refusing.
  async function mount(fs: Filesystem, recover = false) {
    setMounting(fs.uuid)
    try {
      const res = await mountPool(fs.uuid, recover)
      if (res.error) throw new Error(res.error)
      setStray(null)
      toast.success(`Mounted ${poolName(fs)}`, res.warnings?.join(" ") || undefined)
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      if (!recover && msg.includes("were written into")) setStray({ uuid: fs.uuid, reason: msg })
      else toast.error(`Could not mount ${poolName(fs)}`, msg)
    } finally {
      setMounting(null)
    }
  }
  // fixBoot sets the pool's /etc/fstab options to Cortex's standard, so the
  // next boot waits long enough for its USB disks.
  async function fixBoot(fs: Filesystem) {
    setFixing(fs.uuid)
    try {
      const res = await fixBootMount(fs.uuid)
      if (res.error) throw new Error(res.error)
      toast.success(`Boot mount of ${poolName(fs)} fixed`, "It waits up to 180 s for its disks at the next boot.")
    } catch (e) {
      toast.error(`Could not fix the boot mount of ${poolName(fs)}`, e instanceof Error ? e.message : String(e))
    } finally {
      setFixing(null)
    }
  }
  const pools = (slot?.data as FilesystemsData | undefined)?.filesystems ?? []
  const disks = (disksSlot?.data as DisksData | undefined)?.disks ?? []
  const [creating, setCreating] = useState(false)
  const [expanding, setExpanding] = useState<Filesystem | null>(null)
  const [deleting, setDeleting] = useState<Filesystem | null>(null)

  // Disks leave a pool only with the whole pool, so there is no remove-disk
  // action here.
  function poolActions(fs: Filesystem): MenuAction[] {
    const name = poolName(fs)
    const out: MenuAction[] = []
    if (!fs.mount) out.push({ label: "Mount", aria: `Mount pool ${name}`, icon: HardDriveIcon, run: () => void mount(fs), disabled: mounting !== null, spin: mounting === fs.uuid })
    if (expandable(fs)) out.push({ label: "Add disk", aria: `Add disk to ${name}`, icon: PlusIcon, run: () => setExpanding(fs) })
    return out
  }

  return (
    <CardShell
      title="Pools"
      subtitle={`${pools.length} btrfs pool${pools.length === 1 ? "" : "s"}`}
      action={
        <AddButton label="Create pool" text="New pool" onClick={() => setCreating(true)} />
      }
    >
      {pools.length === 0 && <p className="text-sm text-muted-foreground">No btrfs pools found.</p>}
      {pools.length > 0 && <Totals pools={pools} />}
      <div className="flex flex-col gap-3">
        {pools.map((fs) => (
          <PoolItem
            key={fs.uuid}
            fs={fs}
            members={disks.filter((d) => d.present && fs.devices.includes(d.device))}
            state={{
              tone: fs.balanceRunning || mounting === fs.uuid ? "warn" : fs.mount ? "ok" : "idle",
              label: fs.balanceRunning ? "Balancing" : mounting === fs.uuid ? "Mounting..." : fs.mount ? "Mounted" : "Offline",
            }}
            actions={poolActions(fs)}
            onDelete={() => setDeleting(fs)}
            locked={locks?.[fs.uuid]}
            locking={locking !== null}
            onLock={locks !== null ? (v) => void toggleLock(fs, v) : undefined}
            warnings={
              <>
                {fs.bootMountStale && (
                  <div className="flex flex-wrap items-center justify-between gap-2 anim-attention rounded-lg bg-attention-soft p-2.5" data-testid="boot-mount-stale">
                    <p className="min-w-0 text-xs text-warning">
                      Its boot mount may give up before the disks appear (<span className="font-mono">{fs.bootMount}</span>), leaving it unmounted after a restart.
                    </p>
                    <Button size="sm" variant="outline" onClick={() => fixBoot(fs)} disabled={fixing !== null} className="rounded-lg" aria-label={`Fix boot mount of ${poolName(fs)}`}>
                      {fixing === fs.uuid ? "Fixing..." : "Fix boot mount"}
                    </Button>
                  </div>
                )}
                {stray?.uuid === fs.uuid && !fs.mount && (
                  <div className="flex flex-wrap items-center justify-between gap-2 anim-attention rounded-lg bg-attention-soft p-2.5" data-testid="pool-stray">
                    <p className="min-w-0 text-xs text-danger">{stray.reason}</p>
                    <Button size="sm" variant="outline" onClick={() => mount(fs, true)} disabled={mounting !== null} className="rounded-lg" aria-label={`Recover files and mount pool ${poolName(fs)}`}>
                      Move them into the pool and mount
                    </Button>
                  </div>
                )}
              </>
            }
          />
        ))}
      </div>

      {creating && <PoolCreateDialog open onOpenChange={(v) => !v && setCreating(false)} />}
      {expanding && <PoolExpandDialog key={expanding.uuid} fs={expanding} open onOpenChange={(v) => !v && setExpanding(null)} />}
      {deleting && <PoolDeleteDialog key={deleting.uuid} fs={deleting} open onOpenChange={(v) => !v && setDeleting(null)} />}
    </CardShell>
  )
}
