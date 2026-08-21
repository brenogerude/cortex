import { useEffect, useState } from "react"
import { Link, NavLink, Outlet, useLocation } from "react-router-dom"
import {
  Icon,
  ArrowLeftIcon,
  BackupIcon,
  DashboardSpeedIcon,
  DatabaseIcon,
  FolderSharedIcon,
  GlobalIcon,
  HardDriveIcon,
  LockIcon,
  LogoutIcon,
  MenuIcon,
  NetworkIcon,
  PackageIcon,
  SchedulerIcon,
  ServerStackIcon,
  ServicesIcon,
  ShareIcon,
  ShieldIcon,
  type IconGlyph,
} from "@/lib/icons"

import { Button } from "@/components/ui/button"
import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { PageHeader } from "@/components/molecules/page-header"
import { AppFrame } from "@/components/templates/app-frame"
import { useNode } from "@/hooks/use-node"
import { useNodes } from "@/hooks/use-nodes"
import { useNodeState } from "@/hooks/use-node-state"
import { HeaderActionsSlot } from "@/components/molecules/header-actions"
import { NodeSelector } from "@/components/molecules/node-selector"
import { setTargetNode } from "@/lib/api"
import { ModuleRequired } from "@/components/molecules/module-required"
import { MODULES, navEntry, type NavEntry, pickHost, resolveSection, SECTION_CAPABILITY, sectionHosts, sectionPlace } from "@/lib/node"
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet"
import { cn } from "@/lib/utils"
import type { NodeInfo, State } from "@/lib/types"

// SECTIONS drives the sidebar, in this exact order, under its group heading.
// `to` is relative to /control-panel. `hue` picks the section's glyph tile
// color.
const SECTIONS: { to: string; label: string; icon: IconGlyph; hue: TileHue; group: string }[] = [
  { to: "system-health", label: "System Health", icon: DashboardSpeedIcon, hue: "purple", group: "System" },
  { to: "disks", label: "Disks", icon: HardDriveIcon, hue: "ink", group: "Storage" },
  { to: "storage", label: "Storage", icon: DatabaseIcon, hue: "blue", group: "Storage" },
  { to: "shared-folder", label: "Shared Folders", icon: FolderSharedIcon, hue: "green", group: "Storage" },
  { to: "file-services", label: "File Services", icon: ShareIcon, hue: "orange", group: "Storage" },
  { to: "services", label: "Services", icon: ServicesIcon, hue: "orange", group: "Services" },
  { to: "scheduler", label: "Scheduler", icon: SchedulerIcon, hue: "purple", group: "Services" },
  { to: "backup", label: "Backup and Restore", icon: BackupIcon, hue: "green", group: "Services" },
  { to: "network", label: "Network", icon: GlobalIcon, hue: "blue", group: "Network" },
  { to: "firewall", label: "Firewall", icon: LockIcon, hue: "pink", group: "Network" },
  { to: "dependencies", label: "Dependencies", icon: PackageIcon, hue: "ink", group: "Cluster" },
  { to: "topology", label: "Topology", icon: NetworkIcon, hue: "purple", group: "Cluster" },
  { to: "nodes", label: "Nodes", icon: ServerStackIcon, hue: "blue", group: "Cluster" },
  { to: "security", label: "Security", icon: ShieldIcon, hue: "green", group: "Cluster" },
]

// SectionNav is the list of sections, shared by the desktop rail and the
// mobile drawer. onNavigate closes the drawer after a pick.
// A section this node does not serve is left out. A section gated behind a
// module no node runs reads "missing", one whose module is installed but
// stopped everywhere "disabled": both are greyed out and not clickable, the
// tooltip says why. A section whose core part still works without its
// module (Network: the host's own ports) stays clickable, tagged "basic".
function SectionNav({ node, onNavigate }: { node: NodeInfo | null; onNavigate?: () => void }) {
  const shown = SECTIONS.filter((s) => sectionPlace(node, s.to) !== "absent")
  const groups = [...new Set(shown.map((s) => s.group))]
  return (
    <nav className="flex flex-col gap-0.5" aria-label="Control panel sections">
      {groups.map((g) => (
        <div key={g} className="flex flex-col gap-0.5">
          <div className="px-2 pb-1 pt-3 text-2xs font-medium text-muted-foreground first:pt-0">{g}</div>
          {shown.filter((s) => s.group === g).map((s) => {
            const e = navEntry(node, s.to)
            if (!e.clickable) {
              return (
                <div
                  key={s.to}
                  role="link"
                  aria-disabled="true"
                  title={e.hint}
                  data-testid={`nav-disabled-${s.to}`}
                  className="flex min-h-8 cursor-not-allowed items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-foreground opacity-50 pointer-coarse:min-h-10"
                >
                  <span><GlyphTile icon={s.icon} hue={s.hue} size="sm" /></span>
                  {s.label}
                  <NavTag entry={e} />
                </div>
              )
            }
            return (
            <NavLink
              key={s.to}
              to={s.to}
              onClick={onNavigate}
              className={({ isActive }) =>
                cn(
                  "flex min-h-8 items-center gap-2 rounded-lg px-2 py-1.5 text-sm outline-none transition-colors duration-150 ease-brand focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-10",
                  isActive
                    ? "bg-muted font-medium text-foreground"
                    : "text-foreground hover:bg-accent",
                )
              }
            >
              <GlyphTile icon={s.icon} hue={s.hue} size="sm" />
              {s.label}
              <NavTag entry={e} />
            </NavLink>
            )
          })}
        </div>
      ))}
    </nav>
  )
}

function NavTag({ entry }: { entry: NavEntry }) {
  if (!entry.tag) return null
  return (
    <span className="ml-auto rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground" title={entry.hint}>
      {entry.tag.charAt(0).toUpperCase() + entry.tag.slice(1)}
    </span>
  )
}

// SERVICES_CORTEX opens Services on its Cortex tab (the daemons' controls).
const SERVICES_CORTEX = "/control-panel/services?filter=cortex"

// RemoteNotice replaces a section no daemon serves anywhere yet.
function RemoteNotice({ label }: { label: string }) {
  return (
    <div className="surface rounded-xl p-6 text-sm text-muted-foreground" data-testid="remote-notice">
      <p className="font-medium text-foreground">No daemon serves {label}</p>
      <p className="mt-1">
        Install its daemon on this host (it shows in Services &gt; Cortex) or link a node that runs it, to manage {label} from here.
      </p>
    </div>
  )
}

// StoppedNotice replaces a section whose daemon is stopped on the picked
// host and that has nothing of its own to fall back to (storage): the page
// stays calm instead of failing its requests.
function StoppedNotice({ label, unit, host }: { label: string; unit: string; host: string }) {
  return (
    <div className="surface rounded-xl p-6 text-sm text-muted-foreground" data-testid="stopped-notice">
      <p className="font-medium text-foreground">{unit} is stopped on {host}</p>
      <p className="mt-1">
        {label} comes back as soon as it runs again. What it set up on the host keeps working meanwhile.
      </p>
      <Link to={SERVICES_CORTEX} className="mt-3 inline-flex rounded-md text-sm font-medium text-brand outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">
        Manage it in Services &gt; Cortex
      </Link>
    </div>
  )
}

// DegradedBanner tops a section that fell back to the host baseline because
// its daemon is stopped (Network without cortex-networkd: ports, leases and
// the .local name only).
function DegradedBanner({ unit, host }: { unit: string; host: string }) {
  return (
    <div className="mb-4 rounded-xl border border-warning/25 bg-warning/5 px-3 py-2.5 text-sm text-foreground" role="status" data-testid="degraded-banner">
      {unit} is stopped on {host}: showing this host's own network only. Router, firewall and VPN controls come back when it runs.{" "}
      <Link to={SERVICES_CORTEX} className="rounded-md font-medium text-brand outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">Services &gt; Cortex</Link>
    </div>
  )
}

// PICKS_KEY keeps each section's node pick across reloads (a convenience:
// without storage every section starts on the master's own node).
const PICKS_KEY = "cortex.nodePicks"

function loadPicks(): Record<string, string> {
  try {
    return JSON.parse(localStorage.getItem(PICKS_KEY) ?? "{}") as Record<string, string>
  } catch {
    return {}
  }
}

function savePicks(p: Record<string, string>) {
  try {
    localStorage.setItem(PICKS_KEY, JSON.stringify(p))
  } catch {
    // private window or blocked storage: the pick lasts this visit only
  }
}

// ControlPanelShell is the settings surface inside the shared top bar: a
// grouped section sidebar plus a routed content region opened by a page
// header. From md up the sidebar sits on the left and only the content
// scrolls; below md the sidebar moves into a drawer behind a menu button and
// the whole page scrolls, so a phone gets the full width for content.
export function ControlPanelShell({
  state,
  onLogout,
  user,
}: {
  state: State | null
  onLogout: () => Promise<void>
  user?: string | null
}) {
  const [drawer, setDrawer] = useState(false)
  const { pathname } = useLocation()
  const node = useNode()
  const section = SECTIONS.find((s) => pathname.endsWith("/" + s.to))
  const current = section?.label ?? "Control Panel"
  const place = section ? sectionPlace(node, section.to) : "local"

  // The content-level node selector: which host this section shows. The
  // navigation stays the same; only the content switches machine. On the
  // host, the section's daemon answers while it runs; else the host's own
  // baseline fills in (Network) or the page says the daemon is stopped.
  const { nodes } = useNodes()
  const [picks, setPicks] = useState(loadPicks)
  const sectionKey = section?.to ?? ""
  const hosts = sectionHosts(nodes, sectionKey)
  const hostKey = pickHost(hosts, picks[sectionKey] ?? null, sectionKey)
  const host = hosts.find((h) => h.key === hostKey) ?? null
  const resolved = host ? resolveSection(host, sectionKey) : { target: null, degraded: false, stopped: "" }
  const target = resolved.target
  // Set while rendering, before the page mounts: its first request already
  // names the node (child effects run before this component's own).
  setTargetNode(target)
  useEffect(() => () => setTargetNode(null), [])
  const remote = target !== null && target !== "local"
  const nodeState = useNodeState(remote ? target : null)
  const shown = remote ? nodeState : state
  // The instance picker beside the title: on every host-scoped section, fixed
  // when only one machine serves it, so the page always says which one.
  const showSelector = hosts.length > 0
  // Where a page puts its own actions (Refresh): the header's right edge.
  const [actionsSlot, setActionsSlot] = useState<HTMLDivElement | null>(null)
  const pick = (key: string) => {
    if (!section) return
    const next = { ...picks, [section.to]: key }
    setPicks(next)
    savePicks(next)
  }
  const latency = (h: { key: string }) => {
    if (!host || h.key !== host.key || !target) return null
    const m = host.members.find((n) => n.name === target)
    return m && m.state === "online" ? m.latencyMs : null
  }
  const hostName = host ? host.hostname || host.key : ""

  // body is the section content; with hosts to pick it opens inside the
  // node tabs' folder.
  const body = (
    <>
        {resolved.degraded && <DegradedBanner unit={resolved.stopped} host={hostName} />}
        {hosts.length === 0 && (place === "unlinked" || place === "absent" || place === "stopped") ? (
          place !== "absent" && MODULES[SECTION_CAPABILITY[sectionKey] ?? ""] ? (
            <ModuleRequired module={SECTION_CAPABILITY[sectionKey]} feature={current} reason={place === "stopped" ? "stopped" : "missing"} />
          ) : (
            <RemoteNotice label={current} />
          )
        ) : host && target === null && resolved.stopped ? (
          <StoppedNotice label={current} unit={resolved.stopped} host={hostName} />
        ) : (
          <Outlet key={target ?? "local"} context={{ state: shown }} />
        )}
    </>
  )

  return (
    <AppFrame
      role={node?.role}
      leading={
        <Button
          variant="ghost"
          size="icon"
          className="md:hidden"
          aria-label="Open sections"
          onClick={() => setDrawer(true)}
        >
          <Icon icon={MenuIcon} size={18} />
        </Button>
      }
      actions={
        <Button
          variant="ghost"
          size="icon"
          aria-label={user ? `Log out ${user}` : "Log out"}
          title={user ? `Log out ${user}` : "Log out"}
          onClick={() => void onLogout()}
        >
          <Icon icon={LogoutIcon} size={18} />
        </Button>
      }
    >
    <div className="mx-auto flex w-full max-w-7xl flex-1 flex-col md:h-[calc(100svh-3.5rem)] md:flex-row md:overflow-hidden">
      <aside className="hidden border-r border-line md:block md:w-60 md:shrink-0 md:overflow-y-auto md:px-3 md:py-5">
        <SectionNav node={node} />
      </aside>

      <div className="flex min-w-0 flex-1 flex-col px-4 py-6 sm:px-8 md:min-h-0 md:py-8">
        <PageHeader
          icon={section?.icon ?? DashboardSpeedIcon}
          hue={section?.hue ?? "purple"}
          title={current}
          aside={showSelector && <NodeSelector hosts={hosts} value={hostKey} onChange={pick} latency={latency} />}
          actions={<div ref={setActionsSlot} className="flex items-center gap-2" />}
          className="mb-5 md:mb-6"
        />
        <div className="no-scrollbar pb-2 md:min-h-0 md:flex-1 md:overflow-y-auto">
          <HeaderActionsSlot.Provider value={actionsSlot}>
            {body}
          </HeaderActionsSlot.Provider>
        </div>
      </div>

      <Sheet open={drawer} onOpenChange={setDrawer}>
        <SheetContent side="left" className="surface w-72 gap-3 p-4">
          <SheetTitle className="text-base">Control Panel</SheetTitle>
          <Link
            to="/"
            onClick={() => setDrawer(false)}
            className="inline-flex min-h-10 items-center gap-1.5 rounded-lg text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
          >
            <Icon icon={ArrowLeftIcon} size={16} />
            Dashboard
          </Link>
          <SectionNav node={node} onNavigate={() => setDrawer(false)} />
        </SheetContent>
      </Sheet>
    </div>
    </AppFrame>
  )
}
