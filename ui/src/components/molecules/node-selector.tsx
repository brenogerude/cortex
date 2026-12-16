import { useState } from "react"

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { CheckIcon, ChevronDownIcon, Icon } from "@/lib/icons"
import { cn } from "@/lib/utils"
import { hostState, hostTitle, nodeTitle, type Host } from "@/lib/node"

// StateDot is a node's pulse: a ping ring while it answers, amber while it
// starts, red when it stopped answering.
export function StateDot({ state }: { state: string }) {
  const tone = state === "online" ? "bg-success" : state === "starting" ? "bg-warning" : "bg-danger"
  return (
    <span className="relative inline-flex size-2 shrink-0" aria-hidden>
      {state === "online" && <span className={cn("absolute inline-flex size-full animate-ping rounded-full opacity-60", tone)} />}
      <span className={cn("relative inline-flex size-2 rounded-full", tone)} />
    </span>
  )
}

// NodeSelector is the instance picker beside the page title: which machine
// the section shows, without touching the navigation (same section, another
// machine). The trigger names the host shown, e.g. "nas (Master Node)",
// with its pulse; the menu lists every host serving the section, with the
// gRPC round trip of the section's own node there. With one host it is fixed:
// it still says which machine the page is about, but opens nothing. The
// caller may stretch it (a phone gives it the full width of the page card);
// the menu then opens as wide as the trigger.
export function NodeSelector({
  hosts,
  value,
  onChange,
  latency,
  className,
}: {
  hosts: Host[]
  value: string | null
  onChange: (key: string) => void
  latency?: (h: Host) => number | null
  className?: string
}) {
  const [open, setOpen] = useState(false)
  const current = hosts.find((h) => h.key === value) ?? hosts[0]
  if (!current) return null
  const fixed = hosts.length < 2
  const title = (h: Host) => h.members.map((m) => `${nodeTitle(m)}: ${m.state}${m.error ? ` (${m.error})` : ""}`).join("\n")
  const label = (
    <>
      <StateDot state={hostState(current)} />
      <span className="truncate">{hostTitle(current)}</span>
      {current.simulated && <span className="text-2xs text-muted-foreground">Simulated</span>}
    </>
  )
  const trigger =
    "inline-flex h-control min-w-0 max-w-full items-center gap-2 rounded-lg border border-input bg-card px-2.5 text-sm font-medium text-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
  if (fixed) {
    return (
      <span data-testid="node-selector" aria-label="Node" title={title(current)} className={cn(trigger, className)}>
        {label}
      </span>
    )
  }
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger data-testid="node-selector" aria-label="Node" title={title(current)}
        className={cn(trigger, "transition-colors hover:bg-muted", className)}>
        {label}
        <Icon icon={ChevronDownIcon} size={14} className="ml-auto shrink-0 text-muted-foreground" />
      </PopoverTrigger>
      <PopoverContent align="start" className="w-auto min-w-[max(14rem,var(--anchor-width))] gap-0.5 p-1">
        <div role="radiogroup" aria-label="Node" data-testid="node-options" className="flex flex-col gap-0.5">
          {hosts.map((h) => {
            const active = h.key === current.key
            const ms = latency?.(h) ?? null
            return (
              <button
                key={h.key}
                type="button"
                role="radio"
                aria-checked={active}
                title={title(h)}
                onClick={() => { setOpen(false); onChange(h.key) }}
                className={cn(
                  "flex w-full items-center gap-2 rounded-lg min-h-control px-2.5 py-1 text-left text-sm outline-none transition-colors hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50",
                  active ? "font-medium text-foreground" : "text-muted-foreground",
                )}
              >
                <StateDot state={hostState(h)} />
                <span className="truncate">{hostTitle(h)}</span>
                {h.simulated && <span className="text-2xs text-muted-foreground">Simulated</span>}
                {ms !== null && <span className="ml-auto pl-3 text-xs num text-muted-foreground">{ms} ms</span>}
                {active && <Icon icon={CheckIcon} size={14} className={cn("shrink-0 text-brand", ms === null && "ml-auto")} />}
              </button>
            )
          })}
        </div>
      </PopoverContent>
    </Popover>
  )
}
