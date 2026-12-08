import { useState } from "react"

import { UtcClock } from "@/components/atoms/utc-clock"
import { Button } from "@/components/ui/button"
import { Icon, LogoutIcon, RefreshIcon } from "@/lib/icons"
import { cn } from "@/lib/utils"

// TopBarActions is the right end of the top bar on every screen: the UTC
// clock, Refresh and Log out. Refresh keeps its spin visible briefly so the
// tap feels answered even when the reload is instant.
export function TopBarActions({
  onRefresh,
  onLogout,
  user,
}: {
  onRefresh: () => Promise<void>
  onLogout: () => Promise<void>
  user?: string | null
}) {
  const [spinning, setSpinning] = useState(false)

  async function refresh() {
    setSpinning(true)
    await onRefresh().catch(() => {})
    setTimeout(() => setSpinning(false), 500)
  }

  return (
    <>
      <UtcClock />
      <Button
        variant="default"
        className="max-sm:size-8 max-sm:px-0 max-sm:pointer-coarse:size-10"
        aria-label="Refresh"
        onClick={refresh}
        disabled={spinning}
      >
        <Icon icon={RefreshIcon} size={16} className={cn(spinning && "animate-spin")} />
        <span className="hidden sm:inline">Refresh</span>
      </Button>
      <Button
        variant="ghost"
        size="icon"
        aria-label={user ? `Log out ${user}` : "Log out"}
        title={user ? `Log out ${user}` : "Log out"}
        onClick={() => void onLogout()}
      >
        <Icon icon={LogoutIcon} size={18} />
      </Button>
    </>
  )
}
