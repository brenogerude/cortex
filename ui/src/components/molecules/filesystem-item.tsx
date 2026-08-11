import { MetricRow } from "@/components/atoms/metric-row"
import { StatusBadge } from "@/components/atoms/status-badge"
import { formatBytes } from "@/lib/format"
import { busLabel, mediaLabel } from "@/lib/disk"
import { cn } from "@/lib/utils"
import type { Filesystem } from "@/lib/types"

// usagePercent as an integer 0-100.
function usagePercent(fs: Filesystem) {
  if (fs.totalBytes <= 0) return 0
  return Math.round((fs.usedBytes / fs.totalBytes) * 100)
}

// FilesystemItem is one storage volume card: identity + RAID profile, a usage
// meter, then the backing-disk facts (device, bus/link speed, media, disk size)
// and the filesystem UUID. Its status dot reflects THIS volume alone (btrfs
// device-error counters), so the dashboard shows per-volume health, not one
// rolled-up flag. Error counts drive the dot but are not shown as numbers here.
export function FilesystemItem({ fs }: { fs: Filesystem }) {
  const pct = usagePercent(fs)
  const errs = fs.devErrors
  const healthy = errs.read + errs.write + errs.corruption === 0
  const meterTone =
    pct >= 90 ? "bg-danger" : pct >= 75 ? "bg-warning" : "bg-brand"
  const disk = fs.disks[0]
  const devices = fs.disks.length
    ? fs.disks.map((d) => d.device).join(", ")
    : fs.devices.map((d) => d.replace("/dev/", "")).join(", ")

  return (
    <div className="flex flex-col gap-3 well p-4">
      <div className="flex items-center gap-2">
        <p className="truncate text-sm font-medium text-foreground">{fs.mount}</p>
        <span className="shrink-0 rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">
          {fs.raidProfile || "single"}
        </span>
        <StatusBadge tone={healthy ? "ok" : "bad"} className="ml-auto shrink-0">
          {healthy ? "Healthy" : "Errors"}
        </StatusBadge>
      </div>

      <div>
        <div className="flex justify-between text-xs text-muted-foreground">
          <span className="num">
            {formatBytes(fs.usedBytes)} / {formatBytes(fs.totalBytes)}
          </span>
          <span className="num">{pct}%</span>
        </div>
        <div className="mt-1.5 h-2 overflow-hidden rounded-full bg-muted">
          <div
            className={cn("h-full rounded-full transition-all", meterTone)}
            style={{ width: `${pct}%` }}
          />
        </div>
      </div>

      <div className="flex flex-col gap-1.5">
        <MetricRow label="Device" value={devices || "-"} />
        {disk && <MetricRow label="Bus" value={busLabel(disk)} />}
        {disk && (
          <MetricRow
            label="Media"
            value={`${mediaLabel(disk)}${
              disk.sizeBytes > 0 ? ` - ${formatBytes(disk.sizeBytes)}` : ""
            }`}
          />
        )}
      </div>

      <p
        className="truncate font-mono text-2xs text-muted-foreground"
        title={fs.uuid}
      >
        UUID {fs.uuid || "-"}
      </p>
    </div>
  )
}
