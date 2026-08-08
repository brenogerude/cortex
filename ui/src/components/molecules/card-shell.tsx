import type { ReactNode } from "react"

import { MotionDiv } from "@/lib/motion"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { cn } from "@/lib/utils"

// CardShell is the white card frame every dashboard card shares: a
// medium-weight title with a muted subtitle, the status
// badge top-right, and a spring entrance. Freshness is a page-level stamp in
// DashboardFooter, not a per-card footer, so a card carries no slot. Content
// is card-specific and passed as children.
export function CardShell({
  title,
  subtitle,
  status,
  action,
  children,
  className,
}: {
  title: string
  subtitle?: string
  status?: { tone: Tone; label: string; pulse?: boolean }
  action?: ReactNode
  children: ReactNode
  className?: string
}) {
  return (
    <MotionDiv
      layout
      initial={{ opacity: 0, y: 14, scale: 0.98 }}
      animate={{ opacity: 1, y: 0, scale: 1 }}
      transition={{ type: "spring", stiffness: 320, damping: 30 }}
    >
      <Panel className={cn("flex flex-col gap-4", className)}>
        <div className="flex items-center gap-2.5">
          <div className="min-w-0 flex-1">
            <h2 className="truncate text-sm font-medium leading-5 text-foreground">
              {title}
            </h2>
            {subtitle && (
              <p className="micro truncate">
                {subtitle}
              </p>
            )}
          </div>
          {status && (
            <StatusBadge tone={status.tone} pulse={status.pulse}>
              {status.label}
            </StatusBadge>
          )}
          {action}
        </div>

        <div className="flex flex-col gap-3">{children}</div>
      </Panel>
    </MotionDiv>
  )
}
