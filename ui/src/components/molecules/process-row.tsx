import { useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { formatBytes } from "@/lib/format"
import { ActivityIcon, CancelCircleIcon, ChevronRightIcon, CpuIcon, Icon } from "@/lib/icons"
import type { ProcInfo } from "@/lib/types"
import { cn } from "@/lib/utils"

// Share is one usage figure of a row: the percent over a thin bar, warm once
// it takes a big slice of the machine.
function Share({ pct, label }: { pct: number; label: string }) {
  return (
    <div className="hidden w-20 shrink-0 flex-col items-end gap-1 sm:flex" aria-label={`${label} ${pct.toFixed(1)}%`}>
      <span className="num text-xs text-foreground">{pct.toFixed(1)}%</span>
      <span className="h-1 w-full overflow-hidden rounded-full bg-muted">
        <span className={cn("block h-full rounded-full", pct >= 50 ? "bg-warning" : "bg-brand")} style={{ width: `${Math.min(100, pct)}%` }} />
      </span>
    </div>
  )
}

// ProcessRow is one process: its name, PID and resident memory, then its CPU
// and memory share. Its record and Stop open in the side sheet; kernel
// threads cannot be signalled, so theirs has no Stop.
export function ProcessRow({ proc, onKill }: { proc: ProcInfo; onKill: (p: ProcInfo) => void }) {
  const [open, setOpen] = useState(false)
  const mark = (big: boolean) => <GlyphTile icon={proc.kernel ? CpuIcon : ActivityIcon} hue={proc.kernel ? "ink" : "purple"} size={big ? "lg" : "md"} />
  return (
    <li className="flex items-center gap-3 px-3 py-2" data-testid="process-row">
      {mark(false)}
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 items-center gap-2">
          <span className="truncate text-sm font-medium text-foreground">{proc.name}</span>
          {proc.kernel && <Chip>Kernel</Chip>}
        </p>
        <p className="truncate text-xs text-muted-foreground">
          <span className="num">PID {proc.pid}</span>
          {proc.rssBytes > 0 && <span className="num"> - {formatBytes(proc.rssBytes)} resident</span>}
        </p>
        <p className="num truncate text-xs text-foreground sm:hidden">
          CPU {proc.cpuPct.toFixed(1)}% - Memory {proc.memPct.toFixed(1)}%
        </p>
      </div>
      <Share pct={proc.cpuPct} label="CPU" />
      <Share pct={proc.memPct} label="Memory" />
      <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${proc.name} (${proc.pid})`} title="Usage, stop">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
      {open && (
        <DetailSheet title={proc.name} subtitle={`PID ${proc.pid}${proc.kernel ? " - kernel thread" : ""}`} mark={mark(true)}
          badge={proc.kernel ? <Chip>Kernel</Chip> : undefined} onClose={() => setOpen(false)} testId="process-details">
          <DetailSection title="Usage">
            <DetailList>
              <DetailRow k="CPU" v={`${proc.cpuPct.toFixed(1)}%`} kind="num" />
              <DetailRow k="Memory" v={`${proc.memPct.toFixed(1)}%`} kind="num" />
              <DetailRow k="Resident" v={formatBytes(proc.rssBytes)} kind="num" />
            </DetailList>
          </DetailSection>
          {proc.kernel ? (
            <p className="well px-3.5 py-3 text-xs text-muted-foreground">A kernel thread: it cannot be signalled, so it has no Stop.</p>
          ) : (
            <DangerZone testId="process-danger" actions={[{ label: "Stop process", aria: `Stop ${proc.name} (${proc.pid})`, icon: CancelCircleIcon,
              onClick: () => { setOpen(false); onKill(proc) } }]}>
              Sends it a signal: a clean stop first, or a forced one. A service under systemd may be started again by it.
            </DangerZone>
          )}
        </DetailSheet>
      )}
    </li>
  )
}
