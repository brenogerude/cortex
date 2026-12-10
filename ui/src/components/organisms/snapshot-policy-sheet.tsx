import { useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { NativeSelect } from "@/components/atoms/native-select"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { FormField } from "@/components/molecules/form-field"
import { Banner } from "@/components/molecules/pool-plan"
import { FolderBrowser } from "@/components/organisms/folder-browser"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { convertToSubvolume, deleteSnapshotPolicy, runSnapshotPolicy, saveSnapshotPolicy, snapshotPathInfo } from "@/lib/api"
import { relativeTime } from "@/lib/format"
import { CameraIcon, Icon } from "@/lib/icons"
import { coverageText, policyState, scheduleText, UNITS } from "@/lib/snapshots"
import { toast } from "@/lib/toast"
import type { SnapshotPathInfo, SnapshotPolicies, SnapshotPolicy, SnapshotRoot } from "@/lib/types"

const HOURS = Array.from({ length: 24 }, (_, h) => h)

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

// SnapshotPolicySheet creates or edits one snapshot policy: the folder (new
// policies only; a policy keeps its folder), how often, and how many to keep.
// A plain folder is offered a conversion to a subvolume first, since btrfs
// snapshots whole subvolumes only.
export function SnapshotPolicySheet({
  policy,
  roots,
  onClose,
  onSaved,
  onDelete,
}: {
  policy: SnapshotPolicy
  roots: SnapshotRoot[]
  onClose: () => void
  onSaved: (r: SnapshotPolicies) => void
  onDelete: (p: SnapshotPolicy) => void
}) {
  const isNew = policy.id === ""
  const [draft, setDraft] = useState(policy)
  const [info, setInfo] = useState<SnapshotPathInfo | null>(null)
  const [browsing, setBrowsing] = useState(isNew)
  const [converting, setConverting] = useState(false)
  const [busy, setBusy] = useState(false)
  const set = <K extends keyof SnapshotPolicy>(k: K, v: SnapshotPolicy[K]) => setDraft((d) => ({ ...d, [k]: v }))

  // A new policy checks its folder as it is picked or typed.
  useEffect(() => {
    if (!isNew || !draft.path) {
      setInfo(null)
      return
    }
    const t = setTimeout(() => {
      snapshotPathInfo(draft.path)
        .then(setInfo)
        .catch((e) => setInfo({ path: draft.path, mount: "", subvolume: false, reason: errText(e) }))
    }, 300)
    return () => clearTimeout(t)
  }, [isNew, draft.path])

  const subvolume = isNew ? info?.subvolume === true : policy.subvolume
  const validNumbers = draft.every >= 1 && draft.keep >= 1
  const changed = JSON.stringify(draft) !== JSON.stringify(policy)
  const state = isNew ? null : policyState(policy)

  async function save() {
    setBusy(true)
    try {
      const r = await saveSnapshotPolicy(draft)
      toast.success(isNew ? `Snapshot policy for ${draft.path} added` : `Saved ${draft.name || policy.name}`, scheduleText(draft))
      onSaved(r)
      onClose()
    } catch (e) {
      toast.error("Could not save the snapshot policy", errText(e))
    } finally {
      setBusy(false)
    }
  }

  async function runNow() {
    setBusy(true)
    try {
      const res = await runSnapshotPolicy(policy.id)
      if (res.error) throw new Error(res.error)
      toast.success(`Snapshot of ${policy.name} taken`)
      onClose()
    } catch (e) {
      toast.error(`Could not snapshot ${policy.name}`, errText(e))
    } finally {
      setBusy(false)
    }
  }

  const path = isNew ? draft.path : policy.path
  return (
    <DetailSheet
      title={isNew ? "New snapshot policy" : policy.name}
      subtitle={isNew ? "Snapshot a pool or a folder on its own schedule" : policy.path}
      mark={<GlyphTile icon={CameraIcon} hue="blue" size="lg" />}
      badge={state && <StatusBadge tone={state.tone}>{state.label}</StatusBadge>}
      onClose={onClose}
      testId="snapshot-policy"
    >
      {!isNew && (
        <>
          <div className="flex flex-wrap gap-2" data-testid="snapshot-policy-actions">
            <Button variant="outline" size="sm" className="rounded-lg" disabled={busy || !policy.subvolume} onClick={runNow}>
              <Icon icon={CameraIcon} size={14} /> Take snapshot now
            </Button>
          </div>
          <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line">
            <FigureStrip className="sm:grid-cols-3 sm:divide-x [&>*]:px-3 [&>*:first-child]:pl-0">
              <Figure label="Snapshots" value={`${policy.count} / ${policy.keep}`} sub="held / kept" />
              <Figure label="Last" value={policy.lastRun ? relativeTime(policy.lastRun) : "Never"} />
              <Figure label="Next" value={policy.nextRun ? new Date(policy.nextRun).toLocaleString([], { dateStyle: "short", timeStyle: "short" }) : "-"} />
            </FigureStrip>
          </div>
        </>
      )}

      <DetailSection title="Folder">
        <div className="flex flex-col gap-2">
          {isNew ? (
            <>
              <div className="flex gap-2">
                <Input
                  value={draft.path}
                  onChange={(e) => set("path", e.target.value)}
                  className="rounded-lg font-mono text-xs"
                  aria-label="Folder to snapshot"
                  placeholder={roots[0]?.path ?? "/mnt/POOL"}
                />
                <Button type="button" size="sm" variant="outline" className="h-9 rounded-lg" onClick={() => setBrowsing(!browsing)}>
                  {browsing ? "Done" : "Browse"}
                </Button>
              </div>
              {browsing && roots.length > 0 && (
                <FolderBrowser roots={roots} start={draft.path || roots[0].path} selectable="none" onPath={(p) => set("path", p)} />
              )}
              {roots.length === 0 && <p className="text-xs text-warning">No btrfs pool is mounted.</p>}
            </>
          ) : (
            <p className="font-mono text-xs text-foreground">{policy.path}</p>
          )}
          {subvolume && (
            <Chip tone="ok" dot="ok" className="self-start">
              Subvolume, ready to snapshot
            </Chip>
          )}
          {isNew && info && !info.subvolume && <FolderProblem text={info.reason} canConvert={!!info.mount && info.path !== info.mount && !/does not exist|not on a mounted pool|snapshots folder/.test(info.reason)} onConvert={() => setConverting(true)} />}
          {!isNew && policy.missing && <FolderProblem text={`${policy.path} no longer exists. Snapshots taken so far are kept.`} />}
          {!isNew && !policy.missing && !policy.subvolume && (
            <FolderProblem text={`${policy.path} is a plain folder now. btrfs snapshots whole subvolumes, so convert it to one.`} canConvert onConvert={() => setConverting(true)} />
          )}
          <p className="text-xs text-muted-foreground">
            A snapshot covers the folder and everything inside it, except folders that are subvolumes of their own: give those their own policy.
          </p>
        </div>
      </DetailSection>

      <DetailSection title="Name">
        <Input value={draft.name} onChange={(e) => set("name", e.target.value)} className="rounded-lg" aria-label="Policy name" placeholder={path ? path.split("/").filter(Boolean).pop() : "Photos weekly"} maxLength={60} />
      </DetailSection>

      <DetailSection title="Schedule">
        <div className="flex flex-col gap-3 well px-3.5 py-3">
          <div className="flex items-center justify-between gap-2">
            <label htmlFor="snap-enabled" className="text-sm font-medium text-foreground">
              Run automatically
            </label>
            <ToggleSwitch id="snap-enabled" checked={draft.enabled} onChange={(v) => set("enabled", v)} />
          </div>
          <div className="grid grid-cols-3 gap-2">
            <Input
              type="number"
              min={1}
              max={999}
              value={draft.every}
              onChange={(e) => set("every", Math.max(0, Math.floor(Number(e.target.value))))}
              className="rounded-lg"
              aria-label="Run every"
              disabled={!draft.enabled}
            />
            <NativeSelect aria-label="Interval unit" value={draft.unit} disabled={!draft.enabled} onChange={(e) => set("unit", e.target.value)}>
              {UNITS.map((u) => (
                <option key={u} value={u}>
                  {u}
                </option>
              ))}
            </NativeSelect>
            {draft.unit !== "hours" && (
              <NativeSelect aria-label="Snapshot hour" value={draft.hour} disabled={!draft.enabled} onChange={(e) => set("hour", Number(e.target.value))}>
                {HOURS.map((h) => (
                  <option key={h} value={h}>
                    at {String(h).padStart(2, "0")}:00
                  </option>
                ))}
              </NativeSelect>
            )}
          </div>
          <p className="text-xs text-muted-foreground">{draft.enabled ? (draft.every >= 1 ? scheduleText(draft) : "Run at least every 1 " + draft.unit.replace(/s$/, "")) : "Off: snapshots are taken only by hand."}</p>
        </div>
      </DetailSection>

      <DetailSection title="Retention">
        <FormField
          id="snap-keep"
          label="Snapshots to keep"
          hint={draft.keep >= 1 && draft.every >= 1 ? `The newest ${draft.keep} stay, ${coverageText(draft)}. Older ones are deleted after each new snapshot.` : "Keep at least 1."}
        >
          <Input
            id="snap-keep"
            type="number"
            min={1}
            max={1000}
            value={draft.keep}
            onChange={(e) => set("keep", Math.max(0, Math.floor(Number(e.target.value))))}
            className="rounded-lg"
          />
        </FormField>
      </DetailSection>

      <div className="flex justify-end">
        <Button size="sm" className="rounded-lg" disabled={busy || !validNumbers || !subvolume || (!isNew && !changed)} onClick={save}>
          {isNew ? "Add policy" : "Save policy"}
        </Button>
      </div>

      {!isNew && (
        <DangerZone
          testId="snapshot-policy-danger"
          actions={[{ label: "Delete policy", aria: `Delete snapshot policy ${policy.name}`, onClick: () => onDelete(policy) }]}
        >
          Stops the schedule. You choose next whether its {policy.count === 1 ? "snapshot goes" : `${policy.count} snapshots go`} too.
        </DangerZone>
      )}

      {converting && (
        <ConvertDialog
          path={path}
          onClose={() => setConverting(false)}
          onDone={() => {
            setConverting(false)
            if (isNew) {
              snapshotPathInfo(path).then(setInfo).catch(() => undefined)
            } else {
              onClose()
            }
          }}
        />
      )}
    </DetailSheet>
  )
}

function FolderProblem({ text, canConvert, onConvert }: { text: string; canConvert?: boolean; onConvert?: () => void }) {
  return (
    <div className="flex flex-col gap-2 rounded-lg bg-warning/5 p-3 ring-1 ring-warning/25" data-testid="snapshot-folder-problem">
      <p className="text-xs text-foreground">{text}</p>
      {canConvert && onConvert && (
        <Button size="sm" variant="outline" className="self-start rounded-lg" onClick={onConvert}>
          Convert to subvolume
        </Button>
      )}
    </div>
  )
}

// ConvertDialog confirms turning a plain folder into a subvolume.
function ConvertDialog({ path, onClose, onDone }: { path: string; onClose: () => void; onDone: () => void }) {
  const [running, setRunning] = useState(false)
  const name = path.split("/").filter(Boolean).pop() ?? path
  async function run() {
    setRunning(true)
    try {
      const res = await convertToSubvolume(path)
      if (res.error) throw new Error(res.error)
      toast.success(`${name} is now a subvolume`, `The original is kept as ${name}.before-subvolume; remove it once you have checked the folder.`)
      onDone()
    } catch (e) {
      toast.error(`Could not convert ${name}`, errText(e))
    } finally {
      setRunning(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Convert {name} to a subvolume</DialogTitle>
          <DialogDescription>
            Cortex makes a new subvolume, copies the folder into it with shared blocks (no extra space) and swaps the two names. The folder keeps its path, so shares keep working.
          </DialogDescription>
        </DialogHeader>
        <Banner
          tone="warn"
          title="Stop writing to the folder first"
          items={[
            "Files changed during the copy are not in the new subvolume.",
            `The original stays as ${name}.before-subvolume until you remove it.`,
          ]}
        />
        <DialogFooter>
          <Button variant="outline" onClick={onClose} className="rounded-lg">
            Cancel
          </Button>
          <Button onClick={run} disabled={running} className="rounded-lg">
            Convert
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// DeletePolicyDialog confirms deleting a policy, and whether its snapshots go too.
export function DeletePolicyDialog({ policy, onClose, onDone }: { policy: SnapshotPolicy; onClose: () => void; onDone: () => void }) {
  const [removeSnapshots, setRemoveSnapshots] = useState(false)
  const [running, setRunning] = useState(false)
  async function run() {
    setRunning(true)
    try {
      const res = await deleteSnapshotPolicy(policy.id, removeSnapshots)
      if (res.error) throw new Error(res.error)
      toast.success(`Deleted snapshot policy ${policy.name}`, removeSnapshots ? "Its snapshots were deleted too." : "Its snapshots stay on the pool.")
      onDone()
    } catch (e) {
      toast.error(`Could not delete ${policy.name}`, errText(e))
    } finally {
      setRunning(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Delete snapshot policy {policy.name}</DialogTitle>
          <DialogDescription>No new snapshots of {policy.path} are taken. The folder itself is not touched.</DialogDescription>
        </DialogHeader>
        {policy.count > 0 && (
          <label className="flex items-start gap-2.5 text-sm text-foreground">
            <input type="checkbox" className="mt-0.5 size-4 accent-destructive" checked={removeSnapshots} onChange={(e) => setRemoveSnapshots(e.target.checked)} />
            <span>
              Also delete its {policy.count === 1 ? "snapshot" : `${policy.count} snapshots`}
              <span className="block text-xs text-muted-foreground">They cannot be brought back.</span>
            </span>
          </label>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} className="rounded-lg">
            Cancel
          </Button>
          <Button variant="destructive" onClick={run} disabled={running} className="rounded-lg">
            Delete policy
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
