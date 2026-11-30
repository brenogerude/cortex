import { useState } from "react"
import { Link } from "react-router-dom"

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Icon, MoreVerticalIcon, type IconGlyph } from "@/lib/icons"
import { cn } from "@/lib/utils"

const MENU_ITEM =
  "flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm outline-none transition-colors hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50"

export type MenuAction = { label: string; aria: string; icon: IconGlyph; run?: () => void; to?: string; disabled?: boolean; title?: string; tone?: "warn" | "danger"; spin?: boolean }

// ActionsMenu is the kebab of a card: every action on its subject in one
// place (an instance on Nodes, a port on Network). A dot on it says something
// waits there (an update).
export function ActionsMenu({ name, actions, flag }: { name: string; actions: MenuAction[]; flag?: string }) {
  const [open, setOpen] = useState(false)
  if (actions.length === 0) return null
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger aria-label={`Actions of ${name}`} title={flag}
        className="relative inline-flex size-8 shrink-0 items-center justify-center rounded-full text-muted-foreground outline-none transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
        <Icon icon={MoreVerticalIcon} size={18} />
        {flag && <span className="absolute right-0.5 top-0.5 size-2.5 rounded-full bg-warning ring-2 ring-background" aria-label={flag} role="img" />}
      </PopoverTrigger>
      <PopoverContent align="end" className="w-48 gap-0.5 p-1">
        {actions.map((a) => {
          const cls = cn(MENU_ITEM, a.tone === "warn" && "text-warning", a.tone === "danger" && "text-danger")
          const body = (
            <>
              <Icon icon={a.icon} size={16} className={a.spin ? "animate-spin" : undefined} />
              {a.label}
            </>
          )
          return a.to ? (
            <Link key={a.aria} to={a.to} aria-label={a.aria} className={cls} onClick={() => setOpen(false)}>{body}</Link>
          ) : (
            <button key={a.aria} type="button" aria-label={a.aria} className={cls} disabled={a.disabled} title={a.title}
              onClick={() => { setOpen(false); a.run?.() }}>
              {body}
            </button>
          )
        })}
      </PopoverContent>
    </Popover>
  )
}
