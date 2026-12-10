import { useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { DetailSection } from "@/components/molecules/detail-sheet"
import { Pager } from "@/components/molecules/pager"
import { PoolLeftovers } from "@/components/organisms/pool-leftovers"
import { SnapshotBrowser } from "@/components/organisms/snapshot-browser"
import { ConfirmField } from "@/components/molecules/pool-plan"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { convertToSubvolume, createSubvolume, deleteSubvolume, poolSubvolumes, setSubvolumeReadOnly, snapshotPathInfo, snapshotSubvolume } from "@/lib/api"
import { paginate } from "@/lib/health"
import { CameraIcon, DeleteIcon, FolderIcon, LockIcon, PlusIcon, Icon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { PoolSubvolumes as Data, SnapshotPathInfo, Subvolume } from "@/lib/types"

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function today(): string {
  const d = new Date()
  return `${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, "0")}${String(d.getDate()).padStart(2, "0")}`
}

type Form = { kind: "create" } | { kind: "snapshot"; source: string }

// PoolSubvolumes is the pool sheet's subvolume manager: every subvolume of a
// mounted pool (snapshots behind a toggle), with create, snapshot, read-only
// and delete. A folder becomes snapshot-ready by being a subvolume, so this
// is where new data folders should start.
export function PoolSubvolumes({ uuid, name }: { uuid: string; name: string }) {
  const [data, setData] = useState<Data | null>(null)
  const [error, setError] = useState("")
  const [showSnaps, setShowSnaps] = useState(false)
  const [page, setPage] = useState(0)
  const [form, setForm] = useState<Form | null>(null)
  const [deleting, setDeleting] = useState<Subvolume | null>(null)
  const [busy, setBusy] = useState(false)
  const [browsing, setBrowsing] = useState("")

  const load = useCallback(() => {
    poolSubvolumes(uuid)
      .then((d) => {
        setData(d)
        setError("")
      })
      .catch((e) => setError(errText(e)))
  }, [uuid])
  useEffect(load, [load])

  const all = data?.subvolumes ?? []
  const snaps = all.filter((s) => s.snapshot).length
  const rows = all.filter((s) => showSnaps || !s.snapshot)
  const view = paginate(rows, page)

  async function act(what: string, fn: () => Promise<unknown>, done: string) {
    setBusy(true)
    try {
      await fn()
      toast.success(done)
      setForm(null)
      load()
    } catch (e) {
      toast.error(`Could not ${what}`, errText(e))
    } finally {
      setBusy(false)
    }
  }

  function actions(sv: Subvolume): MenuAction[] {
    const browse: MenuAction[] = sv.snapshot && sv.readOnly
      ? [{ label: "Browse files", aria: `Browse files of ${sv.rel}`, icon: FolderIcon, run: () => setBrowsing(sv.path) }]
      : []
    return [
      ...browse,
      { label: "Snapshot", aria: `Snapshot ${sv.rel}`, icon: CameraIcon, run: () => setForm({ kind: "snapshot", source: sv.rel }) },
      {
        label: sv.readOnly ? "Make writable" : "Make read-only",
        aria: `${sv.readOnly ? "Make writable" : "Make read-only"} ${sv.rel}`,
        icon: LockIcon,
        run: () => void act("change " + sv.rel, () => setSubvolumeReadOnly(uuid, sv.rel, !sv.readOnly), `${sv.rel} is now ${sv.readOnly ? "writable" : "read-only"}`),
      },
      { label: "Delete", aria: `Delete subvolume ${sv.rel}`, icon: DeleteIcon, tone: "danger", disabled: sv.default, title: sv.default ? "The pool's default subvolume" : undefined, run: () => setDeleting(sv) },
    ]
  }

  return (
    <DetailSection title="Subvolumes">
      <div className="flex flex-col gap-2" data-testid="pool-subvolumes">
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setForm({ kind: "create" })} disabled={!data}>
            <Icon icon={PlusIcon} size={14} /> New subvolume
          </Button>
          <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setForm({ kind: "snapshot", source: "" })} disabled={!data}>
            <Icon icon={CameraIcon} size={14} /> Snapshot whole pool
          </Button>
          {snaps > 0 && (
            <label className="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground">
              <input type="checkbox" className="size-3.5" checked={showSnaps} onChange={(e) => { setShowSnaps(e.target.checked); setPage(0) }} />
              Show snapshots ({snaps})
            </label>
          )}
        </div>

        {form && <SubvolumeForm form={form} mount={data?.mount ?? ""} busy={busy} onCancel={() => setForm(null)}
          onConvert={(target) => act("convert " + target, async () => {
            const res = await convertToSubvolume(`${data?.mount}/${target}`)
            if (res.error) throw new Error(res.error)
          }, `${target} is now a subvolume; the original is kept as ${target}.before-subvolume`)}
          onSubmit={(target, ro) =>
            form.kind === "create"
              ? act("create " + target, () => createSubvolume(uuid, target), `Created subvolume ${target}`)
              : act("snapshot " + (form.source || name), () => snapshotSubvolume(uuid, form.source, target, ro), `Snapshot ${target} taken`)
          } />}

        {error ? (
          <p className="text-xs text-warning" data-testid="pool-subvolumes-error">{error}</p>
        ) : !data ? (
          <p className="text-xs text-muted-foreground">Loading subvolumes...</p>
        ) : rows.length === 0 ? (
          <p className="text-xs text-muted-foreground">
            No subvolumes yet: everything sits in the pool's top level. Make one per data folder (Photos, Documents...) to snapshot and manage each on its own.
          </p>
        ) : (
          <div className="overflow-hidden rounded-lg ring-1 ring-line">
            <table className="w-full text-xs">
              <thead className="bg-muted/40 text-left text-muted-foreground">
                <tr>
                  <th className="px-3 py-2 font-medium">Path</th>
                  <th className="px-3 py-2 font-medium">ID</th>
                  <th className="px-3 py-2" aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {view.rows.map((sv) => (
                  <tr key={sv.id} className="border-t border-line" data-testid="subvolume-row">
                    <td className="max-w-0 px-3 py-2">
                      <p className="truncate font-mono text-foreground" title={sv.path}>{sv.rel}</p>
                      <div className="mt-1 flex flex-wrap gap-1">
                        {sv.snapshot && <Chip>Snapshot</Chip>}
                        {sv.readOnly && <Chip icon={LockIcon}>Read-only</Chip>}
                        {sv.default && <Chip tone="brand">Default</Chip>}
                      </div>
                    </td>
                    <td className="num px-3 py-2 text-muted-foreground">{sv.id}</td>
                    <td className="w-10 px-1 py-1 text-right">
                      <ActionsMenu name={sv.rel} actions={actions(sv)} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <Pager view={view} total={rows.length} onPage={setPage} testId="subvolumes-pager" />
        {data?.mount && <PoolLeftovers mount={data.mount} onChanged={load} />}
        <p className="text-xs text-muted-foreground">
          Folders made here are subvolumes from the start, so snapshot policies can point at them. A plain folder that already holds data can be converted from the Snapshots card.
        </p>
      </div>

      {browsing && <SnapshotBrowser snapshot={browsing} onClose={() => setBrowsing("")} />}
      {deleting && (
        <DeleteSubvolumeDialog
          sv={deleting}
          onClose={() => setDeleting(null)}
          onConfirm={(confirm) =>
            act("delete " + deleting.rel, () => deleteSubvolume(uuid, deleting.rel, confirm), `Deleted ${deleting.rel}`).then(() => setDeleting(null))
          }
        />
      )}
    </DetailSection>
  )
}

// SubvolumeForm names a new subvolume or snapshot. For a new subvolume it
// asks what the path already is: btrfs cannot create a subvolume over an
// existing folder, so a folder that holds data is offered a convert instead.
function SubvolumeForm({ form, mount, busy, onCancel, onSubmit, onConvert }: {
  form: Form
  mount: string
  busy: boolean
  onCancel: () => void
  onSubmit: (target: string, readOnly: boolean) => void
  onConvert: (target: string) => void
}) {
  const base = form.kind === "snapshot" ? (form.source ? form.source.split("/").pop() : "pool") : ""
  const [target, setTarget] = useState(form.kind === "snapshot" ? `snapshots/${base}-${today()}` : "")
  const [readOnly, setReadOnly] = useState(true)
  const [info, setInfo] = useState<SnapshotPathInfo | null>(null)
  const title = form.kind === "create" ? "New subvolume" : `Snapshot ${form.source || "of the whole pool"}`
  const rel = target.trim().replace(/^\/+|\/+$/g, "")
  useEffect(() => {
    setInfo(null)
    if (form.kind !== "create" || !mount || !rel) return
    let live = true
    const t = setTimeout(() => {
      snapshotPathInfo(`${mount}/${rel}`).then((i) => live && setInfo(i)).catch(() => {})
    }, 300)
    return () => {
      live = false
      clearTimeout(t)
    }
  }, [form.kind, mount, rel])
  const exists = !!info && (info.subvolume || !info.reason.endsWith("does not exist"))
  const plain = exists && !info?.subvolume
  return (
    <form
      className="flex flex-col gap-2 well px-3.5 py-3"
      data-testid="subvolume-form"
      onSubmit={(e) => {
        e.preventDefault()
        if (plain) onConvert(rel)
        else onSubmit(target.trim(), readOnly)
      }}
    >
      <p className="text-sm font-medium text-foreground">{title}</p>
      <Input
        value={target}
        onChange={(e) => setTarget(e.target.value)}
        className="rounded-lg font-mono text-xs"
        aria-label={form.kind === "create" ? "Subvolume path" : "Snapshot path"}
        placeholder={form.kind === "create" ? "Photos or shares/family" : "snapshots/name"}
        autoFocus
      />
      <p className="text-xs text-muted-foreground">Path from the top of the pool. Missing parent folders are created.</p>
      {info?.subvolume && <p className="text-xs text-warning" data-testid="subvolume-exists">{rel} is already a subvolume.</p>}
      {plain && (
        <p className="text-xs text-warning" data-testid="subvolume-plain">
          {rel} already exists as a plain folder, so btrfs cannot create a subvolume there. Convert it instead: Cortex makes a
          subvolume, copies the files in with shared blocks (no extra space) and swaps the names, so the path and shares stay
          the same. The original is kept as {rel}.before-subvolume until you remove it. Stop writes to the folder first.
        </p>
      )}
      {form.kind === "snapshot" && (
        <label className="flex items-center gap-2 text-xs text-foreground">
          <input type="checkbox" className="size-3.5" checked={readOnly} onChange={(e) => setReadOnly(e.target.checked)} />
          Read-only (a frozen copy; clear it for a writable clone)
        </label>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" size="sm" variant="outline" className="rounded-lg" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" size="sm" className="rounded-lg" disabled={busy || !target.trim() || !!info?.subvolume}>
          {form.kind === "snapshot" ? "Take snapshot" : plain ? "Convert to subvolume" : "Create"}
        </Button>
      </div>
    </form>
  )
}

function DeleteSubvolumeDialog({ sv, onClose, onConfirm }: { sv: Subvolume; onClose: () => void; onConfirm: (confirm: string) => Promise<void> }) {
  const [confirm, setConfirm] = useState("")
  const [running, setRunning] = useState(false)
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Delete {sv.snapshot ? "snapshot" : "subvolume"} {sv.rel}</DialogTitle>
          <DialogDescription>
            Every file in {sv.rel} is deleted. This cannot be undone. Shares or snapshot policies that point at it stop working.
          </DialogDescription>
        </DialogHeader>
        <ConfirmField name={sv.rel} value={confirm} onChange={setConfirm} />
        <DialogFooter>
          <Button variant="outline" onClick={onClose} className="rounded-lg">
            Cancel
          </Button>
          <Button
            variant="destructive"
            className="rounded-lg"
            disabled={confirm !== sv.rel || running}
            onClick={async () => {
              setRunning(true)
              await onConfirm(confirm)
              setRunning(false)
            }}
          >
            Delete
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
