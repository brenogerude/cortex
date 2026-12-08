import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { DatabaseIcon, FolderIcon } from "@/lib/icons"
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
      <header className="flex items-center gap-3">
        <GlyphTile icon={FolderIcon} hue={ok ? "blue" : "ink"} size="md" className={ok ? undefined : "opacity-50"} />
        <p className="min-w-0 flex-1 truncate font-mono text-sm font-semibold text-foreground">{mount.path}</p>
        <StatusBadge tone={ok ? "ok" : "bad"} className="shrink-0" compact>{ok ? "Mounted" : "Missing"}</StatusBadge>
      </header>
      <div className="flex flex-wrap gap-1.5">
        {ok && mount.device && <Chip mono>{mount.device.replace(/^\/dev\//, "")}</Chip>}
        {ok && mount.fstype && <Chip>{mount.fstype}</Chip>}
        {pool && <Chip icon={DatabaseIcon} tone="brand">pool {pool}</Chip>}
        {!mount.expected && <Chip tone="warn" title="It will not come back after a reboot">Mounted by hand, not in fstab</Chip>}
        {!ok && <Chip tone="bad">Not mounted</Chip>}
      </div>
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
