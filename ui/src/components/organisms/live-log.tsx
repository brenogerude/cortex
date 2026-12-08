import { useEffect, useRef, useState } from "react"

import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { lineTone } from "@/lib/backup"
import { cn } from "@/lib/utils"
import type { BackupLogLine } from "@/lib/types"

// LiveLog is the tail -f view of a copy: rsync's output as it streams in,
// pinned to the bottom while Follow is on (scrolling up turns it off, so a
// line can be read while the copy keeps going). Filter narrows the lines
// shown, not the ones kept.
export function LiveLog({ lines, live, onClear }: { lines: BackupLogLine[]; live: boolean; onClear?: () => void }) {
  const box = useRef<HTMLDivElement>(null)
  const [follow, setFollow] = useState(true)
  const [filter, setFilter] = useState("")
  const shown = filter ? lines.filter((l) => l.text.toLowerCase().includes(filter.toLowerCase())) : lines

  useEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [shown, follow])

  return (
    <div className="flex min-w-0 flex-col gap-2" data-testid="live-log">
      <div className="flex flex-wrap items-center gap-2">
        <span className={cn("size-2 rounded-full", live ? "bg-success" : "bg-muted-foreground")} aria-hidden />
        <span className="text-xs text-muted-foreground" data-testid="live-state">{live ? "live" : "reconnecting..."}</span>
        <span className="text-xs text-muted-foreground num">{lines.length} lines</span>
        <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Filter" aria-label="Filter log"
          className="ml-auto h-7 w-36 rounded-lg text-xs" />
        <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
          Follow
          <ToggleSwitch checked={follow} onChange={setFollow} aria-label="Follow the log" />
        </label>
        {onClear && (
          <Button size="sm" variant="outline" className="h-7 rounded-lg text-xs" onClick={onClear}>Clear</Button>
        )}
      </div>
      <div ref={box} role="log" aria-live="off" aria-label="Backup log"
        onScroll={(e) => {
          const el = e.currentTarget
          const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24
          if (!atBottom && follow) setFollow(false)
          if (atBottom && !follow) setFollow(true)
        }}
        className="h-72 overflow-auto rounded-lg bg-foreground p-3 font-mono text-2xs leading-relaxed">
        {shown.length === 0 && <p className="text-zinc-500">{filter ? "No line matches the filter." : "Waiting for output..."}</p>}
        {shown.map((l) => (
          <div key={l.seq} className={cn("break-all whitespace-pre-wrap", lineTone(l.text))}>{l.text}</div>
        ))}
      </div>
    </div>
  )
}
