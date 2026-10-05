import { useCallback, useEffect, useState } from "react"

import { ActionsMenu } from "@/components/molecules/actions-menu"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ShareDialog } from "@/components/organisms/share-dialog"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { deleteShare, getShares, SharesError } from "@/lib/api"
import { Icon, DeleteIcon, EditIcon, LoadingIcon, PlusIcon, RefreshIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Share, SharesData } from "@/lib/types"

// access summarizes who can do what, the way smb.conf decides it.
function access(s: Share): string {
  const who = s.validUsers.length ? s.validUsers.join(", ") : "all accounts"
  return `${s.readOnly ? "read-only" : "read/write"} - ${who}${s.guestOk ? " + guests" : ""}${s.browseable ? "" : " - hidden"}`
}

// SharedFolderPage lists the real shares in smb.conf. Each share is checked
// against the filesystem: one whose folder is gone is flagged, with the
// folder of the same name on a mounted pool offered as the fix.
export function SharedFolderPage() {
  const [data, setData] = useState<SharesData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<Share | null>(null)
  const [deleting, setDeleting] = useState<Share | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getShares())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  async function remove(s: Share) {
    try {
      setData(await deleteShare(s.name))
      toast.success(`Removed share ${s.name}`, `${s.path} and its files are untouched.`)
      setDeleting(null)
    } catch (e) {
      if (e instanceof SharesError && e.data) setData(e.data)
      toast.error(`Could not remove ${s.name}`, e instanceof Error ? e.message : String(e))
    }
  }

  const broken = data?.shares.filter((s) => !s.pathOk) ?? []
  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh shares">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
        <Button className="rounded-lg" onClick={() => setCreating(true)} disabled={!data}>
          <Icon icon={PlusIcon} size={17} />
          Create
        </Button>
      </HeaderActions>

      {broken.length > 0 && (
        <Panel className="border border-warning/25 bg-warning/5 text-sm" data-testid="broken-banner">
          <p className="font-medium text-warning">
            {broken.length} share{broken.length === 1 ? "" : "s"} point{broken.length === 1 ? "s" : ""} at a folder that is not there
          </p>
          <p className="text-xs text-muted-foreground">
            Clients get an error opening {broken.map((s) => s.name).join(", ")}. Edit a share to point it at its folder on a mounted pool.
          </p>
        </Panel>
      )}

      {error && !data ? (
        <Panel className="text-sm text-danger">Could not load shares: {error}</Panel>
      ) : data === null ? (
        <Panel className="flex items-center justify-center text-muted-foreground">
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        </Panel>
      ) : data.error ? (
        <Panel className="text-sm text-danger">{data.error}</Panel>
      ) : data.shares.length === 0 ? (
        <Panel className="text-sm text-muted-foreground">No shares in {data.configPath} yet. Create one to serve a folder over SMB.</Panel>
      ) : (
        <Panel className="p-2">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Folder</TableHead>
                <TableHead>Access</TableHead>
                <TableHead>Protocols</TableHead>
                <TableHead className="w-20" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.shares.map((s) => (
                <TableRow key={s.name} data-testid="share-row">
                  <TableCell>
                    <p className="font-medium text-foreground">{s.name}</p>
                    {s.comment && <p className="text-xs text-muted-foreground">{s.comment}</p>}
                  </TableCell>
                  <TableCell>
                    <p className="font-mono text-xs text-foreground">{s.path || "(none)"}</p>
                    {!s.pathOk && (
                      <p className="text-xs text-danger" data-testid="path-problem">
                        {s.pathProblem}{s.suggested ? ` - found at ${s.suggested}` : ""}
                      </p>
                    )}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">{access(s)}</TableCell>
                  <TableCell>
                    <div className="flex gap-1">
                      <StatusBadge tone={s.enabled ? (s.pathOk ? "ok" : "bad") : "idle"}>SMB {s.enabled ? "on" : "off"}</StatusBadge>
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end">
                      <ActionsMenu name={s.name} actions={[
                        { label: "Edit", aria: `Edit ${s.name}`, icon: EditIcon, run: () => setEditing(s) },
                        { label: "Remove", aria: `Remove ${s.name}`, icon: DeleteIcon, run: () => setDeleting(s), tone: "danger" },
                      ]} />
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Panel>
      )}

      {data && creating && <ShareDialog open onOpenChange={setCreating} data={data} onSaved={setData} />}
      {data && editing && (
        <ShareDialog key={editing.name} open onOpenChange={(v) => !v && setEditing(null)} share={editing} data={data} onSaved={setData} />
      )}
      {deleting && (
        <Dialog open onOpenChange={(v) => !v && setDeleting(null)}>
          <DialogContent className="sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Remove share {deleting.name}?</DialogTitle>
              <DialogDescription>
                The [{deleting.name}] section is removed from smb.conf and clients can no longer open it. The folder <span className="font-mono">{deleting.path}</span> and
                every file in it stay exactly where they are.
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" onClick={() => setDeleting(null)} className="rounded-lg">Cancel</Button>
              <Button variant="destructive" onClick={() => remove(deleting)} className="rounded-lg">Remove share</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}
