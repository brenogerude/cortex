import { lazy, Suspense, useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { ActionsMenu } from "@/components/molecules/actions-menu"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  changeContainerFile, FileChangedError, getContainerFile, getContainerFileVersion, getContainerFileVersions, getContainerFolder, getContainerPlaces, writeContainerFile,
} from "@/lib/api"
import { fileName, folderOf, joinPath, nameProblem, outcomeText, problemIn } from "@/lib/container-files"
import { formatBytes, relativeTime } from "@/lib/format"
import { AlertIcon, ArrowLeftIcon, DeleteIcon, EditIcon, FileIcon, FolderIcon, FolderUpIcon, Icon, LoadingIcon, PlusIcon, RestartIcon, RestoreIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Container, ContainerFile, ContainerFileOutcome, ContainerFileVersion, ContainerFolder, ContainerPlace, ContainerText } from "@/lib/types"
import { cn } from "@/lib/utils"

const CodeEditor = lazy(() => import("@/components/molecules/code-editor"))

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))
const Wait = () => <Icon icon={LoadingIcon} size={18} className="animate-spin text-muted-foreground" />
const ROW = "flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50"

type Ask = { what: "file" | "folder" } | { what: "rename" | "delete"; entry: ContainerFile }

// ContainerFiles edits the files of the server a container was given, and
// nothing else of the server. Applying one restarts the container, which
// gets the old file back when it does not stay up. leave asks before edits
// are lost.
export function ContainerFiles({ c, sharing, onDirty, leave }: {
  c: Container
  /** Running containers that use its network: they restart with it. */
  sharing: string[]
  onDirty: (d: boolean) => void
  leave: (f: () => void) => void
}) {
  const [places, setPlaces] = useState<ContainerPlace[] | null>(null)
  const [error, setError] = useState("")
  const [at, setAt] = useState("") // the open folder, "" for the places
  const [folder, setFolder] = useState<ContainerFolder | null>(null)
  const [file, setFile] = useState("") // the open file
  const [ask, setAsk] = useState<Ask | null>(null)

  useEffect(() => {
    let live = true
    getContainerPlaces(c.id).then((v) => {
      if (!live) return
      setPlaces(v.places)
      const usable = v.places.filter((p) => !p.why)
      if (usable.length === 1 && usable[0].kind === "dir") setAt(usable[0].path)
    }).catch((e: unknown) => live && setError(said(e)))
    return () => {
      live = false
    }
  }, [c.id])

  const list = useCallback((path: string) => {
    if (path) getContainerFolder(c.id, path).then((v) => {
      setFolder(v)
      setError("")
    }).catch((e: unknown) => setError(said(e)))
  }, [c.id])
  useEffect(() => list(at), [list, at])

  const open = (path: string) => path !== file && leave(() => setFile(path))
  // A file that is renamed or deleted is closed first.
  const askOf = (what: "rename" | "delete", entry: ContainerFile) => {
    if (joinPath(at, entry.name) !== file) setAsk({ what, entry })
    else leave(() => {
      setFile("")
      setAsk({ what, entry })
    })
  }
  if (!places) return error ? <p className="text-sm text-danger">Could not read its folders: {error}</p> : <Wait />

  const place = places.find((p) => at === p.path || at.startsWith(`${p.path}/`))
  const shown = folder?.path === at ? folder : null
  const up = () => {
    setError("")
    setAt(place?.path === at ? "" : folderOf(at))
  }
  return (
    <div className="grid gap-4 sm:grid-cols-[14rem_minmax(0,1fr)]" data-testid="container-files">
      <div className={cn("flex min-w-0 flex-col gap-2", file && "hidden sm:flex")}>
        {at === "" ? (
          <ul className="flex flex-col gap-1" aria-label="Folders of the server it was given">
            {places.map((p) => (
              <li key={p.path}>
                <button type="button" className={cn(ROW, "items-start", file === p.path && "bg-muted")} disabled={Boolean(p.why)} onClick={() => (p.kind === "dir" ? setAt(p.path) : open(p.path))}>
                  <Icon icon={p.kind === "dir" ? FolderIcon : FileIcon} size={15} className={cn("mt-px shrink-0", p.kind === "dir" ? "text-info" : "text-muted-foreground")} />
                  <span className="min-w-0 flex-1">
                    <span className={cn("block font-mono break-all", p.why ? "text-muted-foreground" : "text-foreground")}>{p.path}</span>
                    <span className="block break-words text-muted-foreground">{p.why ? `Not edited here: ${p.why}` : <span className="font-mono break-all">{p.host}</span>}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        ) : (
          <>
            <div className="min-w-0 text-xs">
              <p className="font-mono break-all text-foreground" data-testid="files-path">{at}</p>
              {shown && <p className="font-mono break-all text-muted-foreground">On the server: {shown.host}</p>}
            </div>
            {place?.readOnly && <p className="text-xs text-muted-foreground">The container can only read this. You can still change it here.</p>}
            <div className="flex flex-wrap gap-1.5">
              {(places.length > 1 || place?.path !== at) && <Button size="sm" variant="outline" className="rounded-lg" onClick={up}><Icon icon={FolderUpIcon} size={14} /> Up</Button>}
              <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setAsk({ what: "file" })}><Icon icon={PlusIcon} size={14} /> File</Button>
              <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setAsk({ what: "folder" })}><Icon icon={PlusIcon} size={14} /> Folder</Button>
            </div>
            {error ? <p className="text-xs text-danger" role="alert">Could not open it: {error}</p> : !shown ? <Wait /> : (
              <ul className="well max-h-[calc(100vh-24rem)] min-h-40 overflow-y-auto p-1" aria-label={`Files in ${at}`}>
                {shown.entries.map((e) => {
                  const path = joinPath(at, e.name)
                  return (
                    <li key={e.name} className="flex items-center">
                      <button type="button" className={cn(ROW, file === path && "bg-muted")} disabled={e.kind === "other"} aria-current={file === path || undefined}
                        title={e.kind === "other" ? "It is not a file, or a link to outside this folder" : e.name} onClick={() => (e.kind === "dir" ? setAt(path) : open(path))}>
                        <Icon icon={e.kind === "dir" ? FolderIcon : FileIcon} size={15} className={cn("shrink-0", e.kind === "dir" ? "text-info" : "text-muted-foreground")} />
                        <span className={cn("min-w-0 flex-1 truncate", e.kind === "other" ? "text-muted-foreground" : "text-foreground")}>{e.name}</span>
                        {e.kind === "file" && <span className="num shrink-0 text-muted-foreground">{formatBytes(e.size)}</span>}
                      </button>
                      <ActionsMenu name={e.name} actions={[
                        ...(e.kind === "file" ? [{ label: "Rename", aria: `Rename ${e.name}`, icon: EditIcon, run: () => askOf("rename", e) }] : []),
                        ...(e.kind !== "other" ? [{ label: "Delete", aria: `Delete ${e.name}`, icon: DeleteIcon, tone: "danger" as const, run: () => askOf("delete", e) }] : []),
                      ]} />
                    </li>
                  )
                })}
                {shown.entries.length === 0 && <li className="px-2 py-1.5 text-xs text-muted-foreground">This folder is empty.</li>}
              </ul>
            )}
            {shown?.more && <p className="text-xs text-muted-foreground">Only the first {shown.entries.length} are listed.</p>}
          </>
        )}
      </div>

      <div className={cn("min-w-0", !file && "hidden sm:block")}>
        {file ? (
          <>
            <Button size="sm" variant="ghost" className="mb-2 rounded-lg sm:hidden" onClick={() => leave(() => setFile(""))}><Icon icon={ArrowLeftIcon} size={14} /> All files</Button>
            <FileEditor key={file} c={c} path={file} sharing={sharing} onDirty={onDirty} />
          </>
        ) : (
          <p className="well flex h-full min-h-40 items-center justify-center p-6 text-center text-xs text-muted-foreground">
            {at === "" ? "These are the folders and files of the server this container was given. Open one." : "Open a file to edit it."}
          </p>
        )}
      </div>

      {ask && (
        <FileDialog
          c={c} folder={at} ask={ask} onClose={() => setAsk(null)}
          onDone={(opens) => {
            setAsk(null)
            list(at)
            if (opens) open(opens)
          }}
        />
      )}
    </div>
  )
}

// FileDialog names a new file or folder, renames a file, or deletes one.
// onDone gets the path of a new file, to open it.
function FileDialog({ c, folder, ask, onClose, onDone }: { c: Container; folder: string; ask: Ask; onClose: () => void; onDone: (opens: string) => void }) {
  const entry = "entry" in ask ? ask.entry : null
  const [name, setName] = useState(ask.what === "rename" && entry ? entry.name : "")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const problem = nameProblem(name)
  const kind = entry?.kind === "dir" ? "folder" : "file"
  const words = {
    file: { title: "New file", go: "Make it", done: `Made ${name}` },
    folder: { title: "New folder", go: "Make it", done: `Made ${name}` },
    rename: { title: `Rename ${entry?.name}`, go: "Rename", done: `Renamed to ${name}` },
    delete: { title: `Delete ${entry?.name}?`, go: "Delete", done: `Deleted ${entry?.name}` },
  }[ask.what]
  async function go() {
    setBusy(true)
    setError("")
    const path = joinPath(folder, entry?.name ?? name)
    const to = joinPath(folder, name)
    try {
      if (ask.what === "delete") await changeContainerFile(c.id, "delete", { path })
      else if (ask.what === "rename") await changeContainerFile(c.id, "rename", { path, to })
      else await changeContainerFile(c.id, "make", { path, folder: ask.what === "folder" })
      toast.success(words.done)
      onDone(ask.what === "file" ? to : "")
    } catch (e) {
      setError(said(e))
      toast.error(`Could not ${ask.what === "delete" || ask.what === "rename" ? ask.what : "make"} ${entry?.name ?? name}`, said(e))
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && !busy && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="file-dialog">
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            void go()
          }}
        >
          <DialogHeader>
            <DialogTitle>{words.title}</DialogTitle>
            <DialogDescription>
              {ask.what === "delete"
                ? `The ${kind} is deleted from the server.${kind === "folder" ? " Only an empty one can be." : ` ${c.name} may need it the next time it starts.`}`
                : <>In <span className="font-mono break-all">{folder}</span>. {c.name} sees it at once, and most programs read it when they restart.</>}
            </DialogDescription>
          </DialogHeader>
          {ask.what !== "delete" && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="file-name">Name</Label>
              <Input id="file-name" value={name} autoFocus autoComplete="off" spellCheck={false} placeholder={ask.what === "folder" ? "sites" : "site.conf"} onChange={(e) => setName(e.target.value)} className="rounded-lg font-mono" />
              {problem && <p className="text-xs text-danger">{problem}</p>}
            </div>
          )}
          {error && <p className="text-xs text-danger" role="alert">{error}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" className="rounded-lg" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" variant={ask.what === "delete" ? "destructive" : "default"} className="rounded-lg" disabled={busy || ask.what !== "delete" && (!name.trim() || Boolean(problem) || name === entry?.name)}>{words.go}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function FileEditor({ c, path, sharing, onDirty }: { c: Container; path: string; sharing: string[]; onDirty: (d: boolean) => void }) {
  const [file, setFile] = useState<ContainerText | null>(null)
  const [text, setText] = useState("")
  const [error, setError] = useState("")
  const [busy, setBusy] = useState<"" | "save" | "apply">("")
  const [outcome, setOutcome] = useState<ContainerFileOutcome | null>(null)
  const [changed, setChanged] = useState<"" | "save" | "apply">("") // what met another file
  const [asking, setAsking] = useState(false)
  const [typed, setTyped] = useState("")
  const name = fileName(path)
  const dirty = file !== null && text !== file.text
  const runs = c.state === "running" || c.state === "restarting" || c.state === "paused"

  const load = useCallback(async () => {
    const v = await getContainerFile(c.id, path)
    setFile(v)
    setText(v.text)
    setError("")
    setChanged("")
    setOutcome(null)
  }, [c.id, path])
  useEffect(() => {
    load().catch((e: unknown) => setError(said(e)))
  }, [load])
  useEffect(() => onDirty(dirty), [dirty, onDirty])
  useEffect(() => () => onDirty(false), [onDirty])

  async function write(how: "save" | "apply", over = false) {
    if (!file) return
    setAsking(false)
    setBusy(how)
    setOutcome(null)
    setChanged("")
    try {
      const o = await writeContainerFile(c.id, { path, text, base: over ? undefined : file.hash, confirm: typed || undefined }, how === "apply")
      const kept = o.state === "saved" || o.state === "applied" || o.state === "down" && !o.back
      setFile({ ...file, hash: o.hash, ...(kept && { text, modified: new Date().toISOString() }) })
      if (o.state === "saved") toast.success(`Saved ${name}`, `${c.name} was not restarted.`)
      else if (o.state === "applied") toast.success(`Applied ${name}`, `${c.name} runs with it.`)
      else {
        setOutcome(o)
        toast.error(outcomeText(o, c.name).title, outcomeText(o, c.name).body)
      }
    } catch (e) {
      if (e instanceof FileChangedError) {
        setChanged(how)
        toast.error(`${name} was changed meanwhile`, "Nothing was written.")
      } else if (e instanceof TypeError && how === "apply") {
        // This page can be behind the very container that restarts.
        toast.error("The connection was lost", `The server goes on applying ${name}. Open it again in a moment to see how it ended.`)
      } else {
        toast.error(`Could not ${how} ${name}`, said(e))
      }
    } finally {
      setBusy("")
      setTyped("")
    }
  }
  const apply = () => (c.protected || sharing.length > 0 ? setAsking(true) : void write("apply"))

  if (error) {
    return (
      <div className="well flex flex-col items-start gap-2 p-4 text-xs" role="alert">
        <p className="font-mono break-all text-foreground">{path}</p>
        <p className="text-muted-foreground">It is not opened here: {error}.</p>
      </div>
    )
  }
  if (!file) return <Wait />
  const bad = outcome && outcomeText(outcome, c.name)
  return (
    <div className="flex flex-col gap-3" data-testid="file-editor">
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
        <span className="font-mono break-all text-foreground">{name}</span>
        {dirty && <Chip>Not saved</Chip>}
        <span className="ml-auto text-muted-foreground" title={file.modified}>Changed {relativeTime(file.modified)}</span>
      </div>
      <Suspense fallback={<p className="text-xs text-muted-foreground">Opening the editor...</p>}>
        <div className={cn("well h-[calc(100vh-26rem)] min-h-72 p-0", busy && "pointer-events-none opacity-60")}>
          <CodeEditor label={name} lang={/\.ya?ml$/i.test(name) ? "yaml" : undefined} value={text} onChange={setText} problem={problemIn(outcome?.said, path)} />
        </div>
      </Suspense>

      {changed && (
        <div className="flex flex-col gap-2 rounded-lg bg-warning/10 px-3.5 py-2.5 text-xs" role="alert" data-testid="file-changed">
          <p className="text-foreground">{name} was changed on the server after you opened it. Nothing was written.</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" className="rounded-lg" onClick={() => void load().catch((e: unknown) => setError(said(e)))}>Drop mine, open the new one</Button>
            <Button size="sm" variant="outline" className="rounded-lg" onClick={() => (changed === "apply" && c.protected ? setAsking(true) : void write(changed, true))}>Write mine over it</Button>
          </div>
        </div>
      )}
      {outcome && bad && (
        <div className="flex flex-col gap-2 rounded-lg bg-danger/10 px-3.5 py-2.5 text-xs" role="alert" data-testid="file-outcome">
          <p className="flex items-center gap-2 font-medium text-danger"><Icon icon={AlertIcon} size={14} className="shrink-0" /> {bad.title}</p>
          <p className="text-foreground">{bad.body}{outcome.back && " Your text is still in the editor."}</p>
          {outcome.said && <pre className="max-h-48 overflow-auto font-mono leading-5 break-words whitespace-pre-wrap text-foreground">{outcome.said}</pre>}
        </div>
      )}
      {busy === "apply" && (
        <p className="flex items-center gap-2 text-xs text-muted-foreground" role="status">
          <Icon icon={LoadingIcon} size={14} className="animate-spin" /> {runs ? "Restarting" : "Starting"} {c.name} and watching that it stays up...
        </p>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <Button className="rounded-lg" disabled={Boolean(busy)} onClick={apply}><Icon icon={RestartIcon} size={14} /> {runs ? "Apply and restart" : "Apply and start"}</Button>
        <Button variant="outline" className="rounded-lg" disabled={Boolean(busy) || !dirty} onClick={() => void write("save")}>Save only</Button>
        {dirty && <Button variant="ghost" className="rounded-lg" disabled={Boolean(busy)} onClick={() => setText(file.text)}>Discard</Button>}
      </div>
      <Versions c={c} path={path} at={file.hash} onUse={setText} />

      {asking && (
        <Dialog open onOpenChange={(v) => !v && setAsking(false)}>
          <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="apply-confirm">
            <form
              className="contents"
              onSubmit={(e) => {
                e.preventDefault()
                void write("apply", changed === "apply")
              }}
            >
              <DialogHeader>
                <DialogTitle>Apply {name} and {runs ? "restart" : "start"} {c.name}?</DialogTitle>
                <DialogDescription>
                  Whoever is connected to it is dropped.{sharing.length > 0 && ` ${sharing.join(", ")} ${sharing.length === 1 ? "uses" : "use"} its network and will restart after it.`}
                </DialogDescription>
              </DialogHeader>
              {c.protected && (
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="apply-name">This is protected. Type <span className="font-mono">{c.name}</span> to go on.</Label>
                  <Input id="apply-name" value={typed} autoComplete="off" autoFocus onChange={(e) => setTyped(e.target.value)} className="rounded-lg font-mono" />
                </div>
              )}
              <DialogFooter>
                <Button type="button" variant="outline" className="rounded-lg" onClick={() => setAsking(false)}>Cancel</Button>
                <Button type="submit" className="rounded-lg" disabled={c.protected && typed !== c.name}>Apply</Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}

// Versions are the earlier texts of a file, from before each change made
// here. Using one puts it in the editor only.
function Versions({ c, path, at, onUse }: { c: Container; path: string; at: string; onUse: (text: string) => void }) {
  const [list, setList] = useState<ContainerFileVersion[]>([])
  useEffect(() => {
    let live = true
    getContainerFileVersions(c.id, path).then((v) => live && setList(v.versions)).catch(() => {})
    return () => {
      live = false
    }
  }, [c.id, path, at])
  if (list.length === 0) return null
  async function use(v: ContainerFileVersion) {
    try {
      onUse((await getContainerFileVersion(c.id, path, v.id)).text)
      toast.success("The earlier version is in the editor", "Apply it to use it.")
    } catch (e) {
      toast.error("Could not open that version", said(e))
    }
  }
  return (
    <details data-testid="file-versions">
      <summary className="micro cursor-pointer rounded-md outline-none focus-visible:ring-3 focus-visible:ring-ring/50">Earlier versions ({list.length})</summary>
      <ul className="mt-2 divide-y divide-line well p-0">
        {list.map((v) => (
          <li key={v.id} className="flex items-center gap-3 px-3.5 py-1.5 text-xs">
            <span className="min-w-0 flex-1 text-foreground" title={v.at}>Until {relativeTime(v.at)}</span>
            <span className="num text-muted-foreground">{formatBytes(v.size)}</span>
            <Button size="sm" variant="ghost" className="rounded-lg" aria-label={`Put the version from ${v.at} in the editor`} onClick={() => void use(v)}><Icon icon={RestoreIcon} size={14} /> Put in the editor</Button>
          </li>
        ))}
      </ul>
    </details>
  )
}
