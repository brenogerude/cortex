import { useCallback, useEffect, useState } from "react"
import { useSearchParams } from "react-router-dom"

import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { deleteService, getServices, serviceAction, ServicesError } from "@/lib/api"
import {
  Icon,
  DeleteIcon,
  FileTextIcon,
  LoadingIcon,
  LockIcon,
  PlayIcon,
  PlusIcon,
  RefreshIcon,
  RestartIcon,
  StopIcon,
} from "@/lib/icons"
import {
  bootLabel,
  canToggleBoot,
  filterServices,
  isRunning,
  SERVICE_FILTERS,
  serviceState,
  type ServiceFilter,
} from "@/lib/services"
import { toast } from "@/lib/toast"
import { cn } from "@/lib/utils"
import type { ServiceAction, ServicesData, SystemService } from "@/lib/types"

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

// BootControl is the start-at-boot switch plus its words. Shown in its own
// column from lg, under the name on narrower screens.
function BootControl({ s, disabled, idPrefix, onToggle }: {
  s: SystemService
  disabled: boolean
  idPrefix: string
  onToggle: (enable: boolean) => void
}) {
  const id = `${idPrefix}-${s.name}`
  return (
    <div className="flex items-center gap-2">
      {canToggleBoot(s) ? (
        <ToggleSwitch
          id={id}
          checked={s.unitFile === "enabled"}
          disabled={disabled || (s.protected !== "" && s.unitFile === "enabled")}
          onChange={onToggle}
        />
      ) : (
        // keeps the label in the same column as the rows that have a switch
        <span aria-hidden className="w-11 shrink-0" />
      )}
      <label htmlFor={id} className="text-xs text-muted-foreground">
        {bootLabel(s.unitFile)}
      </label>
    </div>
  )
}

// ServicesPage lists the systemd services on the server with start, stop,
// restart and boot controls, plus registering a new service and removing
// one an administrator added. Units the server needs (SSH, networking, systemd,
// Cortex) are shown locked: the server refuses to stop or remove them.
export function ServicesPage() {
  const [data, setData] = useState<ServicesData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [query, setQuery] = useState("")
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
  const counts = data
    ? { running: data.services.filter((s) => s.active === "active").length, failed: data.services.filter((s) => s.active === "failed").length }
    : null

  // rowActions is a unit's menu: run or restart, stop, details, and remove
  // for units Cortex registered. A locked unit keeps its items, disabled with
  // the reason.
  function rowActions(s: SystemService, disabled: boolean, locked: boolean, self: boolean, running: boolean): MenuAction[] {
    const why = locked ? `Protected: ${s.protected}` : undefined
    const out: MenuAction[] = running
      ? [
          { label: "Restart", aria: `Restart ${s.name}`, icon: RestartIcon, disabled: disabled || locked, title: why, run: () => ask(s, "restart") },
          { label: "Stop", aria: `Stop ${s.name}`, icon: StopIcon, disabled: disabled || locked, title: why, run: () => ask(s, "stop") },
        ]
      : [{ label: "Start", aria: `Start ${s.name}`, icon: PlayIcon, disabled: disabled || self, title: self ? why : undefined, run: () => ask(s, "start") }]
    out.push({ label: "Details", aria: `Details of ${s.name}`, icon: FileTextIcon, disabled: s.template, run: () => setDetail(s.name) })
    if (s.custom && !locked && !s.name.startsWith("snap.")) {
      out.push({ label: "Remove", aria: `Remove ${s.name}`, icon: DeleteIcon, disabled, run: () => ask(s, "delete"), tone: "danger" })
    }
    return out
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <p className="hidden text-xs text-muted-foreground lg:block" data-testid="services-summary">
        {data && counts
          ? `${data.services.length} services, ${counts.running} running${counts.failed ? `, ${counts.failed} failed` : ""}.`
          : ""}
        </p>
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
          onChange={(e) => setQuery(e.target.value)}
          className="rounded-lg sm:max-w-xs"
        />
        <div className="flex flex-wrap gap-1" role="group" aria-label="Filter services">
          {SERVICE_FILTERS.map((f) => (
            <Button
              key={f.key}
              size="sm"
              variant={filter === f.key ? "secondary" : "ghost"}
              className="rounded-lg"
              aria-pressed={filter === f.key}
              onClick={() => setFilter(f.key)}
            >
              {f.label}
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
        <Panel className="p-2">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Service</TableHead>
                <TableHead>State</TableHead>
                <TableHead className="hidden lg:table-cell">At boot</TableHead>
                <TableHead className="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.length === 0 && (
                <TableRow>
                  <TableCell colSpan={4} className="py-6 text-center text-sm text-muted-foreground">
                    No service matches.
                  </TableCell>
                </TableRow>
              )}
              {rows.map((s) => {
                const st = serviceState(s)
                const running = isRunning(s)
                const locked = s.protected !== ""
                const self = s.protected === "it is Cortex itself"
                const disabled = busy === s.name || s.template
                return (
                  <TableRow key={s.name} data-testid="service-row">
                    <TableCell className="w-full max-w-0 min-w-24 whitespace-normal">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate font-mono text-sm font-medium text-foreground">{s.name}</span>
                        {locked && (
                          <span className="inline-flex shrink-0" title={`Protected: ${s.protected}`} aria-label={`Protected: ${s.protected}`}>
                            <Icon icon={LockIcon} size={13} className="shrink-0 text-muted-foreground" />
                          </span>
                        )}
                        {s.managed && <span className="rounded-md bg-brand/10 px-1.5 py-0.5 text-2xs font-medium text-brand">Cortex</span>}
                        {s.custom && !s.managed && <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">Custom</span>}
                        {s.template && <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">Template</span>}
                      </div>
                      {s.description && <p className="truncate text-xs text-muted-foreground">{s.description}</p>}
                      <div className="mt-1 lg:hidden">
                        <BootControl s={s} disabled={disabled} idPrefix="boot-m" onToggle={(v) => ask(s, v ? "enable" : "disable")} />
                      </div>
                    </TableCell>
                    <TableCell>
                      <StatusBadge tone={st.tone}>{st.label}</StatusBadge>
                    </TableCell>
                    <TableCell className="hidden lg:table-cell">
                      <BootControl s={s} disabled={disabled} idPrefix="boot" onToggle={(v) => ask(s, v ? "enable" : "disable")} />
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center justify-end gap-1">
                        {busy === s.name && <Icon icon={LoadingIcon} size={14} className="animate-spin text-muted-foreground" />}
                        <ActionsMenu name={s.name} actions={rowActions(s, disabled, locked, self, running)} />
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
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
      {detail && <ServiceDetailSheet name={detail} onClose={() => setDetail("")} />}
    </div>
  )
}
