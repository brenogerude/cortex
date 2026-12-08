import { useState } from "react"

import { Banner, ConfirmField, PlanView } from "@/components/molecules/pool-plan"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { useCandidates, usePoolFlow } from "@/hooks/use-pool-flow"
import { createPool } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { toast } from "@/lib/toast"
import type { PoolCandidate } from "@/lib/types"
import { cn } from "@/lib/utils"

type Profile = "single" | "raid1" | "raid5" | "raid6" | "ext4" | "xfs"

type Spec = {
  title: string
  min: number
  max: number // 0 = no limit
  meta: string // btrfs metadata profile, "" for ext4/xfs
  labelMax: number
  blurb: string
}

// PROFILES mirrors the server rules (lib/btrfs/pool.go, pools.kindOf): btrfs
// metadata is chosen from the data profile, never by the user; ext4 and xfs
// are standalone single-disk volumes with their own label limits.
const PROFILES: Record<Profile, Spec> = {
  single: { title: "Btrfs single disk", min: 1, max: 1, meta: "single", labelMax: 32, blurb: "One disk, snapshots and checksums. No redundancy." },
  raid1: { title: "Btrfs RAID 1", min: 2, max: 0, meta: "RAID 1", labelMax: 32, blurb: "Mirror. Survives 1 failed disk." },
  raid5: { title: "RAID 5", min: 3, max: 0, meta: "RAID 1", labelMax: 32, blurb: "Single parity. Survives 1 failed disk." },
  raid6: { title: "RAID 6", min: 4, max: 0, meta: "RAID 1C3", labelMax: 32, blurb: "Dual parity. Survives 2 failed disks." },
  ext4: { title: "Ext4", min: 1, max: 1, meta: "", labelMax: 16, blurb: "Plain ext4 on one disk. No redundancy." },
  xfs: { title: "XFS", min: 1, max: 1, meta: "", labelMax: 12, blurb: "Plain XFS on one disk. No redundancy." },
}

// usable estimates capacity. Parity: btrfs stripes every chunk across all
// members, so the smallest disk bounds each stripe. RAID 1: two copies on two
// different disks, so the largest disk can only mirror against the rest.
function usable(cs: PoolCandidate[], p: Profile): number {
  const sizes = cs.map((c) => c.sizeBytes)
  const total = sizes.reduce((a, b) => a + b, 0)
  if (p === "raid1") return Math.min(total / 2, total - Math.max(...sizes))
  const parity = p === "raid5" ? 1 : p === "raid6" ? 2 : 0
  if (cs.length <= parity) return 0
  return Math.min(...sizes) * (cs.length - parity)
}

// DiskChoice is one candidate disk as a checkbox or radio row. Ineligible disks
// stay visible, disabled, with the reason; disks that still hold data say so.
export function DiskChoice({
  c,
  type,
  checked,
  onChange,
}: {
  c: PoolCandidate
  type: "checkbox" | "radio"
  checked: boolean
  onChange: (v: boolean) => void
}) {
  return (
    <label
      className={cn(
        "flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2 text-sm",
        checked ? "border-ring bg-muted/40" : "border-input transition-colors hover:bg-muted/40",
        !c.eligible && "cursor-not-allowed opacity-50",
      )}
    >
      <input
        type={type}
        name="pool-disk"
        className="mt-1"
        disabled={!c.eligible}
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
        aria-label={c.alias}
      />
      <span className="min-w-0 flex-1">
        <span className="flex items-baseline justify-between gap-2">
          <span className="truncate font-medium text-foreground">
            {c.alias}
            {c.bayLabel && <span className="ml-1.5 text-2xs text-muted-foreground">{c.bayLabel}</span>}
          </span>
          <span className="shrink-0 text-xs text-muted-foreground">
            <span className="font-mono">{c.device}</span> - <span className="num">{formatBytes(c.sizeBytes)}</span>
          </span>
        </span>
        {!c.eligible && <span className="block text-xs text-muted-foreground">Unavailable: {c.reason}</span>}
        {c.eligible && c.existing.length > 0 && (
          <span className="block text-xs text-danger">Holds data: {c.existing.join(", ")}</span>
        )}
      </span>
    </label>
  )
}

// PoolCreateDialog builds a btrfs pool (data profile, metadata follows it) or a
// standalone ext4/xfs volume on one disk. Review shows the exact commands; the
// run needs the name.
export function PoolCreateDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const { list, error: loadError } = useCandidates(open)
  const [label, setLabel] = useState("")
  const [profile, setProfile] = useState<Profile>("raid5")
  const [picked, setPicked] = useState<string[]>([])
  const [wipe, setWipe] = useState(false)
  const [reset, setReset] = useState(false)
  const [confirm, setConfirm] = useState("")
  const flow = usePoolFlow((dryRun, c) => createPool({ label, profile, diskIds: picked, eraseExistingData: wipe, resetPartitionTable: reset, dryRun, confirm: c }))

  const chosen = (list ?? []).filter((c) => picked.includes(c.diskId))
  const holding = chosen.filter((c) => c.existing.length > 0)
  const spec = PROFILES[profile]
  const oneDisk = spec.max === 1
  const fits = chosen.length >= spec.min && (spec.max === 0 || chosen.length <= spec.max)
  const ready = /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/.test(label) && label.length <= spec.labelMax && fits && (holding.length === 0 || wipe)

  function toggle(id: string, on: boolean) {
    if (oneDisk) setPicked(on ? [id] : [])
    else setPicked((p) => (on ? [...p, id] : p.filter((x) => x !== id)))
  }

  function pickProfile(p: Profile) {
    setProfile(p)
    if (PROFILES[p].max === 1) setPicked((cur) => cur.slice(0, 1))
  }

  async function run() {
    if (await flow.execute(confirm)) toast.success(`Pool ${label} created`)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Create storage pool</DialogTitle>
          <DialogDescription>A btrfs pool across the disks you pick, or a standalone volume on one disk.</DialogDescription>
        </DialogHeader>

        {flow.stage === "form" && (
          <div className="flex flex-col gap-4 py-1">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="pool-name">Pool name</Label>
              <Input id="pool-name" value={label} maxLength={spec.labelMax} placeholder="tank" onChange={(e) => setLabel(e.target.value)} className="rounded-lg" />
              <p className="text-xs text-muted-foreground">
                Letters, digits, - and _, up to {spec.labelMax}. Mounted at /mnt/{label || "<name>"}.
              </p>
            </div>

            <fieldset className="flex flex-col gap-1.5">
              <legend className="mb-1.5 text-sm font-medium text-foreground">Volume type</legend>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {(Object.keys(PROFILES) as Profile[]).map((p) => (
                  <label
                    key={p}
                    className={cn("flex cursor-pointer flex-col gap-0.5 rounded-lg border p-3", profile === p ? "border-ring bg-muted/40" : "border-input transition-colors hover:bg-muted/40")}
                  >
                    <span className="flex items-center gap-2 text-sm font-medium text-foreground">
                      <input type="radio" name="pool-profile" checked={profile === p} onChange={() => pickProfile(p)} aria-label={PROFILES[p].title} />
                      {PROFILES[p].title}
                    </span>
                    <span className="text-xs text-muted-foreground">{PROFILES[p].blurb}</span>
                    <span className="text-xs text-muted-foreground">
                      {PROFILES[p].max === 1 ? "Exactly 1 disk." : `At least ${PROFILES[p].min} disks.`}
                      {PROFILES[p].meta && ` Metadata: ${PROFILES[p].meta}.`}
                    </span>
                  </label>
                ))}
              </div>
              <p className="text-xs text-muted-foreground" data-testid="metadata-note">
                {spec.meta
                  ? `Metadata is set to ${spec.meta} automatically so the file system structure is as safe as the data.`
                  : `A plain ${spec.title} file system on one whole disk, not a btrfs pool. It shows under Mounts.`}
              </p>
            </fieldset>

            <div className="flex flex-col gap-1.5">
              <p className="text-sm font-medium text-foreground">Disks</p>
              {loadError && <p className="text-xs text-danger">{loadError}</p>}
              {!list && !loadError && <p className="text-xs text-muted-foreground">Reading disks...</p>}
              {list?.map((c) => (
                <DiskChoice key={c.diskId} c={c} type={oneDisk ? "radio" : "checkbox"} checked={picked.includes(c.diskId)} onChange={(v) => toggle(c.diskId, v)} />
              ))}
              <p className="text-xs text-muted-foreground">
                {chosen.length} selected
                {fits
                  ? `, about ${formatBytes(usable(chosen, profile))} usable`
                  : oneDisk
                    ? ", pick 1"
                    : `, pick at least ${spec.min}`}
              </p>
            </div>

            <label className="flex items-start gap-2 text-sm">
              <input type="checkbox" className="mt-1" checked={reset} onChange={(e) => setReset(e.target.checked)} aria-label="Reset partition table (deep wipe)" />
              <span>
                <span className="font-medium text-foreground">Reset partition table (deep wipe)</span>
                <span className="block text-xs text-muted-foreground">
                  Erases every signature on the selected disks, even ones that look blank: GPT (primary and backup), MBR, RAID and old
                  enclosure metadata. Use it for a disk moved from another enclosure or controller. The disk is then formatted whole.
                </span>
              </span>
            </label>

            {holding.length > 0 && (
              <>
                <Banner
                  tone="danger"
                  title="Disk contains existing data/filesystem. Are you sure you want to proceed and erase all contents?"
                  items={holding.map((c) => `${c.alias} (${c.device}): ${c.existing.join(", ")}`)}
                />
                <label className="flex items-center gap-2 text-sm font-medium text-danger">
                  <input type="checkbox" checked={wipe} onChange={(e) => setWipe(e.target.checked)} aria-label="Wipe and overwrite data" />
                  Wipe and overwrite data on {holding.length === 1 ? "this disk" : `these ${holding.length} disks`}
                </label>
              </>
            )}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        {flow.stage !== "form" && flow.plan && (
          <div className="flex flex-col gap-3 py-1">
            <Banner tone={holding.length ? "danger" : "warn"} title="Before you continue" items={flow.plan.warnings} />
            <PlanView plan={flow.plan} />
            {flow.stage === "review" && <ConfirmField name={flow.plan.confirm} value={confirm} onChange={setConfirm} />}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        <DialogFooter>
          {flow.stage === "form" && (
            <>
              <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
              <Button onClick={flow.review} disabled={!ready || flow.busy} className="rounded-lg">Review plan</Button>
            </>
          )}
          {flow.stage === "review" && (
            <>
              <Button variant="outline" onClick={flow.back} className="rounded-lg">Back</Button>
              <Button variant="destructive" onClick={run} disabled={flow.busy || confirm !== flow.plan?.confirm} className="rounded-lg">
                {flow.busy ? "Creating..." : "Create pool"}
              </Button>
            </>
          )}
          {flow.stage === "done" && <Button onClick={() => onOpenChange(false)} className="rounded-lg">Close</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
