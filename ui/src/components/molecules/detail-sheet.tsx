import type { ReactNode } from "react"

import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet"
import { cn } from "@/lib/utils"

// DetailSheet is the right-hand panel that holds an item's full record (every
// identifier, every counter), so the card on the page keeps only what you
// scan for. The head repeats the card's identity: mark, name, one-line summary.
export function DetailSheet({
  title,
  subtitle,
  mark,
  badge,
  onClose,
  children,
  testId,
}: {
  title: ReactNode
  subtitle?: ReactNode
  mark?: ReactNode
  badge?: ReactNode
  onClose: () => void
  children: ReactNode
  testId?: string
}) {
  return (
    <Sheet open onOpenChange={(v) => !v && onClose()}>
      <SheetContent side="right" className="surface w-full gap-0 overflow-y-auto p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-lg" data-testid={testId}>
        <header className="flex items-start gap-3 border-b border-line px-5 pt-5 pb-4 pr-12">
          {mark}
          <div className="min-w-0 flex-1">
            <SheetTitle className="truncate text-base font-semibold text-foreground">{title}</SheetTitle>
            {subtitle && <SheetDescription className="mt-0.5 truncate text-xs text-muted-foreground">{subtitle}</SheetDescription>}
          </div>
          {badge && <div className="shrink-0 pt-0.5">{badge}</div>}
        </header>
        <div className="flex flex-col gap-5 px-5 py-4">{children}</div>
      </SheetContent>
    </Sheet>
  )
}

// DetailSection is one titled group of the sheet.
export function DetailSection({ title, children, className }: { title: string; children: ReactNode; className?: string }) {
  return (
    <section className={cn("flex flex-col gap-2", className)}>
      <h3 className="micro">{title}</h3>
      {children}
    </section>
  )
}

// DetailList lays rows out as a two-column definition list inside a well.
export function DetailList({ children }: { children: ReactNode }) {
  return <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-4 gap-y-2 well px-3.5 py-3 text-xs">{children}</dl>
}

// DetailRow is one label/value pair; empty values are skipped so the list only
// shows what was actually reported. kind picks the face: mono for machine
// strings (ids, paths), num for figures, text for words.
export type DetailKind = "mono" | "num" | "text"

const FACE: Record<DetailKind, string> = { mono: "font-mono", num: "num", text: "" }

export function DetailRow({
  k,
  v,
  kind = "mono",
  className,
}: {
  k: string
  v: ReactNode
  kind?: DetailKind
  className?: string
}) {
  if (v === undefined || v === null || v === "") return null
  return (
    <>
      <dt className="text-muted-foreground">{k}</dt>
      <dd className={cn("min-w-0 break-all font-medium text-foreground", FACE[kind], className)}>{v}</dd>
    </>
  )
}
