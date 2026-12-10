// toast.ts - the ONLY place besides the toaster mount that names sonner. Core
// code shows feedback via these verbs so the vendor stays swappable.
import { toast as sonner } from "sonner"

import { afterSettle } from "@/lib/pending"

// shown counts toasts, so an action can tell whether its screen said anything
// (lib/pending.ts falls back to a plain toast when it did not).
let shown = 0
export const toastCount = () => shown

export const toast = {
  // success waits for the screen's reload, so it lands after the change shows
  success: (msg: string, description?: string) => {
    shown++
    afterSettle(() => sonner.success(msg, { description }))
  },
  error: (msg: string, description?: string) => (shown++, sonner.error(msg, { description })),
}
