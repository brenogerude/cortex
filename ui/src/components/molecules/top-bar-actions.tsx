import { useState } from "react"

import { UtcClock } from "@/components/atoms/utc-clock"
import { ActionButton } from "@/components/molecules/action-button"
import { ThemeMenu } from "@/components/molecules/theme-menu"
import { Button } from "@/components/ui/button"
import { Icon, LogoutIcon, RefreshIcon } from "@/lib/icons"

// TopBarActions is the right end of the top bar on every screen: the UTC
// clock, Refresh, the theme and Log out, all outlined: none is a page's main action. Refresh keeps its spin visible briefly so the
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
      <ActionButton icon={RefreshIcon} label="Refresh" onClick={refresh} disabled={spinning} spin={spinning} />
      <ThemeMenu />
      <Button
        variant="outline"
        size="icon"
        className="rounded-lg"
        aria-label={user ? `Log out ${user}` : "Log out"}
        title={user ? `Log out ${user}` : "Log out"}
        onClick={() => void onLogout()}
      >
        <Icon icon={LogoutIcon} size={15} />
      </Button>
    </>
  )
}
