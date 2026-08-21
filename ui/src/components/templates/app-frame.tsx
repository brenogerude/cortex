import type { ReactNode } from "react"
import { NavLink } from "react-router-dom"

import { CortexMark } from "@/components/atoms/cortex-mark"
import { Icon, LinkedNodeIcon, MasterIcon } from "@/lib/icons"
import { cn } from "@/lib/utils"

// The two top-level surfaces. A plain link row, not a <nav> landmark: the
// Control Panel's section list is the page's one navigation landmark.
const SURFACES = [
  { to: "/", label: "Dashboard", end: true },
  { to: "/control-panel", label: "Control Panel", end: false },
]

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

// AppFrame is the top bar both surfaces share: the Cortex mark and wordmark,
// the surface links with a sliding underline, and the caller's actions at the
// right. It is translucent and blurred so content scrolls under it, with one
// hairline below. Children render beneath it, full width; each surface lays
// out its own body.
export function AppFrame({
  actions,
  leading,
  role,
  children,
}: {
  actions?: ReactNode
  leading?: ReactNode
  role?: string // this instance's role (GET /api/node): master or agent
  children: ReactNode
}) {
  return (
    <div className="flex min-h-svh flex-col">
      <header className="sticky top-0 z-20 border-b border-line bg-background/80 backdrop-blur-md">
        <div className="mx-auto flex h-14 w-full max-w-7xl items-center gap-2 px-4 sm:gap-6 sm:px-6">
          {leading}
          <NavLink to="/" className="flex items-center gap-2 rounded-lg text-lg font-medium tracking-[-0.02em] text-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
            <span className="relative">
              <CortexMark size={26} live />
              <RoleBadge role={role} />
            </span>
            <span className="max-sm:hidden">Cortex</span>
          </NavLink>
          <div className="flex items-center gap-4 text-sm font-medium sm:gap-5">
            {SURFACES.map((s) => (
              <NavLink
                key={s.to}
                to={s.to}
                end={s.end}
                className={({ isActive }) =>
                  cn(
                    "relative whitespace-nowrap rounded-md py-1 outline-none focus-visible:ring-3 focus-visible:ring-ring/50 transition-colors duration-150 ease-brand after:absolute after:inset-x-0 after:-bottom-0.5 after:h-[1.5px] after:origin-left after:bg-foreground after:transition-transform after:duration-300 after:ease-brand",
                    isActive
                      ? "text-foreground after:scale-x-100"
                      : "text-muted-foreground after:scale-x-0 hover:text-foreground hover:after:scale-x-100",
                  )
                }
              >
                {s.label}
              </NavLink>
            ))}
          </div>
          <div className="ml-auto flex items-center gap-1 sm:gap-2">{actions}</div>
        </div>
      </header>
      {children}
    </div>
  )
}
