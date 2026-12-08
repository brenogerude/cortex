import { useOutletContext } from "react-router-dom"

import { RefreshButton } from "@/components/molecules/refresh-button"
import { PoolsCard } from "@/components/organisms/pools-card"
import { ScrubCard } from "@/components/organisms/scrub-card"
import { SnapshotsCard } from "@/components/organisms/snapshots-card"
import { MountsCard } from "@/components/organisms/mounts-card"
import type { State } from "@/lib/types"

// StoragePage is the Control Panel home for the btrfs volume domain: pools,
// scrub, snapshots, mounts. Physical disks live on DisksPage. Cards read their slot
// from the shared State handed down through the Control Panel outlet.
export function StoragePage() {
  const { state } = useOutletContext<{ state: State | null }>()
  const cards = state?.cards ?? {}

  return (
    <div className="flex flex-col gap-4">
      <RefreshButton lastRun={cards.filesystems?.lastRun} />
      <PoolsCard slot={cards.filesystems} disksSlot={cards.disks} />
      <div className="columns-1 gap-4 sm:columns-2 [&>*]:mb-4 [&>*]:break-inside-avoid">
      <ScrubCard slot={cards.scrub} fsSlot={cards.filesystems} />
      <SnapshotsCard slot={cards.snapshots} />
      <MountsCard slot={cards.mounts} fsSlot={cards.filesystems} />
      </div>
    </div>
  )
}
