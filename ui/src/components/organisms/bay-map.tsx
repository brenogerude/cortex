import { InlineEdit } from "@/components/atoms/inline-edit"
import { PowerIndicator } from "@/components/atoms/power-indicator"
import { Button } from "@/components/ui/button"
import { StatusBadge } from "@/components/atoms/status-badge"
import { renameBay } from "@/lib/api"
import { Icon, PowerIcon } from "@/lib/icons"
import { isAsleep, powerTone } from "@/lib/power"
import { toast } from "@/lib/toast"
import { cn } from "@/lib/utils"
import type { Bay, DiskEntry } from "@/lib/types"

// BayMap draws the bays as physical slots (the caller renders it only when
// there is at least one), in bay-number order, so a failed
// disk can be walked to: the bay label you gave it, the disk name, the kernel
// device and the serial printed on the drive's sticker.
// onPowerOff/onWake act on every disk currently in a bay at once (enclosure
// maintenance); the pool guard still applies to each.
export function BayMap({
  bays,
  disks,
  onPowerOff,
  onWake,
}: {
  bays: Bay[]
  disks: DiskEntry[]
  onPowerOff?: () => void
  onWake?: () => void
}) {
  const byId = new Map(disks.map((d) => [d.id, d]))

  async function rename(b: Bay, label: string) {
    try {
      await renameBay(b.no, label)
      toast.success(`Bay ${b.no} is now "${label}"`)
    } catch (e) {
      toast.error(`Could not rename bay ${b.no}`, e instanceof Error ? e.message : String(e))
      throw e
    }
  }

  const occupants = bays.map((b) => (b.diskId ? byId.get(b.diskId) : undefined)).filter((d): d is DiskEntry => !!d)
  const spinning = occupants.some((d) => d.power.supported && !isAsleep(d))
  const sleeping = occupants.some((d) => isAsleep(d))

  return (
    <div className="flex flex-col gap-2">
      {occupants.length > 0 && (onPowerOff || onWake) && (
        <div className="flex flex-wrap items-center justify-end gap-2" data-testid="bay-power-actions">
          {onWake && sleeping && (
            <Button size="sm" variant="outline" onClick={onWake} className="rounded-lg">
              <Icon icon={PowerIcon} size={14} /> Wake all bays
            </Button>
          )}
          {onPowerOff && spinning && (
            <Button size="sm" variant="outline" onClick={onPowerOff} className="rounded-lg">
              <Icon icon={PowerIcon} size={14} /> Power off all bays
            </Button>
          )}
        </div>
      )}
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4" data-testid="bay-map">
        {bays.map((b) => {
          const d = b.diskId ? byId.get(b.diskId) : undefined
          const tone = !d ? "bad" : d.health.status === "FAILED" ? "bad" : d.health.status === "PASSED" ? "ok" : "warn"
          return (
            <div
              key={b.no}
              data-testid="bay"
              className={cn(
                "flex flex-col gap-1 rounded-lg border px-3 py-2.5",
                d ? "border-line bg-background/40" : "border-dashed border-danger/25",
              )}
            >
              <span className="micro num flex items-center justify-between">
                #{b.no}
                {d && <PowerIndicator tone={powerTone(d)} />}
              </span>
              <InlineEdit value={b.label} label={b.label} onSave={(v) => rename(b, v)} className="text-sm font-medium" />
              {d ? (
                <>
                  <p className="truncate text-sm text-foreground">{d.alias}</p>
                  <p className="truncate font-mono text-2xs text-muted-foreground">
                    {d.device} - S/N {d.serial || "?"}
                  </p>
                  <StatusBadge tone={tone}>
                    {d.health.status === "UNKNOWN" ? "SMART n/a" : `SMART ${d.health.status.toLowerCase()}`}
                  </StatusBadge>
                </>
              ) : (
                <p className="text-sm text-danger">Empty - the disk in this bay is gone</p>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
