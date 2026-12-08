import { useState } from "react"

import { ActionButton } from "@/components/molecules/action-button"
import { HeaderActions } from "@/components/molecules/header-actions"
import { refresh } from "@/lib/api"
import { RefreshIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"

// RefreshButton re-reads disks, SMART, pools, scrub, snapshots and mounts now
// instead of waiting for the 60 s background poll. The page itself renders
// from the cached copy; the fresh values arrive over the event stream. It
// sits in the page header with the time of the last read.
export function RefreshButton({ lastRun }: { lastRun?: string }) {
  const [busy, setBusy] = useState(false)

  async function run() {
    setBusy(true)
    try {
      await refresh()
      toast.success("Storage refreshed")
    } catch (e) {
      toast.error("Refresh did not finish", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <HeaderActions>
      {lastRun && <span data-testid="last-run" className="hidden text-xs text-muted-foreground sm:inline">Updated {new Date(lastRun).toLocaleTimeString()}</span>}
      <ActionButton icon={RefreshIcon} label={busy ? "Refreshing..." : "Refresh"} onClick={run} disabled={busy} spin={busy} />
    </HeaderActions>
  )
}
