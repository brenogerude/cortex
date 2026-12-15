import { useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ContainerRow, StateMark } from "@/components/molecules/container-row"
import { DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { getContainer, getContainerSecret } from "@/lib/api"
import { copyText } from "@/lib/clipboard"
import { containerState, networkLine, portLabel, stackLine, stackState, type StackView } from "@/lib/containers"
import { relativeTime } from "@/lib/format"
import { AlertIcon, ContainerIcon, CopyIcon, EyeIcon, EyeOffIcon, Icon, LoadingIcon, StackIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Container, ContainerDetail, ContainerEnv } from "@/lib/types"

// StackSheet is one Compose stack and its containers. Opening one replaces
// this sheet (the page swaps them); its Back returns here.
export function StackSheet({ stack: s, onOpen, onClose }: { stack: StackView; onOpen: (name: string) => void; onClose: () => void }) {
  const st = stackState(s)
  return (
    <DetailSheet
      wide
      title={s.name}
      subtitle={stackLine(s)}
      mark={<StateMark icon={StackIcon} tone={st.tone} />}
      badge={<StatusBadge tone={st.tone} pulse={st.tone === "ok"}>{st.label}</StatusBadge>}
      onClose={onClose}
      testId="stack-sheet"
    >
      {s.portainer && <p className="text-xs text-muted-foreground">Portainer deployed this stack and still manages it.</p>}
      <DetailSection title="Services">
        <ul className="divide-y divide-line well p-0">
          {s.containers.map((c) => <ContainerRow key={c.id} c={c} onOpen={() => onOpen(c.name)} />)}
        </ul>
      </DetailSection>
    </DetailSheet>
  )
}

async function copy(text: string, what: string) {
  if (await copyText(text)) toast.success(`Copied ${what}`)
  else toast.error(`Could not copy ${what}`)
}

// EnvRow is one environment variable. A secret's value is not on the page:
// Show reads it, and it is gone again on Hide or when the sheet closes.
function EnvRow({ id, e }: { id: string; e: ContainerEnv }) {
  const [value, setValue] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  async function reveal() {
    setBusy(true)
    try {
      setValue((await getContainerSecret(id, e.name)).value)
    } catch (err) {
      toast.error(`Could not read ${e.name}`, err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  const shown = e.secret ? value : (e.value ?? "")
  return (
    <li className="flex items-center gap-3 px-3 py-1.5 text-xs" data-testid="env-row">
      <div className="grid min-w-0 flex-1 gap-x-3 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <span className="font-mono break-all text-muted-foreground">{e.name}</span>
        <span className="font-mono break-all text-foreground">{shown ?? "********"}</span>
      </div>
      {e.secret && (
        <Button
          variant="ghost"
          size="icon-sm"
          disabled={busy}
          aria-label={value === null ? `Show ${e.name}` : `Hide ${e.name}`}
          title={value === null ? "Show" : "Hide"}
          onClick={() => (value === null ? void reveal() : setValue(null))}
        >
          <Icon icon={value === null ? EyeIcon : EyeOffIcon} size={14} />
        </Button>
      )}
    </li>
  )
}

const MOUNT_KIND: Record<string, string> = { bind: "Folder", volume: "Volume", tmpfs: "Memory" }

// ContainerSheet is one container's whole record: what runs and since when,
// its ports, storage, networks and environment, and Docker's own record.
// onBack returns to the stack it was opened from.
export function ContainerSheet({ c, onBack, onClose }: { c: Container; onBack?: () => void; onClose: () => void }) {
  const [d, setD] = useState<ContainerDetail | null>(null)
  const [error, setError] = useState("")
  // Read again when it stops, restarts or is replaced while the sheet is open.
  useEffect(() => {
    let live = true
    getContainer(c.id)
      .then((v) => {
        if (!live) return
        setD(v)
        setError("")
      })
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)))
    return () => {
      live = false
    }
  }, [c.id, c.state, c.status])

  const st = containerState(c)
  const shared = networkLine(c)
  const ended = c.state === "exited" || c.state === "dead"
  return (
    <DetailSheet
      wide
      title={c.name}
      subtitle={c.image}
      mark={<StateMark icon={ContainerIcon} tone={st.tone} />}
      badge={<StatusBadge tone={st.tone} pulse={st.tone === "ok"}>{st.label}</StatusBadge>}
      onBack={onBack}
      backLabel={c.stack ? `Back to ${c.stack}` : undefined}
      onClose={onClose}
      testId="container-sheet"
    >
      {c.attention && (
        <p className="flex items-center gap-2 rounded-lg bg-danger/10 px-3.5 py-2.5 text-sm text-danger" role="alert">
          <Icon icon={AlertIcon} size={14} className="shrink-0" /> {c.attention}
        </p>
      )}
      <DetailSection title="Container">
        <DetailList>
          <DetailRow k="Status" v={c.status} kind="text" />
          <DetailRow k="Stack" v={c.stack} kind="text" />
          <DetailRow k="Service" v={c.service} kind="text" />
          <DetailRow k="Image" v={c.image} />
          <DetailRow k="Started" v={d?.startedAt && relativeTime(d.startedAt)} kind="text" />
          <DetailRow k="Ended" v={ended && d?.finishedAt ? relativeTime(d.finishedAt) : ""} kind="text" />
          <DetailRow k="Exit code" v={ended ? String(c.exitCode) : ""} kind="num" />
          <DetailRow k="Restart policy" v={d?.restart} />
          <DetailRow k="User" v={d?.user} />
          <DetailRow k="Privileged" v={d?.privileged ? "Yes, with full access to the server" : ""} kind="text" />
          <DetailRow k="Command" v={d?.command} />
          <DetailRow k="Id" v={c.id.slice(0, 12)} />
        </DetailList>
      </DetailSection>

      <DetailSection title="Published ports">
        {c.ports.length === 0 ? (
          <p className="text-xs text-muted-foreground">{shared || "None"}</p>
        ) : (
          <DetailList>
            {c.ports.map((p) => (
              <DetailRow
                key={portLabel(p)}
                k={`${p.host}/${p.proto}`}
                v={`port ${p.container} of the container${p.address === "127.0.0.1" ? ", from this server only" : p.address ? `, on ${p.address}` : ""}`}
                kind="num"
              />
            ))}
          </DetailList>
        )}
      </DetailSection>

      <DetailSection title="Storage">
        {c.mounts.length === 0 ? (
          <p className="text-xs text-muted-foreground">Nothing mounted: what it writes is lost when it is replaced.</p>
        ) : (
          <ul className="divide-y divide-line well p-0">
            {c.mounts.map((m) => (
              <li key={m.target} className="flex items-center gap-2 px-3 py-2 text-xs" data-testid="mount-row">
                <Chip>{MOUNT_KIND[m.kind] ?? m.kind}</Chip>
                <div className="min-w-0 flex-1">
                  <p className="font-mono break-all text-foreground">{m.target}</p>
                  {m.source && <p className="font-mono break-all text-muted-foreground">{m.source}</p>}
                </div>
                {m.readOnly && <Chip>Read-only</Chip>}
              </li>
            ))}
          </ul>
        )}
      </DetailSection>

      {(c.networks.length > 0 || (shared && c.ports.length > 0)) && (
        <DetailSection title="Networks">
          {c.networks.length > 0 ? (
            <DetailList>
              {c.networks.map((n) => <DetailRow key={n.name} k={n.name} v={n.address || "no address"} kind={n.address ? "mono" : "text"} />)}
            </DetailList>
          ) : (
            <p className="text-xs text-muted-foreground">{shared}</p>
          )}
        </DetailSection>
      )}

      {error && <p className="text-sm text-danger" role="alert">{error}</p>}
      {!d && !error && <Icon icon={LoadingIcon} size={20} className="animate-spin text-muted-foreground" />}
      {d && (
        <>
          <DetailSection title="Environment">
            {d.env.length === 0 ? (
              <p className="text-xs text-muted-foreground">None</p>
            ) : (
              <ul className="divide-y divide-line well p-0">
                {d.env.map((e) => <EnvRow key={`${d.id}:${e.name}`} id={d.id} e={e} />)}
              </ul>
            )}
          </DetailSection>
          <details className="flex flex-col gap-2" data-testid="inspect">
            <summary className="micro cursor-pointer rounded-md outline-none focus-visible:ring-3 focus-visible:ring-ring/50">Docker's full record</summary>
            <div className="mt-2 flex items-center justify-between gap-3 text-xs text-muted-foreground">
              <span>Secret values are replaced by ********.</span>
              <Button variant="outline" size="sm" className="rounded-lg" onClick={() => void copy(d.inspect, "the record")}>
                <Icon icon={CopyIcon} size={14} /> Copy
              </Button>
            </div>
            <pre className="mt-2 max-h-96 overflow-auto well p-3 font-mono text-xs whitespace-pre text-foreground">{d.inspect}</pre>
          </details>
        </>
      )}
    </DetailSheet>
  )
}
