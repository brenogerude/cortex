import { useState, type ReactNode } from "react"

import { CapacityBar } from "@/components/atoms/capacity-bar"
import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import type { MenuAction } from "@/components/molecules/actions-menu"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { slotText } from "@/lib/bay"
import { formatBytes } from "@/lib/format"
import { ChevronRightIcon, DatabaseIcon, HardDriveIcon, Icon, LockIcon } from "@/lib/icons"
import { poolName } from "@/lib/pools"
import type { DiskEntry, Filesystem } from "@/lib/types"
import { PoolBalance } from "@/components/organisms/pool-balance"
import { PoolMembers } from "@/components/organisms/pool-members"
import { PoolSubvolumes } from "@/components/organisms/pool-subvolumes"

function profileText(fs: Filesystem): string {
  if (!fs.raidProfile) return fs.mount ? "Profile unknown" : "Not mounted"
  return fs.raidProfile.toUpperCase().replace(/^RAID(\d)/, "RAID $1")
}

function errorCount(fs: Filesystem): number {
  const e = fs.devErrors
  return e.read + e.write + e.flush + e.corruption + e.generation
}

// PoolItem is one btrfs pool: its name, mount point and state; what it is made
// of as chips; how full it is as a capacity bar. Warnings that need a hand
// (boot mount, stray files) stay on the card; the record (members, UUID,
// error counters), the mount point lock and every action open in a side
// sheet, with deleting the pool alone at its bottom.
export function PoolItem({
  fs,
  members,
  state,
  actions,
  onDelete,
  locked,
  locking,
  onLock,
  warnings,
}: {
  fs: Filesystem
  members: DiskEntry[]
  state: { tone: "ok" | "warn" | "idle"; label: string }
  actions: MenuAction[]
  onDelete: () => void
  locked?: boolean
  locking: boolean
  onLock?: (on: boolean) => void
  warnings: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const name = poolName(fs)
  const errs = errorCount(fs)
  const n = fs.devices.length
  return (
    <article className="flex flex-col gap-4 well p-4" data-testid="pool">
      <header className="flex items-start gap-3">
        <GlyphTile icon={DatabaseIcon} hue={fs.mount ? "green" : "ink"} size="lg" className={fs.mount ? undefined : "opacity-50"} />
        <div className="min-w-0 flex-1">
          <p className="truncate text-[15px] leading-5 font-semibold text-foreground">{name}</p>
          <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{fs.mount || "not mounted"}</p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <StatusBadge tone={state.tone} className="mr-1" compact>{state.label}</StatusBadge>
          <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${name}`} title="Members, UUID, errors, lock, actions">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>

      <div className="flex flex-wrap gap-1.5" data-testid="pool-chips">
        <Chip>{profileText(fs)}</Chip>
        <Chip icon={HardDriveIcon}>
          {n} disk{n === 1 ? "" : "s"}
          {fs.devices.length > 0 && <span className="font-mono"> - {fs.devices.map((d) => d.replace(/^\/dev\//, "")).join(", ")}</span>}
        </Chip>
        {errs > 0 && <Chip tone="bad" dot="bad">{errs} device error{errs === 1 ? "" : "s"}</Chip>}
        {locked && <Chip icon={LockIcon}>Mount point locked</Chip>}
      </div>

      {fs.totalBytes > 0 && (
        <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line">
          <CapacityBar used={fs.usedBytes} total={fs.totalBytes} free={fs.freeBytes} />
        </div>
      )}

      {fs.balanceRunning && <p className="text-xs text-warning">Balance running: {fs.balanceDetail || "in progress"}</p>}
      {warnings}

      {open && (
        <DetailSheet
          title={name}
          subtitle={[profileText(fs), fs.mount || "not mounted"].join(" - ")}
          mark={<GlyphTile icon={DatabaseIcon} hue={fs.mount ? "green" : "ink"} size="lg" />}
          badge={<StatusBadge tone={state.tone}>{state.label}</StatusBadge>}
          onClose={() => setOpen(false)}
          testId="pool-details"
        >
          {actions.length > 0 && (
            <div className="flex flex-wrap gap-2" data-testid="pool-actions">
              {actions.map((a) => (
                <Button
                  key={a.label}
                  variant="outline"
                  size="sm"
                  className="rounded-lg"
                  disabled={a.disabled}
                  aria-label={a.aria}
                  title={a.title}
                  onClick={() => {
                    setOpen(false)
                    a.run?.()
                  }}
                >
                  <Icon icon={a.icon} size={14} className={a.spin ? "animate-spin" : undefined} /> {a.label}
                </Button>
              ))}
            </div>
          )}
          {fs.totalBytes > 0 && (
            <DetailSection title="Capacity">
              <div className="well px-3.5 py-3">
                <FigureStrip className="sm:grid-cols-3">
                  <Figure label="Size" value={formatBytes(fs.totalBytes)} />
                  <Figure label="Used" value={formatBytes(fs.usedBytes)} />
                  <Figure label="Free" value={formatBytes(fs.freeBytes)} />
                </FigureStrip>
              </div>
            </DetailSection>
          )}
          {fs.mount && <PoolBalance uuid={fs.uuid} name={name} />}
          {fs.mount && <PoolSubvolumes uuid={fs.uuid} name={name} />}
          {onLock && (
            <DetailSection title="Mount point">
              <div className="flex items-center justify-between gap-3 well px-3.5 py-3" data-testid="pool-lock">
                <p className="min-w-0 text-xs text-muted-foreground">
                  Lock the mount point folder while the pool is missing, so apps cannot write to the system disk.
                </p>
                <ToggleSwitch aria-label={`Lock mount point of ${name}`} checked={!!locked} disabled={locking} onChange={onLock} />
              </div>
            </DetailSection>
          )}
          {fs.mount ? <PoolMembers uuid={fs.uuid} name={name} disks={members} /> : (
          <DetailSection title="Members">
            <DetailList>
              {fs.devices.map((dev) => {
                const d = members.find((m) => m.device === dev)
                return (
                  <DetailRow
                    key={dev}
                    k={dev.replace(/^\/dev\//, "")}
                    v={d ? [d.alias, d.bayNo > 0 ? slotText(d.bayNo) : "", d.sizeBytes > 0 ? formatBytes(d.sizeBytes) : ""].filter(Boolean).join(" - ") : dev}
                    kind={d ? "text" : "mono"}
                  />
                )
              })}
            </DetailList>
          </DetailSection>
          )}
          <DetailSection title="Identity">
            <DetailList>
              <DetailRow k="Label" v={fs.label} kind="text" />
              <DetailRow k="UUID" v={fs.uuid} />
              <DetailRow k="Profile" v={profileText(fs)} kind="text" />
              <DetailRow k="Boot mount" v={fs.bootMount || "no fstab line"} />
            </DetailList>
          </DetailSection>
          <DetailSection title="Device errors">
            <DetailList>
              <DetailRow k="Read" v={fs.devErrors.read} kind="num" />
              <DetailRow k="Write" v={fs.devErrors.write} kind="num" />
              <DetailRow k="Flush" v={fs.devErrors.flush} kind="num" />
              <DetailRow k="Corruption" v={fs.devErrors.corruption} kind="num" />
              <DetailRow k="Generation" v={fs.devErrors.generation} kind="num" />
            </DetailList>
          </DetailSection>
          <DangerZone
            actions={[{
              label: "Delete pool",
              aria: `Delete pool ${name}`,
              onClick: () => {
                setOpen(false)
                onDelete()
              },
            }]}
            testId="pool-danger"
          >
            Deleting the pool unmounts it and erases all {n} of its disks. You review the plan and confirm by name before anything runs.
          </DangerZone>
        </DetailSheet>
      )}
    </article>
  )
}
