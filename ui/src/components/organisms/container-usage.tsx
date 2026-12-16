import { useEffect, useState } from "react"

import { AreaGraph } from "@/components/atoms/area-graph"
import { DetailList, DetailRow, DetailSection } from "@/components/molecules/detail-sheet"
import { useSeries } from "@/hooks/use-usage"
import { getContainerActivity, getContainerSize } from "@/lib/api"
import { cpuText } from "@/lib/containers"
import { formatBps, formatBytes, relativeTime } from "@/lib/format"
import type { Container, ContainerEvent, ContainerSize } from "@/lib/types"

function Chart({ label, value, sub, data, max }: { label: string; value: string; sub?: string; data: number[]; max?: number }) {
  return (
    <div className="min-w-0 flex-1 well px-3.5 py-3">
      <div className="mb-2 flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted-foreground">{label}</span>
        <span className="num font-medium text-foreground">{value}{sub && <span className="font-normal text-muted-foreground"> {sub}</span>}</span>
      </div>
      <AreaGraph data={data} max={max} rows={2} />
    </div>
  )
}

// UsageSection is what the containers of a sheet use now and over the last
// two minutes. Nothing is shown while none of them runs.
export function UsageSection({ of }: { of: Container[] }) {
  const s = useSeries(of.map((c) => c.id))
  const one = of.length === 1 ? of[0] : undefined
  if (!s.now) return null
  return (
    <DetailSection title="Use now">
      <div className="flex flex-col gap-2 sm:flex-row" data-testid="usage">
        <Chart label="CPU" value={cpuText(s.now.cpu)} sub="of one core" data={s.cpu} max={5} />
        <Chart label="Memory" value={formatBytes(s.now.memory)} sub={one ? `of ${formatBytes(s.now.memoryLimit)}` : undefined} data={s.memory} />
      </div>
      <DetailList>
        <DetailRow k="Network" v={`${formatBps(s.now.rx)} in, ${formatBps(s.now.tx)} out`} kind="num" />
        <DetailRow k="Disk" v={`${formatBps(s.now.read)} read, ${formatBps(s.now.write)} written`} kind="num" />
        <DetailRow k="Processes" v={String(s.now.pids)} kind="num" />
      </DetailList>
    </DetailSection>
  )
}

// SizeRow is the disk one container takes. Measuring is slow, so it comes
// after the rest of the sheet.
export function SizeRow({ id }: { id: string }) {
  const [size, setSize] = useState<ContainerSize | null>(null)
  useEffect(() => {
    let live = true
    getContainerSize(id).then((v) => live && setSize(v)).catch(() => {}) // the sheet already says what is wrong with Docker
    return () => {
      live = false
    }
  }, [id])
  return <DetailRow k="Disk size" v={size && `${formatBytes(size.written)} of its own, ${formatBytes(size.total)} with the image`} kind="num" />
}

const DID: Record<string, string> = {
  start: "Started", stop: "Stopped", restart: "Restarted", kill: "Killed", remove: "Removed",
  protect: "Protected", unprotect: "Protection turned off",
  deploy: "Deployed", adopt: "Files brought to Cortex", update: "Updated", back: "Went back to the old image", pull: "Got the image",
  "remove image": "Image removed", "create volume": "Volume made", "remove volume": "Volume removed",
  "create network": "Network made", "remove network": "Network removed", "add registry": "Registry added", "remove registry": "Registry forgotten",
  "move here": "Moved here",
  terminal: "Terminal opened", "terminal closed": "Terminal closed",
}

const FILE_DID: Record<string, string> = { save: "Saved", apply: "Applied", create: "Made", delete: "Deleted", rename: "Renamed" }

// did words an action; those on a file have its path after the verb.
function did(action: string): string {
  const at = action.indexOf(" /")
  return at > 0 ? `${FILE_DID[action.slice(0, at)] ?? action.slice(0, at)}${action.slice(at)}` : (DID[action] ?? action)
}

// ActivitySection is what was done through Cortex to a container or a
// stack, from where. at changes when there may be more.
export function ActivitySection({ name, stack, at }: { name?: string; stack?: string; at: string }) {
  const [events, setEvents] = useState<ContainerEvent[]>([])
  useEffect(() => {
    let live = true
    getContainerActivity(name ? { name } : { stack: stack ?? "" }).then((v) => live && setEvents(v.events)).catch(() => {})
    return () => {
      live = false
    }
  }, [name, stack, at])
  if (events.length === 0) return null
  return (
    <DetailSection title="Activity">
      <ul className="divide-y divide-line well p-0" data-testid="activity">
        {events.map((e, i) => (
          <li key={`${e.at}${i}`} className="flex items-baseline gap-3 px-3 py-1.5 text-xs">
            <div className="min-w-0 flex-1">
              <span className={e.error ? "text-danger" : "text-foreground"}>{e.error ? (e.action === "crash loop" ? "Keeps crashing" : e.action === "terminal" ? "Terminal did not open" : `Failed to ${e.action}`) : did(e.action)}</span>
              {!name && e.name && <span className="text-muted-foreground"> {e.name}</span>}
              {e.error && <p className="break-words text-muted-foreground">{e.error}</p>}
            </div>
            <span className="shrink-0 font-mono text-muted-foreground">{e.from}</span>
            <span className="shrink-0 text-muted-foreground" title={e.at}>{relativeTime(e.at)}</span>
          </li>
        ))}
      </ul>
    </DetailSection>
  )
}
