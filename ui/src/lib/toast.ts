// toast.ts - the ONLY place besides the toaster mount that names sonner. Core
// code shows feedback via these verbs so the vendor stays swappable.
import { toast as sonner } from "sonner"

export const toast = {
  success: (msg: string, description?: string) => sonner.success(msg, { description }),
  error: (msg: string, description?: string) => sonner.error(msg, { description }),
}
