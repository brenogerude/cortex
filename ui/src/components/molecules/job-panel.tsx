import { useEffect, useRef } from "react"

import { GlyphTile } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { CancelCircleIcon, Icon, type IconGlyph } from "@/lib/icons"

// JobPanel shows the running or last job of a page with its output, kept
// scrolled to the newest line while it runs. A finished job can be dismissed;
// lost says the page could not reach the server on its last reads.
export function JobPanel({ job, icon, title, names, tool, lost, dismissing, onDismiss }: {
  job: { state: string; log: string[]; started: string; finished: string; error: string }
  icon: IconGlyph
  title: string
  names: string
  tool: string // what does the work, as the person knows it
  lost: boolean
  dismissing: boolean
  onDismiss: () => void
}) {
  const ref = useRef<HTMLPreElement>(null)
  useEffect(() => {
    if (ref.current) ref.current.scrollTop = ref.current.scrollHeight
  }, [job.log.length])
  const running = job.state === "running"
  const tone = running ? "live" : job.state === "ok" ? "ok" : "bad"
  return (
    <Panel className="flex flex-col gap-3" data-testid="job-panel">
      <div className="flex flex-wrap items-center gap-2.5">
        <GlyphTile icon={icon} hue={running ? "blue" : job.state === "ok" ? "green" : "orange"} />
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-sm leading-5 font-medium text-foreground">
            {title} <span className="font-mono">{names}</span>
          </h2>
          <p className="micro num truncate">
            {job.finished ? `Finished ${new Date(job.finished).toLocaleTimeString()}` : `Started ${new Date(job.started).toLocaleTimeString()}`}
          </p>
        </div>
        <StatusBadge tone={tone} pulse={running}>{running ? "Running" : job.state === "ok" ? "Done" : "Failed"}</StatusBadge>
        {!running && (
          <Button size="sm" variant="outline" className="rounded-lg" disabled={dismissing} onClick={onDismiss}>
            <Icon icon={CancelCircleIcon} size={14} />
            Dismiss
          </Button>
        )}
      </div>
      {lost && running && (
        <p className="text-xs text-warning" role="status">Lost contact with the server; still checking. {tool} keeps running there.</p>
      )}
      {job.error && <p className="text-sm text-danger" role="alert">{tool} failed: {job.error}. The output below says why.</p>}
      <pre ref={ref} data-testid="job-log"
        className="max-h-72 overflow-auto whitespace-pre-wrap break-all well p-3 font-mono text-2xs leading-relaxed text-muted-foreground">
        {job.log.length ? job.log.join("\n") : `Waiting for ${tool}...`}
      </pre>
    </Panel>
  )
}
