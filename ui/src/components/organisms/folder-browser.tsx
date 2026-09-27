import { useCallback, useEffect, useState } from "react"

import { Button } from "@/components/ui/button"
import { browseFolder } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { Icon, FileIcon, FolderIcon, FolderUpIcon, LoadingIcon } from "@/lib/icons"
import { cn } from "@/lib/utils"
import type { BackupRoot, BrowseData } from "@/lib/types"

// FolderBrowser walks the folders of the mounted pools (server-checked: it
// never lists anything off a pool, nor follows a symlink out of one).
// selectable picks which entries get a checkbox: "all" for sources and
// restore items, "none" when only the current folder matters (a target).
// Selected paths are owned by the caller; onPath reports each folder the
// user opens (not the starting one).
export function FolderBrowser({
  roots,
  start,
  lockRoot,
  selectable,
  selected,
  onToggle,
  onPath,
}: {
  roots: BackupRoot[]
  start: string
  lockRoot?: string // stay inside this folder (the restore explorer)
  selectable: "all" | "none"
  selected?: string[]
  onToggle?: (path: string, on: boolean) => void
  onPath?: (path: string) => void
}) {
  const [path, setPath] = useState(start)
  const [data, setData] = useState<BrowseData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)

  const open = useCallback(
    async (p: string, byUser = true) => {
      setLoading(true)
      try {
        const d = await browseFolder(p)
        setData(d)
        setPath(d.path)
        setError("")
        if (byUser) onPath?.(d.path)
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
      } finally {
        setLoading(false)
      }
    },
    [onPath],
  )
  useEffect(() => {
    if (start) void open(start, false)
    // only on mount: later navigation is the user's
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const join = (name: string) => `${path.replace(/\/+$/, "")}/${name}`
  const canUp = data?.parent && (!lockRoot || data.path !== lockRoot)

  return (
    <div className="flex min-w-0 flex-col gap-2" data-testid="folder-browser">
      {!lockRoot && roots.length > 1 && (
        <div className="flex flex-wrap gap-1">
          {roots.map((r) => (
            <Button key={r.path} type="button" size="sm" variant={data?.root === r.path ? "secondary" : "ghost"}
              className="h-7 rounded-lg px-2.5 text-xs" onClick={() => void open(r.path)}>
              {r.name}
            </Button>
          ))}
        </div>
      )}
      <div className="flex items-center gap-1.5">
        <Button type="button" variant="ghost" size="icon-sm" aria-label="Up one folder" disabled={!canUp || loading}
          onClick={() => data?.parent && void open(data.parent)}>
          <Icon icon={FolderUpIcon} size={15} />
        </Button>
        <p className="min-w-0 flex-1 truncate font-mono text-xs text-foreground" data-testid="browser-path" title={path}>
          {path || "-"}
        </p>
        {loading && <Icon icon={LoadingIcon} size={14} className="animate-spin text-muted-foreground" />}
      </div>
      {error && <p className="text-xs text-danger" role="alert">{error}</p>}
      <ul className="max-h-64 overflow-y-auto rounded-lg border border-input" aria-label="Folder contents">
        {data && data.entries.length === 0 && (
          <li className="px-3 py-4 text-center text-xs text-muted-foreground">This folder is empty.</li>
        )}
        {data?.entries.map((e) => {
          const full = join(e.name)
          const checked = selected?.includes(full) ?? false
          return (
            <li key={e.name} className={cn("flex items-center gap-2 border-b border-line px-2 py-1.5 last:border-b-0", checked && "bg-brand/5")}
              data-testid="browser-entry">
              {selectable === "all" && (
                <input type="checkbox" className="size-4 accent-primary" checked={checked} disabled={e.symlink}
                  aria-label={`Select ${e.name}`} onChange={(ev) => onToggle?.(full, ev.target.checked)} />
              )}
              <Icon icon={e.isDir ? FolderIcon : FileIcon} size={14} className={e.isDir ? "text-brand" : "text-muted-foreground"} />
              {e.isDir && !e.symlink ? (
                <button type="button" className="min-w-0 flex-1 truncate rounded-md text-left text-sm text-foreground outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
                  onClick={() => void open(full)}>
                  {e.name}
                </button>
              ) : (
                <span className="min-w-0 flex-1 truncate text-sm text-foreground">
                  {e.name}
                  {e.symlink && <span className="text-xs text-muted-foreground"> (link, not followed)</span>}
                </span>
              )}
              <span className="shrink-0 text-xs text-muted-foreground num">{e.isDir ? "" : formatBytes(e.size)}</span>
            </li>
          )
        })}
      </ul>
      {data?.truncated && <p className="text-xs text-warning">Showing the first 2000 entries of this folder.</p>}
    </div>
  )
}
