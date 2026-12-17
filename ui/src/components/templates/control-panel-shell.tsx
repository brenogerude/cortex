import { useEffect, useState } from "react"
import { Link, NavLink, Outlet, useLocation, useSearchParams } from "react-router-dom"
import {
  Icon,
  ArrowLeftIcon,
  DashboardSpeedIcon,
  MenuIcon,
  SidebarCloseIcon,
  SidebarOpenIcon,
} from "@/lib/icons"

import { Button } from "@/components/ui/button"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { TopBarActions } from "@/components/molecules/top-bar-actions"
import { AppFrame } from "@/components/templates/app-frame"
import { useNode } from "@/hooks/use-node"
import { useTelemetry } from "@/hooks/telemetry-context"
import { clusterHealth } from "@/lib/cluster-health"
import { useNodes } from "@/hooks/use-nodes"
import { useAttention } from "@/hooks/use-attention"
import { useNodeState } from "@/hooks/use-node-state"
import { HeaderActionsSlot } from "@/components/molecules/header-actions"
import { NodeSelector } from "@/components/molecules/node-selector"
import { setCoreNode, setTargetNode } from "@/lib/api"
import { ModuleRequired } from "@/components/molecules/module-required"
import { SECTIONS } from "@/lib/sections"
import { instanceParam, MODULES, navEntry, type NavEntry, resolveSection, routeHost, SECTION_CAPABILITY, SECTION_SCOPE, sectionHosts, sectionPlace } from "@/lib/node"
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet"
import { cn } from "@/lib/utils"
import type { NodeInfo, NodeSummary, State } from "@/lib/types"


// WIDE sections are canvases: they take the full content width instead of
// the centered column every other section uses, tables included.
const WIDE = new Set(["topology"])

// SectionNav is the list of sections, shared by the desktop rail and the
// mobile drawer. onNavigate closes the drawer after a pick. collapsed (the
// desktop rail only) keeps the glyph tiles: group headings turn into thin
// separators, labels into tooltips, and the label text stays for readers.
// A section this node does not serve is left out. A section gated behind a
// module no node runs reads "missing", one whose module is installed but
// stopped everywhere "disabled": both are greyed out and not clickable, the
// tooltip says why. A section whose core part still works without its
// module (Network: the host's own ports) stays clickable, tagged "basic".
function SectionNav({ node, onNavigate, collapsed = false, attention }: { node: NodeInfo | null; attention: string[]; onNavigate?: () => void; collapsed?: boolean }) {
  const shown = SECTIONS.filter((s) => sectionPlace(node, s.to) !== "absent")
  const groups = [...new Set(shown.map((s) => s.group))]
  return (
    <nav className="flex flex-col gap-0.5" aria-label="Control panel sections">
      {groups.map((g) => (
        <div key={g} className="flex flex-col gap-0.5">
          {collapsed ? (
            <div className="mx-auto my-2 h-px w-6 bg-line first:hidden" aria-hidden />
          ) : (
            <div className="px-2 pb-1 pt-3 text-2xs font-medium text-muted-foreground first:pt-0">{g}</div>
          )}
          {shown.filter((s) => s.group === g).map((s) => {
            const e = navEntry(node, s.to)
            if (!e.clickable) {
              return (
                <div
                  key={s.to}
                  role="link"
                  aria-disabled="true"
                  title={collapsed ? `${s.label}: ${e.hint}` : e.hint}
                  data-testid={`nav-disabled-${s.to}`}
                  className={cn("flex min-h-8 cursor-not-allowed items-center gap-2 rounded-lg py-1.5 text-sm text-foreground opacity-50 pointer-coarse:min-h-10", collapsed ? "justify-center px-0" : "px-2")}
                >
                  <span><GlyphTile icon={s.icon} hue={s.hue} size="sm" /></span>
                  <span className={cn(collapsed && "sr-only")}>{s.label}</span>
                  {!collapsed && <NavTag entry={e} />}
                </div>
              )
            }
            return (
            <NavLink
              key={s.to}
              to={s.to}
              onClick={onNavigate}
              title={collapsed ? s.label : undefined}
              className={({ isActive }) =>
                cn(
                  "relative flex min-h-8 items-center gap-2 rounded-lg py-1.5 text-sm outline-none transition-colors duration-150 ease-brand focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-10",
                  collapsed ? "justify-center px-0" : "px-2",
                  isActive
                    ? "bg-muted font-medium text-foreground before:absolute before:inset-y-1.5 before:-left-3 before:w-[3px] before:rounded-r-full before:bg-foreground"
                    : "text-foreground hover:bg-accent",
                )
              }
            >
              <GlyphTile icon={s.icon} hue={s.hue} size="sm" />
              <span className={cn(collapsed && "sr-only")}>{s.label}</span>
              {!collapsed && <NavTag entry={e} />}
              {s.to === "containers" && attention.length > 0 && (
                <span title={`Needs a look: ${attention.join(", ")}`} data-testid="nav-attention" className={cn("num rounded-md bg-danger/10 px-1.5 py-0.5 text-2xs font-medium text-danger", collapsed ? "absolute -top-1 -right-1" : "ml-auto")}>
                  {attention.length}<span className="sr-only"> need a look</span>
                </span>
              )}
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

// DegradedChip sits in the context bar of a section that fell back to the
// host baseline because its daemon is stopped (Network without
// cortex-networkd: ports, leases and the .local name only). The tooltip
// says what is missing; the link goes to the daemon's controls.
function DegradedChip({ unit, host }: { unit: string; host: string }) {
  return (
    <span
      role="status"
      data-testid="degraded-chip"
      title="Showing this host's own network only. Router, firewall and VPN controls come back when it runs."
      className="inline-flex h-7 min-w-0 max-w-full shrink items-center gap-1.5 truncate rounded-full border border-warning/25 bg-warning/5 px-2.5 text-xs text-foreground"
    >
      <span className="size-1.5 shrink-0 rounded-full bg-warning" aria-hidden />
      <span className="truncate">{unit} stopped on {host}</span>
      <Link to={SERVICES_CORTEX} className="shrink-0 rounded-md font-medium text-brand outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">Manage</Link>
    </span>
  )
}

// MasterStatus closes the sidebar: a small card, green while every linked
// host answers and amber when one does not, naming the instance this UI is
// logged in to and how many linked hosts it has. It links to Nodes;
// collapsed it is the dot alone.
// HEALTH_LOOK colors the master card by the cluster's health: green when
// all is well, orange when degraded, red when unhealthy.
const HEALTH_LOOK = {
  ok: { dot: "bg-success", card: "border-success/20 bg-success/5" },
  warn: { dot: "bg-warning", card: "border-warning/25 bg-warning/5" },
  bad: { dot: "bg-danger", card: "border-danger/25 bg-danger/5" },
} as const

// MasterStatus is the health of this Cortex at the foot of the sidebar: the
// same verdict as the Dashboard's (clusterHealth: this machine's resources
// against its thresholds plus every linked node's state), with the role and
// how many machines are linked or offline.
function MasterStatus({ node, nodes, collapsed }: { node: NodeInfo | null; nodes: NodeSummary[]; collapsed: boolean }) {
  const { snapshot } = useTelemetry()
  const health = clusterHealth(snapshot?.status, nodes)
  const selfHost = nodes.find((n) => n.self)?.host
  const linked = [...new Set(nodes.filter((n) => n.host !== selfHost).map((n) => n.host))]
  const down = linked.filter((h) => nodes.filter((n) => n.host === h).every((n) => n.state !== "online")).length
  const name = node?.hostname || "this host"
  const role = node?.role === "agent" ? "node" : "master"
  const detail = `${health.label} - ${role}${linked.length ? `, ${linked.length} linked` : ""}${down ? `, ${down} offline` : ""}`
  const why = health.down.length ? ` (not answering: ${health.down.join(", ")})` : ""
  const look = HEALTH_LOOK[health.tone]
  return (
    <Link
      to="nodes"
      title={`${name}: ${detail}${why}`}
      data-testid="master-status"
      data-health={health.tone}
      className={cn(
        "flex items-center gap-2.5 rounded-xl text-left outline-none transition-colors duration-150 ease-brand hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50",
        collapsed ? "justify-center py-2" : cn("border px-2.5 py-2", look.card),
      )}
    >
      <span className={cn("size-2 shrink-0 rounded-full", look.dot, health.tone !== "ok" && "animate-pulse")} aria-hidden />
      <span className={cn("flex min-w-0 flex-col", collapsed && "sr-only")}>
        <span className="truncate text-sm font-medium text-foreground">{name}</span>
        <span className="truncate text-2xs text-muted-foreground">{detail}</span>
      </span>
    </Link>
  )
}

// RAIL_KEY keeps the desktop sidebar collapsed or expanded across reloads.
const RAIL_KEY = "cortex.sidebar"

function loadCollapsed(): boolean {
  try {
    return localStorage.getItem(RAIL_KEY) === "collapsed"
  } catch {
    return false
  }
}

// INSTANCE is the query parameter naming the host a section shows.
const INSTANCE = "instance"

// withInstance sets or drops ?instance= and keeps every other parameter.
function withInstance(p: URLSearchParams, value: string | null): URLSearchParams {
  const next = new URLSearchParams(p)
  if (value) next.set(INSTANCE, value)
  else next.delete(INSTANCE)
  return next
}

// ControlPanelShell is the settings surface inside the shared top bar. The
// bar shows the path (Control Panel / group / section) and the same clock,
// Refresh and Log out as the Dashboard. The first card of every page names
// it: the section's tile and title, "on" the node selector, the degraded
// chip when the section fell back to its host's baseline, and the page's
// own actions at its right end. From md up a
// full-height sidebar is pinned to the left edge (collapsible to an icon
// rail, the choice kept in localStorage) with the master's status at its
// foot, and only the content scrolls, centered at a readable width unless
// the section is WIDE. Below md the sidebar moves into a
// drawer behind a menu button and the whole page scrolls.
export function ControlPanelShell({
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
  const [drawer, setDrawer] = useState(false)
  const [collapsed, setCollapsed] = useState(loadCollapsed)
  const toggleRail = () => {
    const next = !collapsed
    setCollapsed(next)
    try {
      localStorage.setItem(RAIL_KEY, next ? "collapsed" : "expanded")
    } catch {
      // blocked storage: the choice lasts this visit only
    }
  }
  const { pathname } = useLocation()
  const node = useNode()
  const section = SECTIONS.find((s) => pathname.endsWith("/" + s.to))
  const current = section?.label ?? "Control Panel"
  const place = section ? sectionPlace(node, section.to) : "local"

  // The content-level node selector: which host this section shows, named
  // in the URL as ?instance= (absent: this instance; see routeHost). The
  // navigation stays the same; only the content switches machine. On the
  // host, the section's daemon answers while it runs; else the host's own
  // baseline fills in (Network) or the page says the daemon is stopped.
  const { nodes, loaded } = useNodes()
  const attention = useAttention(nodes)
  const [params, setParams] = useSearchParams()
  const param = params.get(INSTANCE)
  const sectionKey = section?.to ?? ""
  const hosts = sectionHosts(nodes, sectionKey)
  const routed = routeHost(hosts, param, sectionKey)
  const hostKey = routed.key
  // The URL always says which host is shown: an unknown or missing name is
  // replaced by the host the section falls back to (in place, no new entry).
  useEffect(() => {
    if (hosts.length === 0 || routed.param === param) return
    setParams((p) => withInstance(p, routed.param), { replace: true })
  }, [hosts.length, routed.param, param, setParams])
  // A host-scoped section waits for the first node list, so a link naming a
  // node never mounts its page against this instance first.
  const waiting = Boolean(SECTION_SCOPE[sectionKey]) && !loaded
  const host = hosts.find((h) => h.key === hostKey) ?? null
  const resolved = host ? resolveSection(host, sectionKey) : { target: null, degraded: false, stopped: "" }
  const target = resolved.target
  // Set while rendering, before the page mounts: its first request already
  // names the node (child effects run before this component's own).
  setTargetNode(target)
  setCoreNode(host ? resolveSection(host, "users").target : null)
  useEffect(() => () => {
    setTargetNode(null)
    setCoreNode(null)
  }, [])
  const remote = target !== null && target !== "local"
  const nodeState = useNodeState(remote ? target : null)
  const shown = remote ? nodeState : state
  // The instance picker in the page card: on every host-scoped section, fixed
  // when only one machine serves it, so the page always says which one.
  const showSelector = hosts.length > 0
  // Where a page puts its own actions: the right end of the page card.
  const [actionsSlot, setActionsSlot] = useState<HTMLDivElement | null>(null)
  // Refresh in the top bar reloads the app state and remounts the page, so
  // a section that fetched its own data fetches it again.
  const [reloadKey, setReloadKey] = useState(0)
  const refresh = async () => {
    await onRefresh()
    setReloadKey((k) => k + 1)
  }
  const pick = (key: string) => {
    const h = hosts.find((x) => x.key === key)
    if (!h) return
    setParams((p) => withInstance(p, h.self ? null : instanceParam(h)))
  }
  const latency = (h: { key: string }) => {
    if (!host || h.key !== host.key || !target) return null
    const m = host.members.find((n) => n.name === target)
    return m && m.state === "online" ? m.latencyMs : null
  }
  const hostName = host ? host.hostname || host.key : ""
  const wide = WIDE.has(sectionKey)

  // body is the section content; with hosts to pick it opens inside the
  // node tabs' folder.
  const body = (
    <>
        {waiting ? null : hosts.length === 0 && (place === "unlinked" || place === "absent" || place === "stopped") ? (
          place !== "absent" && MODULES[SECTION_CAPABILITY[sectionKey] ?? ""] ? (
            <ModuleRequired module={SECTION_CAPABILITY[sectionKey]} feature={current} reason={place === "stopped" ? "stopped" : "missing"} />
          ) : (
            <RemoteNotice label={current} />
          )
        ) : host && target === null && resolved.stopped ? (
          <StoppedNotice label={current} unit={resolved.stopped} host={hostName} />
        ) : (
          <Outlet key={`${target ?? "local"}:${reloadKey}`} context={{ state: shown }} />
        )}
    </>
  )

  return (
    <AppFrame
      role={node?.role}
      crumbs={
        <>
          <span aria-hidden>/</span>
          <Link to="/control-panel" className="whitespace-nowrap rounded-md outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">Control Panel</Link>
          {section && (
            <>
              <span aria-hidden className="max-sm:hidden">/</span>
              <span className="whitespace-nowrap max-sm:hidden">{section.group}</span>
              <span aria-hidden>/</span>
              <span className="truncate text-foreground">{current}</span>
            </>
          )}
        </>
      }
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
      actions={<TopBarActions onRefresh={refresh} onLogout={onLogout} user={user} />}
    >
    <div className="flex w-full flex-1 flex-col md:h-[calc(100svh-3.5rem)] md:flex-none md:flex-row md:overflow-hidden">
      <aside
        data-testid="section-rail"
        data-collapsed={collapsed}
        className={cn(
          "hidden border-r border-line transition-[width] duration-200 ease-brand md:flex md:shrink-0 md:flex-col md:overflow-y-auto md:py-3",
          collapsed ? "md:w-15 md:px-2.5" : "md:w-60 md:px-3",
        )}
      >
        <div className={cn("mb-2 flex items-center gap-1", collapsed && "flex-col")}>
          <Link
            to="/"
            title="Dashboard"
            className={cn(
              "flex min-h-8 items-center gap-2 rounded-lg text-sm text-muted-foreground outline-none transition-colors duration-150 ease-brand hover:bg-accent hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50",
              collapsed ? "size-8 justify-center" : "flex-1 px-2",
            )}
          >
            <Icon icon={ArrowLeftIcon} size={16} />
            <span className={cn(collapsed && "sr-only")}>Dashboard</span>
          </Link>
          <Button
            variant="ghost"
            size="icon"
            aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
            title={collapsed ? "Expand sidebar" : "Collapse sidebar"}
            aria-pressed={collapsed}
            onClick={toggleRail}
            className="text-muted-foreground"
          >
            <Icon icon={collapsed ? SidebarOpenIcon : SidebarCloseIcon} size={16} />
          </Button>
        </div>
        <SectionNav node={node} attention={attention} collapsed={collapsed} />
        <div className="mt-auto pt-3">
          <MasterStatus node={node} nodes={nodes} collapsed={collapsed} />
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col md:min-h-0">
        <div className="no-scrollbar px-4 py-4 sm:px-6 sm:py-6 md:min-h-0 md:flex-1 md:overflow-y-auto">
          <div className={cn("mx-auto w-full", !wide && "max-w-[60rem]")} data-testid="section-body" data-wide={wide}>
            {/* The page card: what this page is and which machine it shows,
                with the page's own actions at its right end. On a phone the
                title shares the first line with the actions and the machine
                picker takes the full width of a line of its own under them,
                without the "on" that joins it to the title on a wide screen. */}
            <div className="surface mb-4 flex flex-wrap items-center gap-x-3 gap-y-2.5 rounded-xl px-3.5 py-3 sm:px-4" data-testid="page-card">
              <GlyphTile icon={section?.icon ?? DashboardSpeedIcon} hue={section?.hue ?? "purple"} size="md" />
              <h1 className="min-w-0 flex-1 text-lg leading-6 font-medium tracking-[-0.015em] sm:flex-none sm:truncate">{current}</h1>
              {showSelector && (
                <span className="flex min-w-0 items-center gap-2 text-sm text-muted-foreground max-sm:order-last max-sm:basis-full">
                  <span className="max-sm:hidden">on</span>
                  <NodeSelector hosts={hosts} value={hostKey} onChange={pick} latency={latency} className="max-sm:w-full max-sm:px-3" />
                </span>
              )}
              {resolved.degraded && <span className="max-sm:order-last max-sm:basis-full"><DegradedChip unit={resolved.stopped} host={hostName} /></span>}
              <div ref={setActionsSlot} className="ml-auto flex shrink-0 items-center gap-1.5 empty:hidden sm:gap-2" data-testid="page-actions" />
            </div>
            <HeaderActionsSlot.Provider value={actionsSlot}>
              {body}
            </HeaderActionsSlot.Provider>
          </div>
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
          {/* The list is longer than a phone: it scrolls on its own, to the edges. */}
          <div className="-mx-4 -mb-4 min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-4" data-testid="drawer-sections">
            <SectionNav node={node} attention={attention} onNavigate={() => setDrawer(false)} />
          </div>
        </SheetContent>
      </Sheet>
    </div>
    </AppFrame>
  )
}
