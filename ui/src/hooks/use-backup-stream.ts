import { useEffect, useRef, useState } from "react"

import { openBackupStream } from "@/lib/api"
import type { BackupLogLine, BackupRun } from "@/lib/types"

// KEEP is how many log lines the viewer holds; older ones scroll away.
export const KEEP = 2000

// mergeLines appends lines newer than the last one held (a reconnect resends
// the tail, so a line is only ever added once) and keeps the newest KEEP.
export function mergeLines(have: BackupLogLine[], add: BackupLogLine[], keep = KEEP): BackupLogLine[] {
  const last = have.length ? have[have.length - 1].seq : 0
  const fresh = add.filter((l) => l.seq > last)
  if (fresh.length === 0) return have
  const out = have.concat(fresh)
  return out.length > keep ? out.slice(out.length - keep) : out
}

// useBackupStream tails the run in progress while the page is open: the run
// as the server last reported it (null when idle), its log, whether the
// stream is connected, and onDone fires when a run ends (the page reloads
// its history then). Closing the page closes the stream.
export function useBackupStream(onDone?: (run: BackupRun | null) => void) {
  const [run, setRun] = useState<BackupRun | null>(null)
  const [lines, setLines] = useState<BackupLogLine[]>([])
  const [live, setLive] = useState(false)
  const done = useRef(onDone)
  done.current = onDone

  useEffect(() => {
    return openBackupStream({
      onRun: (r) => setRun(r),
      onLines: (tail) => setLines((have) => (tail.length && have.length && tail[0].seq > have[have.length - 1].seq + 1 ? tail : mergeLines(have, tail))),
      onLine: (l) => setLines((have) => mergeLines(have, [l])),
      onDone: (r) => {
        setRun(null)
        done.current?.(r)
      },
      onOpen: () => setLive(true),
      onError: () => setLive(false),
    })
  }, [])

  return { run, lines, live, clear: () => setLines([]) }
}
