import { Link } from "react-router-dom"
import { Icon, ServerStackIcon, SettingsIcon } from "@/lib/icons"

import { buttonVariants } from "@/components/ui/button"
import { StatusBadge } from "@/components/atoms/status-badge"
import { PageHeader } from "@/components/molecules/page-header"
import { AppFrame } from "@/components/templates/app-frame"
import { TopBarActions } from "@/components/molecules/top-bar-actions"
import { DashboardFooter } from "@/components/molecules/dashboard-footer"
import { ResourcesCard } from "@/components/organisms/resources-card"
import { StorageOverviewCard } from "@/components/organisms/storage-overview-card"
import { DateCard } from "@/components/organisms/date-card"
import { useNode } from "@/hooks/use-node"
import { useNodes } from "@/hooks/use-nodes"
import { clusterHealth } from "@/lib/cluster-health"
import { instances, storageInstance } from "@/lib/node"
import { useTelemetry } from "@/hooks/telemetry-context"
import { formatUptime } from "@/lib/format"
import type { CardSlot, State } from "@/lib/types"

// stalestSlot picks the slot that speaks for the whole page: an errored one
// first, else the OLDEST lastRun. The page is only as fresh as its stalest
// card, so reporting the newest would overstate it. Returns undefined only
// when no card has reported yet.
function stalestSlot(cards: State["cards"]): CardSlot | undefined {
  const slots = Object.values(cards)
  return (
    slots.find((s) => s.lastErr) ??
    slots.reduce<CardSlot | undefined>(
      (worst, s) => (!worst || s.lastRun < worst.lastRun ? s : worst),
      undefined,
    )
  )
}

// Dashboard is the signed-in surface: the shared top bar, a page header with
// the hostname and live status chips, then the clock and calendar beside the
// resources card (one machine of the cluster at a time, a third and two
// thirds wide), then the storage overview tagged with the machine it comes
// from.
export function Dashboard({
  state,
  onRefresh,
  onLogout,
  user,
}: {
  state: State | null
  onRefresh: () => Promise<void>
  onLogout: () => Promise<void>
  user?: string | null
}) {
  const cards = state?.cards ?? {}
  // The machine's real hostname, as this Cortex reads it (GET /api/node).
  const node = useNode()
  const hostname = node?.hostname || "Cortex"
  const { snapshot } = useTelemetry()
  const { nodes } = useNodes()
  const health = clusterHealth(snapshot?.status, nodes)
  const machines = instances(nodes, hostname)
  const storageHost = storageInstance(nodes, hostname)

  return (
    <AppFrame
      role={node?.role}
      actions={<TopBarActions onRefresh={onRefresh} onLogout={onLogout} user={user} />}
    >
      <div className="mx-auto flex w-full max-w-7xl flex-1 flex-col gap-4 px-4 pb-16 pt-8 sm:px-6 sm:pt-12">
        <PageHeader
          icon={ServerStackIcon}
          hue="purple"
          eyebrow="Overview"
          title={hostname}
          chips={
            <>
              {snapshot && (
                <StatusBadge tone={health.tone} pulse={health.tone === "ok"} title={health.down.length > 0 ? `Not answering: ${health.down.join(", ")}` : undefined}>
                  {health.label}
                </StatusBadge>
              )}
              {snapshot && (
                <StatusBadge tone="idle">Up {formatUptime(snapshot.uptimeSec)}</StatusBadge>
              )}
            </>
          }
          actions={
            <Link
              to="/control-panel"
              aria-label="Control Panel"
              title="Control Panel"
              className={buttonVariants({ variant: "outline", size: "icon-lg" })}
            >
              <Icon icon={SettingsIcon} size={18} />
            </Link>
          }
          className="mb-4"
        />

        <div id="zone-resources" className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
          <DateCard />
          <ResourcesCard instances={machines} />
        </div>

        <div id="zone-storage">
          <StorageOverviewCard slot={cards.filesystems} host={storageHost} />
        </div>

        <DashboardFooter slot={stalestSlot(cards)} />
      </div>
    </AppFrame>
  )
}
