import { lazy, Suspense, useCallback, useEffect, useRef, useState, type ReactNode } from "react"

import { Link } from "react-router-dom"

import { Chip } from "@/components/atoms/chip"
import { NativeSelect } from "@/components/atoms/native-select"
import { StateMark } from "@/components/molecules/container-row"
import { DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { EnvEditor, NoteList } from "@/components/organisms/stack-editor"
import { useLeave } from "@/components/organisms/stack-sheets"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { checkMove, findPointers, getFoldersOf, lookMove, sizeMove, startMove } from "@/lib/api"
import { formatBytes } from "@/lib/format"
import { FolderIcon, FolderUpIcon, Icon, LoadingIcon, ServerMoveIcon } from "@/lib/icons"
import { asking, asSent, bestAddress, decideAll, hows, keepChoices, LEAVE, mountName, namesOld, oldNames, portsNow, putIn, samePort, startable, swapOld, undecided } from "@/lib/moves"
import { STACK_NAME } from "@/lib/stacks"
import { toast } from "@/lib/toast"
import { cn } from "@/lib/utils"
import type { ContainerFolders, Move, MoveCheck, MoveChoice, MoveFolder, MoveMachine, MoveMount, MovePlan, MovePointer, MovePort, MoveService, MoveSource, MoveWhat } from "@/lib/types"

const CodeEditor = lazy(() => import("@/components/molecules/code-editor"))

const CHECK_MS = 600
const WAIT_S = 180
const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

// Pick is one of a few answers, none of them given at first. With onClear a
// click on the one that is picked takes it back.
function Pick<T extends string>({ label, options, value, onPick, onClear }: { onClear?: () => void; label: string; options: { value: T; label: ReactNode; off?: string }[]; value: T | ""; onPick: (v: T) => void }) {
  return (
    <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <Button
          key={o.value} type="button" role="radio" size="sm" aria-checked={value === o.value} disabled={Boolean(o.off)} title={o.off}
          variant={value === o.value ? "default" : "outline"} className="rounded-lg" onClick={() => (onClear && value === o.value ? onClear() : onPick(o.value))}
        >
          {o.label}
        </Button>
      ))}
    </div>
  )
}

// FolderPicker walks the folders of the new machine. A folder that is not
// there yet can be typed: the move makes it.
function FolderPicker({ node, start, onPick }: { node: string; start: string; onPick: (path: string) => void }) {
  const [at, setAt] = useState<ContainerFolders | null>(null)
  const [error, setError] = useState("")
  const go = useCallback((path: string) => {
    getFoldersOf(node, path).then((v) => {
      setAt(v)
      setError("")
    }).catch((e: unknown) => setError(said(e)))
  }, [node])
  const first = useRef(start)
  useEffect(() => {
    // The folder typed may not be there: its nearest one that is, else the
    // machine's first pool.
    let live = true
    void (async () => {
      for (let p = first.current; p.startsWith("/") && p !== "/"; p = p.slice(0, p.lastIndexOf("/")) || "/") {
        const v = await getFoldersOf(node, p).catch(() => null)
        if (!live) return
        if (v) return setAt(v)
      }
      if (live) go("")
    })()
    return () => {
      live = false
    }
  }, [node, go])
  if (!at) return error ? <p className="text-xs text-danger">{error}</p> : <Icon icon={LoadingIcon} size={14} className="animate-spin text-muted-foreground" />
  const join = (n: string) => `${at.path === "/" ? "" : at.path}/${n}`
  return (
    <div className="flex flex-col gap-2 rounded-lg bg-muted p-2.5" data-testid="folder-picker">
      <div className="flex flex-wrap items-center gap-1">
        {at.starts.map((s) => <Button key={s} type="button" size="sm" variant="ghost" className="h-7 rounded-lg px-2 font-mono text-xs" onClick={() => go(s)}>{s}</Button>)}
      </div>
      <div className="flex items-center gap-1.5">
        <Button type="button" variant="ghost" size="icon-sm" aria-label="Up one folder" disabled={!at.parent} onClick={() => at.parent && go(at.parent)}><Icon icon={FolderUpIcon} size={15} /></Button>
        <p className="min-w-0 flex-1 truncate font-mono text-xs text-foreground" title={at.path}>{at.path}</p>
        <Button type="button" size="sm" variant="outline" className="rounded-lg" onClick={() => onPick(at.path)}>Use this folder</Button>
      </div>
      {error && <p className="text-xs text-danger">{error}</p>}
      <ul className="max-h-48 overflow-y-auto" aria-label="Folders">
        {at.folders.length === 0 && <li className="px-2 py-1.5 text-xs text-muted-foreground">No folder in here.</li>}
        {at.folders.map((f) => (
          <li key={f}>
            <button type="button" className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm outline-none hover:bg-card focus-visible:ring-3 focus-visible:ring-ring/50" onClick={() => go(join(f))}>
              <Icon icon={FolderIcon} size={14} className="text-brand" /> <span className="truncate">{f}</span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}

function MountRow({ m, c, to, canCopy, size, folder, onChange }: { m: MoveMount; c: MoveChoice; to: MoveMachine; canCopy: boolean; size?: string; folder?: MoveFolder; onChange: (c: MoveChoice) => void }) {
  const [browsing, setBrowsing] = useState(false)
  const name = mountName(m)
  const placed = c.how !== "" && c.how !== LEAVE && !m.volume
  const kind = m.volume ? "Volume" : m.file ? "File" : "Folder"
  // The check is of what was typed a moment ago.
  const fresh = c.how !== "" && !m.volume && !m.file && folder !== undefined && !folder.exists && folder.path === c.path
  const full = c.how === "copy" && folder !== undefined && folder.entries > 0
  return (
    <li className="flex flex-col gap-2.5 px-3.5 py-3" data-testid="move-mount">
      <div className="flex items-start gap-2 text-xs">
        <Chip>{kind}</Chip>
        <div className="min-w-0 flex-1">
          <p className="font-mono text-sm break-all text-foreground">{name}</p>
          <p className="text-muted-foreground">{[m.services.join(", "), m.readOnly && "only read", m.missing && "not there"].filter(Boolean).join(", ")}</p>
          {m.shared && m.shared.length > 0 && <p className="text-warning">{m.shared.join(", ")} also use{m.shared.length === 1 ? "s" : ""} it and stay{m.shared.length === 1 ? "s" : ""} here: after a copy each has its own.</p>}
          {m.noCopy && <p className="text-muted-foreground">{m.noCopy}</p>}
        </div>
        {size && <span className="shrink-0 num text-muted-foreground">{size}</span>}
      </div>
      <Pick label={`What happens to ${name}`} options={hows(m, canCopy).map((h) => ({ value: h.how, label: h.label, off: h.off }))} value={c.how} onClear={() => onChange({ ...c, how: "", replace: undefined })} onPick={(how) => onChange({ ...c, how, path: how === LEAVE ? c.source : c.path, replace: undefined })} />
      {c.how === LEAVE && <p className="text-xs text-muted-foreground">It uses the same path on {to.host}, with what is there.</p>}
      {placed && (
        <div className="flex items-center gap-1.5">
          <Input aria-label={`New path of ${name}`} value={c.path ?? ""} spellCheck={false} autoComplete="off" onChange={(e) => onChange({ ...c, path: e.target.value, replace: undefined })} className="h-8 rounded-lg font-mono text-xs" />
          <Button type="button" size="sm" variant="outline" className="rounded-lg" aria-expanded={browsing} aria-label={`Browse folders for ${name}`} onClick={() => setBrowsing(!browsing)}>Browse</Button>
        </div>
      )}
      {fresh && <p className="text-xs text-muted-foreground" role="status">Not on {to.host} yet: the move makes this folder{c.how === "copy" ? "" : ", and it starts empty"}.</p>}
      {browsing && placed && (
        <FolderPicker
          node={to.name} start={c.path ?? ""}
          onPick={(p) => {
            // A file keeps its name in the folder that was picked.
            onChange({ ...c, path: m.file ? `${p === "/" ? "" : p}/${m.source.split("/").pop()}` : p, replace: undefined })
            setBrowsing(false)
          }}
        />
      )}
      {full && (
        <label className="flex items-start gap-2 text-xs text-foreground">
          <input type="checkbox" checked={c.replace ?? false} onChange={(e) => onChange({ ...c, replace: e.target.checked })} className="mt-0.5 size-4 accent-brand" />
          <span>Replace what is there<span className="block text-muted-foreground">{folder.path} on {to.host} has {folder.entries >= 1000 ? "1000 or more" : folder.entries} item{folder.entries === 1 ? "" : "s"}. What is not in the copy is deleted.</span></span>
        </label>
      )}
    </li>
  )
}

// Services says which of the stack's services move. The rest stays and runs.
function Services({ list, from, to, stack, edited, onChange }: { list: MoveService[]; from: string; to: string; stack: string; edited: boolean; onChange: (names: string[]) => void }) {
  const on = list.filter((v) => v.moves).map((v) => v.name)
  return (
    <DetailSection title="Containers that move">
      <ul className="divide-y divide-line well p-0">
        {list.map((v) => (
          <li key={v.name}>
            <label className="flex items-center gap-2.5 px-3.5 py-2.5 text-sm" data-testid="move-service">
              <input
                type="checkbox" aria-label={`Move ${v.name}`} checked={v.moves} disabled={v.moves && on.length === 1} title={v.moves && on.length === 1 ? "At least one has to move" : undefined}
                onChange={() => onChange(v.moves ? on.filter((n) => n !== v.name) : [...on, v.name])} className="size-4 shrink-0 accent-brand"
              />
              <span className={cn("min-w-0 flex-1 truncate", !v.moves && "text-muted-foreground")}>
                {v.name}
                {v.containers.length === 0 ? <span className="text-muted-foreground"> has no container now</span> : v.containers.join() !== v.name && <span className="text-muted-foreground"> {v.containers.join(", ")}</span>}
              </span>
              <span className="shrink-0 text-xs text-muted-foreground">{v.moves ? `Goes to ${to}` : `Stays on ${from}`}</span>
            </label>
          </li>
        ))}
      </ul>
      {on.length < list.length && <p className="text-xs text-muted-foreground" role="status">The whole Compose file and .env of {stack} go to {to}. What stays is switched off in the file there, and stays as it is on {from}, unless a warning here says otherwise. Only the files and ports of what moves are asked about.</p>}
      {edited && <p className="text-xs text-warning">You changed the Compose file. A change here reads it again, and your edits of it are lost.</p>}
    </DetailSection>
  )
}

// Mounts asks about each folder and volume. Two shortcuts answer all at once.
function Mounts({ src, list, to, sizes, folders, onChange }: { src: MoveSource; list: MoveChoice[]; to: MoveMachine; sizes: Record<string, number> | null; folders: MoveFolder[]; onChange: (l: MoveChoice[]) => void }) {
  const [base, setBase] = useState("")
  const [browsing, setBrowsing] = useState(false)
  const mounts = asking(src)
  const system = src.mounts.filter((m) => m.system)
  const paths = mounts.filter((m) => !m.volume).length
  const left = undecided(list)
  const put = (v: string) => {
    setBase(v)
    if (v.startsWith("/")) onChange(putIn(list, v))
  }
  return (
    <DetailSection title="Files">
      {mounts.length === 0 && <p className="text-sm text-muted-foreground">It keeps nothing outside its containers.</p>}
      {mounts.length > 0 && !src.canCopy && (
        <p className="rounded-lg bg-warning/10 px-3.5 py-2.5 text-xs text-warning" role="status">
          {src.hostname} has no rsync, so nothing can be copied. <Link to="/control-panel/dependencies" className="underline">Install it in Dependencies</Link>, then open this again.
        </p>
      )}
      {mounts.length > 1 && (
        <div className="flex flex-col gap-2.5 well px-3.5 py-3">
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <span>For all of them:</span>
            <Button type="button" size="sm" variant="outline" className="rounded-lg" onClick={() => onChange(decideAll(src, list, true))}>Copy all the files</Button>
            <Button type="button" size="sm" variant="outline" className="rounded-lg" onClick={() => onChange(decideAll(src, list, false))}>Copy nothing</Button>
          </div>
          {paths > 1 && (
            <>
              <div className="flex items-center gap-1.5">
                <Input aria-label="Put every folder in" placeholder={`Put every folder in one of ${to.host}`} value={base} spellCheck={false} onChange={(e) => put(e.target.value)} className="h-8 rounded-lg font-mono text-xs" />
                <Button type="button" size="sm" variant="outline" className="rounded-lg" aria-expanded={browsing} aria-label="Browse for one folder" onClick={() => setBrowsing(!browsing)}>Browse</Button>
              </div>
              {browsing && (
                <FolderPicker
                  node={to.name} start={base}
                  onPick={(p) => {
                    put(p)
                    setBrowsing(false)
                  }}
                />
              )}
            </>
          )}
        </div>
      )}
      {mounts.length > 0 && (
        <ul className="divide-y divide-line well p-0">
          {mounts.map((m) => {
            const c = list.find((o) => o.source === m.source)!
            const n = sizes?.[m.source]
            return (
              <MountRow
                key={m.source} m={m} c={c} to={to} canCopy={src.canCopy} folder={folders.find((f) => f.source === m.source)}
                size={m.missing || m.noCopy ? undefined : n !== undefined ? formatBytes(n) : sizes ? "size unknown" : "measuring"}
                onChange={(v) => onChange(list.map((o) => (o.source === v.source ? v : o)))}
              />
            )
          })}
        </ul>
      )}
      {left > 0 && <p className="text-xs text-muted-foreground" role="status">{left} of {list.length} still need{left === 1 ? "s" : ""} an answer.</p>}
      {system.length > 0 && <p className="text-xs text-muted-foreground">Parts of the server, the same on both: <span className="font-mono break-all">{system.map((m) => m.source).join(", ")}</span></p>}
    </DetailSection>
  )
}

// Ports says which ports open on the new machine: as they are, at another
// number or address, or not at all.
function Ports({ src, to, ports, addresses, problems, onChange }: {
  src: MoveSource; to: string; ports: MovePort[]; addresses: MoveCheck["addresses"]
  problems: MovePort[] // the same ports as last checked
  onChange: (p: MovePort) => void
}) {
  const own = addresses.filter((a) => !a.address.includes(":"))
  return (
    <DetailSection title={`Ports on ${to}`}>
      {src.hostNetwork && <p className="text-xs text-muted-foreground">{ports.length > 0 ? "Part of it" : "It"} uses the server's own network: it opens the same ports on {to} by itself, and they are not listed here.</p>}
      {ports.length === 0 && !src.hostNetwork && <p className="text-sm text-muted-foreground">It opens no port.</p>}
      {ports.length > 0 && (
        <ul className="divide-y divide-line well p-0">
          {ports.map((p) => {
            const name = `${p.published}${p.proto === "tcp" ? "" : `/${p.proto}`}`
            const at = p.toAddress ?? ""
            const found = p.off ? undefined : problems.find((o) => samePort(o, p))
            return (
              <li key={[p.service, p.address, p.published, p.target, p.proto].join(" ")} className="flex flex-col gap-2 px-3.5 py-2.5" data-testid="move-port">
                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <label className="flex min-w-40 flex-1 items-center gap-2 text-sm">
                    <input type="checkbox" aria-label={`Open ${name} on ${to}`} checked={!p.off} onChange={(e) => onChange({ ...p, off: !e.target.checked || undefined, wait: undefined })} className="size-4 accent-brand" />
                    <span className={cn("min-w-0", p.off && "text-muted-foreground line-through")}>
                      <span className="num">{name}</span> <span className="text-muted-foreground">to {p.service}, its port <span className="num">{p.target}</span></span>
                    </span>
                  </label>
                  {p.off ? <span className="text-muted-foreground">Not opened</span> : (
                    <>
                      <NativeSelect aria-label={`Address for ${name}`} value={at} onChange={(e) => onChange({ ...p, toAddress: e.target.value || undefined, wait: undefined })} className="w-auto max-w-56">
                        <option value="">Every address</option>
                        {own.map((a) => <option key={a.address} value={a.address}>{a.address} ({a.interface}{a.vpn ? ", VPN" : ""})</option>)}
                        <option value="127.0.0.1">127.0.0.1 (only {to})</option>
                        {at !== "" && at !== "127.0.0.1" && !own.some((a) => a.address === at) && <option value={at}>{at}</option>}
                      </NativeSelect>
                      <Input aria-label={`Port for ${name}`} value={p.to} autoComplete="off" onChange={(e) => onChange({ ...p, to: e.target.value.replace(/[^\d-]/g, "").slice(0, 11), wait: undefined })} className="h-8 w-24 rounded-lg num text-xs" />
                    </>
                  )}
                </div>
                {found?.problem && <p className={cn("text-xs break-words", p.wait ? "text-warning" : "text-danger")}>On {to}: {found.problem}</p>}
                {found?.taken && (
                  <label className="flex items-start gap-2 text-xs text-foreground">
                    <input type="checkbox" checked={p.wait ?? false} onChange={(e) => onChange({ ...p, wait: e.target.checked || undefined })} className="mt-0.5 size-4 accent-brand" />
                    <span>Keep it, I will free this port<span className="block text-muted-foreground">The files go over meanwhile. It does not switch until the port is free.</span></span>
                  </label>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </DetailSection>
  )
}

// StackMoveSheet sets up a move: where to, what happens to each folder and
// volume, its variables, its ports and when it switches. Nothing
// changes before Start, and the new machine says what stands in the way.
export function StackMoveSheet({ what, title, from, machines, onStarted, onClose }: {
  what: MoveWhat
  title: string
  from: MoveMachine
  machines: MoveMachine[]
  onStarted: (m: Move) => void
  onClose: () => void
}) {
  const others = machines.filter((m) => m.name !== from.name)
  const [to, setTo] = useState<MoveMachine | null>(others.length === 1 && others[0].online ? others[0] : null)
  const [src, setSrc] = useState<MoveSource | null>(null)
  const [now, setNow] = useState(what) // what moves, as ticked
  const [seen, setSeen] = useState<MoveWhat | null>(null) // what src is about
  const [error, setError] = useState("")
  const [sizes, setSizes] = useState<Record<string, number> | null>(null)
  const [name, setName] = useState("")
  const [compose, setCompose] = useState("")
  const [env, setEnv] = useState("")
  const [choices, setChoices] = useState<MoveChoice[]>([])
  const [ports, setPorts] = useState<MovePort[]>([])
  const [address, setAddress] = useState("")
  const [clean, setClean] = useState(false)
  const [auto, setAuto] = useState<"auto" | "wait">("wait")
  const [wait, setWait] = useState(String(WAIT_S))
  const [typed, setTyped] = useState("")
  const [tab, setTab] = useState<"" | "env" | "compose">("")
  const [check, setCheck] = useState<MoveCheck | null>(null)
  const [checking, setChecking] = useState(false)
  const [pointers, setPointers] = useState<MovePointer[]>([])
  const [busy, setBusy] = useState(false)
  const { setDirty, leave, dialog } = useLeave()

  const first = useRef({ what, from: from.name })
  const begun = useRef(false)
  useEffect(() => {
    let live = true
    const { from } = first.current
    lookMove({ to: "", name: "", compose: "", env: "", choices: [], from, what: now }).then((s) => {
      if (!live) return
      setSrc(s)
      setSeen(now)
      setError("")
      setCompose(s.compose)
      setChoices((had) => keepChoices(s, had))
      if (!begun.current) {
        // Typed by the user from here on.
        begun.current = true
        setName(s.name)
        setEnv(s.env)
      }
      const paths = asking(s).filter((m) => !m.missing && !m.noCopy).map((m) => m.source)
      if (paths.length === 0) setSizes({})
      else sizeMove(from, paths).then((v) => live && setSizes(v.sizes)).catch(() => live && setSizes({}))
    }).catch((e: unknown) => live && setError(said(e)))
    return () => {
      live = false
    }
  }, [now])
  // The services as ticked, also while the machine is asked about them.
  const services = (src?.services ?? []).map((v) => ({ ...v, moves: !now.service?.length || now.service.includes(v.name) }))
  const some = services.some((v) => !v.moves)
  const stale = seen !== now

  const old = src ? oldNames(src) : []
  const plan: MovePlan | null = !src || !to || stale ? null : {
    from: from.name, to: to.name, what: now, name, compose, env, old,
    choices: choices.map((c) => ({ ...asSent(c), bytes: sizes?.[c.source] })),
    ports, clean: clean && choices.some((c) => c.how === "copy"), auto: auto === "auto", wait: Number(wait) || WAIT_S, confirm: typed || undefined,
  }
  // The check does not depend on the last answers of the form.
  const asked = plan && STACK_NAME.test(name) ? JSON.stringify({ ...plan, clean: undefined, auto: undefined, wait: undefined, confirm: undefined }) : ""
  const known = useRef("") // the machine the address and ports are of
  useEffect(() => {
    if (!asked) return
    let live = true
    setChecking(true)
    const t = setTimeout(() => {
      const p = JSON.parse(asked) as MovePlan
      checkMove(p).then((c) => {
        if (!live) return
        setCheck(c)
        setError("")
        if (known.current !== p.to && c.addresses.length > 0) {
          known.current = p.to
          setAddress(bestAddress(src?.addresses ?? [], c.addresses))
        }
      }).catch((e: unknown) => {
        if (!live) return
        setCheck(null)
        setError(said(e))
      }).finally(() => live && setChecking(false))
    }, CHECK_MS)
    return () => {
      live = false
      clearTimeout(t)
    }
  }, [asked, src])
  const asks = src && to && src.ports.length > 0 ? to.name : ""
  useEffect(() => {
    if (!asks || !src) return
    let live = true
    findPointers({ ...first.current, to: asks, name: src.name, compose: "", env: "", choices: [], old: oldNames(src), ports: src.ports })
      .then((v) => live && setPointers(v.pointers.filter((p) => !(p.node === first.current.from && src.names.includes(p.container)))))
      .catch(() => {}) // only a hint
    return () => {
      live = false
    }
  }, [asks, src])

  const touched = choices.some((c) => c.how) || (src !== null && (env !== src.env || compose !== src.compose))
  useEffect(() => {
    setDirty(touched && !busy)
  }, [touched, busy, setDirty])

  async function start() {
    if (!plan) return
    setBusy(true)
    try {
      const m = await startMove(plan)
      toast.success(`Moving ${title} to ${to?.host}`)
      onStarted(m)
    } catch (e) {
      toast.error(`Could not move ${title}`, said(e))
      setBusy(false)
    }
  }

  const flagged = namesOld(env, old)
  const inFile = swapOld(compose, old, "") !== compose
  const copied = choices.filter((c) => c.how === "copy")
  const total = copied.reduce((n, c) => n + (sizes?.[c.source] ?? 0), 0)
  const stops = src?.notes.filter((n) => n.stop) ?? []
  const left = undecided(choices)
  const open = portsNow(check?.ports ?? src?.ports ?? [], ports)
  const ready = plan !== null && !checking && startable(check) && left === 0 && stops.length === 0 && STACK_NAME.test(name) && (!src?.confirm || typed === src.name)
  return (
    <DetailSheet wide title={`Move ${title}`} subtitle={`From ${from.host} to another machine`} mark={<StateMark icon={ServerMoveIcon} tone="idle" />} onClose={() => leave(onClose)} testId="stack-move">
      {dialog}
      <DetailSection title="To">
        <Pick
          label="Machine" value={to?.name ?? ""} onPick={(v) => setTo(others.find((m) => m.name === v) ?? null)}
          options={others.map((m) => ({ value: m.name, label: m.host, off: m.online ? undefined : "It does not answer" }))}
        />
      </DetailSection>
      {error && <p className="rounded-lg bg-danger/10 px-3.5 py-2.5 text-sm break-words text-danger" role="alert">{error}</p>}
      {!src && !error && <Icon icon={LoadingIcon} size={18} className="animate-spin text-muted-foreground" />}
      {src && services.length > 1 && (
        <Services
          list={services} from={from.host} to={to?.host ?? "the other machine"} stack={src.name} edited={compose !== src.compose}
          onChange={(names) => setNow({ stack: what.stack, service: names.length === services.length ? undefined : names })}
        />
      )}
      {src && <NoteList notes={src.notes} />}
      {src && to && (
        <>
          <Mounts key={to.name} src={src} list={choices} to={to} sizes={sizes} folders={check?.folders ?? []} onChange={setChoices} />
          <DetailSection title="Compose file and variables">
            <div className="flex flex-col gap-3">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="move-name">Name on {to.host}</Label>
                <Input id="move-name" value={name} autoComplete="off" onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9_-]/g, "-"))} className="max-w-xs rounded-lg font-mono" />
              </div>
              {(flagged.length > 0 || inFile) && address && (
                <div className="flex flex-wrap items-center gap-2 rounded-lg bg-warning/10 px-3.5 py-2.5 text-xs text-warning" data-testid="move-old-names">
                  <span className="min-w-0 flex-1">{[flagged.join(", "), inFile && "the Compose file"].filter(Boolean).join(" and ")} name{flagged.length === 1 && !inFile || flagged.length === 0 ? "s" : ""} {from.host}.</span>
                  <Button
                    type="button" size="sm" variant="outline" className="rounded-lg"
                    onClick={() => {
                      setEnv(swapOld(env, old, address))
                      setCompose(swapOld(compose, old, address))
                    }}
                  >
                    Use {address}
                  </Button>
                </div>
              )}
              <div className="flex flex-wrap gap-1.5">
                <Button type="button" size="sm" variant={tab === "env" ? "secondary" : "outline"} className="rounded-lg" aria-expanded={tab === "env"} onClick={() => setTab(tab === "env" ? "" : "env")}>Edit .env</Button>
                <Button type="button" size="sm" variant={tab === "compose" ? "secondary" : "outline"} className="rounded-lg" aria-expanded={tab === "compose"} onClick={() => setTab(tab === "compose" ? "" : "compose")}>Edit compose.yaml</Button>
              </div>
              {tab === "env" && <EnvEditor text={env} onChange={setEnv} />}
              {tab === "compose" && (
                <>
                  <p className="text-xs text-muted-foreground">Leave the folders and ports as they are: what is chosen on this page is written in for you.</p>
                  <Suspense fallback={<p className="text-xs text-muted-foreground">Opening the editor...</p>}>
                    <div className="h-80 well p-0"><CodeEditor label="compose.yaml" lang="yaml" value={compose} onChange={setCompose} problem={check?.error && check.line ? { line: check.line, text: check.error } : undefined} /></div>
                  </Suspense>
                </>
              )}
            </div>
          </DetailSection>
          <Ports
            src={src} to={to.host} ports={open} addresses={check?.addresses ?? []} problems={checking ? [] : check?.ports ?? []}
            onChange={(p) => setPorts([...ports.filter((o) => !samePort(o, p)), p])}
          />
          {pointers.length > 0 && (
            <DetailSection title="Change these yourself">
              <div className="well px-3.5 py-3 text-xs text-muted-foreground" data-testid="move-pointers">
                Their settings name {from.host}, and it will not be there any more:
                <ul className="mt-1 text-foreground">{pointers.map((p) => <li key={p.node + p.container + p.where}>{p.container} <span className="text-muted-foreground">({p.where})</span></li>)}</ul>
              </div>
            </DetailSection>
          )}
          <DetailSection title="Switch">
            <div className="flex flex-col gap-3 well px-3.5 py-3">
              <p className="text-xs text-muted-foreground">Images{copied.length > 0 ? " and files" : ""} go over while it runs on {from.host}. Then it stops here{copied.length > 0 ? ", the last changes are copied," : ""} and it starts there. Once it is healthy there, {some ? `what moved is removed from ${from.host}, and taken out of the Compose file there if Cortex keeps it` : `its containers, networks and Compose file are removed from ${from.host}`}. If it does not get healthy, it starts here again by itself.</p>
              <Pick label="When it switches" value={auto} onPick={setAuto} options={[{ value: "wait", label: "Wait for my click" }, { value: "auto", label: "As soon as it is ready" }]} />
              <label className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                Go back if it is not healthy after
                <Input aria-label="Seconds to get healthy" inputMode="numeric" value={wait} onChange={(e) => setWait(e.target.value.replace(/\D/g, "").slice(0, 4))} className="h-7 w-20 rounded-lg num text-xs" />
                seconds
              </label>
              {copied.length > 0 && (
                <label className="flex items-start gap-2 text-xs text-foreground">
                  <input type="checkbox" checked={clean} onChange={(e) => setClean(e.target.checked)} className="mt-0.5 size-4 accent-brand" />
                  <span>Also delete the copied files from {from.host}<span className="block text-muted-foreground">Last of all, and for good. What another container there uses is kept.</span></span>
                </label>
              )}
            </div>
          </DetailSection>
          <DetailSection title="Before it starts">
            {check?.error && <p className="rounded-lg bg-danger/10 px-3.5 py-2.5 font-mono text-xs break-words whitespace-pre-wrap text-danger" role="alert">{check.line ? `Line ${check.line}: ` : ""}{check.error}</p>}
            {check && <NoteList notes={check.notes.filter((n) => !n.text.startsWith("Choose what happens to"))} />}
            <p className="text-sm text-foreground" role="status" data-testid="move-summary">
              {checking || stale || !check ? `Asking ${to.host}...`
                : left > 0 ? `${left} folder${left === 1 ? " or volume still needs" : "s or volumes still need"} an answer.`
                  : !startable(check) || stops.length > 0 ? "Solve what is in red first."
                    : copied.length > 0 ? `${sizes ? formatBytes(total) : "The files"} in ${copied.length} place${copied.length === 1 ? "" : "s"} go to ${to.host}. The originals ${clean ? "are deleted from" : "stay on"} ${from.host}${clean ? " at the end" : ""}.` : "No file is copied."}
            </p>
            {src.confirm && (
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="move-confirm">It holds a protected container. Type <span className="font-mono">{src.name}</span> to go on.</Label>
                <Input id="move-confirm" value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} className="max-w-xs rounded-lg font-mono" />
              </div>
            )}
            <Button className="self-start rounded-lg" disabled={!ready || busy} onClick={() => void start()}><Icon icon={ServerMoveIcon} size={14} /> Start the move</Button>
          </DetailSection>
        </>
      )}
    </DetailSheet>
  )
}
