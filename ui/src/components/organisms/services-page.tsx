import { useCallback, useEffect, useState } from "react"
import { useSearchParams } from "react-router-dom"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { Pager } from "@/components/molecules/pager"
import { ServiceRow } from "@/components/molecules/service-row"
import { ServiceCreateDialog } from "@/components/organisms/service-create-dialog"
import { ServiceDetailSheet } from "@/components/organisms/service-detail-sheet"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { deleteService, getServices, serviceAction, ServicesError } from "@/lib/api"
import { Icon, LoadingIcon, PlusIcon, RefreshIcon } from "@/lib/icons"
import { paginate } from "@/lib/health"
import { filterServices, SERVICE_FILTERS, type ServiceFilter } from "@/lib/services"
import { toast } from "@/lib/toast"
import { cn } from "@/lib/utils"
import type { ServiceAction, ServicesData, SystemService } from "@/lib/types"

// PAGE_SIZE is how many units one page of the list shows.
const PAGE_SIZE = 10

type Pending = { svc: SystemService; action: ServiceAction | "delete" }

// CONFIRM words the actions that can take something offline. start and
// enable run at once; these ask first.
const CONFIRM: Record<string, { title: (n: string) => string; body: string; button: string }> = {
  stop: { title: (n) => `Stop ${n}?`, body: "It stops now. If it starts at boot it comes back after the next restart.", button: "Stop" },
  restart: { title: (n) => `Restart ${n}?`, body: "It stops and starts again. Clients connected to it are dropped.", button: "Restart" },
  disable: { title: (n) => `Stop starting ${n} at boot?`, body: "It keeps running now; it just will not start after the next reboot.", button: "Disable" },
  delete: {
    title: (n) => `Remove ${n}?`,
    body: "It is stopped and disabled, and its unit file is deleted from the server. A copy of the file is kept in Cortex's backups.",
    button: "Remove service",
  },
}

// Summary is the one-line read of every unit: how many run, how many
// failed, how many start on their own.
function Summary({ list }: { list: SystemService[] }) {
  const running = list.filter((s) => s.active === "active").length
  const failed = list.filter((s) => s.active === "failed").length
  const boot = list.filter((s) => s.unitFile === "enabled").length
  const added = list.filter((s) => s.custom).length
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="services-summary">
      <FigureStrip>
        <Figure label="Running" value={String(running)} sub={`of ${list.length} services`} tone="ok" />
        <Figure label="Failed" value={String(failed)} sub={failed ? "need a look" : "none"} tone={failed ? "bad" : "ok"} />
        <Figure label="Start at boot" value={String(boot)} sub="enabled units" />
        <Figure label="Added here" value={String(added)} sub="registered on this host" />
      </FigureStrip>
    </div>
  )
}

// ServicesPage lists the systemd services on the server; each unit's start,
// stop, restart, boot and remove controls live in its side sheet, next to its
// status and unit file. Registering a new service starts here. Units the server needs (SSH, networking, systemd,
// Cortex) are shown locked: the server refuses to stop or remove them.
export function ServicesPage() {
  const [data, setData] = useState<ServicesData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [query, setQuery] = useState("")
  // page of the filtered list, 0-based; a new search or filter goes back to
  // page one.
  const [page, setPage] = useState(0)
  // ?filter=cortex opens the Cortex tab (the daemons' controls), linked
  // from a section whose daemon is stopped.
  const [params] = useSearchParams()
  const [filter, setFilter] = useState<ServiceFilter>(() =>
    SERVICE_FILTERS.some((f) => f.key === params.get("filter")) ? (params.get("filter") as ServiceFilter) : "all",
  )
  const [busy, setBusy] = useState("")
  const [pending, setPending] = useState<Pending | null>(null)
  const [creating, setCreating] = useState(false)
  const [detail, setDetail] = useState("")

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getServices())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  async function run(svc: SystemService, action: ServiceAction | "delete") {
    setBusy(svc.name)
    try {
      setData(action === "delete" ? await deleteService(svc.name) : await serviceAction(svc.name, action))
      toast.success(action === "delete" ? `Removed ${svc.name}` : `${svc.name}: ${action} done`)
      setPending(null)
    } catch (e) {
      if (e instanceof ServicesError && e.data) setData(e.data)
      toast.error(`Could not ${action} ${svc.name}`, e instanceof Error ? e.message : String(e))
      setPending(null)
    } finally {
      setBusy("")
    }
  }

  const ask = (svc: SystemService, action: ServiceAction | "delete") =>
    CONFIRM[action] ? setPending({ svc, action }) : void run(svc, action)

  const rows = data ? filterServices(data.services, query, filter) : []
  const view = paginate(rows, page, PAGE_SIZE)
  const open = data?.services.find((s) => s.name === detail)

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh services">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
        <Button className="rounded-lg" onClick={() => setCreating(true)} disabled={!data}>
          <Icon icon={PlusIcon} size={17} />
          Register
        </Button>
      </HeaderActions>

      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Input
          aria-label="Search services"
          placeholder="Search by name or description"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            setPage(0)
          }}
          className="rounded-lg sm:max-w-xs"
        />
        <div className="no-scrollbar -mx-4 flex gap-1 overflow-x-auto px-4 sm:mx-0 sm:flex-wrap sm:overflow-visible sm:px-0" role="group" aria-label="Filter services">
          {SERVICE_FILTERS.map((f) => (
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
              {data && <span className="num text-2xs text-muted-foreground">{filterServices(data.services, "", f.key).length}</span>}
            </Button>
          ))}
        </div>
      </div>

      {filter === "cortex" && (
        <p className="text-sm text-muted-foreground" data-testid="cortex-tab-hint">
          The Cortex daemons of this host. Stopping cortex-networkd or cortex-storaged leaves what they set up in place; their
          pages fall back to the host's own view, or say the daemon is stopped, until it runs again. Cortex never stops the
          process serving this page.
        </p>
      )}
      {error && !data ? (
        <Panel className="text-sm text-danger">Could not load services: {error}</Panel>
      ) : data === null ? (
        <Panel className="flex items-center justify-center text-muted-foreground">
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        </Panel>
      ) : (
        <Panel className="flex flex-col gap-4">
          <Summary list={data.services} />
          {rows.length === 0 ? (
            <p className="py-6 text-center text-sm text-muted-foreground">No service matches.</p>
          ) : (
            <ul className="divide-y divide-line well p-0">
              {view.rows.map((s) => (
                <ServiceRow key={s.name} s={s} busy={busy === s.name} onOpen={() => setDetail(s.name)} />
              ))}
            </ul>
          )}
          <Pager view={view} total={rows.length} onPage={setPage} testId="services-pager" />
        </Panel>
      )}

      {pending && (
        <Dialog open onOpenChange={(v) => !v && setPending(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="service-confirm">
            <DialogHeader>
              <DialogTitle>{CONFIRM[pending.action].title(pending.svc.name)}</DialogTitle>
              <DialogDescription>{CONFIRM[pending.action].body}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setPending(null)}>Cancel</Button>
              <Button
                variant={pending.action === "restart" ? "default" : "destructive"}
                className={cn("rounded-lg")}
                disabled={busy !== ""}
                onClick={() => run(pending.svc, pending.action)}
              >
                {CONFIRM[pending.action].button}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {creating && data && <ServiceCreateDialog unitDir={data.unitDir} onClose={() => setCreating(false)} onSaved={setData} />}
      {open && <ServiceDetailSheet service={open} busy={busy !== ""} onAction={(a) => ask(open, a)} onClose={() => setDetail("")} />}
    </div>
  )
}
