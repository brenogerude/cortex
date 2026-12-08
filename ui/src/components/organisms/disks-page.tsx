import { useOutletContext } from "react-router-dom"

import { RefreshButton } from "@/components/molecules/refresh-button"
import { DisksCard } from "@/components/organisms/disks-card"
import type { State } from "@/lib/types"

// DisksPage is the physical layer: the disk registry in hardware order (names keyed
// to the disk's WWN/serial, bays keyed to the port), each disk carrying its own
// SMART summary. Volumes (scrub, snapshots, mounts) stay on StoragePage.
export function DisksPage() {
  const { state } = useOutletContext<{ state: State | null }>()
  const cards = state?.cards ?? {}
  return (
    <div className="flex flex-col gap-4">
      <RefreshButton lastRun={cards.disks?.lastRun} />
      <DisksCard slot={cards.disks} />
    </div>
  )
}
