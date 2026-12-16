import { useEffect, useState } from "react"
import { Link } from "react-router-dom"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { tuneStack } from "@/lib/api"
import { Icon, LoadingIcon } from "@/lib/icons"
import { reachOptions, tuned } from "@/lib/stacks"
import { toast } from "@/lib/toast"
import type { ServerAddress, ServiceTuning, StackTuning } from "@/lib/types"

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

function ServiceForm({ s, addresses, onChange }: { s: ServiceTuning; addresses: ServerAddress[]; onChange: (s: ServiceTuning) => void }) {
  return (
    <li className="flex flex-col gap-3 px-3.5 py-3" data-testid="tune-service">
      <p className="text-sm font-medium text-foreground">{s.name}</p>
      <div className="grid grid-cols-2 gap-3">
        <label className="flex flex-col gap-1 text-xs text-muted-foreground">
          Most memory
          <Input aria-label={`Most memory of ${s.name}`} value={s.memory} placeholder="none, or 512m" spellCheck={false} onChange={(e) => onChange({ ...s, memory: e.target.value.trim() })} className="h-8 rounded-lg font-mono text-xs" />
        </label>
        <label className="flex flex-col gap-1 text-xs text-muted-foreground">
          Most CPUs
          <Input aria-label={`Most CPUs of ${s.name}`} value={s.cpus} placeholder="none, or 1.5" spellCheck={false} onChange={(e) => onChange({ ...s, cpus: e.target.value.trim() })} className="h-8 rounded-lg font-mono text-xs" />
        </label>
      </div>
      {s.ports.map((p, i) => (
        <label key={p.index} className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
          <span className="min-w-24 font-mono text-foreground">{p.published}{p.proto !== "tcp" && `/${p.proto}`}</span>
          <select
            aria-label={`Who reaches port ${p.published} of ${s.name}`} value={p.address}
            onChange={(e) => onChange({ ...s, ports: s.ports.map((o, j) => (j === i ? { ...o, address: e.target.value } : o)) })}
            className="h-8 min-w-0 flex-1 rounded-lg border border-line bg-background px-2 text-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
          >
            {reachOptions(addresses, p.address).map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
        </label>
      ))}
    </li>
  )
}

// TuneEditor changes who reaches a stack's ports and what its services may
// use, in the text of the Compose file. The file is the only record.
export function TuneEditor({ compose, onChange }: { compose: string; onChange: (compose: string) => void }) {
  const [was, setWas] = useState<StackTuning | null>(null)
  const [now, setNow] = useState<ServiceTuning[]>([])
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    let live = true
    tuneStack(compose).then((v) => {
      if (!live) return
      setWas(v)
      setNow(v.services)
      setError("")
    }).catch((e: unknown) => live && setError(said(e)))
    return () => {
      live = false
    }
  }, [compose])
  if (error && !was) return <p className="text-sm text-danger" role="alert">{error}</p>
  if (!was) return <Icon icon={LoadingIcon} size={18} className="animate-spin text-muted-foreground" />
  const changed = tuned(was.services, now)
  async function write() {
    setBusy(true)
    try {
      const v = await tuneStack(compose, changed)
      toast.success("Written to compose.yaml", "Deploy it to have it work that way.")
      setError("")
      onChange(v.compose)
    } catch (e) {
      setError(said(e))
    }
    setBusy(false)
  }
  return (
    <div className="flex flex-col gap-3" data-testid="tune-editor">
      <ul className="divide-y divide-line well p-0">
        {now.map((s, i) => <ServiceForm key={s.name} s={s} addresses={was.addresses} onChange={(v) => setNow(now.map((o, j) => (j === i ? v : o)))} />)}
      </ul>
      {now.some((s) => s.ports.length > 0) && (
        <p className="text-xs text-muted-foreground">
          This says which of the server's addresses a port answers on. What comes in from the internet is up to the <Link to="/control-panel/firewall" className="rounded-md font-medium text-brand outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">Firewall</Link>.
          A port on one address fails to start if the server loses that address.
        </p>
      )}
      {error && <p className="text-sm break-words text-danger" role="alert">{error}</p>}
      <Button size="sm" variant="outline" className="self-start rounded-lg" disabled={busy || changed.length === 0} onClick={() => void write()}>Write to the file</Button>
    </div>
  )
}
