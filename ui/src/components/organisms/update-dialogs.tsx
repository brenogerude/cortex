import { useEffect, useState } from "react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { previewUpdates } from "@/lib/api"
import { Icon, LoadingIcon } from "@/lib/icons"
import type { UpdatesData, UpdatesPreview } from "@/lib/types"
import { countOf, interruptions } from "@/lib/updates"

function Names({ title, names, bad }: { title: string; names: string[]; bad?: boolean }) {
  if (!names.length) return null
  return (
    <div className="flex flex-col gap-1">
      <h3 className={bad ? "text-xs font-medium text-danger" : "text-xs font-medium text-foreground"}>{title}</h3>
      <p className="max-h-32 overflow-y-auto font-mono text-2xs leading-relaxed break-words text-muted-foreground">{names.join(", ")}</p>
    </div>
  )
}

// UpdateDialog asks apt what the update would do before offering it: what
// comes along, what would go away, what it interrupts.
export function UpdateDialog({ names, data, busy, onRun, onClose }: { names: string[]; data: UpdatesData; busy: boolean; onRun: (remove: string[]) => void; onClose: () => void }) {
  const [plan, setPlan] = useState<UpdatesPreview | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    let alive = true
    previewUpdates(names).then((p) => alive && setPlan(p)).catch((e: unknown) => alive && setError(e instanceof Error ? e.message : String(e)))
    return () => {
      alive = false
    }
  }, [names])
  const all = plan ? [...new Set([...names, ...plan.updated])] : names
  const means = interruptions(all, data)
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-lg" data-testid="update-confirm">
        <DialogHeader>
          <DialogTitle>Update {names.length === 1 ? names[0] : countOf(names.length, "package")}?</DialogTitle>
          <DialogDescription>The machine does not restart. Settings files you changed stay as they are.</DialogDescription>
        </DialogHeader>
        {error ? (
          <p className="text-sm text-danger" role="alert">{error}</p>
        ) : !plan ? (
          <p className="flex items-center gap-2 text-sm text-muted-foreground" role="status"><Icon icon={LoadingIcon} size={16} className="animate-spin" />Asking apt what this does...</p>
        ) : (
          <div className="flex flex-col gap-3">
            {means.length > 0 && (
              <ul className="flex list-disc flex-col gap-1 pl-4 text-sm text-warning">{means.map((m) => <li key={m}>{m}</li>)}</ul>
            )}
            <div className="flex flex-col gap-3 well p-3">
              <Names title={`Updated (${plan.updated.length})`} names={plan.updated} />
              <Names title={`Installed along (${plan.added.length})`} names={plan.added} />
              <Names title={`Removed (${plan.removed.length})`} names={plan.removed} bad />
            </div>
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" variant={plan?.removed.length ? "destructive" : "default"} disabled={!plan || busy} onClick={() => plan && onRun(plan.removed)}>
            {busy ? "Starting..." : plan?.removed.length ? `Update and remove ${plan.removed.length}` : "Update"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// ConfirmDialog is a plain yes or no with its consequences.
export function ConfirmDialog({ title, text, action, busy, onConfirm, onClose }: { title: string; text: string; action: string; busy: boolean; onConfirm: () => void; onClose: () => void }) {
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="updates-confirm">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{text}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" disabled={busy} onClick={onConfirm}>{action}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
