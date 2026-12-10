import { useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { DetailSection } from "@/components/molecules/detail-sheet"
import { Banner, ConfirmField, PlanView } from "@/components/molecules/pool-plan"
import { DiskChoice } from "@/components/organisms/pool-create-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { useCandidates, usePoolFlow } from "@/hooks/use-pool-flow"
import { cancelPoolReplace, growPoolDevice, poolDevices, removePoolDevice, replacePoolDevice, resetPoolDeviceErrors } from "@/lib/api"
import { slotText } from "@/lib/bay"
import { formatBytes } from "@/lib/format"
import { DeleteIcon, GrowIcon, ReplaceIcon, RestartIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { DiskEntry, PoolDevice, PoolDevices } from "@/lib/types"

// A member may grow when its disk is bigger by more than rounding (1 GiB).
const GROW_SLACK = 1 << 30
const POLL_MS = 5000

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

export function errorTotal(d: PoolDevice): number {
  const e = d.errors
  return e.read + e.write + e.flush + e.corruption + e.generation
}

export function canGrow(d: PoolDevice): boolean {
  return !d.missing && d.devId > 0 && d.diskBytes > d.sizeBytes + GROW_SLACK
}

function diskOf(d: PoolDevice, disks: DiskEntry[]): DiskEntry | undefined {
  return d.path ? disks.find((x) => x.device === d.path || d.path.startsWith(x.device)) : undefined
}

function memberName(d: PoolDevice, disks: DiskEntry[]): string {
  if (d.missing) return `Missing disk ${d.devId}`
  if (d.devId === 0) return "New disk (copy target)"
  return diskOf(d, disks)?.alias ?? d.path.replace(/^\/dev\//, "")
}

type Pending = { kind: "remove" | "replace"; dev: PoolDevice } | null

// PoolMembers is the Members section of a mounted pool: one row per disk with
// its size, use and error counters, and what can be done to it (replace,
// remove, grow to the disk size, reset errors). A running replace or remove
// shows on top and the list refreshes itself until it ends.
export function PoolMembers({ uuid, name, disks }: { uuid: string; name: string; disks: DiskEntry[] }) {
  const [data, setData] = useState<PoolDevices | null>(null)
  const [error, setError] = useState("")
  const [pending, setPending] = useState<Pending>(null)

  const load = useCallback(() => {
    poolDevices(uuid)
      .then((d) => {
        setData(d)
        setError("")
      })
      .catch((e) => setError(errText(e)))
  }, [uuid])
  useEffect(load, [load])

  const moving = !!data && (data.replace.running || data.devices.some((d) => d.removing))
  useEffect(() => {
    if (!moving) return
    const t = setInterval(load, POLL_MS)
    return () => clearInterval(t)
  }, [moving, load])

  async function quick(what: string, fn: () => Promise<unknown>, done: string) {
    try {
      await fn()
      toast.success(done)
      load()
    } catch (e) {
      toast.error(`Could not ${what}`, errText(e))
    }
  }

  function actions(d: PoolDevice): MenuAction[] {
    const label = memberName(d, disks)
    const busy = moving ? "Wait for the running replace or remove to finish" : undefined
    const out: MenuAction[] = [
      { label: "Replace", aria: `Replace ${label}`, icon: ReplaceIcon, disabled: moving, title: busy, run: () => setPending({ kind: "replace", dev: d }) },
    ]
    if (canGrow(d)) {
      out.push({ label: "Grow to full size", aria: `Grow ${label} to full size`, icon: GrowIcon, disabled: moving, title: busy,
        run: () => void quick("grow " + label, () => growPoolDevice(uuid, d.devId), `${label} now uses its whole disk`) })
    }
    if (errorTotal(d) > 0 && !d.missing) {
      out.push({ label: "Reset error counters", aria: `Reset error counters of ${label}`, icon: RestartIcon,
        run: () => void quick("reset errors of " + label, () => resetPoolDeviceErrors(uuid, d.devId), `Error counters of ${label} reset`) })
    }
    out.push({ label: "Remove from pool", aria: `Remove ${label} from pool`, icon: DeleteIcon, tone: "danger", disabled: moving, title: busy,
      run: () => setPending({ kind: "remove", dev: d }) })
    return out
  }

  return (
    <DetailSection title="Members">
      <div className="flex flex-col gap-2" data-testid="pool-members">
        {data?.replace.running && (
          <div className="flex items-center gap-3 rounded-lg bg-warning/10 px-3.5 py-2.5 ring-1 ring-warning/25" data-testid="pool-replace-running">
            <div className="min-w-0 flex-1">
              <p className="text-xs font-medium text-foreground">Replacing a disk: {data.replace.percent.toFixed(1)}%</p>
              <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-muted">
                <div className="h-full rounded-full bg-warning" style={{ width: `${Math.min(100, data.replace.percent)}%` }} />
              </div>
            </div>
            <Button size="sm" variant="outline" className="rounded-lg"
              onClick={() => void quick("cancel the replace", () => cancelPoolReplace(uuid), "Replace cancelled; the old disk stays in the pool")}>
              Cancel
            </Button>
          </div>
        )}
        {error ? (
          <p className="text-xs text-warning" data-testid="pool-members-error">{error}</p>
        ) : !data ? (
          <p className="text-xs text-muted-foreground">Reading members...</p>
        ) : (
          <div className="overflow-hidden rounded-lg ring-1 ring-line">
            <table className="w-full text-xs">
              <thead className="bg-muted/40 text-left text-muted-foreground">
                <tr>
                  <th className="px-3 py-2 font-medium">Disk</th>
                  <th className="px-3 py-2 text-right font-medium">Size</th>
                  <th className="px-3 py-2 text-right font-medium">Used</th>
                  <th className="px-3 py-2 text-right font-medium">Errors</th>
                  <th className="px-3 py-2" aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {data.devices.map((d) => {
                  const disk = diskOf(d, disks)
                  const errs = errorTotal(d)
                  const label = memberName(d, disks)
                  return (
                    <tr key={`${d.devId}-${d.path}`} className="border-t border-line" data-testid="pool-member-row">
                      <td className="max-w-0 px-3 py-2">
                        <p className="truncate font-medium text-foreground">{label}</p>
                        <p className="truncate font-mono text-muted-foreground">
                          {[d.path.replace(/^\/dev\//, ""), disk && disk.bayNo > 0 ? slotText(disk.bayNo) : "", d.devId > 0 ? `devid ${d.devId}` : ""].filter(Boolean).join(" - ")}
                        </p>
                        <div className="mt-1 flex flex-wrap gap-1 empty:hidden">
                          {d.missing && <Chip tone="bad">Missing</Chip>}
                          {d.removing && <Chip tone="warn" dot="warn">Removing</Chip>}
                          {d.removeError && <Chip tone="bad" title={d.removeError}>Remove failed</Chip>}
                          {canGrow(d) && <Chip title={`The disk has ${formatBytes(d.diskBytes)}`}>Can grow</Chip>}
                        </div>
                        {d.removeError && <p className="mt-1 text-danger">{d.removeError}</p>}
                      </td>
                      <td className="num px-3 py-2 text-right text-muted-foreground">{formatBytes(d.sizeBytes)}</td>
                      <td className="num px-3 py-2 text-right text-muted-foreground">{formatBytes(d.usedBytes)}</td>
                      <td className={`num px-3 py-2 text-right ${errs > 0 ? "font-medium text-warning" : "text-muted-foreground"}`}>{errs}</td>
                      <td className="w-10 px-1 py-1 text-right">
                        {d.devId > 0 && <ActionsMenu name={label} actions={actions(d)} />}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
        <p className="text-xs text-muted-foreground">
          Replace a failing or missing disk with a new one of at least the same size. Removing moves its data to the other disks and needs room for it there.
        </p>
      </div>
      {pending && (
        <MemberDialog
          key={`${pending.kind}-${pending.dev.devId}`}
          uuid={uuid}
          pool={name}
          kind={pending.kind}
          dev={pending.dev}
          label={memberName(pending.dev, disks)}
          onClose={() => {
            setPending(null)
            load()
          }}
        />
      )}
    </DetailSection>
  )
}

// MemberDialog runs a replace or a remove through the usual pool flow: form,
// server plan, typed pool name, run.
function MemberDialog({ uuid, pool, kind, dev, label, onClose }: { uuid: string; pool: string; kind: "remove" | "replace"; dev: PoolDevice; label: string; onClose: () => void }) {
  const { list, error: loadError } = useCandidates(kind === "replace")
  const [diskId, setDiskId] = useState("")
  const [wipe, setWipe] = useState(false)
  const [confirm, setConfirm] = useState("")
  const flow = usePoolFlow((dryRun, c) => {
    const req = { devId: dev.devId, diskId, eraseExistingData: wipe, dryRun, confirm: c }
    return kind === "replace" ? replacePoolDevice(uuid, req) : removePoolDevice(uuid, req)
  })
  const disk = list?.find((c) => c.diskId === diskId)
  const holds = (disk?.existing.length ?? 0) > 0
  const small = !!disk && disk.sizeBytes > 0 && disk.sizeBytes < dev.sizeBytes
  const ready = kind === "remove" || (!!disk && (!holds || wipe) && !small)
  const verb = kind === "replace" ? "Replace" : "Remove"

  async function run() {
    if (await flow.execute(confirm)) toast.success(kind === "replace" ? `Replacing ${label}; the copy runs in the background` : `Removing ${label}; its data moves in the background`)
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{verb} {label}</DialogTitle>
          <DialogDescription>
            {pool} - {formatBytes(dev.sizeBytes)} member, {formatBytes(dev.usedBytes)} used
          </DialogDescription>
        </DialogHeader>

        {flow.stage === "form" && (
          <div className="flex flex-col gap-3 py-1">
            {kind === "replace" ? (
              <div className="flex flex-col gap-1.5">
                <p className="text-sm font-medium text-foreground">New disk (at least {formatBytes(dev.sizeBytes)})</p>
                {loadError && <p className="text-xs text-danger">{loadError}</p>}
                {!list && !loadError && <p className="text-xs text-muted-foreground">Reading disks...</p>}
                {list?.map((c) => (
                  <DiskChoice key={c.diskId} c={c} type="radio" checked={diskId === c.diskId} onChange={() => setDiskId(c.diskId)} />
                ))}
                {small && <p className="text-xs text-danger">{disk?.alias} is smaller than the disk it replaces.</p>}
                {holds && disk && (
                  <>
                    <Banner tone="danger" title="Disk contains existing data. Erase it to use it?" items={[`${disk.alias} (${disk.device}): ${disk.existing.join(", ")}`]} />
                    <label className="flex items-center gap-2 text-sm font-medium text-danger">
                      <input type="checkbox" checked={wipe} onChange={(e) => setWipe(e.target.checked)} aria-label="Wipe and overwrite data" />
                      Wipe and overwrite data on this disk
                    </label>
                  </>
                )}
              </div>
            ) : (
              <p className="text-sm text-muted-foreground">
                The {formatBytes(dev.usedBytes)} on this disk moves to the other disks of {pool}. When it finishes, the disk is no longer part of the pool and can be reused.
              </p>
            )}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        {flow.stage !== "form" && flow.plan && (
          <div className="flex flex-col gap-3 py-1">
            <Banner tone={holds || kind === "remove" ? "danger" : "warn"} title="Before you continue" items={flow.plan.warnings} />
            <PlanView plan={flow.plan} />
            {flow.stage === "review" && <ConfirmField name={flow.plan.confirm} value={confirm} onChange={setConfirm} />}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        <DialogFooter>
          {flow.stage === "form" && (
            <>
              <Button variant="outline" onClick={onClose} className="rounded-lg">Cancel</Button>
              <Button onClick={flow.review} disabled={!ready || flow.busy} className="rounded-lg">Review plan</Button>
            </>
          )}
          {flow.stage === "review" && (
            <>
              <Button variant="outline" onClick={flow.back} className="rounded-lg">Back</Button>
              <Button variant="destructive" onClick={run} disabled={flow.busy || confirm !== flow.plan?.confirm} className="rounded-lg">
                {flow.busy ? "Working..." : `${verb} disk`}
              </Button>
            </>
          )}
          {flow.stage === "done" && <Button onClick={onClose} className="rounded-lg">Close</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
