import { useCallback, useEffect, useState } from "react"

import { StateMark } from "@/components/molecules/container-row"
import { DetailSheet } from "@/components/molecules/detail-sheet"
import { JobView, StackEditor } from "@/components/organisms/stack-editor"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { getStackFiles, getStackHistory, getStackVersion, removeStack } from "@/lib/api"
import { relativeTime } from "@/lib/format"
import { AlertIcon, CheckIcon, Icon, LoadingIcon, StackIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { StackFiles, StackJob, StackVersion } from "@/lib/types"

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

// useLeave asks before unsaved edits, or an open terminal, are lost. leave
// runs f at once when there is nothing to lose. lost says what edits are.
export function useLeave(lost = "What you changed in the Compose file or its variables was not deployed.") {
  const [edits, setDirty] = useState(false)
  const [shell, setShell] = useState(false)
  const dirty = edits || shell
  const [then, setThen] = useState<(() => void) | null>(null)
  const leave = (f: () => void) => (dirty ? setThen(() => f) : f())
  const dialog = then && (
    <Dialog open onOpenChange={(v) => !v && setThen(null)}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="discard">
        <DialogHeader>
          <DialogTitle>{shell ? "Close the terminal?" : "Discard your changes?"}</DialogTitle>
          <DialogDescription>{shell ? "What runs in it ends too." : lost}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={() => setThen(null)}>{shell ? "Keep it open" : "Keep editing"}</Button>
          <Button
            variant="destructive"
            className="rounded-lg"
            onClick={() => {
              setDirty(false)
              setShell(false)
              setThen(null)
              then()
            }}
          >
            {shell ? "Close" : "Discard"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
  return { setDirty, setShell, leave, dialog }
}

// NewStackSheet makes a stack from a pasted or opened Compose file. Once its
// deploy starts it shows that; onOpen goes to the stack.
export function NewStackSheet({ onOpen, onClose }: { onOpen: (name: string) => void; onClose: () => void }) {
  const [name, setName] = useState("")
  const [job, setJob] = useState<StackJob | null>(null)
  const { setDirty, leave, dialog } = useLeave()
  return (
    <DetailSheet wide title={name || "New stack"} subtitle="From a Compose file" mark={<StateMark icon={StackIcon} tone="idle" />} onClose={() => leave(onClose)} testId="new-stack">
      {name ? (
        <>
          <JobView name={name} onEnd={setJob} />
          {job && <Button className="self-start rounded-lg" onClick={() => onOpen(name)}>Open {name}</Button>}
        </>
      ) : (
        <StackEditor onDirty={setDirty} onDeploying={setName} />
      )}
      {dialog}
    </DetailSheet>
  )
}

// StackFilesTab edits the files of a stack Cortex deploys. draft is another
// version to start from.
export function StackFilesTab({ name, draft, onDirty, onDeploying }: {
  name: string
  draft?: StackFiles
  onDirty: (d: boolean) => void
  onDeploying: (name: string) => void
}) {
  const [files, setFiles] = useState<StackFiles | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    let live = true
    getStackFiles(name).then((v) => live && setFiles(v)).catch((e: unknown) => live && setError(said(e)))
    return () => {
      live = false
    }
  }, [name])
  if (error) return <p className="text-sm text-danger">Could not read its files: {error}</p>
  if (!files) return <Icon icon={LoadingIcon} size={18} className="animate-spin text-muted-foreground" />
  return <StackEditor fixed={name} files={draft ?? files} deployed={files} onDirty={onDirty} onDeploying={onDeploying} />
}

function VersionRow({ name, v, current, onUse }: { name: string; v: StackJob; current: boolean; onUse: (f: StackFiles) => void }) {
  const [full, setFull] = useState<StackVersion | null>(null)
  async function toggle() {
    if (full) {
      setFull(null)
      return
    }
    try {
      setFull(await getStackVersion(name, v.id))
    } catch (e) {
      toast.error("Could not read this version", said(e))
    }
  }
  return (
    <li className="flex flex-col gap-2 px-3.5 py-2.5 text-xs" data-testid="version">
      <div className="flex items-center gap-2.5">
        <Icon icon={v.state === "failed" ? AlertIcon : v.state === "running" ? LoadingIcon : CheckIcon} size={14} className={v.state === "failed" ? "text-danger" : v.state === "running" ? "animate-spin" : "text-success"} />
        <div className="min-w-0 flex-1">
          <p className="font-medium text-foreground" title={v.at}>{relativeTime(v.at)}{current && <span className="font-normal text-muted-foreground">, the files it has now</span>}</p>
          <p className="truncate text-muted-foreground" title={v.error}>{v.error || `from ${v.from}`}</p>
        </div>
        <Button size="sm" variant="ghost" className="rounded-lg" aria-expanded={Boolean(full)} onClick={() => void toggle()}>{full ? "Hide" : "Show"}</Button>
      </div>
      {full && (
        <>
          <pre className="max-h-72 overflow-auto rounded-lg bg-muted p-3 font-mono leading-5">{full.compose}</pre>
          {full.log.length > 0 && <pre className="max-h-48 overflow-auto rounded-lg bg-muted p-3 font-mono leading-5 whitespace-pre-wrap">{full.log.join("\n")}</pre>}
          {!current && <Button size="sm" variant="outline" className="self-start rounded-lg" onClick={() => onUse({ compose: full.compose, env: full.env })}>Open in the editor</Button>}
        </>
      )}
    </li>
  )
}

// StackHistoryTab lists what was deployed before. Going back opens those
// files in the editor, where the check says what would change.
export function StackHistoryTab({ name, at, onUse }: { name: string; at: string; onUse: (f: StackFiles) => void }) {
  const [list, setList] = useState<StackJob[] | null>(null)
  useEffect(() => {
    let live = true
    getStackHistory(name).then((h) => live && setList(h.versions)).catch(() => live && setList([]))
    return () => {
      live = false
    }
  }, [name, at])
  if (!list) return <Icon icon={LoadingIcon} size={18} className="animate-spin text-muted-foreground" />
  if (list.length === 0) return <p className="text-sm text-muted-foreground">Not deployed from here yet.</p>
  return <ul className="divide-y divide-line well p-0">{list.map((v, i) => <VersionRow key={v.id} name={name} v={v} current={i === 0} onUse={onUse} />)}</ul>
}

function Box({ checked, onChange, label, hint }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint: string }) {
  return (
    <label className="flex items-start gap-2.5 text-sm">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} className="mt-0.5 size-4 accent-brand" />
      <span>{label}<span className="block text-xs text-muted-foreground">{hint}</span></span>
    </label>
  )
}

// RemoveStackDialog takes a stack down. Data goes only when its box is
// ticked, and then the name is asked for.
export function RemoveStackDialog({ name, managed, guarded, onStarted, onClose }: {
  name: string
  managed: boolean
  /** It holds a protected container. */
  guarded: boolean
  onStarted: () => void
  onClose: () => void
}) {
  const [volumes, setVolumes] = useState(false)
  const [files, setFiles] = useState(false)
  const [typed, setTyped] = useState("")
  const [busy, setBusy] = useState(false)
  const ask = guarded || volumes
  const go = useCallback(async () => {
    setBusy(true)
    try {
      await removeStack(name, { volumes, files, confirm: typed || undefined })
      toast.success(`Removing ${name}`)
      onStarted()
    } catch (e) {
      toast.error(`Could not remove ${name}`, said(e))
      setBusy(false)
    }
  }, [name, volumes, files, typed, onStarted])
  return (
    <Dialog open onOpenChange={(v) => !v && !busy && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="remove-stack">
        <DialogHeader>
          <DialogTitle>Remove {name}?</DialogTitle>
          <DialogDescription>Its containers and networks are deleted. Folders on the server and images stay.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Box checked={volumes} onChange={setVolumes} label="Delete its volumes too" hint="The data in them is gone for good." />
          {managed && <Box checked={files} onChange={setFiles} label="Delete its Compose file and variables too" hint="Otherwise it stays in the list, to deploy again." />}
          {ask && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="remove-confirm">Type <span className="font-mono">{name}</span> to go on.</Label>
              <Input id="remove-confirm" value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} className="rounded-lg font-mono" />
            </div>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" disabled={busy} onClick={onClose}>Cancel</Button>
          <Button variant="destructive" className="rounded-lg" disabled={busy || (ask && typed !== name)} onClick={() => void go()}>Remove</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
