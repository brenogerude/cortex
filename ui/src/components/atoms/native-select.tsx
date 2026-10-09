import type { SelectHTMLAttributes } from "react"

import { cn } from "@/lib/utils"

// NativeSelect is a plain <select> styled exactly like Input (h-8, full width,
// rounded-lg), so form rows line up. Used in storage forms where options can be
// disabled with a reason and must be reachable by keyboard and tests alike.
export function NativeSelect({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      className={cn(
        "h-8 w-full min-w-0 rounded-lg border border-input bg-background px-2 text-sm text-foreground outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...props}
    />
  )
}
