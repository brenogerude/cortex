import { Link } from "react-router-dom"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { StatusDot } from "@/components/atoms/status-dot"
import { buttonVariants } from "@/components/ui/button"
import { DashboardFooter } from "@/components/molecules/dashboard-footer"
import { MachineCard } from "@/components/molecules/machine-card"
import { SectionHead } from "@/components/molecules/section-head"
import { TopBarActions } from "@/components/molecules/top-bar-actions"
import { VolumeRow } from "@/components/molecules/volume-row"
import { DateCard } from "@/components/organisms/date-card"
import { AppFrame } from "@/components/templates/app-frame"
import { useTelemetry } from "@/hooks/telemetry-context"
import { useNode } from "@/hooks/use-node"
import { useNodes } from "@/hooks/use-nodes"
import { clusterHealth } from "@/lib/cluster-health"
import { formatBytes } from "@/lib/format"
import { DatabaseIcon, Icon, ServerStackIcon, SettingsIcon } from "@/lib/icons"
import { instances, storageInstance } from "@/lib/node"
import { headline, machineReading, storageTotals } from "@/lib/overview"
import type { CardSlot, FilesystemsData, State } from "@/lib/types"
import { cn } from "@/lib/utils"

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

// Machine grid columns by count: one machine spans the row, two split it,
// three or more sit three across on wide screens.
const MACHINE_COLS = ["", "", "md:grid-cols-2", "md:grid-cols-2 xl:grid-cols-3"]

// Dashboard is the signed-in surface. The hero says in one sentence how the
// cluster is, over a strip of its totals; then every machine as an
// instrument card with live dials, read from the telemetry and cluster data
// the page already has (no stream per machine: the server speaks HTTP/1.1
// and the browser allows six connections per origin); then the storage
// volumes beside the clock and calendar.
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
  const node = useNode()
  const hostname = node?.hostname || "Cortex"
  const { snapshot, histories } = useTelemetry()
  const { nodes } = useNodes()
  const health = clusterHealth(snapshot?.status, nodes)
  const machines = instances(nodes, hostname)
  const storageHost = storageInstance(nodes, hostname)
  const fss = (cards.filesystems?.data as FilesystemsData | undefined)?.filesystems ?? []
  const totals = storageTotals(fss)
  const online = machines.filter((m) => m.online).length
  const services = nodes.filter((n) => !n.simulated)
  const servicesUp = services.length - health.down.length

  return (
    <AppFrame
      role={node?.role}
      actions={<TopBarActions onRefresh={onRefresh} onLogout={onLogout} user={user} />}
    >
      <div className="mx-auto flex w-full max-w-7xl flex-1 flex-col gap-4 px-4 pb-16 pt-8 sm:px-6 sm:pt-12">
        <section className="surface rounded-2xl px-5 py-6 sm:px-8 sm:py-7" data-testid="dashboard-hero">
          <div className="flex items-start gap-4">
            <GlyphTile icon={ServerStackIcon} hue="purple" size="lg" className="mt-1" />
            <div className="min-w-0 flex-1">
              <p className="flex items-center gap-2 text-sm text-muted-foreground">
                {snapshot && <StatusDot tone={totals.failing.length ? "bad" : health.tone} pulse={health.tone === "ok" && !totals.failing.length} halo={false} className="size-1.5" />}
                {hostname}
              </p>
              <h1 className="mt-1 text-balance text-3xl leading-tight font-semibold tracking-tight text-foreground sm:text-4xl" data-testid="dashboard-headline">
                {headline(health, Boolean(snapshot), totals.failing)}
              </h1>
            </div>
            <Link
              to="/control-panel"
              aria-label="Control Panel"
              title="Control Panel"
              className={buttonVariants({ variant: "outline", size: "icon-lg" })}
            >
              <Icon icon={SettingsIcon} size={18} />
            </Link>
          </div>

          <FigureStrip className="mt-6 border-t border-line pt-5" >
            <Figure label="Machines" value={`${online} of ${machines.length}`} sub="online" tone={online < machines.length ? "bad" : "ok"} testId="hero-machines" />
            <Figure label="Services" value={services.length ? `${servicesUp} of ${services.length}` : "-"} sub="answering" tone={health.down.length ? "warn" : "ok"} testId="hero-services" />
            <Figure label="Volumes" value={fss.length} sub={totals.failing.length ? `${totals.failing.length} with errors` : "no errors"} tone={totals.failing.length ? "bad" : "ok"} testId="hero-volumes" />
            <Figure label="Storage used" value={formatBytes(totals.used)} sub={`of ${formatBytes(totals.total)}`} testId="hero-storage" />
          </FigureStrip>
        </section>

        <ul id="zone-resources" className={cn("grid gap-4", MACHINE_COLS[Math.min(machines.length, 3)])} data-testid="machine-grid">
          {machines.map((m) => (
            <MachineCard
              key={m.key}
              inst={m}
              self={m.node === null && machines.length > 1}
              reading={machineReading(m, nodes, snapshot)}
              history={m.node === null ? histories?.cpu : undefined}
            />
          ))}
        </ul>

        <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <Panel id="zone-storage" className="flex flex-col gap-4" data-testid="dashboard-storage">
            <SectionHead
              icon={DatabaseIcon}
              hue="blue"
              title="Storage"
              sub={storageHost ? `${fss.length} volume${fss.length === 1 ? "" : "s"} on ${storageHost.name}` : "No machine has storage"}
            />
            {fss.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">No volumes reported yet.</p>
            ) : (
              <ul className="divide-y divide-line">
                {fss.map((f) => <VolumeRow key={f.mount} fs={f} />)}
              </ul>
            )}
          </Panel>
          <DateCard />
        </div>

        <DashboardFooter slot={stalestSlot(cards)} />
      </div>
    </AppFrame>
  )
}
