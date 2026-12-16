import type { ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet"
import { ChevronLeftIcon, DeleteIcon, Icon, type IconGlyph } from "@/lib/icons"
import { cn } from "@/lib/utils"

// DetailSheet is the right-hand panel that holds an item's full record (every
// identifier, every counter), so the card on the page keeps only what you
// scan for. The head repeats the card's identity: mark, name, one-line summary.
export function DetailSheet({
  title,
  subtitle,
  mark,
  badge,
  wide,
  onBack,
  backLabel = "Back",
  onClose,
  children,
  testId,
}: {
  title: ReactNode
  subtitle?: ReactNode
  mark?: ReactNode
  badge?: ReactNode
  /** Room for lists of their own (720px). */
  wide?: boolean
  /** Shown when this sheet replaced another one. */
  onBack?: () => void
  backLabel?: string
  onClose: () => void
  children: ReactNode
  testId?: string
}) {
  return (
    <Sheet open onOpenChange={(v) => !v && onClose()}>
      <SheetContent side="right" className={cn("surface w-full gap-0 overflow-y-auto p-0 data-[side=right]:w-full", wide ? "data-[side=right]:sm:max-w-[45rem]" : "data-[side=right]:sm:max-w-lg")} data-testid={testId}>
        <header className="flex items-start gap-3 border-b border-line px-5 pt-5 pb-4 pr-12">
          {onBack && (
            <Button variant="ghost" size="icon" onClick={onBack} aria-label={backLabel} title={backLabel}>
              <Icon icon={ChevronLeftIcon} size={16} />
            </Button>
          )}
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
      <dd className={cn("min-w-0 font-medium text-foreground", kind === "text" ? "wrap-anywhere" : "break-all", FACE[kind], className)}>{v}</dd>
    </>
  )
}

// DangerAction is one destructive button of a DangerZone.
export type DangerAction = { label: string; aria: string; icon?: IconGlyph; onClick: () => void; disabled?: boolean; title?: string }

// DangerZone closes a sheet with its destructive actions: a line on what
// they cost and a full-width red button each. A button only asks; the caller
// opens the confirmation.
export function DangerZone({ children, actions, testId }: { children: ReactNode; actions: DangerAction[]; testId?: string }) {
  if (actions.length === 0) return null
  return (
    <DetailSection title="Danger zone">
      <div className="flex flex-col gap-3 rounded-lg bg-destructive/5 p-3.5 ring-1 ring-destructive/25" data-testid={testId}>
        <p className="text-xs text-muted-foreground">{children}</p>
        {actions.map((a) => (
          <Button
            key={a.aria}
            className="w-full rounded-lg bg-destructive text-destructive-foreground hover:bg-destructive/90"
            aria-label={a.aria}
            title={a.title}
            disabled={a.disabled}
            onClick={a.onClick}
          >
            <Icon icon={a.icon ?? DeleteIcon} size={14} /> {a.label}
          </Button>
        ))}
      </div>
    </DetailSection>
  )
}
