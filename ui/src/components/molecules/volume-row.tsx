import { useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { busLabel, mediaLabel } from "@/lib/disk"
import { formatBytes } from "@/lib/format"
import { ChevronRightIcon, HardDriveIcon, Icon } from "@/lib/icons"
import { fillTone, usedPct, volumeErrors } from "@/lib/overview"
import type { Filesystem } from "@/lib/types"
import { cn } from "@/lib/utils"

const FILL = { ok: "bg-brand", warn: "bg-warning", bad: "bg-danger" } as const

// VolumeRow is one storage volume on the dashboard: its mount, RAID profile
// and disk count, how full it is as a thick bar, and its own health. The
// chevron opens the sheet with the backing disks and the error counters.
export function VolumeRow({ fs }: { fs: Filesystem }) {
  const [open, setOpen] = useState(false)
  const pct = usedPct(fs)
  const errors = volumeErrors(fs)
  const disks = fs.disks.length || fs.devices.length
  const devices = fs.disks.length ? fs.disks.map((d) => d.device) : fs.devices.map((d) => d.replace("/dev/", ""))
  const name = fs.label || fs.mount
  const badge = (
    <StatusBadge tone={errors ? "bad" : "ok"} compact>{errors ? "Errors" : "Healthy"}</StatusBadge>
  )

  return (
    <li className="flex flex-col gap-3 py-4 first:pt-0 last:pb-0" data-testid="volume-row">
      <div className="flex items-center gap-3">
        <GlyphTile icon={HardDriveIcon} hue={errors ? "pink" : "blue"} />
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-semibold text-foreground">{name}</p>
          <p className="truncate text-xs text-muted-foreground">
            {disks} disk{disks === 1 ? "" : "s"}<span className="sm:hidden">, {fs.raidProfile || "single"}</span>, {formatBytes(fs.freeBytes)} free
          </p>
        </div>
        <Chip mono className="max-sm:hidden">{fs.raidProfile || "single"}</Chip>
        {fs.balanceRunning && <Chip tone="brand" dot="live">Balancing</Chip>}
        {badge}
        <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${fs.mount}`} title="Disks, errors">
          <Icon icon={ChevronRightIcon} size={14} />
        </Button>
      </div>

      <div className="flex items-center gap-3 pl-[34px]">
        <div className="h-2.5 flex-1 overflow-hidden rounded-full bg-muted">
          <i
            className={cn("block h-full rounded-full transition-[width] duration-1000 ease-brand motion-reduce:transition-none", FILL[fillTone(pct)])}
            style={{ width: `${pct}%` }}
          />
        </div>
        <span className="num shrink-0 text-right sm:w-36 text-xs text-muted-foreground" data-testid="volume-used">
          <b className="font-semibold text-foreground">{pct}%</b> of {formatBytes(fs.totalBytes)}
        </span>
      </div>

      {open && (
        <DetailSheet
          title={name}
          subtitle={`${formatBytes(fs.usedBytes)} used of ${formatBytes(fs.totalBytes)}`}
          mark={<GlyphTile icon={HardDriveIcon} hue={errors ? "pink" : "blue"} size="lg" />}
          badge={badge}
          onClose={() => setOpen(false)}
          testId="volume-details"
        >
          <DetailSection title="Volume">
            <DetailList>
              <DetailRow k="Mount" v={fs.mount} />
              <DetailRow k="Label" v={fs.label} kind="text" />
              <DetailRow k="Profile" v={fs.raidProfile || "single"} />
              <DetailRow k="UUID" v={fs.uuid} />
              <DetailRow k="Balance" v={fs.balanceRunning ? fs.balanceDetail || "Running" : ""} kind="text" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Disks">
            <DetailList>
              <DetailRow k="Devices" v={devices.join(", ")} />
              {fs.disks.map((d) => (
                <DetailRow key={d.device} k={d.device} v={`${busLabel(d)}, ${mediaLabel(d)}${d.sizeBytes > 0 ? `, ${formatBytes(d.sizeBytes)}` : ""}`} kind="text" />
              ))}
            </DetailList>
          </DetailSection>
          <DetailSection title="Device errors">
            <DetailList>
              <DetailRow k="Read" v={String(fs.devErrors.read)} kind="num" />
              <DetailRow k="Write" v={String(fs.devErrors.write)} kind="num" />
              <DetailRow k="Flush" v={String(fs.devErrors.flush)} kind="num" />
              <DetailRow k="Corruption" v={String(fs.devErrors.corruption)} kind="num" />
              <DetailRow k="Generation" v={String(fs.devErrors.generation)} kind="num" />
            </DetailList>
          </DetailSection>
        </DetailSheet>
      )}
    </li>
  )
}
