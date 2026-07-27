import type { ReactNode } from "react"

import { TooltipProvider } from "@/components/ui/tooltip"
import { Toaster } from "@/components/ui/sonner"

// AppShell is the outermost layout: full-height surface + shared providers.
export function AppShell({ children }: { children: ReactNode }) {
  return (
    <TooltipProvider>
      <div className="min-h-svh">{children}</div>
      <Toaster position="bottom-right" />
    </TooltipProvider>
  )
}
