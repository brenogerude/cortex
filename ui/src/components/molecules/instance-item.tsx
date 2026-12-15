import { Fragment, useEffect, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet, type DangerAction } from "@/components/molecules/detail-sheet"
import { Button, buttonVariants } from "@/components/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { agentTone } from "@/lib/agents"
import type { PowerAction } from "@/lib/api"
import { clip, formatBytes, formatUptime, relativeTime } from "@/lib/format"
import { AlertIcon, AppsIcon, CheckIcon, ChevronRightIcon, ChipIcon, ClockIcon, ContainerIcon, CpuIcon, DeleteIcon, EditIcon, GpuIcon, HardDriveIcon, HeartbeatIcon, Icon, LoadingIcon, MasterIcon, NetworkIcon, NpuIcon, PlayIcon, PlusIcon, PowerIcon, RefreshIcon, RestartIcon, ServerStackIcon, SettingsIcon, UpdateIcon, type IconGlyph } from "@/lib/icons"
import { hostRole, hostState, type Host } from "@/lib/node"
import type { DatasetSync, HostSpecs, NodeSummary, NodeSync, SyncStatus } from "@/lib/types"
import { elapsed, type UpdateRun } from "@/lib/update-run"
import { cn } from "@/lib/utils"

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
            <TooltipTrigger render={<dd className="cursor-help truncate text-xs text-foreground underline decoration-muted-foreground/50 decoration-dotted underline-offset-2" />}>{shown}</TooltipTrigger>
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
export const SERVICE: Record<string, { label: string; icon: IconGlyph; hue: TileHue }> = {
  core: { label: "Core", icon: ServerStackIcon, hue: "ink" },
  network: { label: "Network", icon: NetworkIcon, hue: "blue" },
  storage: { label: "Storage", icon: HardDriveIcon, hue: "green" },
  containers: { label: "Containers", icon: ContainerIcon, hue: "purple" },
}

// serviceKind is what one process of an instance is: its core when it serves
// no module, else its (first) module.
export function serviceKind(m: NodeSummary): string {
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
// config matches the master's copy. Its record and Remove open in the side
// sheet; Restore stays on the tile, next to the flag it fixes.
export function ServiceTile({ m, local, sync, onRestore, onRemove }: {
  m: NodeSummary
  local: boolean
  sync?: NodeSync
  onRestore: (node: string, ds: DatasetSync[]) => void
  onRemove: (m: NodeSummary) => void
}) {
  const [open, setOpen] = useState(false)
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
  const mark = <GlyphTile icon={kind.icon} hue={kind.hue} />
  const badge = <StatusBadge tone={st.tone} pulse={st.pulse}>{st.label}</StatusBadge>
  return (
    <li className="flex flex-col gap-2 well p-3" data-testid={`daemon-${m.name}`}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {mark}
        <div className="min-w-0 flex-1">
          <span className="text-sm font-semibold text-foreground">{kind.label}</span>
          <Facts items={facts} className="text-2xs" />
        </div>
        {/* On a phone the flags take a line of their own under the name. */}
        <div className="flex shrink-0 flex-wrap items-center justify-end gap-1.5 max-sm:order-last max-sm:basis-full max-sm:justify-start max-sm:pl-11">
          <SyncFlag name={m.name} sync={sync} onRestore={(ds) => onRestore(m.name, ds)} />
          {badge}
        </div>
        <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${m.name}`} title="Unit, reach, config copy, actions">
          <Icon icon={ChevronRightIcon} size={14} />
        </Button>
      </div>
      {m.error && m.state !== "online" && <p className="break-all rounded-lg bg-attention-soft p-2 text-2xs text-danger" role="alert">{m.error}</p>}
      {open && (
        <DetailSheet title={kind.label} subtitle={serviceUnit(m)} mark={<GlyphTile icon={kind.icon} hue={kind.hue} size="lg" />} badge={badge}
          onClose={() => setOpen(false)} testId="service-details">
          <DetailSection title="Service">
            <DetailList>
              <DetailRow k="Name" v={m.name} />
              <DetailRow k="Unit" v={serviceUnit(m)} />
              <DetailRow k="Reached at" v={m.address === "local" ? "local socket" : m.address ?? ""} />
              <DetailRow k="Round trip" v={m.state === "online" && !m.self ? `${m.latencyMs} ms` : ""} kind="num" />
              <DetailRow k="Up" v={m.state === "online" && m.uptimeSec > 0 ? formatUptime(m.uptimeSec) : ""} kind="num" />
              <DetailRow k="Last seen" v={m.state !== "online" && m.lastSeen ? relativeTime(m.lastSeen) : ""} kind="text" />
              <DetailRow k="Build" v={m.build ? m.build.slice(0, 12) : ""} />
              <DetailRow k="Error" v={m.state !== "online" ? m.error ?? "" : ""} kind="text" />
            </DetailList>
          </DetailSection>
          {sync && (sync.error || sync.datasets.length > 0) && (
            <DetailSection title="Config copy on the master">
              {sync.error ? (
                <p className="well px-3.5 py-3 text-xs text-muted-foreground">Not checked: {sync.error}</p>
              ) : (
                <DetailList>
                  {sync.datasets.map((d) => (
                    <DetailRow key={d.name} k={d.name} kind="text"
                      v={d.state === "in-sync" ? `in sync, v${d.copyVersion}` : `${d.state}: here v${d.daemonVersion}, copy v${d.copyVersion}`} />
                  ))}
                </DetailList>
              )}
            </DetailSection>
          )}
          {m.removable && (
            <DangerZone testId="service-danger" actions={[{ label: "Remove service", aria: `Remove ${m.name}`, onClick: () => { setOpen(false); onRemove(m) } }]}>
              {local
                ? "Its unit stops and no longer starts at boot; it leaves the cluster."
                : "The instance stops it and deletes its unit, certificates and data there."} Add it back from the instance at any time.
            </DangerZone>
          )}
        </DetailSheet>
      )}
    </li>
  )
}

// instanceTile is the mark of an instance: the same server glyph for every
// one, black for the master and green for a node, whatever modules it serves.
function instanceTile(isMaster: boolean): { icon: IconGlyph; hue: TileHue } {
  return { icon: ServerStackIcon, hue: isMaster ? "ink" : "green" }
}

// instanceName is the name an instance is unlinked by ("" for the master's).
export function instanceName(h: Host): string {
  return h.members.find((m) => m.node)?.node ?? ""
}

// instanceTone is an instance's pulse: its core decides online or offline;
// a service of it that does not answer makes it degraded.
export function instanceTone(h: Host): { tone: Tone; pulse: boolean; label: string } {
  const state = hostState(h)
  if (state !== "online") return agentTone({ state })
  if (h.members.some((m) => !m.self && m.state !== "online")) return { tone: "warn", pulse: false, label: "Degraded" }
  return { tone: "ok", pulse: true, label: "Online" }
}

// InstanceCard is one machine running Cortex: who it is, what it is (its
// specs) and the modules it serves on top of the core every instance runs.
// Every action on the machine opens with its record in the side sheet; the
// machine is restarted, shut down or unlinked as a whole. The master's own
// services are started and stopped in Services > Cortex.
export function InstanceCard({ h, readOnly, run, onDismissRun, onUnlink, onUpdate, onRename, onRefreshSpecs, onPower, onRemove, onAdd, sync, onRestore }: {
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
  const [open, setOpen] = useState(false)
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
  const then = (fn: () => void) => () => {
    setOpen(false)
    fn()
  }
  // What the sheet offers. Changing the machine (rename, specs, update) is
  // the master's; restarting it is open to the one serving this page too.
  const manage = !readOnly && (h.self || joined)
  const why = tooOld ? "This instance runs a Cortex too old for this: update it first." : offline ? "Offline." : undefined
  const showUpdate = !readOnly && !h.self && !!node && joined && (outdated || running || tooOld)
  const canPower = h.self || (joined && !readOnly)
  const powerOff = !h.self && (tooOld || offline)
  const danger: DangerAction[] = []
  if (canPower) {
    danger.push({ label: "Shut down", aria: `Shut down ${name}`, icon: PowerIcon, onClick: then(() => onPower(h, "poweroff")),
      disabled: powerOff, title: powerOff ? why : undefined })
  }
  if (!h.self && node && !readOnly) danger.push({ label: "Unlink", aria: `Unlink ${node}`, icon: DeleteIcon, onClick: then(() => onUnlink(h)) })
  const mark = (
    <span className="relative shrink-0" title={role}>
      <GlyphTile icon={tile.icon} hue={tile.hue} size="lg" />
      {isMaster && (
        <span className="absolute -right-1.5 -top-1.5 grid size-5 place-items-center rounded-full bg-amber-400 text-amber-950 ring-2 ring-background"
          aria-label="Master" role="img">
          <Icon icon={MasterIcon} size={11} />
        </span>
      )}
    </span>
  )
  // The instance serving this page is up by definition: it says so instead
  // of a state.
  const badge = h.self
    ? <Chip tone="brand">This instance</Chip>
    : <StatusBadge tone={st.tone} pulse={st.pulse}>{st.label}</StatusBadge>
  const memory = specs && specs.memBytes > 0 ? formatBytes(specs.memBytes) : ""
  return (
    <Panel className="flex flex-col gap-4" data-testid={`host-${h.key}`}>
      <header className="flex items-start gap-3">
        {mark}
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <h3 className="truncate text-[15px] leading-5 font-semibold text-foreground">{name}</h3>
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
        <div className="flex shrink-0 items-center gap-0.5">
          <span className="mr-1">{h.self ? <Chip tone="brand" className="max-sm:hidden">This instance</Chip> : <StatusBadge tone={st.tone} pulse={st.pulse} compact>{st.label}</StatusBadge>}</span>
          <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${name}`} title="Machine, specs, services, actions">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>

      <div className="flex flex-wrap gap-1.5" data-testid="instance-chips">
        <Chip icon={isMaster ? MasterIcon : ServerStackIcon}>{isMaster ? "Master" : "Node"}</Chip>
        {specs?.arch && <Chip mono>{specs.arch}</Chip>}
        {memory && <Chip icon={ChipIcon}>{memory}</Chip>}
        {outdated && !running && <Chip icon={UpdateIcon} tone="warn" testId="update-flag">Update available</Chip>}
        {tooOld && <Chip tone="warn" title="It cannot update itself: unlink it and join it again once.">Too old to update</Chip>}
      </div>

      {run && <UpdateProgress run={run} onDismiss={() => onDismissRun(run.node)} />}
      <SpecsGrid specs={specs} />
      {/* A node knows its own services, not the master's. */}
      {!(readOnly && !h.self) && <section aria-label={`Services on ${name}`} className="flex flex-col gap-2">
        <h4 className="flex items-center gap-2 text-2xs font-medium text-muted-foreground">
          Services
          <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium num text-foreground" aria-label={`${services.length} services`}>{services.length}</span>
        </h4>
        {services.length === 0 ? (
          <p className="well p-3 text-xs text-muted-foreground">No modules: this instance runs the core only.</p>
        ) : (
          <ul className="flex flex-col gap-2">
            {services.map((m) => (
              <ServiceTile key={m.name} m={m} local={!!h.self} sync={sync?.nodes.find((n) => n.node === m.name)} onRestore={onRestore} onRemove={(x) => onRemove(h, x)} />
            ))}
          </ul>
        )}
      </section>}

      {open && (
        <DetailSheet title={name} subtitle={[isMaster ? "Master" : "Node", addr].filter(Boolean).join(" - ")} mark={mark} badge={badge}
          onClose={() => setOpen(false)} testId="instance-details">
          {(manage || canPower || addable.length > 0 || h.self) && (
            <div className="flex flex-wrap gap-2" data-testid="instance-actions">
              {manage && (
                <Button variant="outline" size="sm" className="rounded-lg" aria-label={`Rename ${name}`} disabled={tooOld || offline}
                  title={tooOld ? "This instance runs a Cortex too old to rename itself: update it first." : offline ? "Offline." : undefined}
                  onClick={then(() => onRename(h))}>
                  <Icon icon={EditIcon} size={14} /> Rename
                </Button>
              )}
              {manage && (
                <Button variant="outline" size="sm" className="rounded-lg" aria-label={`Refresh specs of ${name}`} disabled={tooOld || offline}
                  title="Specs are read once and kept; read them again after a kernel or hardware change."
                  onClick={then(() => onRefreshSpecs(h))}>
                  <Icon icon={RefreshIcon} size={14} /> Refresh specs
                </Button>
              )}
              {showUpdate && (
                <Button variant="outline" size="sm" className="rounded-lg text-warning" aria-label={`Update ${node}`} disabled={tooOld || running || offline}
                  title={tooOld ? "This instance runs a Cortex too old to update itself: unlink it and join it again once." : offline ? "Offline: it updates once it answers again." : undefined}
                  onClick={then(() => onUpdate(h))}>
                  <Icon icon={running ? LoadingIcon : UpdateIcon} size={14} className={running ? "animate-spin" : undefined} /> {running ? "Updating" : "Update"}
                </Button>
              )}
              {canPower && (
                <Button variant="outline" size="sm" className="rounded-lg" aria-label={`Restart ${name}`} disabled={powerOff}
                  title={powerOff ? why : undefined} onClick={then(() => onPower(h, "reboot"))}>
                  <Icon icon={RestartIcon} size={14} /> Restart
                </Button>
              )}
              {addable.map((mod) => (
                <Button key={mod} variant="outline" size="sm" className="rounded-lg" aria-label={`Add ${mod} to ${name}`} onClick={then(() => onAdd(h, mod))}>
                  <Icon icon={PlusIcon} size={14} /> Add {SERVICE[mod]?.label.toLowerCase() ?? mod}
                </Button>
              ))}
              {h.self && !readOnly && (
                <Link to="/control-panel/services?filter=cortex" aria-label="Manage in Services > Cortex"
                  className={buttonVariants({ variant: "outline", size: "sm", className: "rounded-lg" })}>
                  <Icon icon={SettingsIcon} size={14} /> Manage
                </Link>
              )}
            </div>
          )}
          <DetailSection title="Machine">
            <DetailList>
              <DetailRow k="Hostname" v={name} />
              <DetailRow k="Role" v={isMaster ? "Master" : "Node"} kind="text" />
              <DetailRow k="Address" v={addr} />
              <DetailRow k="Up" v={up > 0 ? formatUptime(up) : ""} kind="num" />
              <DetailRow k="Core" v={core ? serviceUnit(core) : ""} />
              <DetailRow k="Build" v={core?.build ? core.build.slice(0, 12) : ""} />
              <DetailRow k="State" v={h.self ? "" : st.label} kind="text" />
            </DetailList>
          </DetailSection>
          {specs && (
            <DetailSection title="Specs">
              <DetailList>
                <DetailRow k="System" v={specs.os} kind="text" />
                <DetailRow k="Kernel" v={[specs.kernel, specs.arch].filter(Boolean).join(" . ")} />
                <DetailRow k="CPU" v={specs.cpu ? `${specs.cpu}${specs.cores > 0 ? `, ${specs.cores} threads` : ""}` : ""} kind="text" />
                <DetailRow k="Memory" v={memory} kind="num" />
                <DetailRow k="Board" v={specs.board} kind="text" />
                <DetailRow k="GPU" v={specs.gpu} kind="text" />
                <DetailRow k="NPU" v={specs.npu} kind="text" />
                <DetailRow k="VPU" v={specs.vpu} kind="text" />
              </DetailList>
            </DetailSection>
          )}
          {!(readOnly && !h.self) && services.length > 0 && (
            <DetailSection title="Services">
              <DetailList>
                {services.map((m) => <DetailRow key={m.name} k={SERVICE[serviceKind(m)].label} v={`${agentTone(m).label} - ${serviceUnit(m)}`} kind="text" />)}
              </DetailList>
            </DetailSection>
          )}
          <DangerZone testId="instance-danger" actions={danger}>
            {[
              canPower && "Shutting down powers the whole machine off; turning it back on needs its power button (or Wake-on-LAN).",
              danger.some((a) => a.label === "Unlink") && "Unlinking makes Cortex forget the instance and every service on it.",
            ].filter(Boolean).join(" ")}
          </DangerZone>
        </DetailSheet>
      )}
    </Panel>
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
          <Button size="sm" variant="outline" className="ml-auto h-6 rounded-lg px-2 text-2xs" onClick={onDismiss}>Dismiss</Button>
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
