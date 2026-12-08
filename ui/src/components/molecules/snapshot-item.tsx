import { Chip } from "@/components/atoms/chip"
import type { Snapshot } from "@/lib/types"

// SnapshotItem is a single read-only snapshot row: its path and generation.
export function SnapshotItem({ snapshot }: { snapshot: Snapshot }) {
  return (
    <div className="flex w-full items-center gap-2.5 well px-3 py-2.5">
      <span className="min-w-0 truncate font-mono text-xs text-foreground">{snapshot.path}</span>
      <Chip className="ml-auto shrink-0 num">gen {snapshot.gen}</Chip>
    </div>
  )
}
