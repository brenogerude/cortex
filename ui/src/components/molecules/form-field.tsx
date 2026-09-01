import type { ReactNode } from "react"

import { Label } from "@/components/ui/label"

// FormField is the one layout every storage form row uses: label on top, the
// control at full width, an optional hint below. Keeps dialogs aligned.
export function FormField({ id, label, hint, children }: { id: string; label: ReactNode; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  )
}
