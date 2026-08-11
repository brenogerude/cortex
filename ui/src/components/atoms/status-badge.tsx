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
}: {
  tone: Tone
  pulse?: boolean
  children: ReactNode
  className?: string
  title?: string
}) {
  return (
    <span
      title={title}
      className={cn(
        "inline-flex items-center gap-1.5 rounded-md bg-card px-2 py-0.5 text-2xs font-medium text-foreground ring-1 ring-line",
        className,
      )}
    >
      <StatusDot tone={tone} pulse={pulse} halo={false} className="size-[5px]" />
      {children}
    </span>
  )
}
