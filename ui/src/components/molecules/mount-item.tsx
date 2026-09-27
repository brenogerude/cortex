import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { managedPath } from "@/lib/mounts"
import type { MountStatus } from "@/lib/types"

// MountItem shows one mount, whether it is present, and the actions that fit
// its state: Unmount when mounted; Mount and Remove when not. A mount made by
// hand (no fstab line) is marked so: it will not come back after a reboot.
export function MountItem({
  mount,
  pool,
  onUnmount,
  onMount,
  onRemove,
}: {
  mount: MountStatus
  pool?: string
  onUnmount?: () => void
  onMount?: () => void
  onRemove?: () => void
}) {
  const ok = mount.mounted
  const managed = managedPath(mount.path)
  return (
    <div className="flex flex-col gap-3 well p-4" data-testid="mount-item">
      <header className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <p className="truncate text-sm font-medium text-foreground">{mount.path}</p>
          <p className="mt-0.5 truncate text-xs text-muted-foreground">
            {ok ? `${mount.device} - ${mount.fstype}` : "not mounted"}
            {pool ? ` - btrfs pool ${pool}` : ""}
            {!mount.expected && " - mounted by hand, not in fstab"}
          </p>
        </div>
        <StatusBadge tone={ok ? "ok" : "bad"} className="shrink-0">{ok ? "Mounted" : "Missing"}</StatusBadge>
      </header>
      {managed && (
        <div className="flex justify-end gap-1.5">
          {ok && onUnmount && (
            <Button size="sm" variant="outline" onClick={onUnmount} className="rounded-lg" aria-label={`Unmount ${mount.path}`}>
              Unmount
            </Button>
          )}
          {!ok && onMount && mount.uuid && (
            <Button size="sm" variant="outline" onClick={onMount} className="rounded-lg" aria-label={`Mount ${mount.path}`}>
              Mount
            </Button>
          )}
          {!ok && onRemove && !pool && (
            <Button size="sm" variant="ghost" onClick={onRemove} className="rounded-lg text-danger" aria-label={`Remove ${mount.path}`}>
              Remove
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
