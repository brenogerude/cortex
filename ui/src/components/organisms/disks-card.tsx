import { useState } from "react"

import { DiskPowerDialog } from "@/components/organisms/disk-power-dialog"

import { CardShell } from "@/components/molecules/card-shell"
import { UsbBridgesPanel } from "@/components/organisms/usb-bridges-panel"
import { KernelEventsPanel } from "@/components/organisms/kernel-events-panel"
import { diskSummary } from "@/lib/kernel-events"
import { DiskItem } from "@/components/molecules/disk-item"
import { BayMap } from "@/components/organisms/bay-map"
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

// DisksCard is the disk registry: every disk ever seen, by the name you gave
// it, with its bay (the bay map shows only once some disk has one). A disk that disappears stays listed as missing, which is
// the point - it tells you which physical disk to go look at. A missing disk
// you retired can be forgotten; an attached one never can.
export function DisksCard({ slot }: { slot?: CardSlot }) {
  const data = slot?.data as DisksData | undefined
  const disks = data?.disks ?? []
  const bays = data?.bays ?? []
  const [editing, setEditing] = useState<DiskEntry | null>(null)
  const [powering, setPowering] = useState<PowerTarget | null>(null)
  const [forgetting, setForgetting] = useState<DiskEntry | null>(null)
  const attached = disks.filter((d) => d.present)
  const missing = disks.filter((d) => !d.present)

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
    >
      {/* The bay map only exists once a disk was given a bay; before that it
          would be an empty frame. */}
      {bays.length > 0 && (
        <div className="flex flex-col gap-2">
          <p className="micro">Bay map</p>
          <BayMap
            bays={bays}
            disks={disks}
            onPowerOff={() => setPowering({ title: "Power off all bays", call: powerBays })}
            onWake={() => wake("all bays", powerBays)}
          />
        </div>
      )}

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
