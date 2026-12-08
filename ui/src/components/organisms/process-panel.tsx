import { useState } from "react"

import { Icon, ActivityIcon, ChevronLeftIcon, ChevronRightIcon, CloseIcon, FilterIcon } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"
import { ProcessRow } from "@/components/molecules/process-row"
import { ProcessFilterSheet } from "@/components/organisms/process-filter-sheet"
import { ProcessKillDialog } from "@/components/organisms/process-kill-dialog"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { activeFilters, filterProcesses, NO_FILTER, paginate, type ProcFilter } from "@/lib/health"
import { cn } from "@/lib/utils"
import type { ProcInfo } from "@/lib/types"

const SORT_LABEL = { cpu: "CPU", mem: "Memory", name: "Name", pid: "PID" } as const

// Chip is one active filter under the header, removable on its own.
function Chip({ label, onClear }: { label: string; onClear: () => void }) {
  return (
    <span className="inline-flex items-center gap-1 rounded-full bg-muted py-0.5 pl-2.5 pr-1 text-xs text-foreground">
      {label}
      <button
        type="button"
        aria-label={`Clear ${label}`}
        onClick={onClear}
        className="inline-grid size-4 place-items-center rounded-full text-muted-foreground outline-none hover:bg-background hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        <Icon icon={CloseIcon} size={11} />
      </button>
    </span>
  )
}

// ProcessPanel is the live process manager: the filters (search by PID or
// name, CPU and memory floors, sort) live in a side sheet behind the Filters
// button, the active ones show as chips, and the table is paged so it never
// outgrows the screen. Filters are client state, so each new frame is
// re-filtered as it arrives; any filter change goes back to page one.
export function ProcessPanel({ processes }: { processes: ProcInfo[] }) {
  const [f, setF] = useState<ProcFilter>(NO_FILTER)
  const [page, setPage] = useState(0)
  const [filtering, setFiltering] = useState(false)
  const [killing, setKilling] = useState<ProcInfo | null>(null)
  const rows = filterProcesses(processes, f)
  const view = paginate(rows, page)
  const active = activeFilters(f)
  const change = (next: ProcFilter) => {
    setF(next)
    setPage(0)
  }

  return (
    <Panel className="flex flex-col gap-3">
      <header className="flex flex-wrap items-center gap-2">
        <Icon icon={ActivityIcon} size={20} className="shrink-0 text-brand" />
        <h2 className="text-sm font-medium text-foreground">Processes</h2>
        <span className="text-xs text-muted-foreground" data-testid="process-count">
          {rows.length} of {processes.length}
        </span>
        <span className="text-xs text-muted-foreground">- by {SORT_LABEL[f.sort]}</span>
        <Button variant="outline" size="sm" className="ml-auto rounded-lg" onClick={() => setFiltering(true)}>
          <Icon icon={FilterIcon} size={14} />
          Filters
          {active > 0 && (
            <span className="ml-0.5 inline-grid min-w-4 place-items-center rounded-full bg-brand px-1 text-2xs font-medium text-white" data-testid="filter-count">
              {active}
            </span>
          )}
        </Button>
      </header>

      {active > 0 && (
        <div className="flex flex-wrap items-center gap-1.5" data-testid="filter-chips">
          {f.query.trim() && <Chip label={`"${f.query.trim()}"`} onClear={() => change({ ...f, query: "" })} />}
          {f.minCpu > 0 && <Chip label={`CPU >= ${f.minCpu}%`} onClear={() => change({ ...f, minCpu: 0 })} />}
          {f.minMem > 0 && <Chip label={`Memory >= ${f.minMem}%`} onClear={() => change({ ...f, minMem: 0 })} />}
          <button type="button" onClick={() => change({ ...NO_FILTER, sort: f.sort })} className="rounded-md px-1.5 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
            Clear all
          </button>
        </div>
      )}

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className={cn("w-16", f.sort === "pid" && "text-foreground")}>PID</TableHead>
            <TableHead className={cn(f.sort === "name" && "text-foreground")}>Name</TableHead>
            <TableHead className={cn("text-right", f.sort === "cpu" && "text-foreground")}>CPU</TableHead>
            <TableHead className={cn("text-right", f.sort === "mem" && "text-foreground")}>Memory</TableHead>
            <TableHead className="hidden text-right sm:table-cell">Resident</TableHead>
            <TableHead className="w-10" />
          </TableRow>
        </TableHeader>
        <TableBody>
          {view.rows.map((p) => (
            <ProcessRow key={p.pid} proc={p} onKill={setKilling} />
          ))}
        </TableBody>
      </Table>
      {rows.length === 0 && (
        <p className="py-6 text-center text-sm text-muted-foreground">No process matches these filters.</p>
      )}

      {view.pages > 1 && (
        <footer className="flex items-center justify-between gap-2 border-t border-line pt-3 text-xs text-muted-foreground" data-testid="process-pager">
          <span className="num">
            {view.from}-{view.to} of {rows.length}
          </span>
          <div className="flex items-center gap-1">
            <Button variant="ghost" size="icon-sm" aria-label="Previous page" disabled={view.page === 0} onClick={() => setPage(view.page - 1)}>
              <Icon icon={ChevronLeftIcon} size={15} />
            </Button>
            <span className="num min-w-12 text-center" data-testid="process-page">
              {view.page + 1} / {view.pages}
            </span>
            <Button variant="ghost" size="icon-sm" aria-label="Next page" disabled={view.page >= view.pages - 1} onClick={() => setPage(view.page + 1)}>
              <Icon icon={ChevronRightIcon} size={15} />
            </Button>
          </div>
        </footer>
      )}

      {filtering && <ProcessFilterSheet value={f} onChange={change} onClose={() => setFiltering(false)} />}
      {killing && <ProcessKillDialog proc={killing} onClose={() => setKilling(null)} />}
    </Panel>
  )
}
