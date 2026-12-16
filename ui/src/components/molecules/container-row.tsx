import type { ReactNode } from "react"

import { AreaGraph } from "@/components/atoms/area-graph"
import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { Button } from "@/components/ui/button"
import { useSeries } from "@/hooks/use-usage"
import { containerState, cpuText, portLabel, stackLine, stackState, type StackView } from "@/lib/containers"
import { formatBytes } from "@/lib/format"
import { ChevronRightIcon, ContainerIcon, Icon, LockIcon, StackIcon, type IconGlyph } from "@/lib/icons"
import type { Container, ContainerPort } from "@/lib/types"

const HUE = { ok: "blue", warn: "purple", bad: "orange", idle: "ink", live: "blue" } as const

// StateMark is a container's or a stack's tile, tinted by its state.
export function StateMark({ icon, tone, size = "lg" }: { icon: IconGlyph; tone: Tone; size?: "md" | "lg" }) {
  return <GlyphTile icon={icon} hue={HUE[tone]} size={size} className={tone === "idle" ? "opacity-50" : undefined} />
}

// PORTS_SHOWN is how many published ports a row names before "+n".
const PORTS_SHOWN = 2

// PortChips are the published ports of a row, hidden on a phone (the sheet
// lists them all).
function PortChips({ ports }: { ports: ContainerPort[] }) {
  const more = ports.length - PORTS_SHOWN
  return (
    <span className="hidden shrink-0 items-center gap-1 md:flex">
      {ports.slice(0, PORTS_SHOWN).map((p) => (
        <Chip key={portLabel(p)} mono title={`Server port ${p.host} goes to port ${p.container} of the container`}>{portLabel(p)}</Chip>
      ))}
      {more > 0 && <Chip title={ports.slice(PORTS_SHOWN).map(portLabel).join(", ")}>+{more}</Chip>}
    </span>
  )
}

// UseSpark is what a row uses now, with its last two minutes of CPU. Hidden
// where there is no room, and while it does not run.
function UseSpark({ ids }: { ids: string[] }) {
  const s = useSeries(ids)
  if (!s.now) return null
  return (
    <span className="hidden shrink-0 items-center gap-2 sm:flex" data-testid="row-usage" title="CPU, in percent of one core, and memory">
      <span className="w-14">{s.cpu.length > 1 && <AreaGraph data={s.cpu} max={5} rows={1} />}</span>
      <span className="w-16 text-right text-2xs leading-tight num text-muted-foreground">
        <span className="block text-foreground">{cpuText(s.now.cpu)}</span>
        {formatBytes(s.now.memory)}
      </span>
    </span>
  )
}

function Row({ mark, name, chips, line, bad, ids, ports, state, label, onOpen, testId }: {
  mark: ReactNode
  name: string
  chips?: ReactNode
  line: string
  bad?: boolean
  ids: string[]
  ports: ContainerPort[]
  state: { tone: Tone; label: string }
  label: string
  onOpen: () => void
  testId: string
}) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid={testId}>
      {mark}
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground">{name}</span>
          {chips}
        </div>
        <p className={bad ? "truncate text-xs text-danger" : "truncate text-xs text-muted-foreground"} title={line}>{line}</p>
      </div>
      <UseSpark ids={ids} />
      <PortChips ports={ports} />
      <StatusBadge tone={state.tone} pulse={state.tone === "ok"} className="shrink-0" compact>{state.label}</StatusBadge>
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={label}>
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// ContainerRow is one container in a list: its state, name, what it runs (or
// what is wrong with it) and its published ports. showStack names its stack,
// where the list mixes them.
export function ContainerRow({ c, showStack, onOpen }: { c: Container; showStack?: boolean; onOpen: () => void }) {
  const st = containerState(c)
  return (
    <Row
      testId="container-row"
      mark={<StateMark icon={ContainerIcon} tone={st.tone} size="md" />}
      name={c.name}
      chips={
        <>
          {showStack && c.stack && <Chip icon={StackIcon} title={`Stack ${c.stack}`}>{c.stack}</Chip>}
          {c.update && <Chip title="Its registry has a newer image">Update</Chip>}
          {c.protected && <span title="Protected" className="shrink-0 text-muted-foreground"><Icon icon={LockIcon} size={12} /></span>}
        </>
      }
      line={c.attention || (c.movedTo ? `Moving to ${c.movedTo}` : `${c.image}, ${c.status}`)}
      bad={Boolean(c.attention)}
      ids={[c.id]}
      ports={c.ports}
      state={st}
      label={`Show details of ${c.name}`}
      onOpen={onOpen}
    />
  )
}

// StackRow is one Compose stack: how many of its containers run and the
// ports they publish together.
export function StackRow({ s, onOpen }: { s: StackView; onOpen: () => void }) {
  const st = stackState(s)
  return (
    <Row
      testId="stack-row"
      mark={<StateMark icon={StackIcon} tone={st.tone} size="md" />}
      name={s.name}
      chips={
        <>
          {s.portainer && <Chip title="Deployed by Portainer">Portainer</Chip>}
          {s.containers.some((c) => c.update) && <Chip title="A registry has a newer image for it">Update</Chip>}
        </>
      }
      line={stackLine(s)}
      ids={s.containers.map((c) => c.id)}
      ports={s.containers.flatMap((c) => c.ports)}
      state={st}
      label={`Show details of stack ${s.name}`}
      onOpen={onOpen}
    />
  )
}
