import { useState, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { AccountsError } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { AccountsData } from "@/lib/types"

// AccountForm is the dialog every change of the Users and Groups page goes
// through: it runs the call, hands the fresh accounts over (failures carry
// them too) and stays open with the error when the server refuses.
export function AccountForm({
  title,
  body,
  button,
  danger,
  ready = true,
  save,
  done,
  onData,
  onClose,
  children,
  testId,
}: {
  title: string
  body: ReactNode
  button: string
  danger?: boolean
  ready?: boolean
  save: () => Promise<AccountsData>
  done: string
  onData: (d: AccountsData) => void
  onClose: () => void
  children?: ReactNode
  testId: string
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  async function submit() {
    setBusy(true)
    setError("")
    try {
      const d = await save()
      onData(d)
      toast.success(done)
      onClose()
    } catch (e) {
      if (e instanceof AccountsError && e.data) onData(e.data)
      setError(e instanceof Error ? e.message : String(e))
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && !busy && onClose()}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg" data-testid={testId}>
        <form className="contents" onSubmit={(e) => {
          e.preventDefault()
          if (ready && !busy) void submit()
        }}>
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{body}</DialogDescription>
          </DialogHeader>
          {children && <div className="flex flex-col gap-4">{children}</div>}
          {error && <p className="text-sm text-danger" role="alert">{error}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" className="rounded-lg" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" variant={danger ? "destructive" : "default"} className="rounded-lg" disabled={!ready || busy}>{busy ? "Working..." : button}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
