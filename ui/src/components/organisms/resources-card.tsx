import { useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { useHealthStream } from "@/hooks/use-health-stream"
import { TEMP_BAD_C, TEMP_WARN_C, tempTone } from "@/lib/derive"
import { formatBytes, formatUptime } from "@/lib/format"
import { ChevronLeftIcon, ChevronRightIcon, Icon, LoadingIcon } from "@/lib/icons"
import type { Instance } from "@/lib/node"
import type { HealthFrame } from "@/lib/types"
import { cn } from "@/lib/utils"

export type Metric = "cpu" | "temp" | "mem" | "load"
type Tone = "brand" | "ok" | "warn" | "bad" | "ink" | "purple"

const FILL: Record<Tone, string> = {
  brand: "var(--brand)",
  ok: "var(--success)",
  warn: "var(--warning)",
  bad: "var(--danger)",
  ink: "var(--foreground)",
  purple: "var(--tile-purple-a)",
}

// HOT_C is the top of the temperature bar.
const HOT_C = 85

type Reading = { label: string; value: string; unit: string; pct: number; tone: Tone }


// readings is the one-line summary of each metric of a frame.
function readings(f: HealthFrame): Record<Metric, Reading> {
  const cores = Math.max(1, f.cores.length)
  return {
    cpu: { label: "CPU", value: String(f.cpuPct), unit: "%", pct: f.cpuPct, tone: "brand" },
    temp: { label: "CPU temp", value: String(Math.round(f.cpuTempC)), unit: "C", pct: (f.cpuTempC / HOT_C) * 100, tone: tempTone(f.cpuTempC) },
    mem: { label: "Memory", value: formatBytes(f.mem.usedBytes), unit: `/ ${formatBytes(f.mem.totalBytes)}`, pct: f.memPct, tone: "purple" },
    load: { label: "Load (1m)", value: f.load1.toFixed(2), unit: `/ ${cores}`, pct: (f.load1 / cores) * 100, tone: "ink" },
  }
}

const METRICS: { id: Metric; label: string }[] = [
  { id: "cpu", label: "CPU" },
  { id: "temp", label: "CPU temp" },
  { id: "mem", label: "Memory" },
  { id: "load", label: "Load (1m)" },
]

function Bar({ pct, tone, className }: { pct: number; tone: Tone; className?: string }) {
  return (
    <div className={cn("h-1 overflow-hidden rounded-full bg-muted", className)}>
      <i className="block h-full rounded-full transition-[width,background] duration-700 ease-brand"
        style={{ width: `${Math.max(0, Math.min(100, pct))}%`, background: FILL[tone] }} />
    </div>
  )
}

// ResourcesCard is the dashboard's resource readout: one row per metric on
// the left, the picked metric in detail on the right, for one machine at a
// time, with how long that machine has been up. The arrows step through the
// cluster's machines and the badge names the one shown, so a value is never
// read as another machine's.
export function ResourcesCard({ instances }: { instances: Instance[] }) {
  const [metric, setMetric] = useState<Metric>("cpu")
  const [idx, setIdx] = useState(0)
  if (instances.length === 0) return null
  const at = Math.min(idx, instances.length - 1)
  const step = (d: number) => setIdx((at + d + instances.length) % instances.length)
  return (
    <InstanceResources key={instances[at].key} inst={instances[at]} metric={metric} onMetric={setMetric}
      pos={at} count={instances.length} onStep={step} />
  )
}

function InstanceResources({ inst, metric, onMetric, pos, count, onStep }: {
  inst: Instance
  metric: Metric
  onMetric: (m: Metric) => void
  pos: number
  count: number
  onStep: (d: number) => void
}) {
  const { frame } = useHealthStream(undefined, inst.node)
  const r = frame ? readings(frame) : null
  return (
    <Panel className="flex h-full flex-col gap-4" data-testid="dashboard-stats">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-baseline gap-2">
          <h2 className="text-sm font-medium text-foreground">Resources</h2>
          {frame && frame.uptimeSec > 0 && (
            <span className="num text-xs text-muted-foreground" data-testid="instance-uptime">Up {formatUptime(frame.uptimeSec)}</span>
          )}
        </div>
        <div className="flex items-center gap-1" data-testid="instance-carousel">
          {count > 1 && (
            <button type="button" aria-label="Previous instance" onClick={() => onStep(-1)}
              className="inline-flex size-7 items-center justify-center rounded-full text-muted-foreground outline-none transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
              <Icon icon={ChevronLeftIcon} size={16} />
            </button>
          )}
          <StatusBadge tone={inst.online ? "ok" : "bad"} title={count > 1 ? `${pos + 1} of ${count}` : undefined}>
            <span data-testid="instance-name">{inst.name}</span>
          </StatusBadge>
          {count > 1 && (
            <button type="button" aria-label="Next instance" onClick={() => onStep(1)}
              className="inline-flex size-7 items-center justify-center rounded-full text-muted-foreground outline-none transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
              <Icon icon={ChevronRightIcon} size={16} />
            </button>
          )}
        </div>
      </header>

      <div className="grid flex-1 gap-4 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]">
        <div role="tablist" aria-label="Metric" aria-orientation="vertical" className="flex flex-col gap-1">
          {METRICS.map((m) => {
            const v = r?.[m.id]
            const on = m.id === metric
            return (
              <button key={m.id} type="button" role="tab" aria-selected={on} onClick={() => onMetric(m.id)}
                className={cn(
                  "flex flex-col gap-1.5 rounded-lg px-3 py-2.5 text-left outline-none transition-colors focus-visible:ring-3 focus-visible:ring-ring/50",
                  on ? "bg-muted" : "hover:bg-muted/60",
                )}>
                <span className="flex items-baseline justify-between gap-2">
                  <span className="text-xs font-medium text-muted-foreground">{m.label}</span>
                  <span className="num text-sm font-medium text-foreground">
                    {v ? <>{v.value} <small className="text-xs font-normal text-muted-foreground">{v.unit}</small></> : "-"}
                  </span>
                </span>
                <Bar pct={v?.pct ?? 0} tone={v?.tone ?? "brand"} />
              </button>
            )
          })}
        </div>

        <div role="tabpanel" aria-label={`${METRICS.find((m) => m.id === metric)?.label} of ${inst.name}`}
          className="flex min-h-40 flex-col well p-4" data-testid="metric-detail">
          {frame ? (
            <Detail metric={metric} f={frame} />
          ) : (
            <div className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground">
              {inst.online && <Icon icon={LoadingIcon} size={18} className="animate-spin" />}
              {inst.online ? "Reading..." : `${inst.name} is not answering`}
            </div>
          )}
        </div>
      </div>
    </Panel>
  )
}

function Big({ value, unit }: { value: string; unit: string }) {
  return (
    <p className="flex items-baseline gap-1 num text-2xl tracking-tight text-foreground">
      <span key={value} className="anim-word-in">{value}</span>
      <small className="text-xs text-muted-foreground">{unit}</small>
    </p>
  )
}

// Detail is one metric in full: CPU per core, the temperature against its
// bands, memory by use, load over 1, 5 and 15 minutes against the cores.
function Detail({ metric, f }: { metric: Metric; f: HealthFrame }) {
  const r = readings(f)[metric]
  const cores = Math.max(1, f.cores.length)
  if (metric === "cpu") {
    return (
      <div className="flex flex-col gap-3">
        <Big value={r.value} unit={`% of ${f.cores.length} cores`} />
        <div className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-4" data-testid="cpu-cores">
          {f.cores.map((c, i) => (
            <div key={i} className="flex flex-col gap-1">
              <span className="flex justify-between text-2xs text-muted-foreground">
                <span>Core {i}</span><span className="num">{c}%</span>
              </span>
              <Bar pct={c} tone="brand" />
            </div>
          ))}
        </div>
      </div>
    )
  }
  if (metric === "temp") {
    return (
      <div className="flex flex-col gap-3">
        <Big value={r.value} unit="C" />
        <Bar pct={r.pct} tone={r.tone} className="h-1.5" />
        <p className="text-xs text-muted-foreground">Warm from {TEMP_WARN_C} C, hot from {TEMP_BAD_C} C.</p>
      </div>
    )
  }
  if (metric === "mem") {
    const m = f.mem
    const total = Math.max(1, m.totalBytes)
    const cache = m.cacheBytes + m.buffersBytes
    const parts = [
      { label: "Used", bytes: m.usedBytes, color: FILL.purple },
      { label: "Cache and buffers", bytes: cache, color: "var(--muted-foreground)" },
      { label: "Free", bytes: m.freeBytes, color: "var(--muted)" },
    ]
    return (
      <div className="flex flex-col gap-3">
        <Big value={r.value} unit={r.unit} />
        <div className="flex h-1.5 overflow-hidden rounded-full bg-muted">
          {parts.slice(0, 2).map((p) => (
            <i key={p.label} className="block h-full" style={{ width: `${(p.bytes / total) * 100}%`, background: p.color }} />
          ))}
        </div>
        <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
          {parts.map((p) => (
            <li key={p.label} className="flex items-center gap-1.5">
              <span className="size-2 rounded-full ring-1 ring-line" style={{ background: p.color }} />
              {p.label} <span className="num font-medium text-foreground">{formatBytes(p.bytes)}</span>
            </li>
          ))}
        </ul>
      </div>
    )
  }
  const loads = [
    { label: "1 min", v: f.load1 },
    { label: "5 min", v: f.load5 },
    { label: "15 min", v: f.load15 },
  ]
  return (
    <div className="flex flex-col gap-3">
      <Big value={r.value} unit={`/ ${cores} cores`} />
      <div className="grid grid-cols-3 gap-4">
        {loads.map((l) => (
          <div key={l.label} className="flex flex-col gap-1">
            <span className="flex justify-between text-2xs text-muted-foreground">
              <span>{l.label}</span><span className="num">{l.v.toFixed(2)}</span>
            </span>
            <Bar pct={(l.v / cores) * 100} tone="ink" />
          </div>
        ))}
      </div>
    </div>
  )
}
