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
import { Input } from "@/components/ui/input"
import { saveThresholds } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { HealthThresholds, Threshold } from "@/lib/types"

// ThresholdsDialog edits the CPU and memory limits that decide Healthy /
// Warning / Unhealthy. The server validates them (warning 1-99, below the
// unhealthy limit, max 100) and both streams re-judge at once.
export function ThresholdsDialog({ current, onClose }: { current: HealthThresholds; onClose: () => void }) {
  const [th, setTh] = useState<HealthThresholds>(current)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  const edit = (metric: "cpu" | "mem", key: keyof Threshold, v: string) =>
    setTh((p) => ({ ...p, [metric]: { ...p[metric], [key]: Math.round(Number(v) || 0) } }))

  async function save() {
    setBusy(true)
    setError("")
    try {
      await saveThresholds(th)
      toast.success("Thresholds saved")
      onClose()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const row = (metric: "cpu" | "mem", label: string) => (
    <div className="grid grid-cols-[1fr_auto_auto] items-center gap-3">
      <span className="text-sm font-medium text-foreground">{label}</span>
      {(["warnPct", "critPct"] as const).map((k) => (
        <label key={k} className="flex items-center gap-1.5 text-xs text-muted-foreground">
          {k === "warnPct" ? "Warning" : "Unhealthy"}
          <Input
            aria-label={`${label} ${k === "warnPct" ? "warning" : "unhealthy"} %`}
            type="number"
            min={1}
            max={100}
            value={th[metric][k]}
            onChange={(e) => edit(metric, k, e.target.value)}
            className="w-20 rounded-lg"
          />
          %
        </label>
      ))}
    </div>
  )

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-lg" data-testid="thresholds-dialog">
        <DialogHeader>
          <DialogTitle>Health thresholds</DialogTitle>
          <DialogDescription>
            Below the warning limit a metric is Healthy; from it, Warning; from the unhealthy limit, Unhealthy. The
            system status is the worse of CPU and memory.
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          {row("cpu", "CPU")}
          {row("mem", "Memory")}
        </div>
        {error && (
          <p className="text-sm text-danger" role="alert">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>
            Cancel
          </Button>
          <Button className="rounded-lg" onClick={save} disabled={busy}>
            {busy ? "Saving..." : "Save"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
