import { useEffect, useRef, useState, type ReactNode } from "react"
import { Link, useSearchParams } from "react-router-dom"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { ActionButton } from "@/components/molecules/action-button"
import { ContainerRow, StackRow } from "@/components/molecules/container-row"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { ContainerSheet, StackSheet } from "@/components/organisms/container-sheets"
import { ThingsTab, UpdatesBar } from "@/components/organisms/container-things"
import { MoveSheet, MovesPanel } from "@/components/organisms/move-view"
import { AdoptContainerSheet, PortainerSheet } from "@/components/organisms/stack-import"
import { StackMoveSheet } from "@/components/organisms/stack-move"
import { NewStackSheet } from "@/components/organisms/stack-sheets"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useContainers } from "@/hooks/use-containers"
import { useMoves } from "@/hooks/use-moves"
import { UsageContext } from "@/hooks/use-usage"
import { getTargetNode } from "@/lib/api"
import { CONTAINER_FILTERS, filterContainers, stackViews, type ContainerFilter, type StackView } from "@/lib/containers"
import { paginate } from "@/lib/health"
import { AlertIcon, ContainerIcon, DownloadIcon, Icon, LoadingIcon, PlusIcon, RefreshIcon, StackIcon } from "@/lib/icons"
import type { Container, ContainerEngine, ContainersData, MoveWhat } from "@/lib/types"
import { cn } from "@/lib/utils"

// PAGE_SIZE is how many rows one page of a list shows.
const PAGE_SIZE = 10

const TABS = [
  { key: "stacks", label: "Stacks" },
  { key: "containers", label: "Containers" },
  { key: "images", label: "Images" },
  { key: "volumes", label: "Volumes" },
  { key: "networks", label: "Networks" },
] as const
type TabKey = (typeof TABS)[number]["key"]

const LINK = "rounded-md font-medium text-brand outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"

// EngineNotice stands in for the lists while Docker cannot be read, and says
// what to do about it.
function EngineNotice({ engine }: { engine: ContainerEngine }) {
  const say: Record<string, { title: string; body: ReactNode }> = {
    missing: {
      title: "Docker is not installed here",
      body: <>Install it on the <Link className={LINK} to="/control-panel/dependencies">Dependencies page</Link>; this page fills in by itself.</>,
    },
    stopped: {
      title: "Docker is stopped",
      body: <>No container runs until it starts. Start the docker service on the <Link className={LINK} to="/control-panel/services">Background Services page</Link>.</>,
    },
    denied: {
      title: "Cortex cannot open Docker's socket",
      body: engine.error ? "Its user could not be given access." : "Its user is being given access; this takes a few seconds.",
    },
  }
  const s = say[engine.state]
  return (
    <Panel className="text-sm text-muted-foreground" data-testid="engine-notice">
      <p className="font-medium text-foreground">{s?.title ?? `Docker is ${engine.state}`}</p>
      {s && <p className="mt-1">{s.body}</p>}
      {engine.error && <p className="mt-2 font-mono text-xs break-all">{engine.error}</p>}
    </Panel>
  )
}

function Summary({ data, stacks }: { data: ContainersData; stacks: StackView[] }) {
  const running = data.containers.filter((c) => c.state === "running").length
  const look = data.containers.filter((c) => c.attention).length
  const ports = data.containers.reduce((n, c) => n + c.ports.length, 0)
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="containers-summary">
      <FigureStrip>
        <Figure label="Running" value={String(running)} sub={`of ${data.containers.length} container${data.containers.length === 1 ? "" : "s"}`} />
        <Figure label="Needs a look" value={String(look)} sub={look ? "see below" : "none"} tone={look ? "bad" : "ok"} />
        <Figure label="Stacks" value={String(stacks.length)} sub={`${ports} published port${ports === 1 ? "" : "s"}`} />
        <Figure label="Docker" value={data.engine.version ?? "-"} sub="engine version" />
      </FigureStrip>
    </div>
  )
}

// Block is one titled, paginated list of the page.
function Block<T>({ title, sub, icon, hue, rows, row, testId }: {
  title: string
  sub?: string
  icon: typeof StackIcon
  hue: "blue" | "orange" | "ink"
  rows: T[]
  row: (r: T) => ReactNode
  testId: string
}) {
  const [page, setPage] = useState(0)
  const view = paginate(rows, page, PAGE_SIZE)
  return (
    <Panel className="flex flex-col gap-3" data-testid={testId}>
      <SectionHead icon={icon} hue={hue} title={title} sub={sub} />
      <ul className="divide-y divide-line well p-0">{view.rows.map(row)}</ul>
      <Pager view={view} total={rows.length} onPage={setPage} />
    </Panel>
  )
}

// ContainersTab lists every container, with search and the state filter.
function ContainersTab({ list, onOpen }: { list: Container[]; onOpen: (name: string) => void }) {
  const [query, setQuery] = useState("")
  const [filter, setFilter] = useState<ContainerFilter>("all")
  const [page, setPage] = useState(0)
  const rows = filterContainers(list, query, filter)
  const view = paginate(rows, page, PAGE_SIZE)
  return (
    <Panel className="flex flex-col gap-3" data-testid="containers-list">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Input
          aria-label="Search containers"
          placeholder="Name, image, stack or port"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            setPage(0)
          }}
          className="rounded-lg sm:max-w-xs"
        />
        <div className="no-scrollbar flex gap-1 overflow-x-auto" role="group" aria-label="Filter containers">
          {CONTAINER_FILTERS.map((f) => (
            <Button
              key={f.key}
              size="sm"
              variant={filter === f.key ? "secondary" : "ghost"}
              className="shrink-0 rounded-lg"
              aria-pressed={filter === f.key}
              onClick={() => {
                setFilter(f.key)
                setPage(0)
              }}
            >
              {f.label}
              <span className="num text-2xs text-muted-foreground">{filterContainers(list, "", f.key).length}</span>
            </Button>
          ))}
        </div>
      </div>
      {rows.length === 0 ? (
        <p className="py-6 text-center text-sm text-muted-foreground">{list.length === 0 ? "No container on this machine." : "No container matches."}</p>
      ) : (
        <ul className="divide-y divide-line well p-0">
          {view.rows.map((c) => <ContainerRow key={c.id} c={c} showStack onOpen={() => onOpen(c.name)} />)}
        </ul>
      )}
      <Pager view={view} total={rows.length} onPage={setPage} testId="containers-pager" />
    </Panel>
  )
}

function StacksTab({ data, stacks, onStack, onContainer }: {
  data: ContainersData
  stacks: StackView[]
  onStack: (name: string) => void
  onContainer: (name: string) => void
}) {
  const look = data.containers.filter((c) => c.attention)
  const alone = data.containers.filter((c) => !c.stack)
  return (
    <>
      <Summary data={data} stacks={stacks} />
      {look.length > 0 && (
        <Block title="Needs a look" icon={AlertIcon} hue="orange" rows={look} testId="needs-a-look"
          row={(c) => <ContainerRow key={c.id} c={c} showStack onOpen={() => onContainer(c.name)} />} />
      )}
      {stacks.length > 0 && (
        <Block title="Stacks" sub="Grouped by their Compose project" icon={StackIcon} hue="blue" rows={stacks} testId="stacks"
          row={(s) => <StackRow key={s.name} s={s} onOpen={() => onStack(s.name)} />} />
      )}
      {alone.length > 0 && (
        <Block title="Standalone containers" sub="Not part of a stack" icon={ContainerIcon} hue="ink" rows={alone} testId="standalone"
          row={(c) => <ContainerRow key={c.id} c={c} onOpen={() => onContainer(c.name)} />} />
      )}
      {data.containers.length === 0 && stacks.length === 0 && <Panel className="text-sm text-muted-foreground">No container on this machine.</Panel>}
    </>
  )
}

// ContainersPage shows what runs in Docker on the picked machine, live: its
// stacks and its containers, each with its full record and its controls in a
// side sheet. ?tab= keeps the open tab. A sheet is held by name, not id, so
// it stays open when Compose replaces the container.
export function ContainersPage() {
  const { data, usage, error, loading, load } = useContainers()
  const [params, setParams] = useSearchParams()
  const tab: TabKey = TABS.find((t) => t.key === params.get("tab"))?.key ?? "stacks"
  // On a phone the open tab may be beside the screen.
  const tabs = useRef<HTMLDivElement>(null)
  const shown = data?.engine.state === "running"
  useEffect(() => {
    tabs.current?.querySelector(`[data-tab=${tab}]`)?.scrollIntoView?.({ block: "nearest", inline: "nearest" })
  }, [tab, shown])
  const [stack, setStack] = useState("")
  const [container, setContainer] = useState("")
  const [adding, setAdding] = useState(false)
  const [importing, setImporting] = useState(false)
  const [adopting, setAdopting] = useState<Container | null>(null)
  const { moves, reload: reloadMoves } = useMoves()
  const [moving, setMoving] = useState<{ what: MoveWhat; title: string } | null>(null)
  const [move, setMove] = useState("")
  const here = moves?.machines.find((m) => m.name === getTargetNode())
  const canMove = Boolean(here && moves && moves.machines.length > 1)
  const openMove = moves?.moves.find((m) => m.id === move)

  const pickTab = (key: TabKey) =>
    setParams((p) => {
      const next = new URLSearchParams(p)
      if (key === "stacks") next.delete("tab")
      else next.set("tab", key)
      return next
    }, { replace: true })
  const close = () => {
    setStack("")
    setContainer("")
  }

  const stacks = data ? stackViews(data) : []
  const openStack = stacks.find((s) => s.name === stack)
  const openContainer = data?.containers.find((c) => c.name === container)
  const count: Partial<Record<TabKey, number>> = { stacks: stacks.length, containers: data?.containers.length ?? 0 }

  return (
    <UsageContext value={usage}>
    <div className="flex flex-col gap-4">
      <HeaderActions>
        {data?.engine.state === "running" && (stacks.some((s) => s.portainer) || data.containers.some((c) => c.image.includes("portainer/portainer"))) && (
          <ActionButton icon={DownloadIcon} label="Import from Portainer" aria-label="Import from Portainer" onClick={() => setImporting(true)} />
        )}
        {data?.engine.state === "running" && <ActionButton icon={PlusIcon} label="New stack" aria-label="New stack" onClick={() => setAdding(true)} />}
        <ActionButton icon={RefreshIcon} label="Refresh" aria-label="Refresh containers" onClick={load} disabled={loading} spin={loading} />
      </HeaderActions>
      {error && data && (
        <p className="rounded-lg bg-warning/10 px-3.5 py-2.5 text-sm text-warning" role="status">Showing the last known state: {error}</p>
      )}
      {!data ? (
        error ? (
          <Panel className="text-sm text-danger">Could not load containers: {error}</Panel>
        ) : (
          <Panel className="flex items-center justify-center text-muted-foreground">
            <Icon icon={LoadingIcon} size={22} className="animate-spin" />
          </Panel>
        )
      ) : data.engine.state !== "running" ? (
        <EngineNotice engine={data.engine} />
      ) : (
        <>
          {data.engine.error && <p className="text-sm text-danger" role="alert">Docker did not list its containers: {data.engine.error}</p>}
          <div ref={tabs} className="no-scrollbar flex gap-1 overflow-x-auto" role="tablist" aria-label="Containers views">
            {TABS.map((t) => (
              <Button
                key={t.key}
                role="tab"
                size="sm"
                variant={tab === t.key ? "secondary" : "ghost"}
                className={cn("shrink-0 rounded-lg", tab !== t.key && "text-muted-foreground")}
                aria-selected={tab === t.key}
                data-tab={t.key}
                onClick={() => pickTab(t.key)}
              >
                {t.label} <span className="num text-2xs text-muted-foreground">{count[t.key]}</span>
              </Button>
            ))}
          </div>
          {tab === "stacks" && (
            <MovesPanel
              moves={here && moves ? moves.moves.filter((m) => m.from === here.name || m.to === here.name) : []}
              onOpen={setMove}
            />
          )}
          {tab === "stacks" ? (
            <StacksTab data={data} stacks={stacks} onStack={setStack} onContainer={setContainer} />
          ) : tab === "containers" ? (
            <ContainersTab list={data.containers} onOpen={setContainer} />
          ) : (
            <>
              {tab === "images" && <UpdatesBar data={data} />}
              <ThingsTab key={tab} kind={tab} at={data.containers.map((c) => c.id).join()} />
            </>
          )}
        </>
      )}
      {openMove ? (
        <MoveSheet m={openMove} onChange={reloadMoves} onClose={() => setMove("")} />
      ) : moving && here && moves ? (
        <StackMoveSheet
          what={moving.what}
          title={moving.title}
          from={here}
          machines={moves.machines}
          onClose={() => setMoving(null)}
          onStarted={(m) => {
            setMoving(null)
            close()
            setMove(m.id)
            void reloadMoves()
          }}
        />
      ) : adding ? (
        <NewStackSheet
          onClose={() => setAdding(false)}
          onOpen={(name) => {
            setAdding(false)
            setStack(name)
          }}
        />
      ) : importing ? (
        <PortainerSheet all={data?.containers ?? []} onClose={() => setImporting(false)} />
      ) : adopting ? (
        <AdoptContainerSheet
          c={adopting}
          onClose={() => setAdopting(null)}
          onOpen={(name) => {
            setAdopting(null)
            close()
            setStack(name)
          }}
        />
      ) : openContainer ? (
        <ContainerSheet key={openContainer.name} c={openContainer} all={data?.containers ?? []} onBack={openStack && (() => setContainer(""))} onAdopt={() => setAdopting(openContainer)} onClose={close}
          onMove={canMove ? () => setMoving({ what: openContainer.stack ? { stack: openContainer.stack, service: openContainer.service ? [openContainer.service] : undefined } : { container: openContainer.id }, title: openContainer.name }) : undefined} />
      ) : (
        openStack && <StackSheet key={openStack.name} stack={openStack} onOpen={setContainer} onClose={close} onMove={canMove ? () => setMoving({ what: { stack: openStack.name }, title: openStack.name }) : undefined} />
      )}
    </div>
    </UsageContext>
  )
}
