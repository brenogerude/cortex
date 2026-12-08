import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

export type FigureTone = "ok" | "warn" | "bad" | "muted"

const TONE: Record<FigureTone, string> = {
  ok: "text-foreground",
  warn: "text-warning",
  bad: "text-danger",
  muted: "text-muted-foreground",
}

// Figure is one headline number of an item: a small label over the value in a
// larger tabular face, with an optional quiet unit line under it. The tone
// colors only the value, so a healthy row reads as plain ink and a bad figure
// is the one thing that stands out.
export function Figure({
  label,
  value,
  sub,
  tone = "ok",
  className,
  testId,
}: {
  label: string
  value: ReactNode
  sub?: ReactNode
  tone?: FigureTone
  className?: string
  testId?: string
}) {
  return (
    <div className={cn("flex min-w-0 flex-col gap-0.5", className)} data-testid={testId}>
      <span className="micro truncate">{label}</span>
      <span className={cn("truncate num text-lg leading-6 font-semibold tracking-tight", TONE[tone])}>{value}</span>
      {sub && <span className="truncate num text-2xs text-muted-foreground">{sub}</span>}
    </div>
  )
}

// FigureStrip sets figures side by side, split by hairlines, as one row.
export function FigureStrip({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div
      className={cn(
        "grid grid-cols-2 gap-y-3 sm:grid-cols-4 sm:divide-x sm:divide-line [&>*]:px-3 sm:[&>*:first-child]:pl-0",
        className,
      )}
    >
      {children}
    </div>
  )
}
