import { useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { StateMark } from "@/components/molecules/container-row"
import { DetailSheet } from "@/components/molecules/detail-sheet"
import { JobView, NoteList, StackEditor } from "@/components/organisms/stack-editor"
import { useLeave } from "@/components/organisms/stack-sheets"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { adoptStack, proposeContainer, proposeStack, readPortainer } from "@/lib/api"
import { Icon, LoadingIcon, StackIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Container, StackJob, StackProposal } from "@/lib/types"

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

// portainerAddress guesses where this machine's Portainer answers.
function portainerAddress(all: Container[]): string {
  const ports = all.find((c) => c.image.includes("portainer/portainer"))?.ports ?? []
  const tls = ports.find((p) => p.container === 9443)
  const plain = ports.find((p) => p.container === 9000)
  return tls ? `https://127.0.0.1:${tls.host}` : plain ? `http://127.0.0.1:${plain.host}` : ""
}

const takeable = (p: StackProposal) => !p.owned && !p.notes.some((n) => n.stop)

function Candidate({ p, picked, onPick }: { p: StackProposal; picked: boolean; onPick: (v: boolean) => void }) {
  const [shown, setShown] = useState(false)
  const can = takeable(p)
  return (
    <li className="flex flex-col gap-2 px-3.5 py-2.5 text-xs" data-testid="candidate">
      <div className="flex items-center gap-2.5">
        <input type="checkbox" aria-label={`Bring ${p.name}`} checked={picked && can} disabled={!can} onChange={(e) => onPick(e.target.checked)} className="size-4 accent-brand" />
        <span className="min-w-0 flex-1 truncate text-sm font-medium text-foreground">{p.name}</span>
        {p.owned ? <Chip>In Cortex already</Chip> : !p.here && <Chip>Nothing of it on this machine</Chip>}
        {p.compose && <Button size="sm" variant="ghost" className="rounded-lg" aria-expanded={shown} onClick={() => setShown(!shown)}>{shown ? "Hide" : "Show"}</Button>}
      </div>
      <NoteList notes={p.notes} />
      {shown && <pre className="max-h-72 overflow-auto rounded-lg bg-muted p-3 font-mono leading-5">{p.compose}</pre>}
    </li>
  )
}

// PortainerSheet copies stacks out of Portainer: their Compose files and
// variables. No container is touched.
export function PortainerSheet({ all, onClose }: { all: Container[]; onClose: () => void }) {
  const [url, setUrl] = useState(() => portainerAddress(all))
  const [token, setToken] = useState("")
  const [insecure, setInsecure] = useState(false)
  const [list, setList] = useState<StackProposal[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [taken, setTaken] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  async function read() {
    setBusy(true)
    setError("")
    try {
      const { stacks } = await readPortainer({ url, token, insecure })
      setToken("")
      setList(stacks)
      toast.success(`Found ${stacks.length} stack${stacks.length === 1 ? "" : "s"}`)
      setPicked(new Set(stacks.filter((p) => takeable(p) && p.here).map((p) => p.name)))
    } catch (e) {
      setError(said(e))
    } finally {
      setBusy(false)
    }
  }
  async function bring() {
    setBusy(true)
    const done: string[] = []
    for (const p of list ?? []) {
      if (!picked.has(p.name) || !takeable(p)) continue
      try {
        await adoptStack({ name: p.name, compose: p.compose, env: p.env })
        done.push(p.name)
      } catch (e) {
        toast.error(`Could not bring ${p.name}`, said(e))
      }
    }
    setBusy(false)
    if (done.length === 0) return
    toast.success(`Brought ${done.length} stack${done.length === 1 ? "" : "s"}`)
    setTaken(done)
  }

  return (
    <DetailSheet wide title="Import from Portainer" subtitle="Copies Compose files and variables. Nothing restarts." mark={<StateMark icon={StackIcon} tone="idle" />} onClose={onClose} testId="portainer">
      {taken.length > 0 ? (
        <div className="flex flex-col gap-3 text-sm" data-testid="portainer-next">
          <p>Cortex has the files of {taken.join(", ")} now. What runs was not touched.</p>
          <ol className="flex list-decimal flex-col gap-1.5 pl-5 text-muted-foreground">
            <li>Open the stack you would miss least, look at what its deploy would change, and deploy it.</li>
            <li>When it works, deploy the others the same way. From then on, do not change them in Portainer.</li>
            <li>Stop Portainer and leave it stopped for a week.</li>
            <li>Then remove it. Its volume stays until you delete it.</li>
          </ol>
          <Button className="self-start rounded-lg" onClick={onClose}>Done</Button>
        </div>
      ) : list ? (
        <>
          {list.length === 0 ? <p className="text-sm text-muted-foreground">This Portainer has no stacks.</p> : (
            <ul className="divide-y divide-line well p-0">
              {list.map((p) => (
                <Candidate
                  key={p.name} p={p} picked={picked.has(p.name)}
                  onPick={(v) => setPicked((was) => {
                    const next = new Set(was)
                    if (v) next.add(p.name)
                    else next.delete(p.name)
                    return next
                  })}
                />
              ))}
            </ul>
          )}
          <div className="flex gap-2">
            <Button className="rounded-lg" disabled={busy || picked.size === 0} onClick={() => void bring()}>Bring {picked.size} stack{picked.size === 1 ? "" : "s"}</Button>
            <Button variant="outline" className="rounded-lg" disabled={busy} onClick={() => setList(null)}>Back</Button>
          </div>
        </>
      ) : (
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void read()
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="portainer-url">Portainer's address, as this machine reaches it</Label>
            <Input id="portainer-url" value={url} spellCheck={false} placeholder="https://192.168.1.10:9443" onChange={(e) => setUrl(e.target.value)} className="rounded-lg font-mono" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="portainer-token">Access token</Label>
            <Input id="portainer-token" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} className="rounded-lg font-mono" />
            <p className="text-xs text-muted-foreground">Make one in Portainer, under your user name, My account, Access tokens. Cortex uses it once and does not keep it.</p>
          </div>
          <label className="flex items-start gap-2.5 text-sm">
            <input type="checkbox" checked={insecure} onChange={(e) => setInsecure(e.target.checked)} className="mt-0.5 size-4 accent-brand" />
            <span>Accept a certificate nobody vouches for<span className="block text-xs text-muted-foreground">Portainer makes its own when it is installed. Safe when the address is this machine.</span></span>
          </label>
          {error && <p className="text-sm break-words text-danger" role="alert">{error}</p>}
          <Button type="submit" className="self-start rounded-lg" disabled={busy || !url || !token}>Read its stacks</Button>
        </form>
      )}
    </DetailSheet>
  )
}

const FROM: Record<string, string> = {
  files: "These are the files it was deployed from.",
  containers: "Its files are not on this machine, so this was written from what runs. Read it before you deploy.",
}

// useProposal reads the files something not yet in Cortex could have.
function useProposal(read: () => Promise<StackProposal>, key: string) {
  const [p, setP] = useState<StackProposal | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    let live = true
    read().then((v) => live && setP(v)).catch((e: unknown) => live && setError(said(e)))
    return () => {
      live = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- read is made anew on every render; key says what it reads
  }, [key])
  const wait = error ? <p className="text-sm text-danger">Could not read what it is made of: {error}</p>
    : !p && <Icon icon={LoadingIcon} size={18} className="animate-spin text-muted-foreground" />
  return { p, wait }
}

function About({ p }: { p: StackProposal }) {
  return (
    <div className="flex flex-col gap-2 text-xs text-muted-foreground">
      <p>{FROM[p.from]}{p.path && <> Read from <span className="font-mono break-all">{p.path}</span>.</>}</p>
      <NoteList notes={p.notes} />
    </div>
  )
}

// StackAdoptTab brings a stack another tool deployed under Cortex.
export function StackAdoptTab({ name, portainer, onDirty, onDeploying, onKept }: {
  name: string
  portainer: boolean
  onDirty: (d: boolean) => void
  onDeploying: (name: string) => void
  onKept: () => void
}) {
  const { p, wait } = useProposal(() => proposeStack(name), name)
  if (!p) return wait
  return (
    <>
      {portainer && p.from === "containers" && <p className="text-xs text-warning">Portainer has the original file, with its comments. Import from Portainer, at the top of the page, copies it.</p>}
      <About p={p} />
      <StackEditor
        fixed={name} files={p} onDirty={onDirty} onDeploying={onDeploying}
        onKeep={async (f) => {
          await adoptStack({ name, ...f })
          toast.success(`Cortex has the files of ${name}`)
          onKept()
        }}
      />
    </>
  )
}

// AdoptContainerSheet makes a stack of a container that is in none. The
// container is replaced, and comes back if the new one does not start.
export function AdoptContainerSheet({ c, onOpen, onClose }: { c: Container; onOpen: (name: string) => void; onClose: () => void }) {
  const { p, wait } = useProposal(() => proposeContainer(c.id), c.id)
  const [name, setName] = useState("")
  const [job, setJob] = useState<StackJob | null>(null)
  const { setDirty, leave, dialog } = useLeave()
  return (
    <DetailSheet wide title={`Make ${c.name} a stack`} subtitle="Gives it a Compose file, to change and update it from here" mark={<StateMark icon={StackIcon} tone="idle" />} onClose={() => leave(onClose)} testId="adopt-container">
      {name ? (
        <>
          <JobView name={name} onEnd={setJob} />
          {job && <Button className="self-start rounded-lg" onClick={() => onOpen(name)}>Open {name}</Button>}
        </>
      ) : p ? (
        <>
          <About p={p} />
          <StackEditor startName={p.name} files={p} replaces={c.id} onDirty={setDirty} onDeploying={setName} />
        </>
      ) : wait}
      {dialog}
    </DetailSheet>
  )
}
