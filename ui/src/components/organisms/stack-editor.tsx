import { lazy, Suspense, useEffect, useRef, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { TuneEditor } from "@/components/organisms/stack-tune"
import { SnapshotPicker } from "@/components/organisms/stack-update"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { checkStack, deployStack, openPullJob, openStackJob } from "@/lib/api"
import { AlertIcon, CheckIcon, DeleteIcon, EyeIcon, EyeOffIcon, Icon, LoadingIcon, PlayIcon, PlusIcon, UploadIcon } from "@/lib/icons"
import { addEnvRow, changeLabel, deployable, envRows, removeEnvRow, SECRET_NAME, setEnvRow, STACK_NAME, type EnvRow } from "@/lib/stacks"
import { toast } from "@/lib/toast"
import type { StackCheck, StackFiles, StackJob, StackNote } from "@/lib/types"
import { cn } from "@/lib/utils"

const CodeEditor = lazy(() => import("@/components/molecules/code-editor"))

// CHECK_MS is the pause in typing after which the files are checked.
const CHECK_MS = 700

const NEW_COMPOSE = `services:
  app:
    image:
    restart: unless-stopped
`

function EnvTableRow({ r, onSet, onRemove }: { r: EnvRow; onSet: (name: string, value: string) => void; onRemove: () => void }) {
  const secret = SECRET_NAME.test(r.name)
  const [shown, setShown] = useState(false)
  return (
    <li className="flex items-center gap-1.5 px-2 py-1.5" data-testid="env-edit">
      <Input aria-label={`Name of ${r.name}`} value={r.name} spellCheck={false} onChange={(e) => onSet(e.target.value.replace(/[^\w.-]/g, ""), r.value)} className="h-8 flex-2 rounded-lg font-mono text-xs" />
      <Input
        aria-label={`Value of ${r.name}`} value={r.value} spellCheck={false} autoComplete="off"
        type={secret && !shown ? "password" : "text"} onChange={(e) => onSet(r.name, e.target.value)} className="h-8 flex-3 rounded-lg font-mono text-xs"
      />
      <Button variant="ghost" size="icon-sm" className={cn(!secret && "invisible")} aria-label={shown ? `Hide ${r.name}` : `Show ${r.name}`} onClick={() => setShown(!shown)}>
        <Icon icon={shown ? EyeOffIcon : EyeIcon} size={14} />
      </Button>
      <Button variant="ghost" size="icon-sm" aria-label={`Remove ${r.name}`} onClick={onRemove}>
        <Icon icon={DeleteIcon} size={14} />
      </Button>
    </li>
  )
}

// EnvEditor shows the .env file as a table, or as text to paste into.
export function EnvEditor({ text, onChange }: { text: string; onChange: (v: string) => void }) {
  const [asText, setAsText] = useState(false)
  const [name, setName] = useState("")
  const [value, setValue] = useState("")
  const rows = envRows(text)
  const twice = rows.find((r, i) => rows.findIndex((o) => o.name === r.name) !== i)
  function add() {
    if (!name) return
    onChange(addEnvRow(text, name, value))
    setName("")
    setValue("")
  }
  return (
    <div className="flex flex-col gap-2" data-testid="env-editor">
      <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
        <span>{rows.length} variable{rows.length === 1 ? "" : "s"}. Use one in the Compose file as <code className="font-mono">{"${NAME}"}</code>.</span>
        <Button size="sm" variant="ghost" className="rounded-lg" onClick={() => setAsText(!asText)}>{asText ? "Show as table" : "Edit as text"}</Button>
      </div>
      {asText ? (
        <div className="h-80 well p-0"><CodeEditor label=".env" value={text} onChange={onChange} /></div>
      ) : (
        <ul className="divide-y divide-line well p-0">
          {rows.map((r) => <EnvTableRow key={r.line} r={r} onSet={(n, v) => onChange(setEnvRow(text, r.line, n || "NAME", v))} onRemove={() => onChange(removeEnvRow(text, r.line))} />)}
          <li>
            <form
              className="flex items-center gap-1.5 px-2 py-1.5"
              onSubmit={(e) => {
                e.preventDefault()
                add()
              }}
            >
              <Input aria-label="New variable" placeholder="NAME" value={name} spellCheck={false} onChange={(e) => setName(e.target.value.replace(/[^\w.-]/g, ""))} className="h-8 flex-2 rounded-lg font-mono text-xs" />
              <Input aria-label="New value" placeholder="value" value={value} spellCheck={false} autoComplete="off" onChange={(e) => setValue(e.target.value)} className="h-8 flex-3 rounded-lg font-mono text-xs" />
              <Button type="submit" size="sm" variant="outline" className="rounded-lg" disabled={!name}><Icon icon={PlusIcon} size={14} /> Add</Button>
            </form>
          </li>
        </ul>
      )}
      {twice && <p className="text-xs text-warning">{twice.name} is there twice: the last one counts.</p>}
    </div>
  )
}

// NoteList is what to know about a stack's files.
export function NoteList({ notes }: { notes: StackNote[] }) {
  if (notes.length === 0) return null
  // Two ports can have the same thing said of them: it is said once. The
  // text is the key, and React leaves rows behind when a key comes twice.
  const once = new Map(notes.map((n) => [`${n.service}${n.text}`, n]))
  return (
    <ul className="flex flex-col gap-1.5 well px-3.5 py-3 text-xs">
      {[...once].map(([key, n]) => (
        <li key={key} className={cn("flex gap-2", n.stop ? "text-danger" : "text-foreground")}>
          <Icon icon={AlertIcon} size={14} className={cn("mt-px shrink-0", !n.stop && "text-warning")} />
          <span className="min-w-0 break-words">{n.service && <b className="font-medium">{n.service} </b>}{n.text}</span>
        </li>
      ))}
    </ul>
  )
}

// CheckView is what a deploy would do, or why it cannot be done.
function CheckView({ check, busy }: { check: StackCheck | null; busy: boolean }) {
  if (!check) return busy ? <p className="text-xs text-muted-foreground" role="status">Checking...</p> : null
  if (check.error) {
    return (
      <p className="rounded-lg bg-danger/10 px-3.5 py-2.5 font-mono text-xs break-words whitespace-pre-wrap text-danger" role="alert">
        {check.line ? `Line ${check.line}: ` : ""}{check.error}
      </p>
    )
  }
  return (
    <div className={cn("flex flex-col gap-2", busy && "opacity-60")} data-testid="stack-check">
      <NoteList notes={check.notes} />
      <ul className="divide-y divide-line well p-0 text-xs">
        {check.services.map((s) => (
          <li key={s.name} className="flex items-center gap-3 px-3.5 py-2">
            <span className="font-medium text-foreground">{s.name}</span>
            <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground">{s.image}</span>
            <Chip>{changeLabel(s)}</Chip>
          </li>
        ))}
      </ul>
    </div>
  )
}

// JobView follows a stack's deploy or removal, or with image the download of
// the image called name, live.
export function JobView({ name, image, onEnd }: { name: string; image?: boolean; onEnd?: (j: StackJob) => void }) {
  const [job, setJob] = useState<StackJob | null>(null)
  const [lines, setLines] = useState<string[]>([])
  const box = useRef<HTMLPreElement>(null)
  const ended = useRef(onEnd)
  useEffect(() => {
    ended.current = onEnd
  }, [onEnd])
  useEffect(() => (image ? openPullJob : openStackJob)(name, {
    onOpen: () => setLines([]),
    onFrame: (f) => {
      setJob(f.job)
      setLines((was) => [...was, ...f.lines])
      if (f.job.state !== "running") ended.current?.(f.job)
    },
  }), [name, image])
  useEffect(() => {
    if (box.current) box.current.scrollTop = box.current.scrollHeight
  }, [lines])
  const words = image ? ["Getting it", "It is here", "Could not get it"] : job?.action === "remove" ? ["Removing", "Removed", "Could not remove it"] : job?.action === "update" ? ["Updating", "Updated", "The update failed"] : job?.action === "back" ? ["Going back", "Back on the old image", "Could not go back"] : ["Deploying", "Deployed", "The deploy failed"]
  return (
    <div className="flex flex-col gap-2" data-testid="stack-job">
      <p className={cn("flex items-center gap-2 text-sm font-medium", job?.state === "failed" && "text-danger")} role="status">
        {job?.state === "done" ? <Icon icon={CheckIcon} size={16} className="text-success" />
          : job?.state === "failed" ? <Icon icon={AlertIcon} size={16} />
            : <Icon icon={LoadingIcon} size={16} className="animate-spin" />}
        {job?.state === "done" ? words[1] : job?.state === "failed" ? words[2] : words[0]}
      </p>
      {job?.error && <p className="text-xs break-words text-danger">{job.error}</p>}
      <pre ref={box} className="max-h-72 min-h-24 overflow-auto well p-3 font-mono text-xs leading-5 whitespace-pre-wrap">{lines.join("\n") || "Starting..."}</pre>
    </div>
  )
}

// StackEditor edits a stack's two files, checks them as you type and deploys
// them. fixed is the name of a stack that exists; a new one gets its name
// here. onDirty says whether there is something to lose.
export function StackEditor({ fixed, startName = "", files, deployed, replaces, onDirty, onDeploying, onKeep }: {
  fixed?: string
  /** The name a new one is offered. */
  startName?: string
  /** What the editor starts with. */
  files?: StackFiles
  /** What is deployed now, when that is not what it starts with. */
  deployed?: StackFiles
  /** The id of a container in no stack that it takes over from. */
  replaces?: string
  onDirty: (d: boolean) => void
  onDeploying: (name: string) => void
  /** Keeps the files without deploying them. */
  onKeep?: (f: StackFiles) => Promise<void>
}) {
  const [name, setName] = useState(fixed ?? startName)
  const [compose, setCompose] = useState(files?.compose ?? NEW_COMPOSE)
  const [env, setEnv] = useState(files?.env ?? "")
  const [tab, setTab] = useState<"compose" | "env" | "tune">("compose")
  const [pull, setPull] = useState(false)
  const [skip, setSkip] = useState<string[]>([])
  const [typed, setTyped] = useState("")
  const [check, setCheck] = useState<StackCheck | null>(null)
  const [checking, setChecking] = useState(false)
  const [busy, setBusy] = useState(false)
  const upload = useRef<HTMLInputElement>(null)

  const base = deployed ?? files
  const dirty = compose !== (base?.compose ?? NEW_COMPOSE) || env !== (base?.env ?? "")
  useEffect(() => {
    onDirty(dirty)
    return () => onDirty(false)
  }, [dirty, onDirty])

  const named = STACK_NAME.test(name)
  // A new stack has nothing to lose yet.
  const subvolumes = fixed || replaces ? (check?.subvolumes ?? []) : []
  useEffect(() => {
    let live = true
    const t = setTimeout(() => {
      if (!compose.trim() || compose === NEW_COMPOSE) {
        setCheck(null)
        return
      }
      setChecking(true)
      checkStack({ name: named ? name : "new-stack", compose, env, replaces })
        .then((c) => live && setCheck(c))
        .catch((e: unknown) => live && setCheck({ error: e instanceof Error ? e.message : String(e), notes: [], services: [] }))
        .finally(() => live && setChecking(false))
    }, CHECK_MS)
    return () => {
      live = false
      clearTimeout(t)
    }
  }, [name, named, compose, env, replaces])

  async function deploy() {
    setBusy(true)
    try {
      await deployStack({ name, compose, env, pull, replaces, confirm: typed || undefined, snapshots: subvolumes.map((v) => v.path).filter((p) => !skip.includes(p)) })
      toast.success(`Deploying ${name}`)
      onDirty(false)
      onDeploying(name)
    } catch (e) {
      toast.error(`Could not deploy ${name}`, e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  async function keep() {
    setBusy(true)
    try {
      await onKeep?.({ compose, env })
    } catch (e) {
      toast.error(`Could not keep the files of ${name}`, e instanceof Error ? e.message : String(e))
      setBusy(false)
    }
  }
  async function take(list: FileList | null) {
    for (const f of list ?? []) {
      const text = await f.text()
      if (/\.ya?ml$/i.test(f.name)) setCompose(text)
      else setEnv(text)
    }
    if (upload.current) upload.current.value = ""
  }
  const idle = check !== null && deployable(check) && check.services.every((s) => s.change === "same")

  return (
    <div className="flex flex-col gap-4" data-testid="stack-editor">
      {!fixed && (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="stack-name">Name</Label>
          <Input id="stack-name" value={name} autoComplete="off" placeholder="media" onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, "-"))} className="max-w-xs rounded-lg font-mono" />
        </div>
      )}
      <div className="flex flex-wrap items-center gap-1" role="tablist" aria-label="Files">
        {([["compose", "compose.yaml"], ["env", ".env"], ["tune", "Ports and limits"]] as const).map(([k, label]) => (
          <Button key={k} role="tab" size="sm" variant={tab === k ? "secondary" : "ghost"} className={cn("rounded-lg text-xs", k !== "tune" && "font-mono")} aria-selected={tab === k} onClick={() => setTab(k)}>{label}</Button>
        ))}
        <Button size="sm" variant="ghost" className="ml-auto rounded-lg" onClick={() => upload.current?.click()}><Icon icon={UploadIcon} size={14} /> Open file</Button>
        <input ref={upload} type="file" multiple hidden aria-label="Open a Compose or .env file" onChange={(e) => void take(e.target.files)} />
      </div>
      <Suspense fallback={<p className="text-xs text-muted-foreground">Opening the editor...</p>}>
        {tab === "compose" ? (
          <div className="h-[calc(100vh-26rem)] min-h-72 well p-0">
            <CodeEditor label="compose.yaml" lang="yaml" value={compose} onChange={setCompose} problem={check?.error && check.line ? { line: check.line, text: check.error } : undefined} />
          </div>
        ) : tab === "env" ? (
          <EnvEditor text={env} onChange={setEnv} />
        ) : (
          <TuneEditor compose={compose} onChange={setCompose} />
        )}
      </Suspense>
      <CheckView check={check} busy={checking} />
      {check?.confirm && (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="deploy-confirm">This replaces a protected container. Type <span className="font-mono">{name}</span> to go on.</Label>
          <Input id="deploy-confirm" value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} className="max-w-xs rounded-lg font-mono" />
        </div>
      )}
      {deployable(check) && <SnapshotPicker list={subvolumes} skip={skip} onSkip={setSkip} />}
      <div className="flex flex-wrap items-center gap-3">
        <Button className="rounded-lg" disabled={busy || checking || !named || !deployable(check) || Boolean(check?.confirm && typed !== name)} onClick={() => void deploy()}>
          <Icon icon={PlayIcon} size={14} /> {idle && !dirty && !pull ? "Deploy again" : "Deploy"}
        </Button>
        {onKeep && <Button variant="outline" className="rounded-lg" disabled={busy || checking || Boolean(check?.error)} onClick={() => void keep()}>Keep the files, deploy later</Button>}
        <label className="flex items-center gap-2 text-xs text-muted-foreground">
          <input type="checkbox" checked={pull} onChange={(e) => setPull(e.target.checked)} className="size-4 accent-brand" />
          Get newer images first
        </label>
      </div>
    </div>
  )
}
