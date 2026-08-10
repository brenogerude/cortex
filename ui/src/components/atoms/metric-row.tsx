import type { ReactNode } from "react"

import { cn } from "@/lib/utils"
import type { Tone } from "./status-dot"

const TONE_TEXT: Record<Tone, string> = {
  ok: "text-foreground",
  warn: "text-warning",
  bad: "text-danger",
  idle: "text-muted-foreground",
  live: "text-brand",
}

// MetricRow is a labeled value line: muted label on the left, emphasized
// tabular value on the right.
export function MetricRow({
  label,
  value,
  tone = "ok",
}: {
  label: ReactNode
  value: ReactNode
  tone?: Tone
}) {
  return (
    <div className="flex items-baseline justify-between gap-3 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <span className={cn("font-medium num", TONE_TEXT[tone])}>
        {value}
      </span>
    </div>
  )
}
