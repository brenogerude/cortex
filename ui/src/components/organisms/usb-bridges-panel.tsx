import { useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { setBridgeMode } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { UsbBridge } from "@/lib/types"

const BOOT_TEXT: Record<string, string> = {
  set: "boot argument in step",
  "not-set": "boot argument not updated yet",
  unsupported: "no boot config Cortex can manage; re-applied when Cortex starts",
}

// UsbBridgesPanel lists the USB-SATA bridge models behind the disks and the
// mode Cortex keeps each in. Cortex stores the choice in its disk registry and
// applies it itself (live, and as a kernel boot argument), so a fresh install
// with the same registry and bay puts it back with no manual step.
export function UsbBridgesPanel({ bridges }: { bridges: UsbBridge[] }) {
  const [busy, setBusy] = useState("")
  if (bridges.length === 0) return null

  async function change(b: UsbBridge, mode: "auto" | "usb-storage") {
    setBusy(b.id)
    try {
      await setBridgeMode(b.id, mode)
      toast.success(mode === "auto" ? `${b.id}: kernel default` : `${b.id}: usb-storage forced`)
    } catch (e) {
      toast.error(`Could not change ${b.id}`, e instanceof Error ? e.message : String(e))
    } finally {
      setBusy("")
    }
  }

  return (
    <div className="flex flex-col gap-2" data-testid="usb-bridges">
      <p className="micro">USB bridges</p>
      {bridges.map((b) => (
        <div key={b.id} className="flex flex-col gap-1.5 well p-3 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-foreground">{b.id}</span>
            <span className="min-w-0 flex-1 truncate text-muted-foreground">{b.name}</span>
            <NativeSelect value={b.mode} disabled={busy === b.id} aria-label={`Mode of bridge ${b.id}`} className="w-56"
              onChange={(e) => void change(b, e.target.value as "auto" | "usb-storage")}>
              <option value="auto">Kernel default (UAS when offered)</option>
              <option value="usb-storage">Force usb-storage (no UAS)</option>
            </NativeSelect>
          </div>
          <p className="text-muted-foreground" data-testid="bridge-status">{b.status}</p>
          {b.mode === "usb-storage" && <p className="text-muted-foreground">{BOOT_TEXT[b.boot] ?? b.boot}</p>}
          {b.error && <p className="text-warning">{b.error}</p>}
          <ul className="flex flex-wrap gap-1.5">
            {b.ports.map((p) => (
              <li key={p.port} className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-2xs text-foreground">
                {p.port} {p.alias && `- ${p.alias}`} - {p.driver || "?"}{p.inUse ? " (in use)" : ""}
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  )
}
