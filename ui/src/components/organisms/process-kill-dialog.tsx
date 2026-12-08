import { useState } from "react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { killProcess } from "@/lib/api"
import { toast } from "@/lib/toast"
import { cn } from "@/lib/utils"
import type { ProcInfo } from "@/lib/types"

type Sig = "TERM" | "KILL"

const SIGNALS: { sig: Sig; title: string; hint: string }[] = [
  { sig: "TERM", title: "Stop (SIGTERM)", hint: "Asks the process to exit cleanly. Use this first." },
  { sig: "KILL", title: "Force stop (SIGKILL)", hint: "Ends it at once. Unsaved work in it is lost." },
]

// ProcessKillDialog confirms a stop and sends the chosen signal. The server
// refuses protected processes (init, sshd, systemd daemons, Cortex itself);
// its message is shown as-is.
export function ProcessKillDialog({ proc, onClose }: { proc: ProcInfo; onClose: () => void }) {
  const [sig, setSig] = useState<Sig>("TERM")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  async function confirm() {
    setBusy(true)
    setError("")
    try {
      const r = await killProcess(proc.pid, sig)
      toast.success(`Sent SIG${r.signal} to ${r.name}`, `PID ${r.pid}. It leaves the list once it exits.`)
      onClose()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="kill-dialog">
        <DialogHeader>
          <DialogTitle>
            Stop {proc.name} ({proc.pid})?
          </DialogTitle>
          <DialogDescription>
            Using {proc.cpuPct.toFixed(1)}% CPU and {proc.memPct.toFixed(1)}% memory. A service under systemd may be
            started again by it.
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-2" role="radiogroup" aria-label="Signal">
          {SIGNALS.map((o) => (
            <button
              key={o.sig}
              type="button"
              role="radio"
              aria-checked={sig === o.sig}
              onClick={() => setSig(o.sig)}
              className={cn(
                "rounded-lg border px-3 py-2 text-left outline-none transition-colors focus-visible:ring-3 focus-visible:ring-ring/50",
                sig === o.sig ? "border-foreground/30 bg-muted" : "border-input hover:bg-muted/60",
              )}
            >
              <p className="text-sm font-medium text-foreground">{o.title}</p>
              <p className="text-xs text-muted-foreground">{o.hint}</p>
            </button>
          ))}
        </div>

        {error && (
          <p className="text-sm text-danger" role="alert" data-testid="kill-error">
            {error}
          </p>
        )}

        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="destructive" className="rounded-lg" onClick={confirm} disabled={busy}>
            {busy ? "Sending..." : `Send SIG${sig}`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
