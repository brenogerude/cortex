import { useEffect, useState } from "react"
import { Link } from "react-router-dom"

import { ArcGauge, type GaugeTone } from "@/components/atoms/arc-gauge"
import { AreaGraph } from "@/components/atoms/area-graph"
import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { buttonVariants } from "@/components/ui/button"
import { TEMP_BAD_C, tempTone } from "@/lib/derive"
import { formatBytes, formatUptime } from "@/lib/format"
import { HEALTH_WINDOW, pushWindow } from "@/lib/health"
import { ChevronRightIcon, Icon, ServerStackIcon } from "@/lib/icons"
import type { Instance } from "@/lib/node"
import { fillTone, type MachineReading } from "@/lib/overview"
import { cn } from "@/lib/utils"

const TEMP_WORD = { ok: "Normal", warn: "Warm", bad: "Hot" } as const

// dial is a usage dial's color: its own while calm, then the capacity
// bands (orange from 75%, red from 90%).
function dial(pct: number, own: GaugeTone): GaugeTone {
  const t = fillTone(pct)
  return t === "ok" ? own : t
}

// useTrace keeps the CPU trace of a machine whose page sends no history:
// one sample per new reading (a poll), dropped when the machine goes quiet.
function useTrace(r: MachineReading | null, given?: number[]): number[] {
  const [trace, setTrace] = useState<number[]>([])
  const key = r ? `${r.uptimeSec}:${r.cpuPct}` : ""
  useEffect(() => {
    if (given) return
    setTrace((t) => (r ? pushWindow(t, r.cpuPct, HEALTH_WINDOW) : []))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, given])
  return given ?? trace
}

// MachineCard is one machine of the cluster as an instrument: its name and
// how long it has been up, a dial each for CPU, memory and (where the
// machine reports it) temperature, and its CPU trace under them. The
// chevron opens System Health on this machine (?instance= names any other). reading comes from data
// the page already holds; history is the trace when the page has one.
export function MachineCard({ inst, self, reading: r, history }: {
  inst: Instance
  self: boolean
  reading: MachineReading | null
  history?: number[]
}) {
  const trace = useTrace(r, history)
  const temp = r?.tempC !== undefined ? tempTone(r.tempC) : "ok"
  const state = !inst.online ? "Not answering" : r ? `Up ${formatUptime(r.uptimeSec)}` : "Reading..."
  const withTemp = !r || r.tempC !== undefined
  const cpuSub = r ? [r.cores ? `${r.cores} cores` : "", r.load1 !== undefined ? `load ${r.load1.toFixed(2)}` : ""].filter(Boolean).join(", ") : undefined

  return (
    <li className="flex min-w-0 flex-col gap-4 rounded-xl bg-card p-4 ring-1 ring-line sm:p-5" data-testid="machine-card" data-machine={inst.name}>
      <header className="flex items-center gap-3">
        <GlyphTile icon={ServerStackIcon} hue={self ? "purple" : "blue"} size="lg" />
        <div className="min-w-0 flex-1">
          <h3 className="truncate text-base leading-6 font-semibold text-foreground">{inst.name}</h3>
          <p className="truncate text-xs text-muted-foreground" data-testid="machine-state">{state}</p>
        </div>
        {self && <Chip className="max-sm:hidden">This instance</Chip>}
        <StatusBadge tone={inst.online ? "ok" : "bad"} pulse={inst.online} compact>
          {inst.online ? "Online" : "Offline"}
        </StatusBadge>
        <Link
          to={inst.node === null ? "/control-panel/system-health" : `/control-panel/system-health?instance=${encodeURIComponent(inst.name)}`}
          aria-label={`Show System Health of ${inst.name}`}
          title="System Health"
          className={buttonVariants({ variant: "ghost", size: "icon-sm" })}
        >
          <Icon icon={ChevronRightIcon} size={14} />
        </Link>
      </header>

      <div className={cn("grid gap-2", withTemp ? "grid-cols-3" : "grid-cols-2")}>
        <ArcGauge
          label="CPU"
          value={r ? String(r.cpuPct) : "-"}
          unit={r ? "%" : undefined}
          pct={r ? r.cpuPct : null}
          tone={r ? dial(r.cpuPct, "brand") : "brand"}
          sub={cpuSub || undefined}
          testId="gauge-cpu"
        />
        <ArcGauge
          label="Memory"
          value={r ? String(r.memPct) : "-"}
          unit={r ? "%" : undefined}
          pct={r ? r.memPct : null}
          tone={r ? dial(r.memPct, "purple") : "purple"}
          sub={r ? `${formatBytes(r.memUsed)} of ${formatBytes(r.memTotal)}` : undefined}
          testId="gauge-mem"
        />
        {withTemp && (
          <ArcGauge
            label="Temperature"
            value={r?.tempC !== undefined ? String(Math.round(r.tempC)) : "-"}
            unit={r?.tempC !== undefined ? "C" : undefined}
            pct={r?.tempC !== undefined ? (r.tempC / (TEMP_BAD_C + 10)) * 100 : null}
            tone={temp}
            sub={r?.tempC !== undefined ? TEMP_WORD[temp] : undefined}
            testId="gauge-temp"
          />
        )}
      </div>

      <div className="border-t border-line pt-3" title="CPU over the last readings">
        {r && trace.length > 1 ? (
          <AreaGraph data={trace} max={20} rows={2} />
        ) : (
          <p className="flex h-11 items-center justify-center text-xs text-muted-foreground">
            {inst.online ? "Collecting the CPU trace" : `${inst.name} is not answering`}
          </p>
        )}
      </div>
    </li>
  )
}
