import { useState } from "react"

import { MeterBar } from "@/components/atoms/meter-bar"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { StateMark } from "@/components/molecules/container-row"
import { DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { SectionHead } from "@/components/molecules/section-head"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { actMove, forgetMove, type MoveVerb } from "@/lib/api"
import { formatBytes, relativeTime } from "@/lib/format"
import { AlertIcon, CheckIcon, ChevronRightIcon, Icon, LoadingIcon, ServerMoveIcon } from "@/lib/icons"
import { isActive, mountName, movedWhat, moveState, seconds, stages } from "@/lib/moves"
import { toast } from "@/lib/toast"
import type { Move, MoveCopy } from "@/lib/types"
import { cn } from "@/lib/utils"

const said = (e: unknown) => (e instanceof Error ? e.message : String(e))

// moveLine is what a move does now, in one line.
function moveLine(m: Move): string {
  if (m.waits || m.blocked) return (m.waits || m.blocked)!
  const c = m.copies.find((x) => x.pct > 0 && x.pct < 100)
  const where = `${m.fromHost} to ${m.toHost}`
  if (c && isActive(m)) return `${where}, copying ${mountName(c)}: ${c.pct}%`
  if (m.error) return m.error
  return m.ended ? `${where}, ${relativeTime(m.ended)}` : where
}

// logLine shows the time of a line as the clock here does.
const logLine = (l: string) => l.replace(/^\S+Z(?= )/, (at) => new Date(at).toLocaleTimeString([], { hour12: false }))

function CopyRow({ c }: { c: MoveCopy }) {
  return (
    <li className="flex flex-col gap-1.5 px-3.5 py-2.5 text-xs" data-testid="move-copy">
      <div className="flex items-center gap-3">
        <span className="min-w-0 flex-1 truncate font-mono text-foreground" title={mountName(c)}>{mountName(c)}</span>
        <span className="shrink-0 num text-muted-foreground">{c.rate ? `${formatBytes(c.bytes)}, ${c.rate}, ${c.left} left` : c.once ? "Copied" : "Waits"}</span>
      </div>
      {c.rate && <MeterBar pct={c.pct} />}
      {c.path && c.path !== c.source && <p className="truncate font-mono text-muted-foreground" title={c.path}>to {c.path}</p>}
    </li>
  )
}

const ASK: Record<string, { title: (m: Move) => string; body: (m: Move) => string; go: string }> = {
  cancel: {
    title: (m) => `Cancel the move of ${movedWhat(m)}?`,
    body: (m) => `It keeps running on ${m.fromHost}. Its containers on ${m.toHost} are removed. What was copied there stays.`,
    go: "Cancel the move",
  },
}

// SAID is what begins with each click: the list of steps shows how it goes.
const SAID: Record<MoveVerb, (m: Move) => string> = {
  switch: (m) => (m.state === "ready" ? `Switching ${m.source} to ${m.toHost}` : `${m.source} switches as soon as it is ready`),
  cancel: (m) => `Canceling the move of ${m.source}`,
  retry: () => "Trying again",
}

// MoveSheet follows one move and holds what the user can decide about it.
export function MoveSheet({ m, onChange, onClose }: { m: Move; onChange: () => Promise<void>; onClose: () => void }) {
  const [asked, setAsked] = useState<MoveVerb | null>(null)
  const [busy, setBusy] = useState(false)
  const st = moveState(m)
  async function run(verb: MoveVerb) {
    setBusy(true)
    try {
      await actMove(m.id, verb)
      toast.success(SAID[verb](m))
      await onChange()
      setAsked(null)
    } catch (e) {
      toast.error("That did not work", said(e))
    } finally {
      setBusy(false)
    }
  }
  async function dismiss() {
    try {
      await forgetMove(m.id)
      toast.success(`The move of ${m.source} is no longer listed`)
      await onChange()
      onClose()
    } catch (e) {
      toast.error("Could not clear the record", said(e))
    }
  }
  const before = m.state === "copying" || m.state === "ready"
  const stuck = Boolean(m.error) && (m.state === "finishing" || m.state === "returning")
  const text = asked && ASK[asked]
  return (
    <DetailSheet
      wide
      title={`${movedWhat(m)} to ${m.toHost}`}
      subtitle={`From ${m.fromHost}, started ${relativeTime(m.at)}`}
      mark={<StateMark icon={ServerMoveIcon} tone={st.tone} />}
      badge={<StatusBadge tone={st.tone} pulse={isActive(m)}>{st.label}</StatusBadge>}
      onClose={onClose}
      testId="move-sheet"
    >
      {m.error && <p className="rounded-lg bg-danger/10 px-3.5 py-2.5 text-sm break-words text-danger" role="alert">{m.error}</p>}
      {m.waits && <p className="rounded-lg bg-warning/10 px-3.5 py-2.5 text-sm break-words text-warning" role="status">{m.waits}. Trying again.</p>}
      {m.blocked && <p className="rounded-lg bg-warning/10 px-3.5 py-2.5 text-sm break-words text-warning" role="status">Not switched: {m.blocked} It still runs on {m.fromHost}. Free the port, then switch again.</p>}
      {m.state === "ready" && !m.blocked && (
        <p className="text-sm text-foreground">
          {m.copies.length > 0 ? `All its files are on ${m.toHost}. Going over them again for what changed took ${seconds(m.pass)}. That is done once more at the switch, so it is away for about that long, plus its own start.` : `${m.toHost} is ready. It is away only while it stops here and starts there.`}
        </p>
      )}
      {m.state === "finished" && (
        <p className="text-sm text-foreground">
          {m.what.service?.length ? `${m.what.service.join(", ")} moved to ${m.toHost} and left ${m.fromHost}; the rest of ${m.source} stays there.` : `It runs on ${m.toHost} and is gone from ${m.fromHost}.`} It was away for {seconds(m.down ?? 0)}.{m.copies.length > 0 && !m.clean ? ` The files that were copied are still on ${m.fromHost} too.` : ""}
        </p>
      )}
      <div className="flex flex-wrap gap-2 empty:hidden">
        {before && <Button className="rounded-lg" disabled={busy || (m.state === "copying" && m.auto)} onClick={() => void run("switch")}>{m.state === "ready" ? "Switch now" : m.auto ? "Switches by itself" : "Switch as soon as ready"}</Button>}
        {before && <Button variant="outline" className="rounded-lg" disabled={busy} onClick={() => setAsked("cancel")}>Cancel the move</Button>}
        {stuck && <Button className="rounded-lg" disabled={busy} onClick={() => void run("retry")}>Try again</Button>}
        {!isActive(m) && <Button variant="outline" className="rounded-lg" title="Only this record of the move goes. The stack stays as it is." onClick={() => void dismiss()}>Clear this record</Button>}
      </div>
      {!["failed", "canceled", "returning"].includes(m.state) && (
        <DetailSection title="Steps">
          <ol className="divide-y divide-line well p-0" aria-label="Steps">
            {stages(m).map((s) => (
              <li key={s.label} className={cn("flex items-center gap-2.5 px-3.5 py-2 text-sm", s.state === "next" && "text-muted-foreground")} aria-current={s.state === "now" ? "step" : undefined}>
                <span className="flex size-4 shrink-0 items-center justify-center">
                  {s.state === "done" ? <Icon icon={CheckIcon} size={14} className="text-success" /> : s.state === "now" && (m.state === "ready" ? <Icon icon={AlertIcon} size={14} className="text-warning" /> : <Icon icon={LoadingIcon} size={14} className="animate-spin" />)}
                </span>
                {s.label}
              </li>
            ))}
          </ol>
        </DetailSection>
      )}
      {m.copies.length > 0 && (
        <DetailSection title="Files">
          <ul className="divide-y divide-line well p-0">{m.copies.map((c) => <CopyRow key={c.source} c={c} />)}</ul>
        </DetailSection>
      )}
      <DetailSection title="Details">
        <DetailList>
          <DetailRow k={`Name on ${m.toHost}`} v={m.name} />
          <DetailRow k="Not waited for" v={m.sick?.length ? `${m.sick.join(", ")}: not healthy before the move either` : ""} kind="text" />
          <DetailRow k="Away for" v={m.down ? seconds(m.down) : ""} kind="text" />
        </DetailList>
      </DetailSection>
      <DetailSection title="Log">
        <pre className="max-h-64 min-h-16 overflow-auto well p-3 font-mono text-xs leading-5 whitespace-pre-wrap">{m.lines.map(logLine).join("\n")}</pre>
      </DetailSection>
      {asked && text && (
        <Dialog open onOpenChange={(v) => !v && !busy && setAsked(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="move-confirm">
            <DialogHeader>
              <DialogTitle>{text.title(m)}</DialogTitle>
              <DialogDescription>{text.body(m)}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" className="rounded-lg" disabled={busy} onClick={() => setAsked(null)}>Not now</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy} onClick={() => void run(asked)}>{text.go}</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </DetailSheet>
  )
}

// MovesPanel lists the moves from or to this machine.
export function MovesPanel({ moves, onOpen }: { moves: Move[]; onOpen: (id: string) => void }) {
  if (moves.length === 0) return null
  return (
    <Panel className="flex flex-col gap-3" data-testid="moves">
      <SectionHead icon={ServerMoveIcon} hue="purple" title="Moves" sub="Between this machine and others" />
      <ul className="divide-y divide-line well p-0">
        {moves.map((m) => {
          const st = moveState(m)
          return (
            <li key={m.id} className="flex items-center gap-3 px-3 py-2.5" data-testid="move-row">
              <StateMark icon={ServerMoveIcon} tone={st.tone} size="md" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium text-foreground">{movedWhat(m)}</p>
                <p className={cn("truncate text-xs", m.error ? "text-danger" : "text-muted-foreground")} title={moveLine(m)}>{moveLine(m)}</p>
              </div>
              <StatusBadge tone={st.tone} pulse={isActive(m)} className="shrink-0" compact>{st.label}</StatusBadge>
              <Button variant="ghost" size="icon-sm" onClick={() => onOpen(m.id)} aria-label={`Show the move of ${m.source}`}><Icon icon={ChevronRightIcon} size={14} /></Button>
            </li>
          )
        })}
      </ul>
    </Panel>
  )
}
