import { useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { setSataCap } from "@/lib/api"
import { relativeTime } from "@/lib/format"
import { toast } from "@/lib/toast"
import type { DiskEntry } from "@/lib/types"

const LIMITS = [
  { v: "3.0", label: "Cap at 3.0 Gb/s" },
  { v: "1.5", label: "Cap at 1.5 Gb/s" },
  { v: "none", label: "No cap (full speed)" },
]

// SataCap sets the SATA link speed cap on a Seagate drive (openSeaChest
// --phySpeed). The drive stores the cap, so it follows the drive to any bay;
// it applies when the drive next negotiates its link, after a power cycle.
export function SataCap({ disk }: { disk: DiskEntry }) {
  const c = disk.sataCap
  const [limit, setLimit] = useState(c.limit && c.limit !== "none" ? c.limit : "3.0")
  const [confirm, setConfirm] = useState("")
  const [busy, setBusy] = useState(false)
  if (!c.supported) return null
  const speed = disk.link.ifSpeed || "?"
  const capped = c.limit && c.limit !== "none"
  const waiting = capped && !speed.startsWith(c.limit)

  async function apply() {
    setBusy(true)
    try {
      await setSataCap(disk.id, { limit, confirm })
      toast.success(`${disk.alias}: link cap set`, "Power-cycle the bay; the link shows the new speed once the drive renegotiates.")
      setConfirm("")
    } catch (e) {
      toast.error("Could not change the link speed", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="flex flex-col gap-1.5 border-t border-line pt-3 text-xs" data-testid="sata-cap">
      <p className="micro">SATA link speed</p>
      <p className="text-muted-foreground">
        Negotiated now: <span className="num font-medium text-foreground">{speed}</span>
        {disk.link.ifMaxSpeed && <> (drive max {disk.link.ifMaxSpeed})</>}
        {capped && <> - Cortex set a {c.limit} Gb/s cap {c.setAt ? relativeTime(c.setAt) : ""}</>}
      </p>
      {waiting && (
        <p className="text-warning">The cap is stored on the drive; power-cycle the bay so the link renegotiates at {c.limit} Gb/s.</p>
      )}
      {c.error && <p className="text-danger">{c.error}</p>}
      {!c.tool ? (
        <p className="text-muted-foreground">Install openSeaChest on the Dependencies page to cap this drive's link.</p>
      ) : (
        <>
          <p className="text-muted-foreground">
            A slower link fixes drives whose 6 Gb/s link corrupts writes behind some USB bridges (rising link CRC errors).
            If the bridge cannot work at the capped speed the drive disappears; set "No cap" from another enclosure to undo.
            The disk must be unmounted.
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <NativeSelect value={limit} onChange={(e) => setLimit(e.target.value)} aria-label="Link speed cap" className="w-48">
              {LIMITS.map((l) => <option key={l.v} value={l.v}>{l.label}</option>)}
            </NativeSelect>
            <Input value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={`Type ${disk.alias} to confirm`}
              aria-label="Confirm disk name" className="h-8 w-56 rounded-lg" />
            <Button size="sm" className="rounded-lg" disabled={busy || confirm !== disk.alias} onClick={() => void apply()}>
              {busy ? "Applying..." : "Apply"}
            </Button>
          </div>
        </>
      )}
      {c.output && (
        <details>
          <summary className="cursor-pointer rounded-lg text-muted-foreground outline-none focus-visible:ring-3 focus-visible:ring-ring/50">openSeaChest output</summary>
          <pre className="mt-1 whitespace-pre-wrap font-mono text-2xs text-foreground">{c.output}</pre>
        </details>
      )}
    </section>
  )
}
