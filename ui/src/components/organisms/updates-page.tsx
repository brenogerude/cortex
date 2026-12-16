import { useCallback, useEffect, useRef, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { ActionButton } from "@/components/molecules/action-button"
import { HeaderActions } from "@/components/molecules/header-actions"
import { JobPanel } from "@/components/molecules/job-panel"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { RunRow, RunSheet, StaleRow, UpdateRow, UpdateSheet } from "@/components/molecules/update-rows"
import { AutoUpdatesPanel } from "@/components/organisms/auto-updates-panel"
import { ConfirmDialog, UpdateDialog } from "@/components/organisms/update-dialogs"
import { Button } from "@/components/ui/button"
import { checkPackages, dismissUpdatesJob, getTargetNode, getUpdates, holdPackage, powerInstance, restartStale, runUpdates, setAutoUpdates, UpdatesError } from "@/lib/api"
import { relativeTime } from "@/lib/format"
import { paginate } from "@/lib/health"
import { ClockIcon, Icon, LoadingIcon, PackageIcon, PowerIcon, RefreshIcon, RestartIcon, UpdateIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { UpdateRun, UpdatesData } from "@/lib/types"
import { countOf, KEPT_REASON, packagesOf, UPDATE_VIEWS, type UpdateView } from "@/lib/updates"

const POLL_MS = 1000
const POLL_MAX_MS = 5000

const JOB: Record<string, { title: string; done: string; tool: string }> = {
  check: { title: "Check for updates", done: "Package lists refreshed", tool: "apt-get" },
  update: { title: "Update", done: "Updated", tool: "apt-get" },
  restart: { title: "Restart", done: "Services restarted", tool: "systemctl" },
  setup: { title: "Set up automatic updates", done: "Automatic updates are on", tool: "apt-get" },
}

const words = (e: unknown) => (e instanceof Error ? e.message : String(e))

// UpdatesPage lists what can be updated on one machine and takes it, renews
// the services an update left on the old version without restarting the
// machine, and sets the system's own automatic updates.
export function UpdatesPage() {
  const [data, setData] = useState<UpdatesData | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [lost, setLost] = useState(false)
  const [view, setView] = useState<UpdateView>("all")
  const [chosen, setChosen] = useState<string[]>([])
  const [page, setPage] = useState(0)
  const [runPage, setRunPage] = useState(0)
  const [open, setOpen] = useState("")
  const [run, setRun] = useState<UpdateRun | null>(null)
  const [updating, setUpdating] = useState<string[] | null>(null)
  const [restarting, setRestarting] = useState<string[] | null>(null)
  const [rebooting, setRebooting] = useState(false)
  const seen = useRef("")

  const load = useCallback(async () => {
    try {
      setData(await getUpdates())
      setError("")
    } catch (e) {
      setError(words(e))
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  // While a job runs, re-read one request at a time. Cortex itself may restart
  // on the way: a failed read backs off and the next good one goes on.
  const running = data?.job?.state === "running"
  useEffect(() => {
    if (!running) return
    let stop = false
    let timer: ReturnType<typeof setTimeout>
    let delay = POLL_MS
    const tick = async () => {
      try {
        const d = await getUpdates()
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

  useEffect(() => {
    const j = data?.job
    if (!j) return
    const before = seen.current
    seen.current = `${j.id}:${j.state}`
    if (before !== `${j.id}:running` || j.state === "running") return
    if (j.state === "ok") toast.success(JOB[j.action]?.done ?? "Done")
    else toast.error(`${JOB[j.action]?.title ?? "The job"} failed`, j.error)
  }, [data?.job])

  // act sends one change; every answer, a refusal included, is the fresh page.
  const act = async (done: string, failed: string, f: () => Promise<UpdatesData>): Promise<boolean> => {
    setBusy(true)
    try {
      setData(await f())
      toast.success(done)
      return true
    } catch (e) {
      if (e instanceof UpdatesError && e.data) setData(e.data)
      toast.error(failed, words(e))
      return false
    } finally {
      setBusy(false)
    }
  }

  if (!data) {
    return error
      ? <Panel className="text-sm text-danger">Could not read the updates: {error}</Panel>
      : <Panel className="flex items-center justify-center text-muted-foreground"><Icon icon={LoadingIcon} size={22} className="animate-spin" /></Panel>
  }

  const locked = busy || running
  const shown = packagesOf(data, view)
  const picked = chosen.filter((n) => data.packages.some((p) => p.name === n))
  const target = picked.length ? picked : shown.map((p) => p.name)
  const rows = paginate(shown, page)
  const runs = paginate(data.runs, runPage, 5)
  const security = data.packages.filter((p) => p.security).length
  const safe = data.services.filter((s) => s.restart === "safe").map((s) => s.unit)
  const detail = data.packages.find((p) => p.name === open)
  const r = data.restart
  const waits = data.services.length > 0 || r.needed
  const update = async (remove: string[]) => {
    if (updating && (await act("Update started", "Could not update", () => runUpdates(updating, remove)))) {
      setChosen([])
      setOpen("")
    }
    setUpdating(null)
  }
  const restart = async (units: string[]) => {
    await act("Restarting", "Could not restart", () => restartStale(units))
    setRestarting(null)
  }
  const reboot = async () => {
    setBusy(true)
    try {
      await powerInstance(getTargetNode(), "reboot")
      toast.success("The machine is restarting", "It is back in about a minute.")
    } catch (e) {
      toast.error("Could not restart the machine", words(e))
    } finally {
      setBusy(false)
      setRebooting(false)
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <ActionButton icon={RefreshIcon} label="Check now" disabled={locked} spin={running && data.job?.action === "check"} onClick={() => void act("Checking for updates", "Could not check", checkPackages)} />
      </HeaderActions>

      <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="updates-summary">
        <FigureStrip>
          <Figure label="To update" value={String(data.packages.length)} sub={security ? `${security} for security` : "none for security"} tone={security ? "warn" : "ok"} />
          <Figure label="Last check" value={relativeTime(data.checked)} sub={data.system || "unknown system"} />
          <Figure label="Restart" value={r.needed ? "Waiting" : "Not needed"} sub={r.newKernel ? "for the new kernel" : r.needed ? "of the machine" : "everything is in use"} tone={r.needed ? "warn" : "ok"} />
          <Figure label="Automatic" value={data.auto.set.on ? "On" : "Off"} sub={data.auto.next ? `next ${new Date(data.auto.next).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" })}` : "you update by hand"} />
        </FigureStrip>
      </div>

      {data.job && (
        <JobPanel job={data.job} icon={data.job.action === "restart" ? RestartIcon : UpdateIcon} title={JOB[data.job.action]?.title ?? "Update"}
          names={data.job.action === "update" || data.job.action === "restart" ? data.job.names.join(" ") : ""} tool={JOB[data.job.action]?.tool ?? "apt-get"}
          lost={lost} dismissing={busy} onDismiss={() => void act("Dismissed", "Could not dismiss", () => dismissUpdatesJob(data.job!.id))} />
      )}

      <Panel className="flex flex-col gap-4" data-testid="updates-packages">
        <SectionHead icon={PackageIcon} hue="blue" title="Packages to update" sub={data.packages.length ? "Updating never restarts the machine" : "Everything is up to date"}>
          {target.length > 0 && (
            <Button className="shrink-0 rounded-lg" disabled={locked} onClick={() => setUpdating(target)}>
              <Icon icon={UpdateIcon} size={14} />
              {picked.length ? `Update ${picked.length} chosen` : view === "all" ? "Update all" : `Update these ${target.length}`}
            </Button>
          )}
        </SectionHead>
        {data.packages.length > 0 && (
          <div className="no-scrollbar -mx-4 flex gap-1 overflow-x-auto px-4" role="group" aria-label="Show">
            {UPDATE_VIEWS.map((v) => (
              <Button key={v.key} size="sm" variant={view === v.key ? "secondary" : "ghost"} className="shrink-0 rounded-lg" aria-pressed={view === v.key}
                onClick={() => {
                  setView(v.key)
                  setChosen([])
                  setPage(0)
                }}>
                {v.label}
                <span className="num text-2xs text-muted-foreground">{packagesOf(data, v.key).length}</span>
              </Button>
            ))}
          </div>
        )}
        {data.packages.length > 0 && shown.length === 0 && <p className="py-4 text-center text-sm text-muted-foreground">None of these.</p>}
        {rows.rows.length > 0 && (
          <ul className="divide-y divide-line well p-0">
            {rows.rows.map((p) => (
              <UpdateRow key={p.name} p={p} checked={picked.includes(p.name)} disabled={locked} onOpen={() => setOpen(p.name)}
                onCheck={(v) => setChosen(v ? [...picked, p.name] : picked.filter((n) => n !== p.name))} />
            ))}
          </ul>
        )}
        <Pager view={rows} total={shown.length} onPage={setPage} testId="updates-pager" />
        {data.kept.length > 0 && (
          <div className="flex flex-col gap-2" data-testid="updates-kept">
            <h3 className="micro">Left out</h3>
            <ul className="divide-y divide-line well p-0">
              {data.kept.map((k) => (
                <li key={k.name} className="flex items-center gap-3 px-3 py-2.5">
                  <div className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-sm font-medium text-foreground">{k.name}</span>
                    <p className="text-xs text-muted-foreground">{KEPT_REASON[k.reason]}</p>
                  </div>
                  {k.reason === "held" && (
                    <Button size="sm" variant="outline" className="shrink-0 rounded-lg" disabled={locked} aria-label={`Let ${k.name} update`} onClick={() => void act("It updates again", "Could not let it go", () => holdPackage(k.name, false))}>Let it update</Button>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </Panel>

      <Panel className="flex flex-col gap-4" data-testid="updates-stale">
        <SectionHead icon={RestartIcon} hue="green" title="In use after updating"
          sub={waits ? "What still runs an old version, and how to renew it" : "Every running program is on its installed version"}>
          {safe.length > 1 && (
            <Button size="sm" variant="secondary" className="shrink-0 rounded-lg" disabled={locked} onClick={() => void restart(safe)}>Restart safe ({safe.length})</Button>
          )}
        </SectionHead>
        {r.needed && (
          <div className="flex flex-wrap items-center gap-3 rounded-lg bg-warning/10 p-3.5" data-testid="restart-needed">
            <div className="min-w-0 flex-1 basis-60">
              <p className="text-sm font-medium text-foreground">A restart of the machine is waiting</p>
              <p className="text-xs text-muted-foreground">
                {r.newKernel
                  ? `It runs kernel ${r.kernel}; ${r.newKernel} is installed. A kernel only changes with a restart, so choose a good moment: until then the machine goes on as it is.`
                  : `${r.packages.length ? r.packages.join(", ") : "A part of the system"} only changes with a restart. Choose a good moment: until then the machine goes on as it is.`}
              </p>
            </div>
            <Button variant="outline" className="rounded-lg" disabled={locked} onClick={() => setRebooting(true)}>
              <Icon icon={PowerIcon} size={14} />
              Restart the machine
            </Button>
          </div>
        )}
        {data.services.length > 0 && (
          <ul className="divide-y divide-line well p-0">
            {data.services.map((s) => <StaleRow key={s.unit} s={s} disabled={locked} onRestart={() => (s.restart === "safe" ? void restart([s.unit]) : setRestarting([s.unit]))} />)}
          </ul>
        )}
      </Panel>

      <AutoUpdatesPanel auto={data.auto} busy={locked} onSave={(a) => act("Automatic updates saved", "Could not save", () => setAutoUpdates(a))} />

      <Panel className="flex flex-col gap-4" data-testid="updates-runs">
        <SectionHead icon={ClockIcon} hue="ink" title="Past updates" sub={data.runs.length ? "From this machine's own apt log" : "None in this machine's apt log"} />
        {data.runs.length > 0 && <ul className="divide-y divide-line well p-0">{runs.rows.map((x) => <RunRow key={x.when} r={x} onOpen={() => setRun(x)} />)}</ul>}
        <Pager view={runs} total={data.runs.length} onPage={setRunPage} testId="runs-pager" />
      </Panel>

      {detail && (
        <UpdateSheet p={detail} busy={locked} onClose={() => setOpen("")} onUpdate={() => setUpdating([detail.name])}
          onHold={() => void act(`${detail.name} is held`, "Could not hold it", () => holdPackage(detail.name, true))} />
      )}
      {run && <RunSheet r={run} onClose={() => setRun(null)} />}
      {updating && <UpdateDialog names={updating} data={data} busy={busy} onRun={(remove) => void update(remove)} onClose={() => setUpdating(null)} />}
      {restarting && (
        <ConfirmDialog title={`Restart ${countOf(restarting.length, "service")}?`} text={`${restarting.join(", ")}. ${data.services.find((s) => s.unit === restarting[0])?.why ?? ""}`} action="Restart"
          busy={busy} onConfirm={() => void restart(restarting)} onClose={() => setRestarting(null)} />
      )}
      {rebooting && (
        <ConfirmDialog title="Restart the machine?" text="Everything on it stops and comes back, containers and shared folders included. It takes about a minute." action="Restart the machine"
          busy={busy} onConfirm={() => void reboot()} onClose={() => setRebooting(false)} />
      )}
    </div>
  )
}
