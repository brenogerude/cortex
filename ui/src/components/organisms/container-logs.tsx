import { memo, useEffect, useRef, useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { openContainerLogs } from "@/lib/api"
import { filterLogs, LOG_KEPT, plainText } from "@/lib/containers"
import { ArrowDownIcon, ClockIcon, DownloadIcon, Icon } from "@/lib/icons"
import type { Container, ContainerLogLine } from "@/lib/types"
import { cn } from "@/lib/utils"

type Line = ContainerLogLine & { n: number }

// SHOWN is how many lines are drawn; the filter and the download use all
// that are held.
const SHOWN = 1000
const RETRY_MS = 3000
const TAILS = [200, 1000, LOG_KEPT]

const LogRow = memo(function LogRow({ l, name, times }: { l: Line; name?: string; times: boolean }) {
  return (
    <div className={cn("flex gap-2 px-3 hover:bg-muted/60", l.err && "text-danger")} data-testid="log-line">
      {times && <span className="shrink-0 text-muted-foreground">{new Date(l.at).toLocaleTimeString([], { hour12: false })}</span>}
      {name && <span className="w-24 shrink-0 truncate text-brand" title={name}>{name}</span>}
      <span className="min-w-0 flex-1 break-words whitespace-pre-wrap">{l.text}</span>
    </div>
  )
})

// ContainerLog follows what one container, or a whole stack merged by time,
// writes. It keeps to the newest line until you scroll up. The stream lives
// as long as this is on screen.
export function ContainerLog({ of, name }: { of: Container[]; name: string }) {
  const [tail, setTail] = useState(TAILS[0])
  const [lines, setLines] = useState<Line[]>([])
  const [dropped, setDropped] = useState(0)
  const [state, setState] = useState<"connecting" | "live" | "lost">("connecting")
  const [query, setQuery] = useState("")
  const [times, setTimes] = useState(false)
  const [follow, setFollow] = useState(true)
  const box = useRef<HTMLDivElement>(null)
  const ids = of.map((c) => c.id).join(",")

  useEffect(() => {
    let n = 0
    let timer: ReturnType<typeof setTimeout> | undefined
    let close = () => {}
    const connect = () => {
      close = openContainerLogs(ids.split(","), tail, {
        onOpen: () => {
          setLines([])
          setDropped(0)
          setState("live")
        },
        onLogs: (f) => {
          const add = f.lines.map((l) => ({ ...l, text: plainText(l.text), n: n++ }))
          setLines((was) => [...was, ...add].slice(-LOG_KEPT))
          if (f.dropped) setDropped((d) => d + (f.dropped ?? 0))
        },
        onError: (refused) => {
          setState("lost")
          if (refused) {
            close()
            timer = setTimeout(connect, RETRY_MS)
          }
        },
      })
    }
    connect()
    return () => {
      clearTimeout(timer)
      close()
    }
  }, [ids, tail])

  const found = filterLogs(lines, query)
  const shown = found.slice(-SHOWN)
  const names = new Map(of.map((c) => [c.id, c.service || c.name]))
  useEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [follow, shown.length, lines, times])

  function download() {
    const text = found.map((l) => `${l.at} ${of.length > 1 ? `${names.get(l.id)} ` : ""}${l.text}\n`).join("")
    const a = document.createElement("a")
    a.href = URL.createObjectURL(new Blob([text], { type: "text/plain" }))
    a.download = `${name}.log`
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }

  return (
    <div className="flex flex-col gap-2" data-testid="container-log">
      <div className="flex flex-wrap items-center gap-2">
        <Input aria-label="Filter log lines" placeholder="Filter lines" value={query} onChange={(e) => setQuery(e.target.value)} className="min-w-32 flex-1 rounded-lg" />
        <NativeSelect aria-label="Lines to start with" className="w-auto" value={tail} onChange={(e) => setTail(Number(e.target.value))}>
          {TAILS.map((t) => <option key={t} value={t}>Last {t}</option>)}
        </NativeSelect>
        <Button size="icon-sm" variant={times ? "secondary" : "outline"} className="rounded-lg" aria-pressed={times} aria-label="Show times" title="Show times" onClick={() => setTimes(!times)}>
          <Icon icon={ClockIcon} size={14} />
        </Button>
        <Button size="icon-sm" variant="outline" className="rounded-lg" aria-label="Download these lines" title="Download these lines" disabled={found.length === 0} onClick={download}>
          <Icon icon={DownloadIcon} size={14} />
        </Button>
      </div>
      <div className="relative">
        <div
          ref={box}
          role="log"
          aria-label={`Log of ${name}`}
          tabIndex={0}
          className="h-[calc(100vh-18rem)] min-h-64 overflow-auto well py-2 font-mono text-xs leading-5 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
          onScroll={(e) => {
            const b = e.currentTarget
            setFollow(b.scrollHeight - b.scrollTop - b.clientHeight < 24)
          }}
        >
          {shown.length === 0 ? (
            <p className="px-3 text-muted-foreground">{state === "connecting" ? "Reading..." : lines.length === 0 ? "Nothing written yet." : "No line matches."}</p>
          ) : (
            shown.map((l) => <LogRow key={l.n} l={l} name={of.length > 1 ? names.get(l.id) : undefined} times={times} />)
          )}
        </div>
        {!follow && (
          <Button size="sm" className="absolute right-4 bottom-3 rounded-lg shadow-lift" onClick={() => setFollow(true)}>
            <Icon icon={ArrowDownIcon} size={14} /> Newest
          </Button>
        )}
      </div>
      <p className="text-2xs text-muted-foreground" role="status">
        {state === "lost" ? "Connection lost, trying again. " : ""}
        {found.length} line{found.length === 1 ? "" : "s"}
        {found.length > SHOWN ? `, the last ${SHOWN} shown` : ""}
        {dropped > 0 ? `. ${dropped} came too fast and were left out` : ""}
      </p>
    </div>
  )
}
