import type { CSSProperties } from "react"

import { MotionDiv } from "@/lib/motion"

import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { FilesystemItem } from "@/components/molecules/filesystem-item"
import { formatBytes } from "@/lib/format"
import type { Instance } from "@/lib/node"
import type { CardSlot, FilesystemsData } from "@/lib/types"

// StorageOverviewCard is the wide banner listing each btrfs volume on its own
// card. These disks are independent single-profile filesystems, not a pooled or
// RAID array, so there is no unified capacity and no single health flag - each
// card carries its own status. The footer only states the combined used/total
// as a sum across volumes, never a single pool bar.
//
// Layout: up to three cards share a row and split it evenly (one card fills the
// row, two split in half, three in thirds). A fourth card wraps to a new row but
// stays one-third wide, so cards never reflow width as the count grows.
// host tags the card with the machine the volumes are on.
export function StorageOverviewCard({ slot, host }: { slot?: CardSlot; host?: Instance | null }) {
  const fss = (slot?.data as FilesystemsData | undefined)?.filesystems ?? []
  const cols = Math.min(Math.max(fss.length, 1), 3)
  const usedBytes = fss.reduce((n, f) => n + f.usedBytes, 0)
  const totalBytes = fss.reduce((n, f) => n + f.totalBytes, 0)

  return (
    <MotionDiv
      initial={{ opacity: 0, y: 12 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ type: "spring", stiffness: 320, damping: 30 }}
      className="mb-4"
    >
      <Panel className="flex flex-col gap-4">
        <div className="flex items-center gap-3">
          <div>
            <h2 className="text-sm font-medium text-foreground">
              Storage
            </h2>
            <span className="text-xs text-muted-foreground">
              {fss.length} volume{fss.length === 1 ? "" : "s"}
            </span>
          </div>
          {host && (
            <StatusBadge tone={host.online ? "ok" : "bad"} className="ml-auto" title="The machine these volumes are on">
              <span data-testid="storage-host">{host.name}</span>
            </StatusBadge>
          )}
        </div>

        {fss.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            No filesystems reported.
          </p>
        ) : (
          <>
            <div
              className="grid grid-cols-1 gap-3 sm:[grid-template-columns:var(--cols)]"
              style={
                { "--cols": `repeat(${cols}, minmax(0, 1fr))` } as CSSProperties
              }
            >
              {fss.map((f) => (
                <FilesystemItem key={f.mount} fs={f} />
              ))}
            </div>
            <p className="text-xs text-muted-foreground">
              {formatBytes(usedBytes)} used of {formatBytes(totalBytes)} combined
              across {fss.length} independent volume
              {fss.length === 1 ? "" : "s"}
            </p>
          </>
        )}
      </Panel>
    </MotionDiv>
  )
}
