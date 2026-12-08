import { useCallback, useEffect, useRef, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { DepRow, DepSheet } from "@/components/molecules/dep-item"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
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
import { DepsError, dismissDepsJob, getDeps, installDeps, uninstallDeps } from "@/lib/api"
import { ACTION_LABEL, aptPreview, GROUPS, jobRunning, packageFor, summarize, type DepsAction } from "@/lib/deps"
import { paginate } from "@/lib/health"
import { CancelCircleIcon, DeleteIcon, Icon, LoadingIcon, PackageIcon, RefreshIcon, type IconGlyph } from "@/lib/icons"
import type { TileHue } from "@/components/atoms/glyph-tile"
import { toast } from "@/lib/toast"
import type { Dependency, DepsData, DepsJob } from "@/lib/types"

type Ask = { items: Dependency[]; action: DepsAction }

// POLL_MS is how often the page re-reads while apt runs; after a failed
// read it backs off to POLL_MAX_MS and keeps trying.
const POLL_MS = 1000
const POLL_MAX_MS = 5000
const PAGE = 10

// GROUP_LOOK is each block's tile.
const GROUP_LOOK: Record<string, { icon: IconGlyph; hue: TileHue }> = {
  core: { icon: PackageIcon, hue: "blue" },
  network: { icon: PackageIcon, hue: "green" },
  storage: { icon: PackageIcon, hue: "purple" },
  containers: { icon: PackageIcon, hue: "pink" },
  leftover: { icon: DeleteIcon, hue: "orange" },
}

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
      <div className="flex flex-wrap items-center gap-2.5">
        <GlyphTile icon={job.action === "uninstall" ? DeleteIcon : PackageIcon} hue={job.state === "running" ? "blue" : job.state === "ok" ? "green" : "orange"} />
        <div className="min-w-0 flex-1">
          <h2 className="truncate text-sm leading-5 font-medium text-foreground">
            {ACTION_LABEL[job.action as DepsAction] ?? "Install"}{" "}
            <span className="font-mono">{job.packages.join(" ")}</span>
          </h2>
          <p className="micro num truncate">
            {job.finished ? `Finished ${new Date(job.finished).toLocaleTimeString()}` : `Started ${new Date(job.started).toLocaleTimeString()}`}
          </p>
        </div>
        <StatusBadge tone={tone} pulse={job.state === "running"}>{label}</StatusBadge>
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
  const [pages, setPages] = useState<Record<string, number>>({})
  const [detail, setDetail] = useState("")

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
  const open = items.find((d) => d.id === detail)

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh dependencies">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
      </HeaderActions>

      {data && (
        <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="deps-summary">
          <FigureStrip>
            <Figure label="Installed" value={`${sum.installed} of ${sum.total}`} sub="packages Cortex uses here" />
            <Figure label="Required missing" value={String(sum.requiredMissing)} sub={sum.requiredMissing ? "install to run every feature" : "nothing required is missing"}
              tone={sum.requiredMissing ? "bad" : "ok"} />
            <Figure label="Left over" value={String(sum.leftover)} sub="installed, used by nothing here" tone={sum.leftover ? "warn" : "ok"} />
            <Figure label="System" value={data.arch || "-"} sub={data.system || "unknown"} />
          </FigureStrip>
        </div>
      )}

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
          const view = paginate(rows, pages[g.key] ?? 0, PAGE)
          return (
            <Panel key={g.key} className="flex flex-col gap-4" data-testid={`group-${g.key}`}>
              <SectionHead icon={GROUP_LOOK[g.key]?.icon ?? PackageIcon} hue={GROUP_LOOK[g.key]?.hue ?? "blue"} title={g.label} sub={g.hint}>
                {bulk.length > 1 && (
                  <Button size="sm" variant={leftover ? "outline" : "secondary"} className={leftover ? "rounded-lg text-danger hover:text-danger" : "rounded-lg"}
                    disabled={running} onClick={() => setAsk({ items: bulk, action: leftover ? "uninstall" : "install" })}>
                    <Icon icon={leftover ? DeleteIcon : PackageIcon} size={14} />
                    {leftover ? `Uninstall all (${bulk.length})` : `Install missing (${bulk.length})`}
                  </Button>
                )}
              </SectionHead>
              <ul className="divide-y divide-line well">
                {view.rows.map((d) => <DepRow key={d.id} d={d} leftover={leftover} onOpen={() => setDetail(d.id)} />)}
              </ul>
              <Pager view={view} total={rows.length} onPage={(p) => setPages({ ...pages, [g.key]: p })} testId={`pager-${g.key}`} />
            </Panel>
          )
        })
      )}

      {open && <DepSheet d={open} busy={running} onClose={() => setDetail("")} onAction={(action) => setAsk({ items: [open], action })} />}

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
