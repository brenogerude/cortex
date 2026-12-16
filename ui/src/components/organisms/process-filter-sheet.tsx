import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet"
import { NO_FILTER, type ProcFilter, type ProcSort } from "@/lib/health"
import { cn } from "@/lib/utils"

const SORTS: { id: ProcSort; label: string }[] = [
  { id: "cpu", label: "CPU" },
  { id: "mem", label: "Memory" },
  { id: "name", label: "Name" },
  { id: "pid", label: "PID" },
]

// ProcessFilterSheet is the process table's filter panel, opened from the
// side like the other detail panels: search by PID or name, sort order and
// the CPU and memory floors. Changes apply as they are made, so the table
// behind it updates live; Reset puts every filter back.
export function ProcessFilterSheet({ value, onChange, onClose }: { value: ProcFilter; onChange: (f: ProcFilter) => void; onClose: () => void }) {
  const set = <K extends keyof ProcFilter>(k: K, v: ProcFilter[K]) => onChange({ ...value, [k]: v })
  const num = (v: string) => Math.max(0, Number(v) || 0)
  return (
    <Sheet open onOpenChange={(v) => !v && onClose()}>
      <SheetContent side="right" className="surface w-full gap-5 overflow-y-auto p-5 sm:max-w-sm" data-testid="process-filters">
        <div className="flex flex-col gap-1">
          <SheetTitle className="text-base">Filter processes</SheetTitle>
          <SheetDescription className="text-xs">The table updates as you change these.</SheetDescription>
        </div>

        <label className="flex flex-col gap-1.5">
          <span className="label">Search</span>
          <Input
            aria-label="Search by PID or name"
            placeholder="PID or name"
            value={value.query}
            onChange={(e) => set("query", e.target.value)}
            className="rounded-lg"
          />
        </label>

        <div className="flex flex-col gap-1.5">
          <span className="label">Sort by</span>
          <div role="radiogroup" aria-label="Sort by" className="grid h-control grid-cols-4 gap-0.5 rounded-lg bg-muted p-0.5">
            {SORTS.map((s) => (
              <button
                key={s.id}
                type="button"
                role="radio"
                aria-checked={value.sort === s.id}
                onClick={() => set("sort", s.id)}
                className={cn(
                  "rounded-md px-2 text-xs font-medium outline-none transition-colors focus-visible:ring-3 focus-visible:ring-ring/50",
                  value.sort === s.id ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground",
                )}
              >
                {s.label}
              </button>
            ))}
          </div>
        </div>

        {([["minCpu", "CPU at least", "Minimum CPU %"], ["minMem", "Memory at least", "Minimum memory %"]] as const).map(([k, label, aria]) => (
          <label key={k} className="flex flex-col gap-1.5">
            <span className="label">{label}</span>
            <span className="flex items-center gap-2 text-sm text-muted-foreground">
              <Input
                aria-label={aria}
                type="number"
                min={0}
                step={0.5}
                value={value[k] || ""}
                placeholder="0"
                onChange={(e) => set(k, num(e.target.value))}
                className="rounded-lg"
              />
              %
            </span>
          </label>
        ))}

        <div className="mt-auto flex gap-2">
          <Button variant="outline" className="flex-1 rounded-lg" onClick={() => onChange(NO_FILTER)}>
            Reset
          </Button>
          <Button className="flex-1 rounded-lg" onClick={onClose}>
            Done
          </Button>
        </div>
      </SheetContent>
    </Sheet>
  )
}
