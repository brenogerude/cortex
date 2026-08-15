import { useState } from "react"

import { Icon, ActivityIcon } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"
import { ProcessRow } from "@/components/molecules/process-row"
import { ProcessKillDialog } from "@/components/organisms/process-kill-dialog"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { filterProcesses, NO_FILTER, type ProcFilter } from "@/lib/health"
import { cn } from "@/lib/utils"
import type { ProcInfo } from "@/lib/types"

// ProcessPanel is the live process manager: search by PID or name, minimum
// CPU and memory filters, sort by either, and a stop action per row. Filters
// are client state, so each new frame is re-filtered as it arrives.
export function ProcessPanel({ processes }: { processes: ProcInfo[] }) {
  const [f, setF] = useState<ProcFilter>(NO_FILTER)
  const [killing, setKilling] = useState<ProcInfo | null>(null)
  const rows = filterProcesses(processes, f)
  const set = <K extends keyof ProcFilter>(k: K, v: ProcFilter[K]) => setF((p) => ({ ...p, [k]: v }))
  const num = (v: string) => Math.max(0, Number(v) || 0)

  return (
    <Panel className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center gap-2">
        <Icon icon={ActivityIcon} size={20} className="shrink-0 text-brand" />
        <h2 className="text-sm font-medium text-foreground">Processes</h2>
        <span className="text-xs text-muted-foreground" data-testid="process-count">
          {rows.length} of {processes.length}
        </span>
        <div className="ml-auto flex gap-1">
          {(["cpu", "mem"] as const).map((k) => (
            <Button
              key={k}
              variant={f.sort === k ? "secondary" : "ghost"}
              size="sm"
              className="rounded-lg"
              onClick={() => set("sort", k)}
            >
              {k === "cpu" ? "CPU" : "Memory"}
            </Button>
          ))}
        </div>
      </header>

      <div className="grid gap-2 sm:grid-cols-[1fr_auto_auto]">
        <Input
          aria-label="Search by PID or name"
          placeholder="Search by PID or name"
          value={f.query}
          onChange={(e) => set("query", e.target.value)}
          className="rounded-lg"
        />
        <label className="flex items-center gap-2 text-xs text-muted-foreground">
          CPU at least
          <Input
            aria-label="Minimum CPU %"
            type="number"
            min={0}
            step={0.5}
            value={f.minCpu || ""}
            placeholder="0"
            onChange={(e) => set("minCpu", num(e.target.value))}
            className="w-20 rounded-lg"
          />
          %
        </label>
        <label className="flex items-center gap-2 text-xs text-muted-foreground">
          Memory at least
          <Input
            aria-label="Minimum memory %"
            type="number"
            min={0}
            step={0.5}
            value={f.minMem || ""}
            placeholder="0"
            onChange={(e) => set("minMem", num(e.target.value))}
            className="w-20 rounded-lg"
          />
          %
        </label>
      </div>

      <div className="max-h-[520px] overflow-auto">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-16">PID</TableHead>
              <TableHead>Name</TableHead>
              <TableHead className={cn("text-right", f.sort === "cpu" && "text-foreground")}>CPU</TableHead>
              <TableHead className={cn("text-right", f.sort === "mem" && "text-foreground")}>Memory</TableHead>
              <TableHead className="hidden text-right sm:table-cell">Resident</TableHead>
              <TableHead className="w-10" />
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((p) => (
              <ProcessRow key={p.pid} proc={p} onKill={setKilling} />
            ))}
          </TableBody>
        </Table>
        {rows.length === 0 && (
          <p className="py-6 text-center text-sm text-muted-foreground">No process matches these filters.</p>
        )}
      </div>

      {killing && <ProcessKillDialog proc={killing} onClose={() => setKilling(null)} />}
    </Panel>
  )
}
