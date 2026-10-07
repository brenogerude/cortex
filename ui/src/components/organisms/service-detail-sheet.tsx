import { useEffect, useState } from "react"

import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet"
import { getServiceDetail } from "@/lib/api"
import { Icon, LoadingIcon } from "@/lib/icons"
import type { ServiceDetail } from "@/lib/types"

// ServiceDetailSheet shows one unit's `systemctl status` (state plus its latest
// log lines) and its unit file, read when the sheet opens.
export function ServiceDetailSheet({ name, onClose }: { name: string; onClose: () => void }) {
  const [d, setD] = useState<ServiceDetail | null>(null)
  const [error, setError] = useState("")

  useEffect(() => {
    let live = true
    getServiceDetail(name)
      .then((v) => live && setD(v))
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)))
    return () => {
      live = false
    }
  }, [name])

  return (
    <Sheet open onOpenChange={(v) => !v && onClose()}>
      <SheetContent side="right" className="surface w-full gap-3 overflow-y-auto p-4 sm:max-w-xl" data-testid="service-detail">
        <SheetTitle className="font-mono text-base">{name}.service</SheetTitle>
        {error && <p className="text-sm text-danger" role="alert">{error}</p>}
        {!d && !error && <Icon icon={LoadingIcon} size={20} className="animate-spin text-muted-foreground" />}
        {d && (
          <>
            <section className="flex flex-col gap-1">
              <h3 className="label">Status and recent log</h3>
              <pre className="max-h-80 overflow-auto well p-3 font-mono text-xs whitespace-pre text-foreground">
                {d.status || "(no output)"}
              </pre>
            </section>
            <section className="flex flex-col gap-1">
              <h3 className="label">Unit file</h3>
              <pre className="max-h-80 overflow-auto well p-3 font-mono text-xs whitespace-pre text-foreground">
                {d.unitText || "(no output)"}
              </pre>
            </section>
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}
