import type { ReactNode } from "react"

import { StatusDot, type Tone as DotTone } from "@/components/atoms/status-dot"
import { Icon, type IconGlyph } from "@/lib/icons"
import { cn } from "@/lib/utils"

export type ChipTone = "neutral" | "ok" | "warn" | "bad" | "brand"

const TONE: Record<ChipTone, string> = {
  neutral: "bg-muted text-muted-foreground",
  ok: "bg-success/10 text-success",
  warn: "bg-warning/10 text-warning",
  bad: "bg-danger/10 text-danger",
  brand: "bg-brand/10 text-brand",
}

// Chip is a quiet fact tag: one short attribute of an item (its bus, its
// mount, its power mode) on a tinted fill. Neutral by default; a tone only
// when the fact itself is a state worth noticing. A dot marks a live state.
export function Chip({
  children,
  icon,
  tone = "neutral",
  dot,
  mono,
  title,
  className,
  testId,
}: {
  children: ReactNode
  icon?: IconGlyph
  tone?: ChipTone
  dot?: DotTone
  mono?: boolean
  title?: string
  className?: string
  testId?: string
}) {
  return (
    <span
      title={title}
      data-testid={testId}
      className={cn(
        "inline-flex h-6 max-w-full min-w-0 items-center gap-1.5 rounded-md px-2 text-2xs font-medium whitespace-nowrap",
        TONE[tone],
        mono && "font-mono",
        className,
      )}
    >
      {dot && <StatusDot tone={dot} halo={false} className="size-[5px]" />}
      {icon && <Icon icon={icon} size={12} className="shrink-0 opacity-80" />}
      <span className="truncate">{children}</span>
    </span>
  )
}
