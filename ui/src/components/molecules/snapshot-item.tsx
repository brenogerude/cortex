import type { Snapshot } from "@/lib/types"

// SnapshotItem is a single read-only snapshot row: its path and generation.
export function SnapshotItem({ snapshot }: { snapshot: Snapshot }) {
  return (
    <div className="flex w-full items-center gap-2.5 well px-3 py-2.5">
      <span className="truncate text-sm text-foreground">{snapshot.path}</span>
      <span className="ml-auto shrink-0 text-xs text-muted-foreground num">
        Gen {snapshot.gen}
      </span>
    </div>
  )
}
