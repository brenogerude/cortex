import { useEffect, useState, type ReactNode } from "react"

import { Chip } from "@/components/atoms/chip"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { ContainerRow, StateMark } from "@/components/molecules/container-row"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { SettingRow } from "@/components/molecules/setting-row"
import { ControlBar, useControl } from "@/components/organisms/container-controls"
import { ContainerFiles } from "@/components/organisms/container-files"
import { ContainerLog } from "@/components/organisms/container-logs"
import { ContainerTerminal } from "@/components/organisms/container-terminal"
import { ActivitySection, SizeRow, UsageSection } from "@/components/organisms/container-usage"
import { JobView } from "@/components/organisms/stack-editor"
import { StackAdoptTab } from "@/components/organisms/stack-import"
import { RemoveStackDialog, StackFilesTab, StackHistoryTab, useLeave } from "@/components/organisms/stack-sheets"
import { StackUpdates } from "@/components/organisms/stack-update"
import { Button } from "@/components/ui/button"
import { actContainer, actStack, getContainer, getContainerSecret, protectContainer } from "@/lib/api"
import { copyText } from "@/lib/clipboard"
import { containerState, networkLine, portLabel, stackLine, stackState, type StackView } from "@/lib/containers"
import { relativeTime } from "@/lib/format"
import { AlertIcon, CancelCircleIcon, ContainerIcon, CopyIcon, EyeIcon, EyeOffIcon, Icon, LoadingIcon, StackIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Container, ContainerDetail, ContainerEnv, StackFiles } from "@/lib/types"

// SheetTabs switches what a sheet shows under its head.
function SheetTabs<K extends string>({ tabs, tab, onTab }: { tabs: Partial<Record<K, string>>; tab: K; onTab: (k: K) => void }) {
  return (
    <div className="no-scrollbar flex shrink-0 gap-1 overflow-x-auto" role="tablist">
      {(Object.entries(tabs) as [K, ReactNode][]).map(([k, label]) => (
        <Button key={k} role="tab" size="sm" variant={tab === k ? "secondary" : "ghost"} className="rounded-lg" aria-selected={tab === k} onClick={() => onTab(k)}>
          {label}
        </Button>
      ))}
    </div>
  )
}

const on = (c: Container) => c.state === "running" || c.state === "restarting" || c.state === "paused"

type StackTab = "services" | "adopt" | "files" | "logs" | "terminal" | "history"

// StackSheet is one Compose stack and its containers. Opening one replaces
// this sheet (the page swaps them); its Back returns here.
export function StackSheet({ stack: s, onOpen, onMove, onClose }: {
  stack: StackView
  onOpen: (name: string) => void
  /** Moves it to another machine, when there is one. */
  onMove?: () => void
  onClose: () => void
}) {
  const st = stackState(s)
  const [tab, setTab] = useState<StackTab>("services")
  const [draft, setDraft] = useState<StackFiles | undefined>()
  const [following, setFollowing] = useState(s.job?.state === "running")
  const [removing, setRemoving] = useState(false)
  const { setDirty, setShell, leave, dialog } = useLeave()
  const running = s.job?.state === "running"
  // Stopped and kept for a move back: changing it here waits for that.
  const moved = s.containers.some((c) => c.movedTo)
  const tabs: Partial<Record<StackTab, string>> = {
    services: "Services",
    ...(!moved && (s.managed ? { files: "Compose and .env" } : { adopt: "Bring to Cortex" })),
    ...(s.containers.length > 0 && { logs: "Logs", terminal: "Terminal" }),
    ...(s.managed && { history: "History" }),
  }
  const pick = (t: StackTab) => leave(() => {
    setTab(t)
    setDraft(undefined)
  })
  const control = useControl({
    name: s.name,
    confirmName: s.containers.some((c) => c.protected) ? s.name : undefined,
    sharing: [],
    run: (verb, confirm) => actStack(s.name, verb as "start" | "stop" | "restart", confirm),
  })
  return (
    <DetailSheet
      wide
      title={s.name}
      subtitle={stackLine(s)}
      mark={<StateMark icon={StackIcon} tone={st.tone} />}
      badge={<StatusBadge tone={st.tone} pulse={st.tone === "ok"}>{st.label}</StatusBadge>}
      onClose={() => leave(onClose)}
      testId="stack-sheet"
    >
      {s.portainer && <p className="text-xs text-muted-foreground">{s.managed ? "Cortex has its files now. Deploy it once from here, and do not change it in Portainer." : "Portainer deployed this stack and still manages it."}</p>}
      {s.outside && !s.portainer && <p className="text-xs text-warning">Another tool deployed what runs. Its files here may not match until you deploy them.</p>}
      {s.job?.state === "failed" && !following && (
        <p className="rounded-lg bg-danger/10 px-3.5 py-2.5 text-xs break-words text-danger" role="alert">
          The last {s.job.action === "remove" ? "removal" : s.job.action === "update" ? "update" : "deploy"} failed: {s.job.error}
        </p>
      )}
      {following ? (
        <>
          <JobView name={s.name} />
          {!running && <Button size="sm" variant="outline" className="self-start rounded-lg" onClick={() => setFollowing(false)}>Back to the stack</Button>}
        </>
      ) : (
        <>
          <MovedNote of={s.containers} />
          {s.containers.length > 0 && (
            <ControlBar name={s.name} start={s.containers.some((c) => !on(c) && !c.movedTo)} stop={s.containers.some(on)} busy={control.busy || running} ask={control.ask} onMove={moved ? undefined : onMove} />
          )}
          <SheetTabs tabs={tabs} tab={tab} onTab={pick} />
          {tab === "logs" && <ContainerLog of={s.containers} name={s.name} />}
          {tab === "terminal" && <ContainerTerminal of={s.containers} onOpen={setShell} />}
          {tab === "files" && <StackFilesTab name={s.name} draft={draft} onDirty={setDirty} onDeploying={() => setFollowing(true)} />}
          {tab === "adopt" && (
            <StackAdoptTab name={s.name} portainer={s.portainer} onDirty={setDirty} onDeploying={() => setFollowing(true)} onKept={() => setTab("services")} />
          )}
          {tab === "history" && (
            <StackHistoryTab
              name={s.name}
              at={`${s.job?.id}${s.job?.state}`}
              onUse={(f) => {
                setDraft(f)
                setTab("files")
              }}
            />
          )}
          {tab === "services" && (
            <>
              {!moved && <StackUpdates s={s} onStarted={() => setFollowing(true)} />}
              {s.containers.length === 0 && <p className="text-sm text-muted-foreground">Nothing of it runs. Deploy it from its Compose file.</p>}
              {s.containers.length > 0 && (
                <ul className="divide-y divide-line well p-0" aria-label="Services">
                  {s.containers.map((c) => <ContainerRow key={c.id} c={c} onOpen={() => onOpen(c.name)} />)}
                </ul>
              )}
              <UsageSection of={s.containers} />
              <ActivitySection stack={s.name} at={`${s.job?.state}${s.containers.map((c) => c.state + c.id).join()}`} />
              {!moved && <DangerZone testId="stack-danger" actions={[{ label: "Remove stack", aria: `Remove stack ${s.name}`, onClick: () => setRemoving(true), disabled: running }]}>
                Its volumes and files stay unless you say so.
              </DangerZone>}
            </>
          )}
        </>
      )}
      {control.dialog}
      {dialog}
      {removing && (
        <RemoveStackDialog
          name={s.name}
          managed={s.managed}
          guarded={s.containers.some((c) => c.protected)}
          onClose={() => setRemoving(false)}
          onStarted={() => {
            setRemoving(false)
            setFollowing(true)
          }}
        />
      )}
    </DetailSheet>
  )
}

// MovedNote says why it is stopped here while it moves.
function MovedNote({ of }: { of: Container[] }) {
  const to = of.find((c) => c.movedTo)?.movedTo
  if (!to) return null
  return <p className="rounded-lg bg-muted px-3.5 py-2.5 text-sm text-foreground" data-testid="moved-note">It is moving to {to}. Once it runs there it is removed from here; if it does not, it starts here again.</p>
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
          size="icon"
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
export function ContainerSheet({ c, all, onBack, onAdopt, onMove, onClose }: {
  c: Container
  all: Container[]
  onBack?: () => void
  /** Makes a stack of it. */
  onAdopt: () => void
  /** Moves it to another machine, when there is one. */
  onMove?: () => void
  onClose: () => void
}) {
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

  const [tab, setTab] = useState<"details" | "files" | "logs" | "terminal">("details")
  const { setDirty, setShell, leave, dialog } = useLeave("What you changed in the file was not saved.")
  const sharing = all.filter((o) => o.networkOf === c.name && o.state === "running").map((o) => o.name)
  const control = useControl({
    name: c.name,
    confirmName: c.protected ? c.name : undefined,
    sharing,
    run: (verb, confirm) => actContainer(c.id, verb, confirm),
  })
  async function protect(v: boolean) {
    try {
      await protectContainer(c.id, v)
      toast.success(v ? `${c.name} is protected` : `${c.name} is no longer protected`)
    } catch (e) {
      toast.error(`Could not change the protection of ${c.name}`, e instanceof Error ? e.message : String(e))
    }
  }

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
      onBack={onBack && (() => leave(onBack))}
      backLabel={c.stack ? `Back to ${c.stack}` : undefined}
      onClose={() => leave(onClose)}
      testId="container-sheet"
    >
      {c.attention && (
        <p className="flex items-center gap-2 rounded-lg bg-danger/10 px-3.5 py-2.5 text-sm text-danger" role="alert">
          <Icon icon={AlertIcon} size={14} className="shrink-0" /> {c.attention}
        </p>
      )}
      <MovedNote of={[c]} />
      <ControlBar name={c.name} start={!on(c) && !c.movedTo} stop={on(c)} busy={control.busy} ask={control.ask} onMove={c.movedTo ? undefined : onMove} />
      <SheetTabs tabs={{ details: "Details", ...(!c.movedTo && c.mounts.some((m) => m.kind === "bind") && { files: "Files" }), logs: "Logs", terminal: "Terminal" }} tab={tab} onTab={(k) => leave(() => setTab(k))} />
      {control.dialog}
      {dialog}
      {tab === "logs" ? <ContainerLog of={[c]} name={c.name} /> : tab === "terminal" ? <ContainerTerminal of={[c]} onOpen={setShell} /> : tab === "files" ? <ContainerFiles c={c} sharing={sharing} onDirty={setDirty} leave={leave} /> : (
      <>
      <UsageSection of={[c]} />
      <DetailSection title="Container">
        <DetailList>
          <DetailRow k="Status" v={c.status} kind="text" />
          <DetailRow k="Stack" v={c.stack} kind="text" />
          <DetailRow k="Service" v={c.service} kind="text" />
          <DetailRow k="Image" v={c.image} />
          {c.update && <DetailRow k="Update" v={c.stack ? `A newer one is there: update it in stack ${c.stack}` : "A newer one is there: make it a stack to update it here"} kind="text" />}
          <DetailRow k="Started" v={d?.startedAt && relativeTime(d.startedAt)} kind="text" />
          <DetailRow k="Ended" v={ended && d?.finishedAt ? relativeTime(d.finishedAt) : ""} kind="text" />
          <DetailRow k="Exit code" v={ended ? String(c.exitCode) : ""} kind="num" />
          <DetailRow k="Restart policy" v={d?.restart} />
          <DetailRow k="User" v={d?.user} />
          <DetailRow k="Privileged" v={d?.privileged ? "Yes, with full access to the server" : ""} kind="text" />
          <DetailRow k="Command" v={d?.command} />
          <SizeRow id={c.id} />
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

      {!c.stack && !c.movedTo && (
        <DetailSection title="Compose">
          <div className="flex flex-wrap items-center justify-between gap-3 well px-3.5 py-3 text-xs text-muted-foreground">
            <span className="min-w-0 flex-1">It was started by hand, so there is no file to change or update it from.</span>
            <Button size="sm" variant="outline" className="rounded-lg" onClick={onAdopt}>Make it a stack</Button>
          </div>
        </DetailSection>
      )}
      <ActivitySection name={c.name} at={c.id + c.state + c.protected} />
      <DetailSection title="Protection">
        <div className="well px-3.5 py-3">
          <SettingRow label="Ask for its name first" hint="Stopping, restarting or removing it needs its name typed.">
            <ToggleSwitch checked={c.protected} onChange={(v) => void protect(v)} aria-label={`Protect ${c.name}`} />
          </SettingRow>
        </div>
      </DetailSection>
      {!c.movedTo && <DangerZone
        testId="container-danger"
        actions={on(c)
          ? [{ label: "Kill", aria: `Kill ${c.name}`, icon: CancelCircleIcon, onClick: () => control.ask("kill"), disabled: control.busy }]
          : [{ label: "Remove container", aria: `Remove ${c.name}`, onClick: () => control.ask("remove"), disabled: control.busy }]}
      >
        {on(c) ? "Kill ends it at once, for when it does not stop. It can be removed once it is stopped." : "Its volumes, folders and image stay."}
      </DangerZone>}
      </>
      )}
    </DetailSheet>
  )
}
