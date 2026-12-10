import { useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { browseSnapshot, restoreSnapshot, snapshotDownloadUrl } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { CameraIcon, DownloadIcon, FileIcon, FolderIcon, FolderUpIcon, Icon, ReplaceIcon, RestoreIcon, SymlinkIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { SnapshotBrowse, SnapshotEntry } from "@/lib/types"

const STAMP = /^(\d{4})-(\d{2})-(\d{2})_(\d{2})-(\d{2})-(\d{2})$/

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

function base(p: string): string {
  return p.slice(p.lastIndexOf("/") + 1)
}

// snapshotTime reads a snapshot's name as its time when it is one of ours
// (2026-12-09_03-00-00), else "".
export function snapshotTime(path: string): string {
  const m = STAMP.exec(base(path))
  if (!m) return ""
  const d = new Date(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6])
  return d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })
}

function join(dir: string, name: string): string {
  return dir ? `${dir}/${name}` : name
}

function modified(iso: string): string {
  return iso ? new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : ""
}

function download(snapshot: string, rel: string, name: string) {
  const a = document.createElement("a")
  a.href = snapshotDownloadUrl(snapshot, rel)
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
}

type Replace = { rel: string; name: string; dir: boolean }

// SnapshotBrowser opens a read-only snapshot like a folder: walk its tree,
// download a file (or a folder as .tar.gz), and restore one into the live
// subvolume, either as a copy beside the current one or in its place (the
// server snapshots the subvolume first).
export function SnapshotBrowser({ snapshot, onClose }: { snapshot: string; onClose: () => void }) {
  const [dir, setDir] = useState("")
  const [data, setData] = useState<SnapshotBrowse | null>(null)
  const [error, setError] = useState("")
  const [replacing, setReplacing] = useState<Replace | null>(null)

  const load = useCallback((rel: string) => {
    setData(null)
    setError("")
    browseSnapshot(snapshot, rel).then(setData).catch((e) => setError(errText(e)))
  }, [snapshot])
  useEffect(() => load(dir), [load, dir])

  const origin = data?.origin ?? ""
  const crumbs = dir ? dir.split("/") : []
  const time = snapshotTime(snapshot)

  async function restoreCopy(rel: string, name: string) {
    try {
      const res = await restoreSnapshot(snapshot, rel, "copy")
      if (res.error) throw new Error(res.error)
      toast.success(`Restored a copy of ${name}`, `Beside the current one, named "(restored ${base(snapshot)})".`)
    } catch (e) {
      toast.error(`Could not restore ${name}`, errText(e))
    }
  }

  // actions on one item, by its path inside the snapshot
  function actions(rel: string, name: string, kind: SnapshotEntry["kind"]): MenuAction[] {
    const out: MenuAction[] = []
    if (kind === "file" || kind === "dir") {
      out.push({ label: kind === "dir" ? "Download as .tar.gz" : "Download", aria: `Download ${name}`, icon: DownloadIcon,
        run: () => download(snapshot, rel, kind === "dir" ? `${name}.tar.gz` : name) })
    }
    const why = origin ? undefined : "The subvolume this snapshot was taken of is gone"
    out.push(
      { label: "Restore a copy", aria: `Restore a copy of ${name}`, icon: RestoreIcon, disabled: !origin, title: why, run: () => void restoreCopy(rel, name) },
      { label: "Replace current", aria: `Replace current ${name}`, icon: ReplaceIcon, tone: "warn", disabled: !origin, title: why,
        run: () => setReplacing({ rel, name, dir: kind === "dir" }) },
    )
    return out
  }

  return (
    <DetailSheet
      title={time || base(snapshot)}
      subtitle={snapshot}
      mark={<GlyphTile icon={CameraIcon} hue="blue" size="md" />}
      badge={<Chip>Read-only</Chip>}
      onClose={onClose}
      testId="snapshot-browser"
    >
      <p className="text-xs text-muted-foreground" data-testid="snapshot-origin">
        {data && (origin
          ? <>Taken of <span className="font-mono text-foreground">{origin}</span>. Restore puts files back there.</>
          : "The subvolume this snapshot was taken of is gone: files can be downloaded, not restored in place.")}
      </p>

      <nav className="flex flex-wrap items-center gap-1 text-xs" aria-label="Folder path" data-testid="snapshot-crumbs">
        <button type="button" className="rounded px-1 font-mono text-foreground hover:bg-muted" onClick={() => setDir("")}>{base(snapshot)}</button>
        {crumbs.map((c, i) => (
          <span key={i} className="flex items-center gap-1">
            <span className="text-muted-foreground">/</span>
            <button type="button" className="rounded px-1 font-mono text-foreground hover:bg-muted" onClick={() => setDir(crumbs.slice(0, i + 1).join("/"))}>{c}</button>
          </span>
        ))}
        {dir && (
          <span className="ml-auto flex gap-1.5">
            <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setDir(crumbs.slice(0, -1).join("/"))}>
              <Icon icon={FolderUpIcon} size={14} /> Up
            </Button>
            <ActionsMenu name={base(dir)} actions={actions(dir, base(dir), "dir")} />
          </span>
        )}
      </nav>

      {error ? (
        <p className="text-xs text-warning" data-testid="snapshot-browse-error">{error}</p>
      ) : !data ? (
        <p className="text-xs text-muted-foreground">Loading...</p>
      ) : data.entries.length === 0 ? (
        <p className="text-xs text-muted-foreground">This folder was empty when the snapshot was taken.</p>
      ) : (
        <div className="overflow-hidden rounded-lg ring-1 ring-line">
          <table className="w-full text-xs">
            <thead className="bg-muted/40 text-left text-muted-foreground">
              <tr>
                <th className="px-3 py-2 font-medium">Name</th>
                <th className="px-3 py-2 text-right font-medium">Size</th>
                <th className="hidden px-3 py-2 font-medium sm:table-cell">Modified</th>
                <th className="px-1 py-2" aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data.entries.map((e) => (
                <tr key={e.name} className="border-t border-line" data-testid="snapshot-entry">
                  <td className="max-w-0 px-3 py-1.5">
                    {e.kind === "dir" ? (
                      <button type="button" className="flex w-full min-w-0 items-center gap-2 text-left text-foreground hover:underline"
                        onClick={() => setDir(join(dir, e.name))} aria-label={`Open ${e.name}`}>
                        <Icon icon={FolderIcon} size={15} className="shrink-0 text-info" />
                        <span className="truncate">{e.name}</span>
                      </button>
                    ) : (
                      <span className="flex min-w-0 items-center gap-2 text-foreground">
                        <Icon icon={e.kind === "link" ? SymlinkIcon : FileIcon} size={15} className="shrink-0 text-muted-foreground" />
                        <span className="truncate" title={e.name}>{e.name}</span>
                      </span>
                    )}
                  </td>
                  <td className="num px-3 py-1.5 text-right text-muted-foreground">{e.kind === "file" ? formatBytes(e.size) : ""}</td>
                  <td className="hidden px-3 py-1.5 whitespace-nowrap text-muted-foreground sm:table-cell">{modified(e.modified)}</td>
                  <td className="w-10 px-1 py-0.5 text-right"><ActionsMenu name={e.name} actions={actions(join(dir, e.name), e.name, e.kind)} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {data?.truncated && <p className="text-xs text-muted-foreground">Only the first {data.entries.length} items are listed.</p>}

      {replacing && (
        <ReplaceDialog item={replacing} origin={origin} snapshot={snapshot} onClose={() => setReplacing(null)} />
      )}
    </DetailSheet>
  )
}

function ReplaceDialog({ item, origin, snapshot, onClose }: { item: Replace; origin: string; snapshot: string; onClose: () => void }) {
  const [running, setRunning] = useState(false)
  const target = `${origin}/${item.rel}`
  async function go() {
    setRunning(true)
    try {
      const res = await restoreSnapshot(snapshot, item.rel, "replace")
      if (res.error) throw new Error(res.error)
      toast.success(`Restored ${item.name}`, `The version from ${snapshotTime(snapshot) || base(snapshot)} is back in place.`)
      onClose()
    } catch (e) {
      toast.error(`Could not restore ${item.name}`, errText(e))
      setRunning(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Replace {item.name}</DialogTitle>
          <DialogDescription>
            The current <span className="font-mono">{target}</span> is replaced by the {item.dir ? "folder" : "file"} from this snapshot.
            {item.dir && " Files added to it since then are removed."} A snapshot of {base(origin)} is taken first, under
            .snapshots/before-restore, so the current version can still be recovered.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} className="rounded-lg">Cancel</Button>
          <Button className="rounded-lg" disabled={running} onClick={go}>Replace current</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
