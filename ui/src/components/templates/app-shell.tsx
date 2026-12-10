import { useEffect, type ReactNode } from "react"

import { TooltipProvider } from "@/components/ui/tooltip"
import { Toaster } from "@/components/ui/sonner"
import { installPending } from "@/lib/pending"

// AppShell is the outermost layout: full-height surface + shared providers.
// It also ties every request to the button that started it (lib/pending).
export function AppShell({ children }: { children: ReactNode }) {
  useEffect(installPending, [])
  return (
    <TooltipProvider>
      <div className="min-h-svh">{children}</div>
      <Toaster position="top-right" />
    </TooltipProvider>
  )
}
