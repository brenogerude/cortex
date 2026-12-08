import type { ReactNode } from "react"
import { Link } from "react-router-dom"

import { CortexMark } from "@/components/atoms/cortex-mark"
import { Icon, LinkedNodeIcon, MasterIcon } from "@/lib/icons"
import { cn } from "@/lib/utils"

// RoleBadge sits on the Cortex mark and says what this instance is: a crown
// tipped over the corner on the master, a link on a node joined to one.
function RoleBadge({ role }: { role?: string }) {
  if (!role) return null
  const master = role === "master"
  return (
    <span role="img" aria-label={master ? "Master" : "Node"} title={master ? "Master" : "Node"} data-testid="role-badge"
      className={cn("absolute -right-2 -top-2 grid size-4 place-items-center rounded-full ring-2 ring-background",
        master ? "rotate-45 bg-amber-400 text-amber-950" : "bg-success text-white")}>
      <Icon icon={master ? MasterIcon : LinkedNodeIcon} size={10} />
    </span>
  )
}

// AppFrame is the one top bar every screen shares: the Cortex mark (home,
// the Dashboard), the caller's crumbs after it (the Control Panel path),
// and the caller's actions at the right. It spans the screen, translucent and blurred so content
// scrolls under it, with one hairline below. Children render beneath it,
// full width; each screen lays out its own body.
export function AppFrame({
  actions,
  leading,
  crumbs,
  role,
  children,
}: {
  actions?: ReactNode
  leading?: ReactNode
  crumbs?: ReactNode
  role?: string // this instance's role (GET /api/node): master or agent
  children: ReactNode
}) {
  return (
    <div className="flex min-h-svh flex-col">
      <header className="sticky top-0 z-20 border-b border-line bg-background/80 backdrop-blur-md">
        <div className="flex h-14 w-full items-center gap-2 px-4 sm:gap-4">
          {leading}
          <Link to="/" aria-label="Dashboard" title="Dashboard" className="flex items-center gap-2 rounded-lg text-lg font-medium tracking-[-0.02em] text-foreground outline-none transition-opacity hover:opacity-75 focus-visible:ring-3 focus-visible:ring-ring/50">
            <span className="relative">
              <CortexMark size={26} live />
              <RoleBadge role={role} />
            </span>
            <span className="max-sm:hidden">Cortex</span>
          </Link>
          {crumbs && (
            <div className="flex min-w-0 items-center gap-1.5 text-sm text-muted-foreground" data-testid="crumbs">
              {crumbs}
            </div>
          )}
          <div className="ml-auto flex items-center gap-1 sm:gap-2">{actions}</div>
        </div>
      </header>
      {children}
    </div>
  )
}
