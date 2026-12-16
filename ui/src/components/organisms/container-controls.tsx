import { useState } from "react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import type { ContainerVerb } from "@/lib/api"
import { confirmText } from "@/lib/containers"
import { Icon, PlayIcon, RestartIcon, ServerMoveIcon, StopIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"

const LABEL: Record<ContainerVerb, string> = { start: "Start", stop: "Stop", restart: "Restart", kill: "Kill", remove: "Remove" }
const DONE: Record<ContainerVerb, string> = { start: "Started", stop: "Stopped", restart: "Restarted", kill: "Killed", remove: "Removed" }

// useControl runs lifecycle verbs on one container or stack: start at once,
// the others after a question, and what is protected after its name is
// typed. dialog is the open question.
export function useControl({ name, confirmName, sharing, run }: {
  name: string
  /** Set when it is protected: what must be typed. */
  confirmName?: string
  /** Running containers that use its network. */
  sharing: string[]
  run: (verb: ContainerVerb, confirm?: string) => Promise<void>
}) {
  const [asked, setAsked] = useState<ContainerVerb | null>(null)
  const [typed, setTyped] = useState("")
  const [busy, setBusy] = useState(false)

  async function go(verb: ContainerVerb) {
    setBusy(true)
    try {
      await run(verb, typed || undefined)
      toast.success(`${DONE[verb]} ${name}`)
      setAsked(null)
    } catch (e) {
      toast.error(`Could not ${verb} ${name}`, e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const ask = (verb: ContainerVerb) => {
    setTyped("")
    if (verb === "start") void go(verb)
    else setAsked(verb)
  }
  const text = asked && confirmText(asked, name, sharing)
  const dialog = asked && text && (
    <Dialog open onOpenChange={(v) => !v && !busy && setAsked(null)}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="container-confirm">
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            void go(asked)
          }}
        >
          <DialogHeader>
            <DialogTitle>{text.title}</DialogTitle>
            <DialogDescription>{text.body}</DialogDescription>
          </DialogHeader>
          {confirmName && (
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="confirm-name">This is protected. Type <span className="font-mono">{confirmName}</span> to go on.</Label>
              <Input id="confirm-name" value={typed} autoComplete="off" autoFocus onChange={(e) => setTyped(e.target.value)} className="rounded-lg font-mono" />
            </div>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" className="rounded-lg" disabled={busy} onClick={() => setAsked(null)}>Cancel</Button>
            <Button type="submit" variant={asked === "restart" ? "default" : "destructive"} className="rounded-lg" disabled={busy || (Boolean(confirmName) && typed !== confirmName)}>
              {LABEL[asked]}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
  return { ask, busy, dialog }
}

// ControlBar is the start, stop and restart of a sheet. start and stop say
// which of them apply now; a stack that runs in part has both.
export function ControlBar({ name, start, stop, busy, ask, onMove }: { name: string; start: boolean; stop: boolean; busy: boolean; ask: (v: ContainerVerb) => void; onMove?: () => void }) {
  return (
    <div className="flex flex-wrap gap-2 empty:hidden" data-testid="control-bar">
      {start && (
        <Button size="sm" className="rounded-lg" disabled={busy} aria-label={`Start ${name}`} onClick={() => ask("start")}>
          <Icon icon={PlayIcon} size={14} /> Start
        </Button>
      )}
      {stop && (
        <>
          <Button size="sm" variant="outline" className="rounded-lg" disabled={busy} aria-label={`Restart ${name}`} onClick={() => ask("restart")}>
            <Icon icon={RestartIcon} size={14} /> Restart
          </Button>
          <Button size="sm" variant="outline" className="rounded-lg" disabled={busy} aria-label={`Stop ${name}`} onClick={() => ask("stop")}>
            <Icon icon={StopIcon} size={14} /> Stop
          </Button>
        </>
      )}
      {onMove && (
        <Button size="sm" variant="outline" className="rounded-lg" disabled={busy} aria-label={`Move ${name} to another machine`} onClick={onMove}>
          <Icon icon={ServerMoveIcon} size={14} /> Move
        </Button>
      )}
    </div>
  )
}
