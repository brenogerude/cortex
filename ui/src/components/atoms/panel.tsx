import type { HTMLAttributes } from "react"

import { cn } from "@/lib/utils"

// Panel is THE card surface for the whole UI: the single place the surface,
// radius, border, shadow and base padding are defined. Every card wraps its
// content in a Panel so the surface changes in one file. Layout overrides pass
// through className; tailwind-merge lets the caller's classes win.
export function Panel({
  className,
  style,
  children,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "surface relative min-w-0 rounded-xl p-3.5 sm:p-5",
        className,
      )}
      style={style}
      {...props}
    >
      {children}
    </div>
  )
}
