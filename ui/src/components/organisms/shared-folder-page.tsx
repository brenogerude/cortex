import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { ShareItem } from "@/components/molecules/share-item"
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
import { deleteShare, getShares, SharesError } from "@/lib/api"
import { Icon, LoadingIcon, PlusIcon, RefreshIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Share, SharesData } from "@/lib/types"

// Summary is the one-line read of every share: how many clients can open,
// how many are writable, and what is exposed beyond named accounts.
function Summary({ shares }: { shares: Share[] }) {
  const served = shares.filter((s) => s.enabled && s.pathOk).length
  const broken = shares.filter((s) => s.enabled && !s.pathOk).length
  const writable = shares.filter((s) => !s.readOnly).length
  const guests = shares.filter((s) => s.guestOk).length
  const hidden = shares.filter((s) => !s.browseable).length
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="share-summary">
      <FigureStrip>
        <Figure label="Shares" value={String(shares.length)} sub={broken ? `${broken} folder${broken === 1 ? "" : "s"} missing` : `${served} served`} tone={broken ? "bad" : "ok"} />
        <Figure label="Read/write" value={String(writable)} sub={`${shares.length - writable} read only`} />
        <Figure label="Guest access" value={String(guests)} sub={guests ? "open without a password" : "accounts only"} tone={guests ? "warn" : undefined} />
        <Figure label="Hidden" value={String(hidden)} sub="not in the share list" />
      </FigureStrip>
    </div>
  )
}

// SharedFolderPage lists the real shares in smb.conf. Each share is checked
// against the filesystem: one whose folder is gone is flagged, with the
// folder of the same name on a mounted pool offered as the fix. Each share
// is a card; its record, Edit and Remove live in its side sheet.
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
        <Panel className="flex flex-col gap-4">
          <div className="flex items-center gap-2.5">
            <div className="min-w-0 flex-1">
              <h2 className="truncate text-sm leading-5 font-medium text-foreground">Shares</h2>
              <p className="micro truncate">{data.configPath}</p>
            </div>
          </div>
          <Summary shares={data.shares} />
          <div className="grid gap-3 lg:grid-cols-2">
            {data.shares.map((s) => (
              <ShareItem key={s.name} share={s} onEdit={() => setEditing(s)} onRemove={() => setDeleting(s)} />
            ))}
          </div>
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
