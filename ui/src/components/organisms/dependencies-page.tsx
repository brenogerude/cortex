import { useCallback, useEffect, useRef, useState } from "react"

import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { DepsError, dismissDepsJob, getDeps, installDeps, uninstallDeps } from "@/lib/api"
import { ACTION_LABEL, aptPreview, depState, GROUPS, jobRunning, packageFor, summarize, usedBy, type DepsAction } from "@/lib/deps"
import { CancelCircleIcon, DeleteIcon, Icon, LoadingIcon, PackageIcon, RefreshIcon, RestartIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { Dependency, DepsData, DepsJob } from "@/lib/types"

type Ask = { items: Dependency[]; action: DepsAction }

// POLL_MS is how often the page re-reads while apt runs; after a failed
// read it backs off to POLL_MAX_MS and keeps trying.
const POLL_MS = 1000
const POLL_MAX_MS = 5000

// JobPanel shows the running or last apt job with its output, kept scrolled
// to the newest line while it runs. A finished job can be dismissed; lost
// says the page could not reach the server on its last reads.
function JobPanel({ job, lost, dismissing, onDismiss }: {
  job: DepsJob
  lost: boolean
  dismissing: boolean
  onDismiss: () => void
}) {
  const ref = useRef<HTMLPreElement>(null)
  useEffect(() => {
    if (ref.current) ref.current.scrollTop = ref.current.scrollHeight
  }, [job.log.length])
  const tone = job.state === "running" ? "live" : job.state === "ok" ? "ok" : "bad"
  const label = job.state === "running" ? "Running" : job.state === "ok" ? "Done" : "Failed"
  return (
    <Panel className="flex flex-col gap-3" data-testid="job-panel">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-medium text-foreground">
          {ACTION_LABEL[job.action as DepsAction] ?? "Install"}{" "}
          <span className="font-mono">{job.packages.join(" ")}</span>
        </h2>
        <StatusBadge tone={tone} pulse={job.state === "running"}>{label}</StatusBadge>
        <span className="ml-auto num text-xs text-muted-foreground">
          {job.finished ? `Finished ${new Date(job.finished).toLocaleTimeString()}` : `Started ${new Date(job.started).toLocaleTimeString()}`}
        </span>
        {job.state !== "running" && (
          <Button size="sm" variant="ghost" className="rounded-lg" disabled={dismissing} onClick={onDismiss}>
            <Icon icon={CancelCircleIcon} size={14} />
            Dismiss
          </Button>
        )}
      </div>
      {lost && job.state === "running" && (
        <p className="text-xs text-warning" role="status">Lost contact with the server; still checking. apt-get keeps running there.</p>
      )}
      {job.error && <p className="text-sm text-danger" role="alert">apt-get failed: {job.error}. The output below says why.</p>}
      <pre ref={ref} data-testid="job-log"
        className="max-h-72 overflow-auto whitespace-pre-wrap break-all well p-3 font-mono text-2xs leading-relaxed text-muted-foreground">
        {job.log.length ? job.log.join("\n") : "Waiting for apt-get..."}
      </pre>
    </Panel>
  )
}

// DependenciesPage lists the OS packages Cortex relies on, in blocks: the
// core every instance runs, each module this instance runs, and the
// leftovers no part of it uses. It installs, reinstalls and uninstalls (a
// purge) with apt-get on this machine. Only catalog ids are sent; the server
// builds the apt command itself.
export function DependenciesPage() {
  const [data, setData] = useState<DepsData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [ask, setAsk] = useState<Ask | null>(null)
  const [starting, setStarting] = useState(false)
  const [lost, setLost] = useState(false)
  const [dismissing, setDismissing] = useState(false)
  const lastJob = useRef<string>("")

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getDeps())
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

  // While a job runs, re-read one request at a time (no overlapping polls).
  // A failed read never ends the loop: it backs off and says so, and the
  // first good read brings the state (and the badges) back.
  const running = jobRunning(data)
  useEffect(() => {
    if (!running) return
    let stop = false
    let timer: ReturnType<typeof setTimeout>
    let delay = POLL_MS
    const tick = async () => {
      try {
        const d = await getDeps()
        if (stop) return
        setData(d)
        setLost(false)
        delay = POLL_MS
      } catch {
        if (stop) return
        setLost(true)
        delay = Math.min(delay * 2, POLL_MAX_MS)
      }
      if (!stop) timer = setTimeout(tick, delay)
    }
    timer = setTimeout(tick, POLL_MS)
    return () => {
      stop = true
      clearTimeout(timer)
    }
  }, [running])

  async function dismiss(id: number) {
    setDismissing(true)
    try {
      setData(await dismissDepsJob(id))
    } catch (e) {
      if (e instanceof DepsError && e.data) setData(e.data)
      toast.error("Could not dismiss", e instanceof Error ? e.message : String(e))
    } finally {
      setDismissing(false)
    }
  }

  // Tell the user once when a job they watched ends.
  useEffect(() => {
    const j = data?.job
    if (!j) return
    const key = `${j.id}:${j.state}`
    const prev = lastJob.current
    lastJob.current = key
    if (prev === `${j.id}:running` && j.state !== "running") {
      if (j.state === "ok") toast.success(`${j.action === "uninstall" ? "Uninstalled" : j.action === "reinstall" ? "Reinstalled" : "Installed"} ${j.packages.join(", ")}`)
      else toast.error("apt-get failed", j.error)
    }
  }, [data?.job])

  async function start(a: Ask) {
    setStarting(true)
    try {
      const ids = a.items.map((d) => d.id)
      setData(a.action === "uninstall" ? await uninstallDeps(ids) : await installDeps(ids, a.action === "reinstall"))
      setAsk(null)
    } catch (e) {
      if (e instanceof DepsError && e.data) setData(e.data)
      toast.error(a.action === "uninstall" ? "Not uninstalled" : "Could not start apt-get", e instanceof Error ? e.message : String(e))
      setAsk(null)
    } finally {
      setStarting(false)
    }
  }

  const items = data?.items ?? []
  const sum = summarize(items)

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <p className="hidden text-xs text-muted-foreground lg:block" data-testid="deps-summary">
        {data
          ? `${sum.installed} of ${sum.total} installed${sum.requiredMissing ? `, ${sum.requiredMissing} required missing` : ", nothing required is missing"}` +
          `${sum.leftover ? `, ${sum.leftover} left over` : ""}.` +
          (data.system ? ` ${data.system}, ${data.arch}.` : "")
          : ""}
        </p>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh dependencies">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
      </HeaderActions>

      {data?.job && (
        <JobPanel job={data.job} lost={lost} dismissing={dismissing} onDismiss={() => void dismiss(data.job!.id)} />
      )}

      {error && !data ? (
        <Panel className="text-sm text-danger">Could not read the packages: {error}</Panel>
      ) : data === null ? (
        <Panel className="flex items-center justify-center text-muted-foreground">
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        </Panel>
      ) : (
        GROUPS.map((g) => {
          const rows = items.filter((d) => d.group === g.key)
          if (!rows.length) return null
          const leftover = g.key === "leftover"
          // The block's bulk action: install what is missing, or purge every
          // leftover. One click, then the confirm dialog names them all.
          const bulk = leftover ? rows.filter((d) => d.canUninstall) : rows.filter((d) => d.canInstall)
          return (
            <Panel key={g.key} className="p-2" data-testid={`group-${g.key}`}>
              <div className="flex flex-wrap items-start gap-2 px-2 pb-1 pt-2">
                <div className="min-w-0 flex-1">
                  <h2 className="text-sm font-medium text-foreground">{g.label}</h2>
                  <p className="text-xs text-muted-foreground">{g.hint}</p>
                </div>
                {bulk.length > 1 && (
                  <Button size="sm" variant={leftover ? "outline" : "secondary"} className={leftover ? "rounded-lg text-danger hover:text-danger" : "rounded-lg"}
                    disabled={running} onClick={() => setAsk({ items: bulk, action: leftover ? "uninstall" : "install" })}>
                    <Icon icon={leftover ? DeleteIcon : PackageIcon} size={14} />
                    {leftover ? `Uninstall all (${bulk.length})` : `Install missing (${bulk.length})`}
                  </Button>
                )}
              </div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Package</TableHead>
                    <TableHead className="hidden sm:table-cell">State</TableHead>
                    <TableHead className="text-right">Action</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rows.map((d) => {
                    const st = depState(d)
                    return (
                      <TableRow key={d.id} data-testid="dep-row">
                        <TableCell className="w-full max-w-0 min-w-32 whitespace-normal align-top">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-sm font-medium text-foreground">{d.name}</span>
                            <StatusBadge tone={st.tone} className="sm:hidden">{st.label}</StatusBadge>
                            {!leftover && (d.required
                              ? <span className="rounded-md bg-brand/10 px-1.5 py-0.5 text-2xs font-medium text-brand">Required</span>
                              : <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">Optional</span>)}
                            <span className="font-mono text-2xs text-muted-foreground">
                              {d.state === "installed" ? `${d.package} ${d.version}` : packageFor(d)}
                            </span>
                          </div>
                          {leftover && <p className="text-xs text-foreground" data-testid="used-by">{usedBy(d)}</p>}
                          <p className="text-xs text-muted-foreground">{d.role}</p>
                          {d.note && <p className="mt-0.5 text-xs text-muted-foreground">{d.note}</p>}
                          <p className="mt-0.5 font-mono text-2xs text-muted-foreground">
                            {d.binaryPath ? d.binaryPath : `${d.binary}: not found`}
                          </p>
                        </TableCell>
                        <TableCell className="hidden align-top sm:table-cell">
                          <StatusBadge tone={st.tone}>{st.label}</StatusBadge>
                        </TableCell>
                        <TableCell className="align-top">
                          <div className="flex justify-end gap-1">
                            {d.canInstall && (
                              <Button size="sm" variant="secondary" className="rounded-lg" disabled={running}
                                onClick={() => setAsk({ items: [d], action: "install" })}>
                                {d.state === "broken" ? "Repair" : "Install"}
                              </Button>
                            )}
                            {d.canReinstall && !leftover && (
                              <Button size="icon-sm" variant="ghost" aria-label={`Reinstall ${d.name}`} title="Reinstall" disabled={running}
                                onClick={() => setAsk({ items: [d], action: "reinstall" })}>
                                <Icon icon={RestartIcon} size={14} />
                              </Button>
                            )}
                            {d.canUninstall && (
                              <Button size="icon-sm" variant="ghost" className="text-danger hover:text-danger" aria-label={`Uninstall ${d.name}`}
                                title="Uninstall (purge)" disabled={running} onClick={() => setAsk({ items: [d], action: "uninstall" })}>
                                <Icon icon={DeleteIcon} size={14} />
                              </Button>
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                    )
                  })}
                </TableBody>
              </Table>
            </Panel>
          )
        })
      )}

      {ask && (
        <Dialog open onOpenChange={(v) => !v && setAsk(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-lg" data-testid="deps-confirm">
            <DialogHeader>
              <DialogTitle>
                {ACTION_LABEL[ask.action]} {ask.items.map((d) => d.name).join(", ")}?
              </DialogTitle>
              <DialogDescription>
                {ask.action === "uninstall"
                  ? "Cortex purges them with apt-get as root on this machine: the packages, their config files, and what apt pulled in only for them. " +
                    "This cannot be undone; installing again starts from fresh config. Cortex checks first and refuses if anything you installed on purpose would go with them."
                  : "Cortex runs apt-get as root on this machine. It refreshes the package lists first and usually takes under a minute; the output appears on this page."}
              </DialogDescription>
            </DialogHeader>
            <pre className="whitespace-pre-wrap break-all well p-3 font-mono text-2xs text-muted-foreground">
              {aptPreview(ask.items.map(packageFor), ask.action)}
            </pre>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setAsk(null)}>Cancel</Button>
              <Button className="rounded-lg" variant={ask.action === "uninstall" ? "destructive" : "default"} disabled={starting} onClick={() => start(ask)}>
                {starting ? "Starting..." : ACTION_LABEL[ask.action]}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}
