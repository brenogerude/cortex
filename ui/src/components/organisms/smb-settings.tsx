import { useCallback, useEffect, useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { ActionsMenu, type MenuAction } from "@/components/molecules/actions-menu"
import { HeaderActions } from "@/components/molecules/header-actions"
import { SettingRow } from "@/components/molecules/setting-row"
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
import { getSmb, setSmbGlobal, SmbError, smbService, type SmbAction, type SmbDaemon } from "@/lib/api"
import { Icon, LoadingIcon, PlayIcon, PowerIcon, RefreshIcon, RestartIcon, StopIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { SmbGlobal, SmbStatus, SmbUnit } from "@/lib/types"

const PROTOCOLS = [
  { value: "SMB2", label: "SMB 2.0" },
  { value: "SMB2_10", label: "SMB 2.1" },
  { value: "SMB3", label: "SMB 3.0" },
  { value: "SMB3_11", label: "SMB 3.1.1" },
]

const ENCRYPTION = [
  { value: "off", label: "Off" },
  { value: "if_required", label: "Only if the client asks" },
  { value: "desired", label: "Preferred" },
  { value: "required", label: "Required" },
]

// What each daemon does, shown on its card.
const ROLE: Record<SmbDaemon, string> = {
  smbd: "File server: serves the shares. Stopping it disconnects every client.",
  nmbd: "NetBIOS name service: lets older Windows clients find the server by name. Shares keep working without it.",
}

type Confirm = { title: string; body: string; button: string }

// Actions that drop clients or change boot behavior ask first; the rest run
// on click. Keyed per daemon because stopping nmbd costs far less than smbd.
const CONFIRM: Record<SmbDaemon, Partial<Record<SmbAction, Confirm>>> = {
  smbd: {
    stop: {
      title: "Stop smbd?",
      body: "The file server stops now. Every connected client is disconnected and open files may lose unsaved changes. The shares come back when smbd is started again.",
      button: "Stop smbd",
    },
    restart: {
      title: "Restart smbd?",
      body: "Connected clients are dropped for a few seconds and reconnect on their own; copies in progress may fail.",
      button: "Restart smbd",
    },
    disable: {
      title: "Disable smbd at boot?",
      body: "smbd keeps running now, but after the next reboot the shares are unavailable until it is started by hand.",
      button: "Disable at boot",
    },
  },
  nmbd: {
    stop: {
      title: "Stop nmbd?",
      body: "Shares stay available by IP address and DNS name. Older Windows clients stop finding the server by its NetBIOS name until nmbd runs again.",
      button: "Stop nmbd",
    },
    disable: {
      title: "Disable nmbd at boot?",
      body: "nmbd keeps running now but will not start after the next reboot.",
      button: "Disable at boot",
    },
  },
}

function unitTone(u: SmbUnit): Tone {
  if (u.load !== "loaded" || u.active === "failed") return "bad"
  if (u.active === "active") return "ok"
  return u.active === "inactive" ? "idle" : "warn"
}

// SmbSettings is the live Samba service: daemon state and controls, then the
// [global] settings of smb.conf. Shares are listed read-only; they are
// managed under Shared Folders.
export function SmbSettings() {
  const [st, setSt] = useState<SmbStatus | null>(null)
  const [loadError, setLoadError] = useState("")
  const [loading, setLoading] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setSt(await getSmb())
      setLoadError("")
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  if (!st) {
    return (
      <div className="flex flex-col items-center justify-center gap-2 py-8 text-sm text-muted-foreground">
        {loadError ? (
          <>
            <p className="max-w-full text-center text-danger">Could not read the SMB service: {loadError}</p>
            <Button variant="outline" size="sm" onClick={load}>Try again</Button>
          </>
        ) : (
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        )}
      </div>
    )
  }
  return <SmbPanel st={st} onStatus={setSt} onRefresh={load} refreshing={loading} />
}

export function SmbPanel({
  st,
  onStatus,
  onRefresh,
  refreshing,
}: {
  st: SmbStatus
  onStatus: (s: SmbStatus) => void
  onRefresh: () => void
  refreshing: boolean
}) {
  const [busy, setBusy] = useState<string | null>(null) // "unit:action"
  const [confirming, setConfirming] = useState<{ unit: SmbDaemon; action: SmbAction } | null>(null)

  async function run(unit: SmbDaemon, action: SmbAction) {
    setConfirming(null)
    setBusy(`${unit}:${action}`)
    try {
      onStatus(await smbService(unit, action))
      toast.success(`${unit}: ${action} done`)
    } catch (e) {
      if (e instanceof SmbError && e.status) onStatus(e.status)
      toast.error(`${unit}: ${action} failed`, e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(null)
    }
  }

  function ask(unit: SmbDaemon, action: SmbAction) {
    if (CONFIRM[unit][action]) setConfirming({ unit, action })
    else void run(unit, action)
  }

  if (!st.installed) {
    return (
      <div className="flex flex-col gap-2 py-6 text-sm" data-testid="smb-not-installed">
        <div><StatusBadge tone="bad">Not installed</StatusBadge></div>
        <p className="text-muted-foreground">
          Samba (smbd) is not installed on this host. Install the samba package, then refresh.
        </p>
        <div>
          <Button variant="outline" size="sm" onClick={onRefresh}>Refresh</Button>
        </div>
      </div>
    )
  }

  const confirm = confirming ? CONFIRM[confirming.unit][confirming.action] : undefined
  return (
    <div className="flex flex-col gap-6">
      <section className="flex flex-col gap-3" aria-label="Service">
        <HeaderActions>
          <Button variant="ghost" className="rounded-lg" onClick={onRefresh} disabled={refreshing} aria-label="Refresh SMB status">
            <Icon icon={RefreshIcon} size={15} className={refreshing ? "animate-spin" : undefined} />
            <span className="hidden sm:inline">Refresh</span>
          </Button>
        </HeaderActions>
        <header className="flex flex-wrap items-center gap-2">
          <h3 className="text-sm font-medium text-foreground">Samba daemons</h3>
          <StatusBadge tone={st.running ? "ok" : "bad"} pulse={st.running}>
            {st.running ? "Shares online" : "Shares offline"}
          </StatusBadge>
        </header>
        <div className="grid gap-3 sm:grid-cols-2">
          {st.units.map((u) => (
            <DaemonCard key={u.name} unit={u} busy={busy} onAction={ask} />
          ))}
        </div>
      </section>

      {st.error ? (
        <p className="text-sm text-danger" role="alert">{st.error}</p>
      ) : (
        <GlobalForm key={JSON.stringify(st.global)} st={st} onStatus={onStatus} />
      )}

      <section className="flex flex-col gap-1 border-t border-line pt-3 text-xs text-muted-foreground" aria-label="Shares">
        <p data-testid="smb-shares">
          {st.shares.length} share{st.shares.length === 1 ? "" : "s"} defined in {st.configPath}
          {st.shares.length > 0 ? `: ${st.shares.join(", ")}` : ""}.
        </p>
      </section>

      {confirming && confirm && (
        <Dialog open onOpenChange={(v) => !v && setConfirming(null)}>
          <DialogContent className="sm:max-w-md">
            <DialogHeader>
              <DialogTitle>{confirm.title}</DialogTitle>
              <DialogDescription>{confirm.body}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" onClick={() => setConfirming(null)} className="rounded-lg">Cancel</Button>
              <Button variant="destructive" onClick={() => run(confirming.unit, confirming.action)} className="rounded-lg">
                {confirm.button}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}

// DaemonCard is one Samba daemon: its systemd state and its own controls in
// its menu. Actions are labeled with the daemon name so smbd and nmbd never
// mix.
function DaemonCard({
  unit: u,
  busy,
  onAction,
}: {
  unit: SmbUnit
  busy: string | null
  onAction: (unit: SmbDaemon, action: SmbAction) => void
}) {
  const name = u.name as SmbDaemon
  const loaded = u.load === "loaded"
  const running = u.active === "active"
  const enabled = u.unitFile === "enabled"
  const act = (action: SmbAction, idle: string, icon: MenuAction["icon"], tone?: MenuAction["tone"]): MenuAction => ({
    label: idle, aria: `${idle} ${name}`, icon: busy === `${name}:${action}` ? LoadingIcon : icon, spin: busy === `${name}:${action}`,
    disabled: !!busy, run: () => onAction(name, action), tone,
  })
  const actions: MenuAction[] = !loaded ? [] : [
    ...(running ? [act("restart", "Restart", RestartIcon), act("stop", "Stop", StopIcon, "danger")] : [act("start", "Start", PlayIcon)]),
    enabled ? act("disable", "Disable at boot", PowerIcon) : act("enable", "Enable at boot", PowerIcon),
  ]

  return (
    <article className="flex flex-col gap-2 well p-3" data-testid={`daemon-${name}`}>
      <header className="flex flex-wrap items-center gap-2">
        <span className="font-mono text-sm font-medium text-foreground">{name}</span>
        <span className="ml-auto order-last"><ActionsMenu name={name} actions={actions} /></span>
        <StatusBadge tone={unitTone(u)} pulse={running}>
          {!loaded ? "Not installed" : `${u.active} (${u.sub})`}
        </StatusBadge>
        {loaded && <StatusBadge tone={enabled ? "ok" : "warn"}>{enabled ? "On at boot" : `${u.unitFile || "off"} at boot`}</StatusBadge>}
      </header>
      <p className="text-xs text-muted-foreground">{ROLE[name] ?? ""}</p>
      {running && u.since && <p className="text-xs text-muted-foreground">Active since <span className="num">{u.since}</span></p>}
    </article>
  )
}

// options adds the file's current value when it is not one the UI offers, so
// opening the form never silently changes it.
function options(list: { value: string; label: string }[], current: string) {
  return current && !list.some((o) => o.value === current) ? [...list, { value: current, label: `${current} (from smb.conf)` }] : list
}

function GlobalForm({ st, onStatus }: { st: SmbStatus; onStatus: (s: SmbStatus) => void }) {
  const [g, setG] = useState<SmbGlobal>(st.global)
  const [saving, setSaving] = useState(false)
  const dirty = JSON.stringify(g) !== JSON.stringify(st.global)
  const set = <K extends keyof SmbGlobal>(k: K, v: SmbGlobal[K]) => setG((prev) => ({ ...prev, [k]: v }))

  async function save() {
    setSaving(true)
    try {
      onStatus(await setSmbGlobal({ ...g, workgroup: g.workgroup.trim(), netbiosName: g.netbiosName.trim(), serverString: g.serverString.trim() }))
      toast.success("Saved SMB settings", st.running ? "smbd reloaded smb.conf; connected clients stay connected." : "Applied the next time SMB starts.")
    } catch (e) {
      if (e instanceof SmbError && e.status) onStatus(e.status)
      toast.error("Could not save SMB settings", e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="flex flex-col gap-4" aria-label="Global settings">
      <div>
        <h3 className="text-sm font-medium text-foreground">Global settings</h3>
        <p className="text-xs text-muted-foreground">
          The [global] section of {st.configPath}. A blank field removes the line so Samba's default (shown greyed) applies.
          The previous file is kept as smb.conf.cortex.bak.
        </p>
      </div>
      <SettingRow label="Workgroup" hint="Windows workgroup the server announces itself in." htmlFor="smb-workgroup">
        <Input id="smb-workgroup" value={g.workgroup} placeholder={st.defaults.workgroup} maxLength={15}
          onChange={(e) => set("workgroup", e.target.value)} className="w-48 rounded-lg" />
      </SettingRow>
      <SettingRow label="NetBIOS name" hint="The name clients see when browsing the network." htmlFor="smb-netbios">
        <Input id="smb-netbios" value={g.netbiosName} placeholder={st.defaults.netbiosName} maxLength={15}
          onChange={(e) => set("netbiosName", e.target.value)} className="w-48 rounded-lg" />
      </SettingRow>
      <SettingRow label="Server description" hint="server string, shown next to the name in some clients." htmlFor="smb-string">
        <Input id="smb-string" value={g.serverString} placeholder={st.defaults.serverString} maxLength={64}
          onChange={(e) => set("serverString", e.target.value)} className="w-48 rounded-lg" />
      </SettingRow>
      <SettingRow label="Minimum protocol" hint="Clients older than this are refused." htmlFor="smb-proto">
        <NativeSelect id="smb-proto" value={g.minProtocol} onChange={(e) => set("minProtocol", e.target.value)} className="w-48">
          <option value="">Default ({st.defaults.minProtocol})</option>
          {options(PROTOCOLS, g.minProtocol).map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        </NativeSelect>
      </SettingRow>
      <SettingRow label="Encryption" hint="server smb encrypt, for SMB 3 clients. Required refuses clients without it." htmlFor="smb-encrypt">
        <NativeSelect id="smb-encrypt" value={g.encryption} onChange={(e) => set("encryption", e.target.value)} className="w-48">
          <option value="">Default</option>
          {options(ENCRYPTION, g.encryption).map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        </NativeSelect>
      </SettingRow>
      <SettingRow
        label="Guest access for unknown users"
        hint="map to guest = bad user. Each share still decides with its own guest ok setting."
        htmlFor="smb-guest"
      >
        <ToggleSwitch id="smb-guest" checked={g.guestAccess} onChange={(v) => set("guestAccess", v)} />
      </SettingRow>
      <div className="flex justify-end gap-2">
        <Button variant="ghost" className="rounded-lg" disabled={!dirty || saving} onClick={() => setG(st.global)}>
          Reset
        </Button>
        <Button className="rounded-lg" disabled={!dirty || saving} onClick={save}>
          {saving ? "Saving..." : "Save"}
        </Button>
      </div>
    </section>
  )
}
