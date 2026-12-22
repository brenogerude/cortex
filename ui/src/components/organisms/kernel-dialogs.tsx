import { useCallback, useEffect, useState, type FormEvent } from "react"

import { FormField } from "@/components/molecules/form-field"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Select } from "@/components/ui/select"
import { getKernelCatalog, getKernelDriver } from "@/lib/api"
import { isSwitch, paramHint } from "@/lib/kernel"
import type { KernelCatalog, KernelData, KernelDriver, KernelOption, KernelOptionRequest } from "@/lib/types"

const SWITCH = [{ value: "1", label: "On" }, { value: "0", label: "Off" }]
const SHOWN = 30 // rows of a list; typing narrows it

type Row = { key: string; title: string; sub: string }

// Choices lists what the machine says there is, for a click to pick.
function Choices({ label, rows, disabled, onPick }: { label: string; rows: Row[]; disabled?: boolean; onPick: (key: string) => void }) {
  if (rows.length === 0) return null
  return (
    <ul aria-label={label} className="well flex max-h-56 flex-col overflow-y-auto p-1">
      {rows.slice(0, SHOWN).map((r) => (
        <li key={r.key}>
          <button type="button" disabled={disabled} onClick={() => onPick(r.key)}
            className="flex w-full flex-col gap-0.5 rounded-md px-2.5 py-2 text-left outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50">
            <span className="break-words text-sm text-foreground">{r.title}</span>
            {r.sub && <span className="break-words text-xs text-muted-foreground">{r.sub}</span>}
          </button>
        </li>
      ))}
    </ul>
  )
}

// useCatalog reads what can be set on this machine, once per dialog.
function useCatalog() {
  const [catalog, setCatalog] = useState<KernelCatalog | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    let on = true
    getKernelCatalog().then((c) => on && setCatalog(c), (e) => on && setError(`Could not read what this machine has: ${e instanceof Error ? e.message : String(e)}`))
    return () => {
      on = false
    }
  }, [])
  return { catalog, error }
}

// driverRows are the drivers matching what was typed: the machine's hardware
// first, then the rest its kernel has.
function driverRows(c: KernelCatalog, typed: string): Row[] {
  const q = typed.trim().toLowerCase()
  const has = (...t: string[]) => t.some((x) => x.toLowerCase().includes(q))
  const used = c.inUse.filter((d) => has(d.name, d.name.replaceAll("_", "-"), d.description, ...d.devices))
    .map((d) => ({ key: d.name, title: d.devices.join(", ") || d.description || d.name, sub: d.name }))
  if (q.length < 2) return used
  const here = new Set(c.inUse.map((d) => d.name))
  const rest = c.drivers.filter((d) => !here.has(d) && has(d, d.replaceAll("_", "-")))
  rest.sort((a, b) => Number(b.startsWith(q)) - Number(a.startsWith(q)))
  return [...used, ...rest.map((d) => ({ key: d, title: d, sub: "Not in use on this machine" }))]
}

// OptionDialog sets one option of a driver, picked from what the driver itself
// says it takes. With edit it changes the value of one already set.
export function OptionDialog({ edit, busy, onSave, onClose }: { edit?: KernelOption; busy: boolean; onSave: (r: KernelOptionRequest) => void; onClose: () => void }) {
  const [name, setName] = useState(edit?.driver ?? "")
  const [driver, setDriver] = useState<KernelDriver | null>(null)
  const [picked, setPicked] = useState(edit?.name ?? "")
  const [value, setValue] = useState(edit?.value ?? "")
  const [error, setError] = useState("")
  const [looking, setLooking] = useState(false)
  const { catalog, error: noCatalog } = useCatalog()

  const look = useCallback(async (driverName: string, option: string, keep?: string) => {
    setLooking(true)
    setError("")
    setDriver(null)
    try {
      const d = await getKernelDriver(driverName)
      const p = d.params.find((x) => x.name === option) ?? d.params[0]
      setDriver(d)
      setPicked(p?.name ?? "")
      setValue(keep ?? (isSwitch(p) ? "1" : ""))
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLooking(false)
    }
  }, [])
  useEffect(() => {
    if (edit) void look(edit.driver, edit.name, edit.value)
  }, [edit, look])

  const param = driver?.params.find((p) => p.name === picked)
  const usable = !!driver && !driver.builtin && !!param
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!driver) void look(name.trim(), "")
    else if (usable) onSave({ driver: driver.name, name: picked, value: value.trim(), remove: false })
  }
  const rows = catalog && !edit && !driver ? driverRows(catalog, name) : []
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-lg" data-testid="kernel-option-dialog">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{edit ? `Change ${edit.name}` : "Add a driver option"}</DialogTitle>
            <DialogDescription>It applies in every start of this machine, after kernel updates too.</DialogDescription>
          </DialogHeader>
          <FormField id="kernel-driver" label="Driver" hint={driver?.description || "Pick the hardware, or search every driver this kernel has."}>
            <div className="flex gap-2">
              <Input id="kernel-driver" value={name} disabled={!!edit} autoComplete="off" autoCapitalize="none" spellCheck={false} className="min-w-0 flex-1 rounded-lg font-mono"
                onChange={(e) => {
                  setName(e.target.value)
                  setDriver(null)
                }} />
              {!edit && <Button type="button" variant="outline" className="shrink-0 rounded-lg" disabled={!name.trim() || looking || !!driver} onClick={() => void look(name.trim(), "")}>{looking ? "Reading..." : "Show options"}</Button>}
            </div>
          </FormField>
          <Choices label="Drivers" rows={rows} disabled={looking}
            onPick={(d) => {
              setName(d)
              void look(d, "")
            }} />
          {!edit && !driver && !catalog && !noCatalog && <p className="text-sm text-muted-foreground">Reading the hardware...</p>}
          {!edit && noCatalog && <p className="text-sm text-danger" role="alert">{noCatalog}</p>}
          {error && <p className="text-sm text-danger" role="alert">{error}</p>}
          {driver?.builtin && <p className="text-sm text-warning">This driver is part of the kernel itself. Add its option as a boot flag instead: <span className="font-mono">{driver.name}.option=value</span></p>}
          {driver && driver.params.length === 0 && <p className="text-sm text-muted-foreground">This driver takes no options.</p>}
          {usable && (
            <>
              <FormField id="kernel-param" label="Option" hint={param.description}>
                <Select id="kernel-param" aria-label="Option" value={picked} disabled={!!edit} options={driver.params.map((p) => ({ value: p.name, label: p.name }))}
                  onChange={(v) => {
                    setPicked(v)
                    setValue(isSwitch(driver.params.find((p) => p.name === v)) ? "1" : "")
                  }} />
              </FormField>
              <FormField id="kernel-value" label="Value" hint={isSwitch(param) ? undefined : paramHint(param)}>
                {isSwitch(param)
                  ? <Select id="kernel-value" aria-label="Value" value={value} options={SWITCH} onChange={setValue} />
                  : <Input id="kernel-value" value={value} autoComplete="off" autoCapitalize="none" spellCheck={false} className="rounded-lg font-mono" onChange={(e) => setValue(e.target.value)} />}
              </FormField>
              {driver.storage && <p className="text-sm text-warning">This driver runs disks or filesystems. If the system starts from one of them, a wrong value can keep it from starting, and driver options have no trial start.</p>}
            </>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
            <Button type="submit" className="rounded-lg" disabled={busy || !usable || !value.trim()}>{edit ? "Save" : "Add"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

// FlagDialog adds one flag to the kernel command line.
export function FlagDialog({ data, busy, onSave, onClose }: { data: KernelData; busy: boolean; onSave: (flag: string) => void; onClose: () => void }) {
  const [flag, setFlag] = useState("")
  const { catalog, error } = useCatalog()
  const [key, set] = flag.trim().split("=", 2)
  const q = key.toLowerCase()
  const known = catalog?.flags.find((p) => p.name === key)
  const rows = set !== undefined || known ? [] : (catalog?.flags ?? []).filter((p) => `${p.name} ${p.description}`.toLowerCase().includes(q))
    .map((p) => ({ key: p.name, title: p.name, sub: [p.description, p.live && `Now: ${p.live}`].filter(Boolean).join(". ") }))
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="kernel-flag-dialog">
        <form className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (flag.trim()) onSave(flag.trim())
          }}>
          <DialogHeader>
            <DialogTitle>Add a boot flag</DialogTitle>
            <DialogDescription>
              {data.trials
                ? "The next restart tries it once. If the machine does not come back, turning its power off and on starts it without the flag."
                : "This machine cannot try a flag first: a wrong one can keep it from starting, and undoing that takes its boot disk in another computer. Cortex keeps a copy of the file it changes."}
            </DialogDescription>
          </DialogHeader>
          <FormField id="kernel-flag" label="Flag" hint="A name, or name=value. The list has the options of what is built into this kernel; it takes others too, from its documentation.">
            <Input id="kernel-flag" value={flag} autoComplete="off" autoCapitalize="none" spellCheck={false} className="rounded-lg font-mono" onChange={(e) => setFlag(e.target.value)} />
          </FormField>
          <Choices label="Known flags" rows={rows}
            onPick={(name) => {
              setFlag(`${name}=`)
              document.getElementById("kernel-flag")?.focus()
            }} />
          {known && <p className="text-sm text-muted-foreground">{[known.description, paramHint(known)].filter(Boolean).join(" ")}</p>}
          {error && <p className="text-sm text-danger" role="alert">{error}</p>}
          <DialogFooter>
            <Button type="button" variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
            <Button type="submit" className="rounded-lg" disabled={busy || !flag.trim()}>Add</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
