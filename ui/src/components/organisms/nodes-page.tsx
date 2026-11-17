import { Fragment, useCallback, useEffect, useRef, useState, type ReactNode } from "react"

import { Panel } from "@/components/atoms/panel"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { FormField } from "@/components/molecules/form-field"
import { Button } from "@/components/ui/button"
import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { agentTone, joinedModules, joinError, joinPorts, linkError } from "@/lib/agents"
import { addService, createJoin, getAgents, getMembership, getSyncStatus, linkAgent, powerInstance, removeService, renameNode, refreshSpecs, restoreDataset, unlinkNode, updateNode, type PowerAction } from "@/lib/api"
import { copyText } from "@/lib/clipboard"
import { POLL_MS, useNodes } from "@/hooks/use-nodes"
import { useNode } from "@/hooks/use-node"
import { advanceRun, elapsed, startRun, type UpdateRun } from "@/lib/update-run"
import { clip, formatBytes, formatUptime, relativeTime } from "@/lib/format"
import { cn } from "@/lib/utils"
import { AppsIcon, CheckIcon, ChipIcon, ClockIcon, CopyIcon, CpuIcon, DeleteIcon, EditIcon, GpuIcon, HardDriveIcon, HeartbeatIcon, AlertIcon, Icon, LoadingIcon, MasterIcon, NetworkIcon, NpuIcon, PlayIcon, PlusIcon, PowerIcon, RefreshIcon, RestartIcon, ServerStackIcon, UpdateIcon, SettingsIcon, type IconGlyph } from "@/lib/icons"
import { groupHosts, hostRole, hostState, type Host } from "@/lib/node"
import type { AgentLinkRequest, AgentsData, DatasetSync, HostSpecs, JoinRequest, JoinTicket, NodeSummary, NodeSync, SyncStatus } from "@/lib/types"

// SPEC_MAX is the most characters a spec shows in its half of the card.
const SPEC_MAX = 28

// SpecRow is one fact of a machine on one line: a value longer than SPEC_MAX
// is clipped and shown whole on hover (only then: a value that fits has no
// tooltip). A fact the machine does not have keeps its place, invisible, so
// every instance card has the same height.
function SpecRow({ icon, label, value }: { icon: IconGlyph; label: string; value: string }) {
  const shown = clip(value, SPEC_MAX)
  const cut = shown !== value
  return (
    <div className={cn("flex min-w-0 items-start gap-2", !value && "invisible")} aria-hidden={!value || undefined}
      data-testid={`spec-${label.toLowerCase()}`}>
      <Icon icon={icon} size={13} className="mt-px shrink-0 text-muted-foreground" />
      <div className="min-w-0 flex-1">
        <dt className="text-2xs text-muted-foreground">{label}</dt>
        {cut ? (
          <Tooltip>
            <TooltipTrigger render={<dd className="truncate text-xs text-foreground" />}>{shown}</TooltipTrigger>
            <TooltipContent>{value}</TooltipContent>
          </Tooltip>
        ) : (
          <dd className="truncate text-xs text-foreground">{shown || "-"}</dd>
        )}
      </div>
    </div>
  )
}

// SpecsGrid is what a machine is, as the machine itself reported it: OS,
// kernel, CPU, memory, board and accelerators, two per row in fixed slots.
function SpecsGrid({ specs }: { specs?: HostSpecs }) {
  if (!specs) {
    return <p className="well p-3 text-xs text-muted-foreground">Specs not reported yet: this instance runs an older Cortex.</p>
  }
  const cpu = specs.cpu ? `${specs.cpu}${specs.cores > 0 ? `, ${specs.cores} threads` : ""}` : ""
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-3 well p-3" aria-label="Specs">
      <SpecRow icon={AppsIcon} label="System" value={specs.os} />
      <SpecRow icon={SettingsIcon} label="Kernel" value={[specs.kernel, specs.arch].filter(Boolean).join(" . ")} />
      <SpecRow icon={CpuIcon} label="CPU" value={cpu} />
      <SpecRow icon={ChipIcon} label="Memory" value={specs.memBytes > 0 ? formatBytes(specs.memBytes) : ""} />
      <SpecRow icon={ServerStackIcon} label="Board" value={specs.board} />
      <SpecRow icon={GpuIcon} label="GPU" value={specs.gpu} />
      <SpecRow icon={NpuIcon} label="NPU" value={specs.npu} />
      <SpecRow icon={PlayIcon} label="VPU" value={specs.vpu} />
    </dl>
  )
}

// HEART is a heartbeat's color: the heart itself, its soft halo and the
// wave that spreads from it, as StatusDot does for a service.
const HEART: Record<Tone, { icon: string; halo: string; wave: string }> = {
  ok: { icon: "text-success", halo: "bg-success/12", wave: "bg-success/25" },
  warn: { icon: "text-warning", halo: "bg-warning/12", wave: "bg-warning/25" },
  bad: { icon: "text-danger", halo: "bg-danger/12", wave: "bg-danger/25" },
  idle: { icon: "text-muted-foreground", halo: "bg-muted", wave: "" },
  live: { icon: "text-brand", halo: "bg-brand/12", wave: "bg-brand/25" },
}

// BEAT is how fast a heart beats: brisk when every part answers, slower when
// a service does not, and a slow, heavy beat when the machine is down, like
// a monitor warning that things are bad.
const BEAT: Partial<Record<Tone, string>> = { ok: "1s", warn: "1.8s", bad: "3s", live: "1s" }

// Heartbeat is an instance's state as a beating heart on a soft halo of its
// color, a wave spreading from it at the pace of BEAT.
function Heartbeat({ tone, label }: { tone: Tone; label: string }) {
  const c = HEART[tone]
  const beat = BEAT[tone]
  return (
    <span role="img" aria-label={label} title={label} data-beat={beat ?? "none"}
      className={cn("relative inline-grid size-5 shrink-0 place-items-center rounded-full", c.halo)}>
      {beat && (
        <span aria-hidden="true" className={cn("absolute inset-1 animate-ping rounded-full", c.wave)} style={{ animationDuration: beat }} />
      )}
      <span className={cn("relative inline-flex", beat && "animate-pulse")} style={beat ? { animationDuration: beat } : undefined}>
        <Icon icon={HeartbeatIcon} size={12} className={c.icon} />
      </span>
    </span>
  )
}

// Facts is a line of short facts split by small dots.
function Facts({ items, className }: { items: ReactNode[]; className?: string }) {
  const shown = items.filter((i) => i !== false && i !== "" && i !== null && i !== undefined)
  if (shown.length === 0) return null
  return (
    <p className={cn("flex flex-wrap items-center gap-x-2 gap-y-0.5 text-muted-foreground", className)}>
      {shown.map((it, i) => (
        <Fragment key={i}>
          {i > 0 && <span aria-hidden="true" className="size-[3px] rounded-full bg-muted-foreground/50" />}
          <span>{it}</span>
        </Fragment>
      ))}
    </p>
  )
}

// SERVICE describes each kind of Cortex service an instance runs: its core
// (the master's own, or a joined node's) and one per module.
const SERVICE: Record<string, { label: string; icon: IconGlyph; hue: TileHue }> = {
  core: { label: "Core", icon: ServerStackIcon, hue: "ink" },
  network: { label: "Network", icon: NetworkIcon, hue: "blue" },
  storage: { label: "Storage", icon: HardDriveIcon, hue: "green" },
}

// serviceKind is what one process of an instance is: its core when it serves
// no module, else its (first) module.
function serviceKind(m: NodeSummary): string {
  const c = m.capabilities[0]
  return m.self || !c || !(c in SERVICE) ? "core" : c
}

// serviceUnit is the systemd unit a service runs as on its machine.
function serviceUnit(m: NodeSummary): string {
  if (m.self) return "cortex-core"
  if (m.daemon) return m.daemon
  if (m.simulated) return `simulated (${m.name})`
  return `cortex-agent-${m.name}`
}

// splitAddress cuts a host:port address in two ("" for a missing part).
function splitAddress(address?: string): { host: string; port: string } {
  const i = address?.lastIndexOf(":") ?? -1
  if (!address || i < 0) return { host: address ?? "", port: "" }
  return { host: address.slice(0, i), port: address.slice(i + 1) }
}

// outOfSync lists the datasets of a service that differ from the master's
// copy of them.
function outOfSync(sync?: NodeSync): DatasetSync[] {
  return sync && !sync.error ? sync.datasets.filter((d) => d.state !== "in-sync") : []
}

// SyncFlag says whether a service's config matches the master's copy, with
// Restore when it does not. Nothing when the service has no config to copy.
function SyncFlag({ name, sync, onRestore }: { name: string; sync?: NodeSync; onRestore: (ds: DatasetSync[]) => void }) {
  if (!sync || (!sync.error && sync.datasets.length === 0)) return null
  const off = outOfSync(sync)
  return (
    <span className="inline-flex items-center gap-1.5" data-testid={`sync-${sync.node}`} title={sync.error ? `not checked: ${sync.error}` : undefined}>
      <StatusBadge tone={sync.error ? "idle" : off.length > 0 ? "warn" : "ok"}>
        {sync.error ? "Sync unknown" : off.length > 0 ? "Out of sync" : "In sync"}
      </StatusBadge>
      {off.length > 0 && (
        <Button size="sm" variant="outline" className="h-6 rounded-lg px-2 text-2xs" aria-label={`Restore ${name}`} onClick={() => onRestore(off)}>
          Restore
        </Button>
      )}
    </span>
  )
}

// ServiceTile is one module an instance serves: what it is, the unit it
// runs as, where it is reached ("local": its core's unix socket, else its
// port), gRPC round trip and uptime, whether it answers and whether its
// config matches the master's copy.
function ServiceTile({ m, sync, onRestore, onRemove }: { m: NodeSummary; sync?: NodeSync; onRestore: (node: string, ds: DatasetSync[]) => void; onRemove: (m: NodeSummary) => void }) {
  const st = agentTone(m)
  const kind = SERVICE[serviceKind(m)]
  const { port } = splitAddress(m.address)
  const facts = [
    <span key="unit" className="font-mono">{serviceUnit(m)}</span>,
    m.address === "local" ? "local" : port && `port ${port}`,
    m.state === "online" && !m.self && `${m.latencyMs} ms`,
    m.state === "online" && m.uptimeSec > 0 && `up ${formatUptime(m.uptimeSec)}`,
    m.state !== "online" && m.lastSeen && `last seen ${relativeTime(m.lastSeen)}`,
  ]
  return (
    <li className="flex flex-col gap-2 well p-3" data-testid={`daemon-${m.name}`}>
      <div className="flex items-center gap-3">
        <GlyphTile icon={kind.icon} hue={kind.hue} />
        <div className="min-w-0 flex-1">
          <span className="text-sm font-medium text-foreground">{kind.label}</span>
          <Facts items={facts} className="text-2xs" />
        </div>
        <div className="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
          <SyncFlag name={m.name} sync={sync} onRestore={(ds) => onRestore(m.name, ds)} />
          <StatusBadge tone={st.tone} pulse={st.pulse}>{st.label}</StatusBadge>
          {m.removable && (
            <Button size="sm" variant="ghost" className="h-7 rounded-lg px-2 text-danger hover:text-danger" aria-label={`Remove ${m.name}`} onClick={() => onRemove(m)}>
              <Icon icon={DeleteIcon} size={13} />
            </Button>
          )}
        </div>
      </div>
      {m.error && m.state !== "online" && <p className="break-all text-2xs text-danger" role="alert">{m.error}</p>}
    </li>
  )
}

// instanceTile is the mark of an instance: the same server glyph for every
// one, black for the master and green for a node, whatever modules it serves.
function instanceTile(isMaster: boolean): { icon: IconGlyph; hue: TileHue } {
  return { icon: ServerStackIcon, hue: isMaster ? "ink" : "green" }
}

// instanceName is the name an instance is unlinked by ("" for the master's).
function instanceName(h: Host): string {
  return h.members.find((m) => m.node)?.node ?? ""
}

// instanceTone is an instance's pulse: its core decides online or offline;
// a service of it that does not answer makes it degraded.
function instanceTone(h: Host): { tone: Tone; pulse: boolean; label: string } {
  const state = hostState(h)
  if (state !== "online") return agentTone({ state })
  if (h.members.some((m) => !m.self && m.state !== "online")) return { tone: "warn", pulse: false, label: "Degraded" }
  return { tone: "ok", pulse: true, label: "Online" }
}

// InstanceCard is one machine running Cortex: who it is, what it is (its
// specs) and the modules it serves on top of the core every instance runs.
// An instance is linked and unlinked as a whole; the master's own services
// are started and stopped in Services > Cortex.
// PowerDialog confirms restarting or shutting down an instance's machine,
// saying what goes with it: this page when it is the instance serving it,
// the cluster when it is the master.
function PowerDialog({ target, busy, onNode, hostLabel, onCancel, onConfirm }: {
  target: { h: Host; action: PowerAction } | null
  busy: boolean
  onNode: boolean
  hostLabel: (h: Host) => string
  onCancel: () => void
  onConfirm: () => void
}) {
  const h = target?.h
  const reboot = target?.action === "reboot"
  const verb = reboot ? "Restart" : "Shut down"
  const isMaster = !!h?.members.some((m) => m.role === "master")
  const consequences: string[] = []
  if (h?.self) consequences.push(reboot ? "This page stops answering until it is back, about a minute." : "This page goes away with it.")
  if (isMaster && !onNode) consequences.push(reboot ? "The nodes keep running; they are managed again once it is back." : "The nodes keep running, unmanaged, until it is turned on again.")
  if (!reboot) consequences.push("Turning it back on needs its power button (or Wake-on-LAN); Cortex cannot.")
  return (
    <Dialog open={target !== null} onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{verb} {h && hostLabel(h)}?</DialogTitle>
          <DialogDescription>
            The whole machine {reboot ? "restarts" : "powers off"}, with every service on it. {consequences.join(" ")}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="ghost" onClick={onCancel}>Cancel</Button>
          <Button variant={reboot ? "default" : "destructive"} disabled={busy} onClick={onConfirm}>{busy ? `${verb}...` : verb}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function InstanceCard({ h, readOnly, run, onDismissRun, onUnlink, onUpdate, onRename, onRefreshSpecs, onPower, onRemove, onAdd, sync, onRestore }: {
  h: Host
  // readOnly: the page of a node's own web UI, where the master's card and
  // its own are shown, never changed (the master runs the cluster).
  readOnly?: boolean
  run?: UpdateRun
  onDismissRun: (node: string) => void
  onRename: (h: Host) => void
  onRefreshSpecs: (h: Host) => void
  onPower: (h: Host, action: PowerAction) => void
  onUnlink: (h: Host) => void
  onUpdate: (h: Host) => void
  onRemove: (h: Host, m: NodeSummary) => void
  onAdd: (h: Host, module: string) => void
  sync: SyncStatus | null
  onRestore: (node: string, ds: DatasetSync[]) => void
}) {
  const core = h.members.find((m) => m.self) ?? h.members.find((m) => !m.daemon && m.capabilities.length === 0) ?? h.members[0]
  const node = instanceName(h)
  const role = hostRole(h)
  const st = instanceTone(h)
  const name = h.hostname || node || core?.name || h.key
  // The address the machine is reached at: the one the browser used for the
  // master, the one the master dials for a node.
  const addr = h.self ? window.location.hostname : splitAddress(core?.address).host
  const up = core && core.state === "online" ? core.hostUptimeSec ?? 0 : 0
  const services = h.members.filter((m) => serviceKind(m) !== "core")
  const specs = core?.specs ?? h.members.find((m) => m.specs)?.specs
  const joined = h.members.some((m) => m.uninstall)
  const outdated = h.members.some((m) => m.updateAvailable)
  const tooOld = joined && !core?.build
  const running = run?.phase === "installing" || run?.phase === "restarting"
  const addable = readOnly ? [] : core?.addable ?? []
  const offline = st.label === "Offline"
  const isMaster = h.members.some((m) => m.role === "master")
  const tile = instanceTile(isMaster)
  // Every action on the machine, in its kebab menu. Update shows only when
  // there is something to install (or a run to follow); a too-old core shows
  // it off, with how to recover.
  const actions: MenuAction[] = []
  if (h.self || joined) {
    actions.push({ label: "Rename", aria: `Rename ${name}`, icon: EditIcon, run: () => onRename(h),
      disabled: tooOld || offline,
      title: tooOld ? "This instance runs a Cortex too old to rename itself: update it first." : offline ? "Offline." : undefined })
  }
  if (h.self || joined) {
    actions.push({ label: "Refresh specs", aria: `Refresh specs of ${name}`, icon: RefreshIcon, run: () => onRefreshSpecs(h),
      disabled: tooOld || offline,
      title: "Specs are read once and kept; read them again after a kernel or hardware change." })
  }
  if (h.self) {
    actions.push({ label: "Manage", aria: "Manage in Services > Cortex", icon: SettingsIcon, to: "/control-panel/services?filter=cortex" })
  }
  // The machine itself, restarted or shut down: the one serving this page
  // always (a node's own UI included), another only through the master.
  const power: MenuAction[] = []
  if (h.self || (joined && !readOnly)) {
    const off = !h.self && (tooOld || offline)
    const why = tooOld ? "This instance runs a Cortex too old for this: update it first." : "Offline."
    power.push({ label: "Restart", aria: `Restart ${name}`, icon: RestartIcon, run: () => onPower(h, "reboot"),
      disabled: off, title: off ? why : undefined })
    power.push({ label: "Shut down", aria: `Shut down ${name}`, icon: PowerIcon, run: () => onPower(h, "poweroff"),
      tone: "danger", disabled: off, title: off ? why : undefined })
  }
  if (!h.self && node && joined && (outdated || running || tooOld)) {
    actions.push({ label: running ? "Updating" : "Update", aria: `Update ${node}`, icon: running ? LoadingIcon : UpdateIcon, spin: running,
      run: () => onUpdate(h), tone: "warn", disabled: tooOld || running || offline,
      title: tooOld ? "This instance runs a Cortex too old to update itself: unlink it and join it again once." : offline ? "Offline: it updates once it answers again." : undefined })
  }
  if (readOnly) actions.length = 0
  actions.push(...power)
  if (!h.self && node && !readOnly) {
    actions.push({ label: "Unlink", aria: `Unlink ${node}`, icon: DeleteIcon, run: () => onUnlink(h), tone: "danger" })
  }
  return (
    <Panel className="flex flex-col gap-4" data-testid={`host-${h.key}`}>
      <header className="flex items-start gap-3">
        <span className="relative shrink-0" title={role}>
          <GlyphTile icon={tile.icon} hue={tile.hue} size="lg" />
          {isMaster && (
            <span className="absolute -right-1.5 -top-1.5 grid size-5 place-items-center rounded-full bg-amber-400 text-amber-950 ring-2 ring-background"
              aria-label="Master" role="img">
              <Icon icon={MasterIcon} size={11} />
            </span>
          )}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <h3 className="truncate text-base font-medium text-foreground">{name}</h3>
            {/* The instance serving this page is up by definition: only the
                others show a heartbeat. */}
            {!h.self && <Heartbeat tone={st.tone} label={st.label} />}
          </div>
          <div className="mt-0.5 flex items-center gap-3 text-xs text-muted-foreground">
            {addr && <span className="whitespace-nowrap font-mono" data-testid="instance-address">{addr}</span>}
            {up > 0 && (
              <span className="flex items-center gap-1 whitespace-nowrap num" title={`Machine up for ${formatUptime(up)}`} data-testid="instance-uptime">
                <Icon icon={ClockIcon} size={12} />
                {formatUptime(up)}
              </span>
            )}
          </div>
        </div>
        <ActionsMenu name={name} actions={actions} flag={outdated && !running ? "Update available" : undefined} />
      </header>
      {run && <UpdateProgress run={run} onDismiss={() => onDismissRun(run.node)} />}
      <SpecsGrid specs={specs} />
      {/* A node knows its own services, not the master's. */}
      {!(readOnly && !h.self) && <section aria-label={`Services on ${name}`} className="flex flex-col gap-2">
        <h4 className="flex items-center gap-2 text-2xs font-medium text-muted-foreground">
          Services
          <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium num text-foreground" aria-label={`${services.length} services`}>{services.length}</span>
          {addable.length > 0 && (
            <span className="ml-auto flex gap-1">
              {addable.map((mod) => (
                <Button key={mod} size="sm" variant="outline" className="h-6 rounded-lg px-2 text-2xs" aria-label={`Add ${mod} to ${name}`} onClick={() => onAdd(h, mod)}>
                  <Icon icon={PlusIcon} size={12} />
                  {SERVICE[mod]?.label ?? mod}
                </Button>
              ))}
            </span>
          )}
        </h4>
        {services.length === 0 ? (
          <p className="text-xs text-muted-foreground">No modules: this instance runs the core only.</p>
        ) : (
          <ul className="flex flex-col gap-2">
            {services.map((m) => (
              <ServiceTile key={m.name} m={m} sync={sync?.nodes.find((n) => n.node === m.name)} onRestore={onRestore} onRemove={(x) => onRemove(h, x)} />
            ))}
          </ul>
        )}
      </section>}
    </Panel>
  )
}

// CommandBlock is a shell command to paste on another machine, with a copy
// button (the UI is plain http on the LAN, so copyText has a fallback).
function CommandBlock({ command, label }: { command: string; label: string }) {
  const [copied, setCopied] = useState<"" | "ok" | "fail">("")
  return (
    <div className="flex items-start gap-2 well p-3">
      <code className="min-w-0 flex-1 whitespace-pre-wrap break-all font-mono text-xs">{command}</code>
      <Button type="button" size="sm" variant="ghost" aria-label={`Copy: ${label}`}
        onClick={async () => setCopied((await copyText(command)) ? "ok" : "fail")}>
        <Icon icon={copied === "ok" ? CheckIcon : CopyIcon} size={14} />
        {copied === "fail" ? "Select and copy" : copied === "ok" ? "Copied" : "Copy"}
      </Button>
    </div>
  )
}

const EMPTY_SIM: AgentLinkRequest = { name: "", host: "local", port: 9450, capabilities: ["network"], simulated: true }
const EMPTY_JOIN: JoinRequest = { name: "", port: 9443 }

// JoinSteps shows a join command and waits for the machine to come up.
// onJoined is read through a ref: the page re-renders every few seconds with
// a new callback, and restarting the poll on each would reset its 3 s timer
// before it ever fired.
export function JoinSteps({ ticket, onJoined }: { ticket: JoinTicket; onJoined: (d: AgentsData) => void }) {
  // modules: what the node detected and now exports (null until it joined).
  const [modules, setModules] = useState<string[] | null>(null)
  const joined = useRef(onJoined)
  joined.current = onJoined
  useEffect(() => {
    let stop = false
    const poll = async () => {
      try {
        const d = await getAgents()
        const names = new Set(d.agents.map((a) => a.name))
        if (!stop && ticket.agents.every((n) => names.has(n))) {
          setModules(joinedModules(ticket.node, d.agents))
          joined.current(d)
          return
        }
      } catch {
        // keep waiting; the dialog says what it waits for
      }
      if (!stop) timer = setTimeout(() => void poll(), 3000)
    }
    let timer = setTimeout(() => void poll(), 3000)
    return () => {
      stop = true
      clearTimeout(timer)
    }
  }, [ticket])
  const until = new Date(ticket.expiresAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
  return (
    <section aria-label="Join command" className="flex flex-col gap-2">
      <p className="text-sm">On the new machine, as a user that can use sudo, run:</p>
      <CommandBlock command={ticket.command} label="join command" />
      {ticket.insecure && (
        <p className="flex items-start gap-1.5 text-xs text-warning" role="alert">
          <Icon icon={AlertIcon} size={13} className="mt-0.5 shrink-0" />
          This master serves plain HTTP: the join command and programs can be tampered with on the network. Turn HTTPS on in Security first.
        </p>
      )}
      <ul className="list-disc pl-4 text-xs text-muted-foreground">
        <li>It works once, until {until}. It needs curl and systemd there.</li>
        <li>It downloads Cortex for that machine's CPU (x86-64 or ARM64) into /srv/cortex-agent and runs it as a node ([node] master = false) as cortex-agent-{ticket.node}, with its own web UI on port 8080.</li>
        <li>No modules to pick: the node detects them. Network when it has two or more Ethernet ports, Storage when it has a data disk beside its system disk; each runs as its own unit.</li>
        <li>The machine makes its own keys; only their certificates come from this master. The master never logs in there.</li>
      </ul>
      <p className="text-sm" role="status">
        {modules === null
          ? `Waiting for ${ticket.node} to join...`
          : `${ticket.node} joined. Detected modules: ${modules.length > 0 ? modules.join(", ") : "none (core only)"}.`}
      </p>
    </section>
  )
}

// UPDATE_STEPS are the steps of an update the card shows, in order.
const UPDATE_STEPS: { phase: UpdateRun["phase"]; label: (r: UpdateRun) => string }[] = [
  { phase: "installing", label: (r) => r.programs.length > 0 ? `Programs downloaded and checked (${r.programs.join(", ")})` : "Downloading and checking the programs" },
  { phase: "restarting", label: (r) => `Restarting ${r.node}'s services` },
  { phase: "done", label: () => "Back online on the new build" },
]

// UpdateProgress follows one update inside its card: each step pending,
// running or done, the time it took, and the reason when it failed.
function UpdateProgress({ run, onDismiss }: { run: UpdateRun; onDismiss: () => void }) {
  const [now, setNow] = useState(() => Date.now())
  const live = run.phase === "installing" || run.phase === "restarting"
  useEffect(() => {
    if (!live) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [live])
  const at = UPDATE_STEPS.findIndex((x) => x.phase === run.phase)
  // A failure stops at the step that was running.
  const failedAt = run.phase === "failed" ? (run.programs.length > 0 ? 1 : 0) : -1
  return (
    <section aria-label="Update progress" role="status"
      className={cn("flex flex-col gap-2 rounded-lg p-3 text-xs ring-1",
        run.phase === "failed" ? "bg-danger/5 ring-danger/25" : run.phase === "done" ? "bg-success/5 ring-success/25" : "bg-muted/40 ring-line")}>
      <div className="flex items-center gap-2 font-medium text-foreground">
        {run.phase === "done" ? "Updated" : run.phase === "failed" ? "Update failed" : "Updating"}
        <span className="num text-muted-foreground" data-testid="update-elapsed">{elapsed(run, now)}</span>
        {!live && (
          <Button size="sm" variant="ghost" className="ml-auto h-6 rounded-lg px-2 text-2xs" onClick={onDismiss}>Dismiss</Button>
        )}
      </div>
      <ol className="flex flex-col gap-1.5">
        {UPDATE_STEPS.map((step, i) => {
          const state = failedAt >= 0
            ? (i < failedAt ? "done" : i === failedAt ? "failed" : "pending")
            : run.phase === "done" || i < at ? "done" : i === at ? "running" : "pending"
          return (
            <li key={step.phase} className={cn("flex items-center gap-2", state === "pending" && "text-muted-foreground")} data-state={state}>
              {state === "running" && <Icon icon={LoadingIcon} size={13} className="animate-spin text-brand" />}
              {state === "done" && <Icon icon={CheckIcon} size={13} className="text-success" />}
              {state === "failed" && <Icon icon={AlertIcon} size={13} className="text-danger" />}
              {state === "pending" && <span className="mx-1 size-[5px] rounded-full bg-muted-foreground/40" />}
              {step.label(run)}
            </li>
          )
        })}
      </ol>
      {run.error && <p className="text-danger" role="alert">{run.error}</p>}
    </section>
  )
}

// HOSTNAME is a valid machine name: lowercase letters, digits and dashes, up
// to 63 (the API checks it again).
const HOSTNAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

// RenameDialog renames the machine of an instance: its core runs hostnamectl,
// fixes the hosts file and avahi's <host>.local.
function RenameDialog({ target, busy, onCancel, onRename }: {
  target: { node: string; current: string } | null
  busy: boolean
  onCancel: () => void
  onRename: (hostname: string) => void
}) {
  const [name, setName] = useState(target?.current ?? "")
  const next = name.trim().toLowerCase()
  const valid = HOSTNAME.test(next)
  return (
    <Dialog open={target !== null} onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Rename {target?.current}?</DialogTitle>
          <DialogDescription>
            The machine's hostname: its shell, sudo, this page and its .local name follow. Lowercase letters, digits and dashes, up to 63.
            {target?.node === "local" && " If you reach this page by its .local name, use its IP address afterwards."}
          </DialogDescription>
        </DialogHeader>
        <form id="rename-form" onSubmit={(e) => { e.preventDefault(); if (valid) onRename(next) }} className="flex flex-col gap-1">
          <Input aria-label="Hostname" value={name} onChange={(e) => setName(e.target.value)} className="font-mono text-xs" autoFocus />
          {!valid && name !== "" && <span className="text-xs text-danger" role="alert">Not a valid hostname: no spaces, letters, digits and dashes only.</span>}
        </form>
        <DialogFooter>
          <Button variant="ghost" onClick={onCancel}>Cancel</Button>
          <Button type="submit" form="rename-form" disabled={busy || !valid || next === target?.current.toLowerCase()}>
            {busy ? "Renaming..." : "Rename"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// LinkDialog adds a node: another machine joins with a one-time command it
// runs itself; a simulated node runs here as a systemd unit.
function LinkDialog({ open, onOpenChange, onLinked }: { open: boolean; onOpenChange: (v: boolean) => void; onLinked: (d: AgentsData) => void }) {
  const [where, setWhere] = useState<"join" | "sim">("join")
  const [sim, setSim] = useState<AgentLinkRequest>(EMPTY_SIM)
  const [join, setJoin] = useState<JoinRequest>(EMPTY_JOIN)
  const [ticket, setTicket] = useState<JoinTicket | null>(null)
  const [joined, setJoined] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState("")
  useEffect(() => {
    if (open) {
      setWhere("join")
      setSim(EMPTY_SIM)
      setJoin(EMPTY_JOIN)
      setTicket(null)
      setJoined(false)
      setErr("")
    }
  }, [open])
  const invalid = where === "join" ? joinError(join) : linkError(sim)
  const name = where === "join" ? join.name : sim.name
  const setName = (v: string) => (where === "join" ? setJoin({ ...join, name: v }) : setSim({ ...sim, name: v }))
  const submit = async () => {
    setBusy(true)
    setErr("")
    try {
      if (where === "join") {
        setTicket(await createJoin(join))
      } else {
        onLinked(await linkAgent(sim))
        onOpenChange(false)
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const handleJoined = useCallback((d: AgentsData) => {
    setJoined(true)
    onLinked(d)
  }, [onLinked])
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add a node</DialogTitle>
          <DialogDescription>
            A node is another machine Cortex manages. It joins this master with a one-time command; they then talk over gRPC with mutual TLS, like the daemons on this host.
          </DialogDescription>
        </DialogHeader>
        {ticket ? (
          <JoinSteps ticket={ticket} onJoined={handleJoined} />
        ) : (
          <div className="flex flex-col gap-3">
            <FormField id="agent-where" label="Node">
              <div className="flex gap-2" role="radiogroup" id="agent-where">
                {(["join", "sim"] as const).map((w) => (
                  <Button key={w} type="button" size="sm" variant={where === w ? "default" : "outline"} role="radio" aria-checked={where === w}
                    onClick={() => setWhere(w)}>
                    {w === "join" ? "Another machine" : "Simulated, on this machine"}
                  </Button>
                ))}
              </div>
            </FormField>
            <FormField id="agent-name" label="Name" hint="Lowercase letters, digits and dashes, e.g. gateway.">
              <Input id="agent-name" value={name} onChange={(e) => setName(e.target.value)} />
            </FormField>
            {where === "join" ? (
              <>
                <FormField id="agent-port" label="Port" hint={`The master connects to port ${joinPorts(join)} on the machine; open it if a firewall runs there.`}>
                  <Input id="agent-port" type="number" value={join.port} onChange={(e) => setJoin({ ...join, port: Number(e.target.value) })} />
                </FormField>
              </>
            ) : (
              <>
                <p className="text-xs text-muted-foreground">
                  A network node on a fake host, as a systemd unit here. It never touches real interfaces or disks: use it to try the cluster.
                </p>
                <FormField id="agent-port" label="Port">
                  <Input id="agent-port" type="number" value={sim.port} onChange={(e) => setSim({ ...sim, port: Number(e.target.value) })} />
                </FormField>
              </>
            )}
            {(err || (invalid && name !== "")) && <p className="text-xs text-danger" role="alert">{err || invalid}</p>}
          </div>
        )}
        <DialogFooter>
          {ticket ? (
            <Button variant={joined ? "default" : "ghost"} onClick={() => onOpenChange(false)}>{joined ? "Done" : "Close"}</Button>
          ) : (
            <>
              <Button variant="ghost" onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button disabled={busy || invalid !== ""} onClick={() => void submit()}>
                {where === "join" ? (busy ? "Creating..." : "Create join command") : busy ? "Adding..." : "Add simulated node"}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// NodesPage is the master's view of the cluster: every host (node) with the
// Cortex daemons on it, their live pulse (polled every 5 s), and linking or
// unlinking a node on another host.
export function NodesPage() {
  const [error, setError] = useState("")
  const [linking, setLinking] = useState(false)
  const [unlinking, setUnlinking] = useState<Host | null>(null)
  const [updating, setUpdating] = useState<Host | null>(null)
  const [removing, setRemoving] = useState<{ node: string; m: NodeSummary } | null>(null)
  const [adding, setAdding] = useState<{ node: string; name: string; module: string } | null>(null)
  const [renaming, setRenaming] = useState<{ node: string; current: string } | null>(null)
  const [runs, setRuns] = useState<Record<string, UpdateRun>>({})
  const [busy, setBusy] = useState(false)
  // On a node's own web UI the page shows this instance and its master,
  // read only (GET /api/membership); on the master, the whole cluster.
  const me = useNode()
  const onNode = !!me && me.role !== "master"
  const cluster = useNodes()
  const [membership, setMembership] = useState<NodeSummary[]>([])
  useEffect(() => {
    if (!onNode) return
    const load = () => getMembership().then((m) => setMembership([m.self, ...(m.modules ?? []), ...(m.master ? [m.master] : [])])).catch(() => {})
    load()
    const t = setInterval(load, POLL_MS)
    return () => clearInterval(t)
  }, [onNode])
  const nodes = onNode ? membership : cluster.nodes
  const reload = cluster.reload
  const hosts = groupHosts(nodes)
  const coreOf = useCallback((node: string) => nodes.find((n) => n.name === node && !n.daemon), [nodes])
  const partsOf = useCallback((node: string) => nodes.filter((n) => n.node === node), [nodes])
  // Follow every update in flight: move it on from each fresh read of the
  // nodes, and read them faster while one restarts.
  const restarting = Object.values(runs).some((r) => r.phase === "restarting")
  useEffect(() => {
    setRuns((rs) => {
      let changed = false
      const next: Record<string, UpdateRun> = {}
      for (const [k, r] of Object.entries(rs)) {
        next[k] = advanceRun(r, coreOf(r.node), Date.now(), partsOf(r.node))
        changed = changed || next[k] !== r
      }
      return changed ? next : rs
    })
  }, [nodes, coreOf, partsOf])
  useEffect(() => {
    if (!restarting) return
    const t = setInterval(() => {
      reload()
      setRuns((rs) => {
        const next = { ...rs }
        for (const [k, r] of Object.entries(rs)) next[k] = advanceRun(r, coreOf(r.node), Date.now(), partsOf(r.node))
        return next
      })
    }, 2000)
    return () => clearInterval(t)
  }, [restarting, reload, coreOf, partsOf])
  const [sync, setSync] = useState<SyncStatus | null>(null)
  const [restoring, setRestoring] = useState<{ node: string; ds: DatasetSync[] } | null>(null)
  const [notice, setNotice] = useState("")
  const [powering, setPowering] = useState<{ h: Host; action: PowerAction } | null>(null)
  useEffect(() => {
    if (onNode) return // the master's copy of each daemon: master only
    const load = () => getSyncStatus().then(setSync).catch(() => {})
    load()
    const t = setInterval(load, 5000)
    return () => clearInterval(t)
  }, [onNode])

  const doRestore = async () => {
    if (!restoring) return
    setBusy(true)
    try {
      let ns: NodeSync | null = null
      for (const d of restoring.ds) ns = await restoreDataset(restoring.node, d.name)
      const got = ns
      if (got) setSync((s) => (s ? { nodes: s.nodes.map((n) => (n.node === got.node ? got : n)) } : s))
      setNotice(restoring.ds.some((d) => d.module === "network")
        ? `Restored ${restoring.node}. Open Network and press Keep within 90 s, or the router goes back to what it had.`
        : `Restored ${restoring.node}.`)
      setRestoring(null)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRestoring(null)
    } finally {
      setBusy(false)
    }
  }

  const doPower = async () => {
    if (!powering) return
    const { h, action } = powering
    setBusy(true)
    setError("")
    try {
      await powerInstance(h.self ? null : instanceName(h), action)
      const label = hostLabel(h)
      setNotice(action === "reboot"
        ? `${label} is restarting. It shows online again once it is back.`
        : `${label} is shutting down. Turning it back on needs its power button.`)
      setPowering(null)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setPowering(null)
    } finally {
      setBusy(false)
    }
  }

  const uninstall = unlinking?.members.find((m) => m.uninstall)?.uninstall ?? ""
  const doUnlink = async () => {
    if (!unlinking) return
    setBusy(true)
    try {
      await unlinkNode(instanceName(unlinking))
      setUnlinking(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  // nodeKey is how the API names an instance: "local" for the master's own.
  const nodeKey = (h: Host) => (h.self ? "local" : instanceName(h))
  const hostLabel = (h: Host) => h.hostname || instanceName(h) || h.key

  const doRemove = async () => {
    if (!removing) return
    setBusy(true)
    setError("")
    try {
      await removeService(removing.node, removing.m.name)
      setNotice(`Removed ${removing.m.name}.`)
      setRemoving(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRemoving(null)
    } finally {
      setBusy(false)
    }
  }

  const doAdd = async () => {
    if (!adding) return
    setBusy(true)
    setError("")
    try {
      await addService(adding.node, adding.module)
      setNotice(`Added ${adding.module} to ${adding.name}. It shows online within a few seconds.`)
      setAdding(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setAdding(null)
    } finally {
      setBusy(false)
    }
  }

  const doRename = async (hostname: string) => {
    if (!renaming) return
    setBusy(true)
    setError("")
    try {
      await renameNode(renaming.node, hostname)
      setNotice(`Renamed ${renaming.current} to ${hostname}.`)
      setRenaming(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRenaming(null)
    } finally {
      setBusy(false)
    }
  }

  const doRefreshSpecs = async (h: Host) => {
    setError("")
    try {
      await refreshSpecs(nodeKey(h))
      setNotice(`Read the specs of ${hostLabel(h)} again.`)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  const doUpdate = async () => {
    if (!updating) return
    const node = instanceName(updating)
    setUpdating(null)
    setError("")
    const put = (r: UpdateRun) => setRuns((rs) => ({ ...rs, [node]: r }))
    const run = startRun(node, coreOf(node), Date.now())
    put(run)
    try {
      const u = await updateNode(node)
      put({ ...run, phase: "restarting", programs: u.programs.map((p) => p.unit) })
      reload()
    } catch (e) {
      put({ ...run, phase: "failed", endedAt: Date.now(), error: e instanceof Error ? e.message : String(e) })
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center gap-2">
        {onNode ? (
          <p className="text-sm text-muted-foreground">
            This instance and the master it belongs to. The master adds, updates and unlinks instances: open its own web UI to change them.
          </p>
        ) : (
          <>
            <p className="text-sm text-muted-foreground">
              Each card is an instance: a machine running Cortex, what it is, and the modules it serves on top of the core every instance runs.
              An instance is added, updated and unlinked as a whole.
            </p>
            <Button size="sm" className="ml-auto shrink-0 rounded-lg" onClick={() => setLinking(true)}>
              <Icon icon={PlusIcon} size={14} />
              Add node
            </Button>
          </>
        )}
      </div>
      {error && <p className="text-sm text-danger" role="alert">{error}</p>}
      {notice && <p className="text-sm text-muted-foreground" role="status">{notice}</p>}
      <div className="grid gap-4 md:grid-cols-2">
        {hosts.map((h) => (
          <InstanceCard key={h.key} h={h} readOnly={onNode} run={runs[instanceName(h)]}
            onDismissRun={(n) => setRuns((rs) => { const next = { ...rs }; delete next[n]; return next })}
            onUnlink={setUnlinking} onUpdate={setUpdating}
            onRename={(host) => setRenaming({ node: nodeKey(host), current: hostLabel(host) })}
            onRefreshSpecs={(host) => void doRefreshSpecs(host)}
            onPower={(host, action) => setPowering({ h: host, action })}
            onRemove={(host, m) => setRemoving({ node: nodeKey(host), m })}
            onAdd={(host, module) => setAdding({ node: nodeKey(host), name: hostLabel(host), module })} sync={sync} onRestore={(node, ds) => setRestoring({ node, ds })} />
        ))}
      </div>
      <Dialog open={restoring !== null} onOpenChange={(v) => !v && setRestoring(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Restore {restoring?.node}?</DialogTitle>
            <DialogDescription>
              The master's copy replaces what {restoring?.node} holds now
              ({restoring?.ds.map((d) => `${d.name}: v${d.daemonVersion} -> v${d.copyVersion}`).join(", ")}).
              {restoring?.ds.some((d) => d.module === "network")
                ? " The router applies it at once and keeps it only when you press Keep on the Network page within 90 s; otherwise it goes back."
                : " The backup run history on the service stays as it is."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setRestoring(null)}>Cancel</Button>
            <Button disabled={busy} onClick={() => void doRestore()}>Restore</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={removing !== null} onOpenChange={(v) => !v && setRemoving(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Remove {removing?.m.name}?</DialogTitle>
            <DialogDescription>
              {removing?.node === "local"
                ? "Its unit stops and no longer starts at boot; it leaves the cluster. Add it back here at any time."
                : "The instance stops it and deletes its unit, certificates and data there; the rest of the instance keeps running. Add it back here at any time."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setRemoving(null)}>Cancel</Button>
            <Button variant="destructive" disabled={busy} onClick={() => void doRemove()}>Remove</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={adding !== null} onOpenChange={(v) => !v && setAdding(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add {adding?.module} to {adding?.name}?</DialogTitle>
            <DialogDescription>
              {adding?.node === "local"
                ? "Its unit starts and starts again at boot; it rejoins the cluster."
                : "The instance makes the daemon's key, this master signs its certificate, and the instance downloads its program, checks it and starts it."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setAdding(null)}>Cancel</Button>
            <Button disabled={busy} onClick={() => void doAdd()}>{busy ? "Adding..." : "Add"}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={updating !== null} onOpenChange={(v) => !v && setUpdating(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Update {updating && instanceName(updating)}?</DialogTitle>
            <DialogDescription>
              The instance downloads this master's build of every program it runs
              ({updating?.members.map((m) => SERVICE[serviceKind(m)].label.toLowerCase()).join(", ")}), checks each one,
              and restarts. Its certificates, settings and data stay as they are. It is offline for a few seconds.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setUpdating(null)}>Cancel</Button>
            <Button disabled={busy} onClick={() => void doUpdate()}>{busy ? "Updating..." : "Update"}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <RenameDialog key={renaming?.node ?? ""} target={renaming} busy={busy} onCancel={() => setRenaming(null)} onRename={(n) => void doRename(n)} />
      <LinkDialog open={linking} onOpenChange={setLinking} onLinked={() => reload()} />
      <PowerDialog target={powering} busy={busy} onNode={onNode} hostLabel={hostLabel}
        onCancel={() => setPowering(null)} onConfirm={() => void doPower()} />
      <Dialog open={unlinking !== null} onOpenChange={(v) => !v && setUnlinking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Unlink {unlinking && instanceName(unlinking)}?</DialogTitle>
            <DialogDescription>
              The whole instance goes, with every service on it ({unlinking?.members.map((m) => SERVICE[serviceKind(m)].label.toLowerCase()).join(", ")}).{" "}
              {uninstall
                ? "Cortex forgets them and deletes their certificates. The machine joined by itself, so they keep running there until removed."
                : "Cortex stops them on their host and forgets them; their certificates are deleted."}{" "}
              What they served is no longer managed from here until another instance serves it.
            </DialogDescription>
          </DialogHeader>
          {uninstall && (
            <div className="flex flex-col gap-1">
              <p className="text-xs">To remove the instance from that machine, run there:</p>
              <CommandBlock command={uninstall} label="uninstall command" />
            </div>
          )}
          <DialogFooter>
            <Button variant="ghost" onClick={() => setUnlinking(null)}>Cancel</Button>
            <Button variant="destructive" disabled={busy} onClick={() => void doUnlink()}>Unlink</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
