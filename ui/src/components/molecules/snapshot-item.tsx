import { Chip } from "@/components/atoms/chip"
import { ChevronRightIcon, Icon } from "@/lib/icons"
import type { Snapshot } from "@/lib/types"

// SnapshotItem is a single read-only snapshot row: its path, the policy that
// made it (when one did) and its generation. With onOpen it is a button that
// opens the snapshot's files.
export function SnapshotItem({ snapshot, policy, onOpen }: { snapshot: Snapshot; policy?: string; onOpen?: () => void }) {
  const body = (
    <>
      <span className="min-w-0 truncate font-mono text-xs text-foreground">{snapshot.path}</span>
      {policy && <Chip className="ml-auto shrink-0">{policy}</Chip>}
      <Chip className={policy ? "shrink-0 num" : "ml-auto shrink-0 num"}>gen {snapshot.gen}</Chip>
      {onOpen && <Icon icon={ChevronRightIcon} size={14} className="shrink-0 text-muted-foreground" />}
    </>
  )
  if (!onOpen) return <div className="flex w-full items-center gap-2.5 well px-3 py-2.5">{body}</div>
  return (
    <button type="button" onClick={onOpen} aria-label={`Browse ${snapshot.path}`}
      className="flex w-full items-center gap-2.5 well px-3 py-2.5 text-left outline-none transition-colors hover:ring-ring focus-visible:ring-3 focus-visible:ring-ring/50">
      {body}
    </button>
  )
}
