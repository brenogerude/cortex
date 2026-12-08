import { useMemo, useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { Button } from "@/components/ui/button"
import { markKernelSeen } from "@/lib/api"
import { hintFor, isSeen, KIND_LABEL } from "@/lib/kernel-events"
import { toast } from "@/lib/toast"
import { relativeTime } from "@/lib/format"
import type { KernelEvent, KernelLog } from "@/lib/types"

const SHOWN = 8

// isSeenBoot: the unclean end of the previous boot was marked as seen.
function isSeenBoot(endedAt: string, seenAt: string): boolean {
  return !!seenAt && !!endedAt && Date.parse(seenAt) > Date.parse(endedAt)
}

function EventRow({ e, seen = false }: { e: KernelEvent; seen?: boolean }) {
  const hint = hintFor(e.message)
  return (
    <li className={`flex flex-col gap-1 well p-3 text-xs ${seen ? "opacity-60" : ""}`} data-testid="kernel-event">
      <div className="flex flex-wrap items-center gap-2">
        <span className={`size-2 shrink-0 rounded-full ${e.severity === "bad" ? "bg-danger" : "bg-warning"}`} aria-hidden />
        <span className={e.severity === "bad" ? "font-medium text-danger" : "font-medium text-warning"}>{KIND_LABEL[e.kind] ?? e.kind}</span>
        {(e.disk || e.device) && (
          <span className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-2xs text-foreground">
            {e.disk ? `${e.disk} (${e.device})` : e.device}
          </span>
        )}
        {e.count > 1 && <span className="num text-muted-foreground">x{e.count}</span>}
        {seen && <span className="text-muted-foreground">{e.expected ? "expected" : "seen"}</span>}
        <span className="ml-auto text-muted-foreground">
          {e.count > 1 && e.at !== e.lastAt ? `${relativeTime(e.at)} to ${relativeTime(e.lastAt)}` : relativeTime(e.lastAt)}
        </span>
      </div>
      <p className="break-all font-mono text-2xs text-foreground">{e.message}</p>
      {e.expected && <p className="text-muted-foreground" data-testid="kernel-expected">{e.expected}.</p>}
      {hint && <p className="text-muted-foreground" data-testid="kernel-hint">{hint}</p>}
    </li>
  )
}

// KernelEventsPanel lists the storage messages Cortex picked out of the
// kernel log (failed disk commands, USB link resets, filesystem errors,
// crashes), newest first, with how the previous boot ended. These are the
// kernel's own words: what used to need SSH and dmesg.
export function KernelEventsPanel({ kernel }: { kernel?: KernelLog }) {
  const [disk, setDisk] = useState("")
  const [all, setAll] = useState(false)
  const [busy, setBusy] = useState(false)
  const events = useMemo(() => kernel?.events ?? [], [kernel])
  const disks = useMemo(() => {
    const m = new Map<string, string>()
    for (const e of events) if (e.diskId) m.set(e.diskId, e.disk || e.device)
    return [...m]
  }, [events])
  if (!kernel) return null
  const lb = kernel.lastBoot
  const shown = events.filter((e) => !disk || e.diskId === disk)
  const visible = all ? shown : shown.slice(0, SHOWN)
  const unseen = events.some((e) => !isSeen(e, kernel.seenAt)) || (lb.checked && !lb.clean && !isSeenBoot(lb.endedAt, kernel.seenAt))

  async function markSeen() {
    setBusy(true)
    try {
      await markKernelSeen()
      toast.success("Kernel events marked as seen", "They stay listed; only new ones flag a disk.")
    } catch (e) {
      toast.error("Could not mark the events as seen", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-2" data-testid="kernel-events">
      <div className="flex flex-wrap items-center gap-2">
        <p className="micro flex-1">Kernel events</p>
        {unseen && (
          <Button variant="outline" size="sm" className="rounded-lg" disabled={busy} onClick={() => void markSeen()}>
            Mark all as seen
          </Button>
        )}
        {disks.length > 1 && (
          <NativeSelect value={disk} aria-label="Filter kernel events by disk" className="w-44" onChange={(e) => setDisk(e.target.value)}>
            <option value="">All disks</option>
            {disks.map(([id, name]) => (
              <option key={id} value={id}>{name}</option>
            ))}
          </NativeSelect>
        )}
      </div>

      {lb.checked && !lb.clean && !isSeenBoot(lb.endedAt, kernel.seenAt) && (
        <div className="flex flex-col gap-1.5 rounded-lg border border-warning/25 bg-warning/5 px-3 py-2.5 text-xs text-warning" data-testid="last-boot">
          <p className="font-medium">
            The previous boot did not shut down cleanly{lb.endedAt ? ` (ended ${relativeTime(lb.endedAt)})` : ""}.
          </p>
          <p>{lb.detail}</p>
          {lb.crash.length > 0 && (
            <ul className="flex flex-col gap-1.5">
              {lb.crash.map((e, i) => <EventRow key={i} e={e} />)}
            </ul>
          )}
        </div>
      )}

      {!kernel.available ? (
        <p className="text-sm text-muted-foreground">The kernel log cannot be read on this machine (no journalctl).</p>
      ) : shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">No storage errors in the kernel log for the last 7 days.</p>
      ) : (
        <ul className="flex flex-col gap-1.5">
          {visible.map((e, i) => <EventRow key={`${e.at}-${i}`} e={e} seen={isSeen(e, kernel.seenAt)} />)}
        </ul>
      )}
      {shown.length > SHOWN && (
        <button type="button" className="self-start rounded-md text-xs font-medium text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50" onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show all ${shown.length}`}
        </button>
      )}
    </div>
  )
}
