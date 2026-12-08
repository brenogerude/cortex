import type { ReactNode } from "react"

import { StatusDot, type Tone } from "@/components/atoms/status-dot"
import { cn } from "@/lib/utils"

// StatusBadge is the soft status pill that sits top-right of a card
// head: tinted fill, small status dot, one per card.
export function StatusBadge({
  tone,
  pulse,
  children,
  className,
  title,
  compact,
}: {
  tone: Tone
  pulse?: boolean
  children: ReactNode
  className?: string
  title?: string
  /** In a list row: below sm only the dot shows, the label stays for screen readers. */
  compact?: boolean
}) {
  return (
    <span
      title={title}
      className={cn(
        "inline-flex items-center gap-1.5 rounded-md bg-card px-2 py-0.5 text-2xs font-medium text-foreground ring-1 ring-line",
        compact && "max-sm:size-5 max-sm:justify-center max-sm:gap-0 max-sm:px-0",
        className,
      )}
    >
      <StatusDot tone={tone} pulse={pulse} halo={false} className="size-[5px]" />
      {compact ? <span className="max-sm:sr-only">{children}</span> : children}
    </span>
  )
}
