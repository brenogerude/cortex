import { useEffect, useState } from "react"

import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { saveShare, SharesError, snapshotPathInfo } from "@/lib/api"
import { Icon, DeleteIcon, PlusIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Share, SharesData, SnapshotPathInfo } from "@/lib/types"

// blank is a new share: served, writable, visible, no guests, everyone
// authenticated. These are the form's defaults, not Samba's (Samba's own
// default is read-only).
function blank(): Share {
  return {
    name: "", path: "", comment: "", enabled: true, readOnly: false, browseable: true, guestOk: false,
    validUsers: [], custom: [], pathOk: false, pathProblem: "", suggested: "",
    subvolume: false, snapshotPolicy: "", createSubvolume: false,
  }
}

// ShareDialog creates a share, or edits one (renaming it when the name
// changes). The server checks the folder exists and runs testparm before
// smb.conf is touched; its message is shown as-is when it refuses.
export function ShareDialog({
  open,
  onOpenChange,
  share,
  data,
  onSaved,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  share?: Share // absent: create
  data: SharesData
  onSaved: (d: SharesData) => void
}) {
  const [s, setS] = useState<Share>(() => (share ? { ...share, custom: share.custom.map((c) => ({ ...c })) } : blank()))
  const [users, setUsers] = useState(() => (share?.validUsers ?? []).join(" "))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const set = <K extends keyof Share>(k: K, v: Share[K]) => setS((p) => ({ ...p, [k]: v }))
  // info is what btrfs says about the typed folder; null while unknown or
  // when the path is not on a mounted pool.
  const [info, setInfo] = useState<SnapshotPathInfo | null>(null)
  const [asSubvolume, setAsSubvolume] = useState(true)
  useEffect(() => {
    const p = s.path.trim()
    setInfo(null)
    if (!p.startsWith("/") || p.length < 2) return
    let live = true
    const t = setTimeout(() => {
      snapshotPathInfo(p).then((i) => live && setInfo(i)).catch(() => {})
    }, 300)
    return () => {
      live = false
      clearTimeout(t)
    }
  }, [s.path])
  const missing = !!info && !info.subvolume && info.reason.endsWith("does not exist")

  function addUser(u: string) {
    const list = users.split(/\s+/).filter(Boolean)
    if (!list.includes(u)) setUsers([...list, u].join(" "))
  }

  async function save() {
    setSaving(true)
    setError("")
    try {
      const out = await saveShare({ ...s, createSubvolume: missing && asSubvolume, validUsers: users.split(/[\s,]+/).filter(Boolean) }, share?.name)
      toast.success(share ? `Saved ${s.name}` : `Created ${s.name}`, "smb.conf updated; Samba reloaded it.")
      onSaved(out)
      onOpenChange(false)
    } catch (e) {
      if (e instanceof SharesError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  const fixable = share && !share.pathOk && share.suggested && s.path === share.path
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{share ? `Edit ${share.name}` : "New shared folder"}</DialogTitle>
          <DialogDescription>
            A share is a [section] of {data.configPath}. The folder is on a mounted pool or volume; a new one on a btrfs pool can be
            made as a subvolume, so it can be snapshotted. Files are never moved or deleted from here.
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4">
          <SettingRow label="Name" hint={"What clients see, e.g. \\\\nas\\Media. A trailing $ hides it."} htmlFor="share-name">
            <Input id="share-name" value={s.name} maxLength={64} onChange={(e) => set("name", e.target.value)} className="w-56 rounded-lg" />
          </SettingRow>

          <div className="flex flex-col gap-2">
            <SettingRow label="Folder" hint="Absolute path, e.g. a subvolume of a pool." htmlFor="share-path">
              <Input
                id="share-path"
                value={s.path}
                list="share-roots"
                placeholder={data.roots[0] ? `${data.roots[0]}/...` : "/mnt/..."}
                onChange={(e) => set("path", e.target.value)}
                className="w-56 rounded-lg font-mono text-xs"
              />
            </SettingRow>
            <datalist id="share-roots">
              {data.roots.map((r) => <option key={r} value={r} />)}
            </datalist>
            {data.roots.length > 0 && (
              <div className="flex flex-wrap items-center justify-end gap-1 text-xs text-muted-foreground">
                <span>On:</span>
                {data.roots.map((r) => (
                  <Button key={r} type="button" variant="outline" size="sm" className="h-6 px-2 font-mono text-xs"
                    onClick={() => set("path", s.name ? `${r}/${s.name}` : r)}>
                    {r}{s.name ? `/${s.name}` : ""}
                  </Button>
                ))}
              </div>
            )}
            {info?.subvolume && (
              <p className="text-right text-xs text-success" data-testid="path-subvolume">Subvolume: it can be snapshotted.</p>
            )}
            {info && !info.subvolume && !missing && (
              <p className="text-right text-xs text-warning" data-testid="path-plain">
                Plain folder: btrfs snapshots whole subvolumes. Convert it under Snapshots to snapshot it; the path stays the same.
              </p>
            )}
            {missing && (
              <label className="flex items-center justify-end gap-2 text-xs text-foreground" data-testid="path-create">
                <input type="checkbox" className="size-4 accent-primary" checked={asSubvolume} onChange={(e) => setAsSubvolume(e.target.checked)} />
                {s.path.trim()} does not exist: create it as a subvolume
              </label>
            )}
            {fixable && (
              <p className="rounded-lg border border-warning/25 bg-warning/5 px-3 py-2.5 text-xs text-warning" role="alert" data-testid="path-fix">
                {share.path} {share.pathProblem}. A folder with the same name is on a mounted pool:{" "}
                <button type="button" className="rounded-md font-mono underline outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50" onClick={() => set("path", share.suggested)}>
                  use {share.suggested}
                </button>
              </p>
            )}
          </div>

          <SettingRow label="Description" hint="comment: shown next to the share in some clients." htmlFor="share-comment">
            <Input id="share-comment" value={s.comment} maxLength={128} onChange={(e) => set("comment", e.target.value)} className="w-56 rounded-lg" />
          </SettingRow>

          <fieldset className="flex flex-col gap-3 border-t border-line pt-3">
            <legend className="micro">Protocols</legend>
            <SettingRow label="SMB" hint="Off keeps the share in smb.conf but stops serving it (available = no)." htmlFor="share-smb">
              <ToggleSwitch id="share-smb" checked={s.enabled} onChange={(v) => set("enabled", v)} />
            </SettingRow>
          </fieldset>

          <fieldset className="flex flex-col gap-3 border-t border-line pt-3">
            <legend className="micro">Access</legend>
            <SettingRow label="Read only" hint="read only = yes: nobody can write, whatever their account." htmlFor="share-ro">
              <ToggleSwitch id="share-ro" checked={s.readOnly} onChange={(v) => set("readOnly", v)} />
            </SettingRow>
            <SettingRow label="Visible when browsing" hint="browseable: off hides it from the share list; it still opens by name." htmlFor="share-browse">
              <ToggleSwitch id="share-browse" checked={s.browseable} onChange={(v) => set("browseable", v)} />
            </SettingRow>
            <SettingRow label="Guest access" hint="guest ok: connect without a password (needs guest mapping in File Services)." htmlFor="share-guest">
              <ToggleSwitch id="share-guest" checked={s.guestOk} onChange={(v) => set("guestOk", v)} />
            </SettingRow>
            <div className="flex flex-col gap-1.5">
              <SettingRow label="Allowed users" hint="valid users: empty allows every Samba account. Groups as @name." htmlFor="share-users">
                <Input id="share-users" value={users} placeholder="everyone" onChange={(e) => setUsers(e.target.value)}
                  className="w-56 rounded-lg font-mono text-xs" />
              </SettingRow>
              {data.users.length > 0 && (
                <div className="flex flex-wrap items-center justify-end gap-1 text-xs text-muted-foreground">
                  <span>Samba accounts:</span>
                  {data.users.map((u) => (
                    <Button key={u} type="button" variant="outline" size="sm" className="h-6 px-2 font-mono text-xs" onClick={() => addUser(u)}>
                      + {u}
                    </Button>
                  ))}
                </div>
              )}
            </div>
          </fieldset>

          <fieldset className="flex flex-col gap-2 border-t border-line pt-3" data-testid="share-custom">
            <legend className="micro">Other parameters</legend>
            <p className="text-xs text-muted-foreground">
              Extra smb.conf lines for this share (create mask, vfs objects = fruit streams_xattr ...). Only common share settings are accepted; keys that run commands, change the user or load other files are refused.
            </p>
            {s.custom.map((c, i) => (
              <div key={i} className="flex items-center gap-2">
                <Input aria-label={`Parameter ${i + 1} name`} value={c.key} placeholder="create mask"
                  onChange={(e) => set("custom", s.custom.map((x, j) => (j === i ? { ...x, key: e.target.value } : x)))}
                  className="flex-1 rounded-lg font-mono text-xs" />
                <span className="text-muted-foreground">=</span>
                <Input aria-label={`Parameter ${i + 1} value`} value={c.value} placeholder="0660"
                  onChange={(e) => set("custom", s.custom.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))}
                  className="flex-1 rounded-lg font-mono text-xs" />
                <Button type="button" variant="ghost" size="icon-sm" aria-label={`Remove parameter ${c.key || i + 1}`}
                  onClick={() => set("custom", s.custom.filter((_, j) => j !== i))}>
                  <Icon icon={DeleteIcon} size={14} />
                </Button>
              </div>
            ))}
            <div>
              <Button type="button" variant="outline" size="sm" onClick={() => set("custom", [...s.custom, { key: "", value: "" }])}>
                <Icon icon={PlusIcon} size={14} /> Add parameter
              </Button>
            </div>
          </fieldset>

          {error && <p className="text-sm text-danger" role="alert" data-testid="share-error">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} className="rounded-lg">Cancel</Button>
          <Button onClick={save} disabled={saving || !s.name.trim() || !s.path.trim()} className="rounded-lg">
            {saving ? "Saving..." : share ? "Save" : "Create"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
