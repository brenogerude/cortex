import { CardShell } from "@/components/molecules/card-shell"
import { SnapshotItem } from "@/components/molecules/snapshot-item"
import type { CardSlot, SnapshotsData } from "@/lib/types"

// Snapshots can be numerous; show the newest handful and note the remainder.
const VISIBLE = 6

export function SnapshotsCard({ slot }: { slot?: CardSlot }) {
  const data = slot?.data as SnapshotsData | undefined
  const snapshots = data?.snapshots ?? []
  const count = data?.count ?? snapshots.length
  const shown = snapshots.slice(0, VISIBLE)
  const hidden = Math.max(0, count - shown.length)

  return (
    <CardShell
      title="Snapshots"
      subtitle={`${count} total`}
      status={{ tone: "ok", label: `${count}` }}
    >
      {shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">No snapshots.</p>
      ) : (
        <>
          {shown.map((s) => (
            <SnapshotItem key={s.id} snapshot={s} />
          ))}
          {hidden > 0 && (
            <p className="pt-0.5 text-center text-xs text-muted-foreground">
              + {hidden} more
            </p>
          )}
        </>
      )}
    </CardShell>
  )
}
