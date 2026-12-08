import { useState } from "react"

import { DiskPowerDialog } from "@/components/organisms/disk-power-dialog"

import { CardShell } from "@/components/molecules/card-shell"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { formatBytes, formatTemp } from "@/lib/format"
import { UsbBridgesPanel } from "@/components/organisms/usb-bridges-panel"
import { KernelEventsPanel } from "@/components/organisms/kernel-events-panel"
import { diskSummary } from "@/lib/kernel-events"
import { DiskItem } from "@/components/molecules/disk-item"
import { Button } from "@/components/ui/button"
import { orderDisks } from "@/lib/bay"
import { Icon, PowerIcon } from "@/lib/icons"
import { isAsleep } from "@/lib/power"
import { DiskEditDialog } from "@/components/organisms/disk-edit-dialog"
import { DiskForgetDialog } from "@/components/organisms/disk-forget-dialog"
import type { Tone } from "@/components/atoms/status-dot"
import { locateDisk, powerBays, powerDisk, updateDisk } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { CardSlot, DiskEntry, DiskPowerRequest, DiskPowerResult, DisksData } from "@/lib/types"

// PowerTarget is what the spin-down dialog acts on; built once per click so
// the dialog's dry run runs once.
type PowerTarget = { title: string; call: (req: DiskPowerRequest) => Promise<DiskPowerResult> }

function summarize(disks: DiskEntry[]): { tone: Tone; label: string } {
  const missing = disks.filter((d) => !d.present).length
  if (missing > 0) return { tone: "bad", label: `${missing} missing` }
  if (disks.some((d) => d.duplicate)) return { tone: "warn", label: "Check ids" }
  return { tone: "ok", label: "All attached" }
}

// Fleet is the one-line read of every attached disk: how many, how much raw
// space, the hottest one and how many pass SMART. A figure only takes a tone
// when it needs a look.
function Fleet({ disks }: { disks: DiskEntry[] }) {
  const attached = disks.filter((d) => d.present)
  const raw = attached.reduce((n, d) => n + Math.max(0, d.sizeBytes), 0)
  const hot = attached.reduce<DiskEntry | null>((m, d) => (d.health.tempC > (m?.health.tempC ?? 0) ? d : m), null)
  const hotC = hot?.health.tempC ?? 0
  const known = attached.filter((d) => d.health.status !== "UNKNOWN")
  const passed = known.filter((d) => d.health.status === "PASSED" && d.health.reallocated + d.health.pending + d.health.mediaErrors === 0)
  const spinning = attached.filter((d) => d.power.supported && d.power.state !== "standby" && d.power.state !== "sleeping").length
  const sleeping = attached.filter((d) => d.power.supported && (d.power.state === "standby" || d.power.state === "sleeping")).length
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="disk-fleet">
      <FigureStrip>
        <Figure label="Attached" value={String(attached.length)} sub={sleeping ? `${spinning} spinning, ${sleeping} asleep` : `${spinning} spinning`} />
        <Figure label="Raw capacity" value={raw > 0 ? formatBytes(raw) : "-"} sub="across attached disks" />
        <Figure
          label="Hottest"
          value={hotC ? formatTemp(hotC) : "-"}
          sub={hot?.alias}
          tone={!hotC ? "muted" : hotC >= 60 ? "bad" : hotC >= 50 ? "warn" : "ok"}
        />
        <Figure
          label="SMART clean"
          value={known.length ? `${passed.length} / ${known.length}` : "-"}
          sub={known.length < attached.length ? `${attached.length - known.length} not readable` : "no warnings"}
          tone={!known.length ? "muted" : passed.length < known.length ? "warn" : "ok"}
        />
      </FigureStrip>
    </div>
  )
}

// DisksCard is the disk registry: every disk ever seen, by the name you gave
// it, in hardware order (no-bay disks by device, then bay disks by slot). A disk that disappears stays listed as missing, which is
// the point - it tells you which physical disk to go look at. A missing disk
// you retired can be forgotten; an attached one never can.
export function DisksCard({ slot }: { slot?: CardSlot }) {
  const data = slot?.data as DisksData | undefined
  const disks = data?.disks ?? []
  const bays = data?.bays ?? []
  const [editing, setEditing] = useState<DiskEntry | null>(null)
  const [powering, setPowering] = useState<PowerTarget | null>(null)
  const [forgetting, setForgetting] = useState<DiskEntry | null>(null)
  const attached = orderDisks(disks.filter((d) => d.present))
  const missing = orderDisks(disks.filter((d) => !d.present))
  // The bay is one enclosure; its power buttons act on every disk in it and
  // show only once some disk was placed in a slot.
  const inBay = attached.filter((d) => bays.some((b) => b.diskId === d.id))
  const baySpinning = inBay.some((d) => d.power.supported && !isAsleep(d))
  const baySleeping = inBay.some((d) => isAsleep(d))
  const bayActions = inBay.length > 0 && (
    <div className="flex items-center gap-1.5" data-testid="bay-power-actions">
      {baySleeping && (
        <Button size="sm" variant="outline" className="rounded-lg" onClick={() => wake("the bay", powerBays)}>
          <Icon icon={PowerIcon} size={14} /> Wake bay
        </Button>
      )}
      {baySpinning && (
        <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setPowering({ title: "Power off the bay", call: powerBays })}>
          <Icon icon={PowerIcon} size={14} /> Power off bay
        </Button>
      )}
    </div>
  )

  async function locate(d: DiskEntry) {
    try {
      const s = await locateDisk(d.id)
      toast.success(`Locating ${d.alias}`, `Its activity LED blinks for ${s} seconds.`)
    } catch (e) {
      toast.error(`Could not locate ${d.alias}`, e instanceof Error ? e.message : String(e))
    }
  }

  async function wake(label: string, call: (req: DiskPowerRequest) => Promise<DiskPowerResult>) {
    try {
      await call({ action: "wake", dryRun: false, confirm: "" })
      toast.success(`Waking ${label}`, "Spin-up takes a few seconds; the indicator turns green on the next refresh.")
    } catch (e) {
      toast.error(`Could not wake ${label}`, e instanceof Error ? e.message : String(e))
    }
  }

  async function resetLink(d: DiskEntry) {
    try {
      await updateDisk(d.id, { resetLinkErrors: true })
      toast.success(`${d.alias}: link marked as fixed`, "Only new CRC errors flag it from now on.")
    } catch (e) {
      toast.error(`Could not reset ${d.alias}`, e instanceof Error ? e.message : String(e))
    }
  }

  // rename throws on rejection so the inline input stays open for a fix.
  async function rename(d: DiskEntry, alias: string) {
    try {
      await updateDisk(d.id, { alias })
      toast.success(`Renamed to ${alias}`)
    } catch (e) {
      toast.error(`Could not rename ${d.alias}`, e instanceof Error ? e.message : String(e))
      throw e
    }
  }

  return (
    <CardShell
      title="Disks"
      subtitle={`${attached.length} attached${missing.length ? `, ${missing.length} missing` : ""}`}
      status={summarize(disks)}
      action={bayActions || undefined}
    >
      {attached.length > 0 && <Fleet disks={disks} />}

      <div className="flex flex-col gap-2">
        <p className="micro">All disks</p>
        {disks.length === 0 ? (
          <p className="text-sm text-muted-foreground">No disks reported.</p>
        ) : (
          <div className="flex flex-col gap-3" data-testid="disk-list">
            {attached.map((d) => (
              <DiskItem
                key={d.id}
                disk={d}
                onEdit={d.duplicate || d.identity.startsWith("dev:") ? undefined : () => setEditing(d)}
                onRename={d.duplicate || d.identity.startsWith("dev:") ? undefined : (v) => rename(d, v)}
                onLocate={() => locate(d)}
                onPowerOff={() => setPowering({ title: `Spin down ${d.alias}`, call: (req: DiskPowerRequest) => powerDisk(d.id, req) })}
                onWake={() => wake(d.alias, (req: DiskPowerRequest) => powerDisk(d.id, req))}
                onResetLink={() => void resetLink(d)}
                kernel={diskSummary(data?.kernel?.events ?? [], d.id, Date.now(), data?.kernel?.seenAt)}
              />
            ))}
          </div>
        )}
      </div>

      {missing.length > 0 && (
        <div className="flex flex-col gap-2">
          <p className="micro">Not attached</p>
          <div className="flex flex-col gap-3">
            {missing.map((d) => (
              <DiskItem
                key={d.id}
                disk={d}
                onEdit={() => setEditing(d)}
                onRename={(v) => rename(d, v)}
                onForget={() => setForgetting(d)}
              />
            ))}
          </div>
        </div>
      )}

      <KernelEventsPanel kernel={data?.kernel} />

      <UsbBridgesPanel bridges={data?.bridges ?? []} />

      {powering && (
        <DiskPowerDialog open onOpenChange={(v) => !v && setPowering(null)} title={powering.title} call={powering.call} />
      )}

      {forgetting && (
        <DiskForgetDialog key={forgetting.id} open onOpenChange={(v) => !v && setForgetting(null)} disk={forgetting} />
      )}

      {editing && (
        <DiskEditDialog
          key={editing.id}
          open
          onOpenChange={(v) => !v && setEditing(null)}
          disk={editing}
        />
      )}
    </CardShell>
  )
}
