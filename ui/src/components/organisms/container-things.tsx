import { useCallback, useEffect, useState, type ReactNode } from "react"

import { Chip } from "@/components/atoms/chip"
import { Panel } from "@/components/atoms/panel"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { JobView } from "@/components/organisms/stack-editor"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  addRegistry, checkUpdates, createNetwork, createVolume, getImages, getNetworks, getRegistries, getVolumes, getVolumeSizes, pullImage, removeRegistry, removeThing,
} from "@/lib/api"
import { formatBytes, relativeTime } from "@/lib/format"
import { paginate } from "@/lib/health"
import { DeleteIcon, DownloadIcon, Icon, LoadingIcon, LockIcon, PlusIcon, RefreshIcon, StackIcon } from "@/lib/icons"
import { filterThings, imageThings, networkThings, ONE, totalSize, unused, usedLine, volumeThings, type Thing, type ThingKind } from "@/lib/things"
import { toast } from "@/lib/toast"
import type { ContainerRegistry, ContainersData } from "@/lib/types"

const PAGE_SIZE = 15

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

function ThingRow({ t, kind, onRemove }: { t: Thing; kind: ThingKind; onRemove: () => void }) {
  const used = usedLine(t)
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="thing-row">
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground" title={t.id}>{t.name}</span>
          {t.stack && <Chip icon={StackIcon} title={`Made by stack ${t.stack}`}>{t.stack}</Chip>}
          {unused(t) && <Chip>Unused</Chip>}
        </div>
        <p className="truncate text-xs text-muted-foreground" title={`${used} ${t.line}`}>{used && <span className="text-foreground">{used}. </span>}{t.line}</p>
      </div>
      {t.size !== undefined && <span className="num shrink-0 text-xs text-muted-foreground">{formatBytes(t.size)}</span>}
      <Button variant="ghost" size="icon-sm" className={unused(t) ? "" : "invisible"} aria-label={`Remove ${ONE[kind]} ${t.name}`} onClick={onRemove}>
        <Icon icon={DeleteIcon} size={14} />
      </Button>
    </li>
  )
}

// RemoveThings names exactly what goes, then removes each of them. A volume
// holds data, so the word is typed first.
function RemoveThings({ kind, list, onClose }: { kind: ThingKind; list: Thing[]; onClose: (changed: boolean) => void }) {
  const [typed, setTyped] = useState("")
  const [at, setAt] = useState(-1)
  const what = list.length === 1 ? `${ONE[kind]} ${list[0].name}` : `${list.length} ${kind}`
  const size = totalSize(list)
  async function go() {
    let failed = 0
    for (const [i, t] of list.entries()) {
      setAt(i)
      try {
        await removeThing(kind, t.id, kind === "volumes" ? typed : undefined)
      } catch (e) {
        failed++
        toast.error(`Could not remove ${t.name}`, said(e))
      }
    }
    if (failed < list.length) toast.success(list.length === 1 ? `Removed ${list[0].name}` : `Removed ${list.length - failed} ${kind}`)
    onClose(true)
  }
  return (
    <Dialog open onOpenChange={(v) => !v && at < 0 && onClose(false)}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="remove-things">
        <DialogHeader>
          <DialogTitle>Remove {what}?</DialogTitle>
          <DialogDescription>
            {kind === "volumes" ? "The data in what is listed is gone for good." : kind === "images" ? "What needs one again downloads it again." : "Nothing is connected to what is listed."}
            {size && ` This frees up to ${size}.`}
          </DialogDescription>
        </DialogHeader>
        <ul className="max-h-64 divide-y divide-line overflow-y-auto well p-0 text-xs">
          {list.map((t) => (
            <li key={t.id} className="flex items-center gap-2 px-3 py-2">
              <span className="min-w-0 flex-1 break-all text-foreground">{t.name}{t.stack && <span className="text-muted-foreground"> of stack {t.stack}</span>}</span>
              {t.size !== undefined && <span className="num shrink-0 text-muted-foreground">{formatBytes(t.size)}</span>}
            </li>
          ))}
        </ul>
        {kind === "volumes" && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="things-confirm">Type <span className="font-mono">delete</span> to go on.</Label>
            <Input id="things-confirm" value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} className="rounded-lg font-mono" />
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" disabled={at >= 0} onClick={() => onClose(false)}>Cancel</Button>
          <Button variant="destructive" className="rounded-lg" disabled={at >= 0 || (kind === "volumes" && typed !== "delete")} onClick={() => void go()}>
            {at >= 0 && list.length > 1 ? `Removing ${at + 1} of ${list.length}` : "Remove"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// FormDialog is a small form in a dialog; run's error stays in it.
function FormDialog({ title, about, action, done, run, onClose, children }: {
  title: string
  about: string
  action: string
  done: string
  run: () => Promise<void>
  onClose: (changed: boolean) => void
  children: ReactNode
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  async function go() {
    setBusy(true)
    setError("")
    try {
      await run()
      toast.success(done)
      onClose(true)
    } catch (e) {
      setError(said(e))
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && !busy && onClose(false)}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="thing-form">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{about}</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void go()
          }}
        >
          {children}
          {error && <p className="text-sm break-words text-danger" role="alert">{error}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" className="rounded-lg" disabled={busy} onClick={() => onClose(false)}>Cancel</Button>
            <Button type="submit" className="rounded-lg" disabled={busy}>{action}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function Field({ id, label, hint, value, onChange, placeholder, type }: { id: string; label: string; hint?: string; value: string; onChange: (v: string) => void; placeholder?: string; type?: string }) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} type={type} value={value} placeholder={placeholder} autoComplete="off" spellCheck={false} onChange={(e) => onChange(e.target.value)} className="rounded-lg font-mono" />
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  )
}

function NewVolume({ onClose }: { onClose: (changed: boolean) => void }) {
  const [name, setName] = useState("")
  return (
    <FormDialog title="New volume" about="Storage Docker keeps for containers. A stack makes its own when it is deployed." action="Create" done={`Created ${name}`} run={() => createVolume(name)} onClose={onClose}>
      <Field id="volume-name" label="Name" value={name} onChange={setName} placeholder="media_config" />
    </FormDialog>
  )
}

function NewNetwork({ onClose }: { onClose: (changed: boolean) => void }) {
  const [name, setName] = useState("")
  const [subnet, setSubnet] = useState("")
  const [internal, setInternal] = useState(false)
  return (
    <FormDialog
      title="New network" about="Containers on the same network reach each other by name. Use it to join stacks." action="Create" done={`Created ${name}`}
      run={() => createNetwork({ name, subnet: subnet || undefined, internal })} onClose={onClose}
    >
      <Field id="network-name" label="Name" value={name} onChange={setName} placeholder="proxy" />
      <Field id="network-subnet" label="Subnet" value={subnet} onChange={setSubnet} placeholder="172.30.0.0/24" hint="Leave it empty and Docker picks a free one." />
      <label className="flex items-start gap-2.5 text-sm">
        <input type="checkbox" checked={internal} onChange={(e) => setInternal(e.target.checked)} className="mt-0.5 size-4 accent-brand" />
        <span>No way out<span className="block text-xs text-muted-foreground">Containers on it reach each other, not the internet.</span></span>
      </label>
    </FormDialog>
  )
}

// PullImage gets an image and shows how far it is.
function PullImage({ onClose }: { onClose: (changed: boolean) => void }) {
  const [ref, setRef] = useState("")
  const [job, setJob] = useState("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  async function go() {
    setBusy(true)
    setError("")
    try {
      const j = await pullImage(ref)
      toast.success(`Getting ${j.stack}`)
      setJob(j.stack)
    } catch (e) {
      setError(said(e))
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose(Boolean(job))}>
      <DialogContent className="surface rounded-xl sm:max-w-lg" data-testid="pull-image">
        <DialogHeader>
          <DialogTitle>{job || "Get an image"}</DialogTitle>
          <DialogDescription>{job ? "It goes on when you close this." : "A deploy does this by itself. Here it can be ready before."}</DialogDescription>
        </DialogHeader>
        {job ? <JobView name={job} image /> : (
          <form
            className="flex flex-col gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              void go()
            }}
          >
            <Field id="pull-ref" label="Image" value={ref} onChange={setRef} placeholder="nginx:1.29" />
            {error && <p className="text-sm break-words text-danger" role="alert">{error}</p>}
            <DialogFooter><Button type="submit" className="rounded-lg" disabled={busy || !ref}>Get it</Button></DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

function AddRegistry({ onClose }: { onClose: (changed: boolean) => void }) {
  const [host, setHost] = useState("")
  const [user, setUser] = useState("")
  const [password, setPassword] = useState("")
  return (
    <FormDialog
      title="Add a registry" about="For private images. The login is tried first, then kept on this machine, readable by Cortex only." action="Try and keep" done={`Logged in to ${host}`}
      run={() => addRegistry({ host, user, password })} onClose={onClose}
    >
      <Field id="registry-host" label="Registry" value={host} onChange={setHost} placeholder="ghcr.io" hint="docker.io is Docker Hub." />
      <Field id="registry-user" label="User name" value={user} onChange={setUser} />
      <Field id="registry-password" label="Password or access token" type="password" value={password} onChange={setPassword} />
    </FormDialog>
  )
}

// Registries are the logins a pull and a deploy use.
function Registries() {
  const [list, setList] = useState<ContainerRegistry[] | null>(null)
  const [adding, setAdding] = useState(false)
  const [error, setError] = useState("")
  const load = useCallback(() => {
    getRegistries().then((v) => setList(v.registries)).catch((e: unknown) => setError(said(e)))
  }, [])
  useEffect(load, [load])
  async function drop(host: string) {
    try {
      await removeRegistry(host)
      toast.success(`Forgot the login of ${host}`)
    } catch (e) {
      toast.error(`Could not forget ${host}`, said(e))
    }
    load()
  }
  return (
    <Panel className="flex flex-col gap-3" data-testid="registries">
      <SectionHead icon={LockIcon} hue="ink" title="Private registries" sub="Logins for images that are not public">
        <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setAdding(true)}><Icon icon={PlusIcon} size={14} /> Add</Button>
      </SectionHead>
      {error && <p className="text-sm text-danger">{error}</p>}
      {list && list.length > 0 && (
        <ul className="divide-y divide-line well p-0">
          {list.map((r) => (
            <li key={r.host} className="flex items-center gap-3 px-3 py-2 text-sm">
              <span className="min-w-0 flex-1 truncate font-medium text-foreground">{r.host}<span className="font-normal text-muted-foreground"> as {r.user}</span></span>
              <Button size="sm" variant="ghost" className="rounded-lg" aria-label={`Forget the login of ${r.host}`} onClick={() => void drop(r.host)}>Forget</Button>
            </li>
          ))}
        </ul>
      )}
      {adding && (
        <AddRegistry
          onClose={(changed) => {
            setAdding(false)
            if (changed) load()
          }}
        />
      )}
    </Panel>
  )
}

// UpdatesBar is when the registries were asked for newer images of what runs,
// and asks them again.
export function UpdatesBar({ data }: { data: ContainersData }) {
  const [busy, setBusy] = useState(false)
  const n = new Set(data.containers.filter((c) => c.update).map((c) => c.image)).size
  async function ask() {
    setBusy(true)
    try {
      await checkUpdates()
      toast.success("Asked the registries")
    } catch (e) {
      toast.error("Could not ask the registries", said(e))
    }
    setBusy(false)
  }
  return (
    <Panel className="flex flex-col gap-2 text-sm" data-testid="updates">
      <div className="flex flex-wrap items-center gap-3">
        <p className="min-w-0 flex-1">
          {!data.updatesAt ? "Not yet compared with the registries." : n === 0 ? "No newer image for what runs." : `${n} image${n === 1 ? " has" : "s have"} a newer one under the same tag. Update from the stack.`}
          <span className="block text-xs text-muted-foreground">{data.updatesAt && `Asked ${relativeTime(data.updatesAt)}, once a day. `}A newer version number is not looked for: that one you write in the Compose file.</span>
        </p>
        <Button size="sm" variant="outline" className="rounded-lg" disabled={busy} onClick={() => void ask()}><Icon icon={RefreshIcon} size={14} className={busy ? "animate-spin" : ""} /> Check now</Button>
      </div>
      {data.updatesFailed && data.updatesFailed.length > 0 && (
        <details className="text-xs text-muted-foreground">
          <summary className="cursor-pointer">No answer about {data.updatesFailed.length}</summary>
          <ul className="mt-1 flex flex-col gap-1 break-words">{data.updatesFailed.map((f) => <li key={f}>{f}</li>)}</ul>
        </details>
      )}
    </Panel>
  )
}

async function read(kind: ThingKind): Promise<Thing[]> {
  if (kind === "images") return imageThings((await getImages()).images)
  if (kind === "networks") return networkThings((await getNetworks()).networks)
  return volumeThings((await getVolumes()).volumes, {})
}

const ADD: Record<ThingKind, string> = { images: "Get an image", volumes: "New volume", networks: "New network" }

// ThingsTab lists the images, volumes or networks of the machine, who uses
// each, and removes what nobody does. at changes when the containers do.
export function ThingsTab({ kind, at }: { kind: ThingKind; at: string }) {
  const [list, setList] = useState<Thing[] | null>(null)
  const [sizes, setSizes] = useState<Record<string, number>>({})
  const [error, setError] = useState("")
  const [query, setQuery] = useState("")
  const [only, setOnly] = useState(false)
  const [page, setPage] = useState(0)
  const [going, setGoing] = useState<Thing[]>([])
  const [adding, setAdding] = useState(false)
  const [turn, setTurn] = useState(0)

  useEffect(() => {
    let live = true
    read(kind).then((v) => {
      if (!live) return
      setList(v)
      setError("")
    }).catch((e: unknown) => live && setError(said(e)))
    return () => {
      live = false
    }
  }, [kind, at, turn])
  // Measuring walks the files of every volume, so it comes after the list.
  useEffect(() => {
    if (kind !== "volumes") return
    let live = true
    getVolumeSizes().then((v) => live && setSizes(v.sizes)).catch(() => {}) // the list stands without them
    return () => {
      live = false
    }
  }, [kind, turn])

  if (!list) {
    return error ? <Panel className="text-sm text-danger">Could not list the {kind}: {error}</Panel>
      : <Panel className="flex justify-center text-muted-foreground"><Icon icon={LoadingIcon} size={22} className="animate-spin" /></Panel>
  }
  const all = list.map((t) => ({ ...t, size: t.size ?? sizes[t.id] }))
  const rows = filterThings(all, query, only)
  const free = all.filter(unused)
  const view = paginate(rows, page, PAGE_SIZE)
  const after = (changed: boolean) => {
    setGoing([])
    setAdding(false)
    if (changed) setTurn((n) => n + 1)
  }
  const size = totalSize(all)
  return (
    <>
      <Panel className="flex flex-col gap-3" data-testid={`${kind}-list`}>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            aria-label={`Search ${kind}`} placeholder="Name, stack or container" value={query} className="w-full rounded-lg sm:max-w-xs"
            onChange={(e) => {
              setQuery(e.target.value)
              setPage(0)
            }}
          />
          <Button
            size="sm" variant={only ? "secondary" : "ghost"} className="rounded-lg" aria-pressed={only}
            onClick={() => {
              setOnly(!only)
              setPage(0)
            }}
          >
            Unused <span className="num text-2xs text-muted-foreground">{free.length}</span>
          </Button>
          {size && <span className="num text-xs text-muted-foreground">{size} in all</span>}
          <div className="ml-auto flex gap-2">
            {free.length > 0 && <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setGoing(free)}><Icon icon={DeleteIcon} size={14} /> Remove unused</Button>}
            <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setAdding(true)}><Icon icon={kind === "images" ? DownloadIcon : PlusIcon} size={14} /> {ADD[kind]}</Button>
          </div>
        </div>
        {error && <p className="text-sm text-warning" role="status">Showing the last known list: {error}</p>}
        {rows.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted-foreground">{all.length === 0 ? `No ${kind} on this machine.` : `No ${ONE[kind]} matches.`}</p>
        ) : (
          <ul className="divide-y divide-line well p-0">{view.rows.map((t) => <ThingRow key={t.id} t={t} kind={kind} onRemove={() => setGoing([t])} />)}</ul>
        )}
        <Pager view={view} total={rows.length} onPage={setPage} />
      </Panel>
      {kind === "images" && <Registries />}
      {going.length > 0 && <RemoveThings kind={kind} list={going} onClose={after} />}
      {adding && (kind === "images" ? <PullImage onClose={after} /> : kind === "volumes" ? <NewVolume onClose={after} /> : <NewNetwork onClose={after} />)}
    </>
  )
}
