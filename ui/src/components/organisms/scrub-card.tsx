import { useCallback, useEffect, useState } from "react"

import { CardShell } from "@/components/molecules/card-shell"
import { ScrubItem, type ScrubAction } from "@/components/molecules/scrub-item"
import type { Tone } from "@/components/atoms/status-dot"
import { scrubAction, scrubSchedules, setScrubSchedule } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { CardSlot, FilesystemsData, ScrubData, ScrubSchedule } from "@/lib/types"

function summarize(scrubs: ScrubData["scrubs"]): { tone: Tone; label: string; pulse?: boolean } {
  if (scrubs.some((s) => s.errorsFound > 0)) return { tone: "bad", label: "Errors" }
  if (scrubs.some((s) => s.running)) return { tone: "ok", label: "Scrubbing", pulse: true }
  return { tone: "ok", label: "Clean" }
}

const ACTION_TEXT: Record<ScrubAction, string> = { start: "Started", cancel: "Cancelled", resume: "Resumed" }

// ScrubCard manages btrfs scrubs per mounted pool: status, progress, manual
// start/cancel/resume and the automatic schedule.
export function ScrubCard({ slot, fsSlot }: { slot?: CardSlot; fsSlot?: CardSlot }) {
  const scrubs = (slot?.data as ScrubData | undefined)?.scrubs ?? []
  const pools = (fsSlot?.data as FilesystemsData | undefined)?.filesystems ?? []
  const [schedules, setSchedules] = useState<ScrubSchedule[]>([])
  const [busy, setBusy] = useState("")

  const load = useCallback(() => {
    scrubSchedules()
      .then((r) => setSchedules(r.schedules))
      .catch(() => setSchedules([]))
  }, [])
  useEffect(load, [load])

  async function act(mount: string, a: ScrubAction) {
    setBusy(mount)
    try {
      await scrubAction(mount, a)
      toast.success(`${ACTION_TEXT[a]} scrub of ${mount}`)
    } catch (e) {
      toast.error(`Could not ${a} the scrub of ${mount}`, e instanceof Error ? e.message : String(e))
    } finally {
      setBusy("")
    }
  }

  async function save(sc: ScrubSchedule) {
    try {
      const r = await setScrubSchedule(sc)
      setSchedules(r.schedules)
      toast.success(sc.enabled ? `Scrub of ${sc.mount} scheduled ${sc.frequency} at ${String(sc.hour).padStart(2, "0")}:00` : `Automatic scrub of ${sc.mount} turned off`)
    } catch (e) {
      toast.error("Could not save the scrub schedule", e instanceof Error ? e.message : String(e))
      throw e
    }
  }

  return (
    <CardShell title="Scrub" subtitle="Integrity checks" status={summarize(scrubs)}>
      {scrubs.length === 0 ? (
        <p className="text-sm text-muted-foreground">No mounted btrfs pool to scrub.</p>
      ) : (
        scrubs.map((s) => (
          <ScrubItem
            key={s.mount}
            scrub={s}
            usedBytes={pools.find((p) => p.mount === s.mount)?.usedBytes ?? 0}
            schedule={schedules.find((x) => x.mount === s.mount)}
            busy={busy === s.mount}
            onAction={(a) => act(s.mount, a)}
            onSchedule={save}
          />
        ))
      )}
    </CardShell>
  )
}
