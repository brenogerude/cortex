import { useCallback, useEffect, useRef, useState } from "react"

import { AddButton } from "@/components/atoms/add-button"
import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { ActionButton } from "@/components/molecules/action-button"
import { HeaderActions } from "@/components/molecules/header-actions"
import { SectionHead } from "@/components/molecules/section-head"
import { FlagDialog, OptionDialog } from "@/components/organisms/kernel-dialogs"
import { ConfirmDialog } from "@/components/organisms/update-dialogs"
import { Button } from "@/components/ui/button"
import { endKernelTrial, getKernel, getTargetNode, KernelError, powerInstance, setKernelFlag, setKernelOption } from "@/lib/api"
import { ChipIcon, DeleteIcon, EditIcon, Icon, LoadingIcon, LockIcon, PowerIcon, TerminalIcon } from "@/lib/icons"
import { FLAG_STATE, OPTION_STATE, restartText, TRIAL_TEXT } from "@/lib/kernel"
import { toast } from "@/lib/toast"
import type { KernelData, KernelOption } from "@/lib/types"

const APPLY_POLL_MS = 1000
const RESTART_POLL_MS = 3000
const BOOT: Record<string, string> = { grub: "GRUB", extlinux: "extlinux" }

const words = (e: unknown) => (e instanceof Error ? e.message : String(e))

// KernelPage sets options of drivers and flags of the kernel command line on
// one machine, and says which of them the running kernel uses.
export function KernelPage() {
  const [data, setData] = useState<KernelData | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [option, setOption] = useState<KernelOption | "new" | null>(null)
  const [addingFlag, setAddingFlag] = useState(false)
  const [rebooting, setRebooting] = useState(false)
  const [away, setAway] = useState(false)
  const applied = useRef("")

  const load = useCallback(async () => {
    try {
      setData(await getKernel())
      setError("")
    } catch (e) {
      setError(words(e))
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  // Read again while a change is applied, and after a restart until the
  // machine went and came back.
  const applying = data?.applying ?? false
  useEffect(() => {
    if (!applying && !away) return
    let stop = false
    let gone = false
    let timer: ReturnType<typeof setTimeout>
    const every = away ? RESTART_POLL_MS : APPLY_POLL_MS
    const tick = async () => {
      try {
        const d = await getKernel()
        if (stop) return
        setData(d)
        if (away && gone) {
          setAway(false)
          toast.success("The machine is back")
        }
      } catch {
        gone = true
      }
      if (!stop) timer = setTimeout(tick, every)
    }
    timer = setTimeout(tick, every)
    return () => {
      stop = true
      clearTimeout(timer)
    }
  }, [applying, away])

  // The end of a change this page asked for.
  useEffect(() => {
    if (!data || data.applying || !applied.current) return
    const done = applied.current
    applied.current = ""
    if (data.error) toast.error("The change was undone", data.error)
    else toast.success(done, data.restart ? "A restart of the machine is waiting." : undefined)
  }, [data])

  const act = async (done: string, f: () => Promise<KernelData>): Promise<boolean> => {
    setBusy(true)
    try {
      const d = await f()
      applied.current = done
      setData(d)
      return true
    } catch (e) {
      if (e instanceof KernelError && e.data) setData(e.data)
      toast.error("Could not change it", words(e))
      return false
    } finally {
      setBusy(false)
    }
  }
  const reboot = async () => {
    setBusy(true)
    try {
      await powerInstance(getTargetNode(), "reboot")
      setAway(true)
      toast.success("The machine is restarting")
    } catch (e) {
      toast.error("Could not restart the machine", words(e))
    } finally {
      setBusy(false)
      setRebooting(false)
    }
  }

  if (!data) {
    return error
      ? <Panel className="text-sm text-danger">Could not read the kernel settings: {error}</Panel>
      : <Panel className="flex items-center justify-center text-muted-foreground"><Icon icon={LoadingIcon} size={22} className="animate-spin" /></Panel>
  }

  const locked = busy || applying || away
  const trial = data.trial ? { ...TRIAL_TEXT[data.trial.state], state: data.trial.state } : null
  const status = away
    ? { value: "Restarting", sub: "this page follows it", tone: "warn" as const }
    : applying
      ? { value: "Applying", sub: "making the boot files again", tone: "warn" as const }
      : data.restart
        ? { value: "Restart needed", sub: "for the changes below", tone: "warn" as const }
        : { value: "Up to date", sub: "nothing waits for a restart", tone: "ok" as const }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <ActionButton icon={PowerIcon} label="Restart the machine" primary={data.restart} disabled={locked} onClick={() => setRebooting(true)} />
      </HeaderActions>

      <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="kernel-summary">
        <FigureStrip>
          <Figure label="Kernel" value={data.kernel.split(/[-+]/)[0]} sub={data.kernel} />
          <Figure label="Starts with" value={BOOT[data.boot] ?? "Unknown"} sub={data.trials ? "new flags are tried once" : data.boot ? "no trial start" : "boot flags cannot be set"} />
          <Figure label="State" value={status.value} sub={status.sub} tone={status.tone} />
        </FigureStrip>
      </div>

      {data.error && !applying && (
        <Panel className="flex flex-col gap-1 text-sm" role="alert" data-testid="kernel-error">
          <p className="font-medium text-danger">The last change could not be applied</p>
          <p className="break-words text-muted-foreground">{data.error}</p>
        </Panel>
      )}

      {trial && (
        <div className={`flex flex-wrap items-center gap-3 rounded-lg p-3.5 ${trial.tone}`} data-testid="kernel-trial">
          <div className="min-w-0 flex-1 basis-72">
            <p className="text-sm font-medium text-foreground">{trial.title}</p>
            <p className="text-xs text-muted-foreground">{trial.text}</p>
          </div>
          <div className="flex flex-wrap gap-2">
            {trial.state === "running" && <Button className="rounded-lg" disabled={locked} onClick={() => void act("The flags are kept", () => endKernelTrial(true))}>Keep</Button>}
            <Button variant="outline" className="rounded-lg" disabled={locked} onClick={() => void act("The change is dropped", () => endKernelTrial(false))}>
              {trial.state === "failed" || trial.state === "expired" ? "Dismiss" : "Drop the change"}
            </Button>
          </div>
        </div>
      )}

      <Panel className="flex flex-col gap-4" data-testid="kernel-options">
        <SectionHead icon={ChipIcon} hue="blue" title="Driver options" sub="How a driver treats its hardware">
          <AddButton label="Add a driver option" text="Add" onClick={() => setOption("new")} />
        </SectionHead>
        {data.options.length === 0 && <p className="py-2 text-sm text-muted-foreground">None set. Every driver runs with its own defaults.</p>}
        {data.options.length > 0 && (
          <ul className="divide-y divide-line well p-0">
            {data.options.map((o) => (
              <li key={`${o.driver}.${o.name}`} className="flex items-center gap-2 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className="font-mono text-sm font-medium break-all text-foreground">{o.driver} {o.name}={o.value}</span>
                    <Chip tone={OPTION_STATE[o.state].tone}>{OPTION_STATE[o.state].chip}</Chip>
                  </div>
                  <p className="text-xs text-muted-foreground">{OPTION_STATE[o.state].text}{o.live && o.state !== "active" ? ` Now: ${o.live}.` : ""}</p>
                </div>
                <Button variant="ghost" size="icon" disabled={locked} aria-label={`Change ${o.name}`} title="Change" onClick={() => setOption(o)}><Icon icon={EditIcon} size={14} /></Button>
                <Button variant="ghost" size="icon" disabled={locked} aria-label={`Remove ${o.name}`} title="Remove"
                  onClick={() => void act("Option removed", () => setKernelOption({ driver: o.driver, name: o.name, value: "", remove: true }))}><Icon icon={DeleteIcon} size={14} /></Button>
              </li>
            ))}
          </ul>
        )}
      </Panel>

      <Panel className="flex flex-col gap-4" data-testid="kernel-flags">
        <SectionHead icon={TerminalIcon} hue="orange" title="Boot flags" sub="What the kernel is told when it starts">
          {data.boot && <AddButton label="Add a boot flag" text="Add" onClick={() => setAddingFlag(true)} />}
        </SectionHead>
        {data.flags.length === 0 && <p className="py-2 text-sm text-muted-foreground">{data.boot ? "None set here." : "Cortex cannot write this machine's boot loader."}</p>}
        {data.flags.length > 0 && (
          <ul className="divide-y divide-line well p-0">
            {data.flags.map((f) => (
              <li key={f.flag} className="flex items-center gap-2 px-3 py-2.5">
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                  <span className="font-mono text-sm font-medium break-all text-foreground">{f.flag}</span>
                  <Chip tone={FLAG_STATE[f.state].tone}>{FLAG_STATE[f.state].chip}</Chip>
                </div>
                {f.state !== "leaving" && trial?.state !== "running" && (
                  <Button variant="ghost" size="icon" disabled={locked} aria-label={`Remove ${f.flag}`} title="Remove" onClick={() => void act("Flag removed", () => setKernelFlag(f.flag, true))}><Icon icon={DeleteIcon} size={14} /></Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </Panel>

      {data.elsewhere.length > 0 && (
        <Panel className="flex flex-col gap-4" data-testid="kernel-elsewhere">
          <SectionHead icon={LockIcon} hue="ink" title="Set elsewhere" sub="In force on this machine, not changed here" />
          <ul className="divide-y divide-line well p-0">
            {data.elsewhere.map((e) => (
              <li key={`${e.where} ${e.text}`} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5 px-3 py-2">
                <span className="min-w-0 font-mono text-xs break-all text-foreground">{e.text}</span>
                <span className="text-xs break-all text-muted-foreground">{e.where}</span>
              </li>
            ))}
          </ul>
        </Panel>
      )}

      {option && (
        <OptionDialog edit={option === "new" ? undefined : option} busy={busy} onClose={() => setOption(null)}
          onSave={(r) => void act("Option set", () => setKernelOption(r)).then((ok) => ok && setOption(null))} />
      )}
      {addingFlag && (
        <FlagDialog data={data} busy={busy} onClose={() => setAddingFlag(false)}
          onSave={(flag) => void act("Flag set", () => setKernelFlag(flag, false)).then((ok) => ok && setAddingFlag(false))} />
      )}
      {rebooting && (
        <ConfirmDialog title="Restart the machine?" text={restartText(data)} action="Restart the machine" busy={busy} onConfirm={() => void reboot()} onClose={() => setRebooting(false)} />
      )}
    </div>
  )
}
