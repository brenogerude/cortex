import { Icon, PowerIcon } from "@/lib/icons"
import type { PowerTone } from "@/lib/power"
import { cn } from "@/lib/utils"

const toneClass: Record<PowerTone, string> = {
  on: "text-success",
  off: "text-danger",
  unknown: "text-muted-foreground",
}

const toneLabel: Record<PowerTone, string> = {
  on: "powered on, spinning",
  off: "spun down",
  unknown: "power state unknown",
}

// PowerIndicator is the small power glyph next to a disk name: green when the
// disk is running, red when spun down, gray when unknown.
export function PowerIndicator({ tone, className }: { tone: PowerTone; className?: string }) {
  return (
    <span
      role="img"
      aria-label={toneLabel[tone]}
      title={toneLabel[tone]}
      data-testid="power-indicator"
      data-tone={tone}
      className={cn("inline-flex shrink-0", toneClass[tone], className)}
    >
      <Icon icon={PowerIcon} size={14} />
    </span>
  )
}
