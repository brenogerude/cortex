import { useCallback, useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { NativeSelect } from "@/components/atoms/native-select"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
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
import { ChevronRightIcon, ClockIcon, Icon, LoadingIcon, NetworkIcon, PlayIcon, PowerIcon, RefreshIcon, RestartIcon, ServerStackIcon, StopIcon, type IconGlyph } from "@/lib/icons"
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

// The one-line name of each daemon, under its name on the card.
const TITLE: Record<SmbDaemon, string> = {
  smbd: "File server",
  nmbd: "NetBIOS name service",
}

// What each daemon does, shown in its sheet.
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

// label names a select value the way its options do, falling back to the
// raw smb.conf value.
function label(list: { value: string; label: string }[], v: string): string {
  return list.find((o) => o.value === v)?.label ?? (v === "default" ? "Default" : v)
}

// Summary is the one-line read of the service: is it serving, how many
// shares, and the two settings that decide which clients get in.
function Summary({ st }: { st: SmbStatus }) {
  const proto = st.global.minProtocol || st.defaults.minProtocol
  const enc = st.global.encryption || st.defaults.encryption
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="smb-summary">
      <FigureStrip>
        <Figure label="Service" value={st.running ? "Online" : "Offline"} sub={st.enabled ? "smbd on at boot" : "smbd off at boot"} tone={st.running ? "ok" : "bad"} />
        <Figure testId="smb-shares" label="Shares" value={String(st.shares.length)} sub="managed in Shared Folders" />
        <Figure label="Min protocol" value={label(PROTOCOLS, proto)} sub={st.global.minProtocol ? "set in smb.conf" : "Samba default"} />
        <Figure label="Encryption" value={label(ENCRYPTION, enc)} sub={st.global.guestAccess ? "guests mapped" : "no guest mapping"} tone={enc === "required" ? "ok" : undefined} />
      </FigureStrip>
    </div>
  )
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
      <Panel className="flex flex-col items-center justify-center gap-2 py-8 text-sm text-muted-foreground">
        {loadError ? (
          <>
            <p className="max-w-full text-center text-danger">Could not read the SMB service: {loadError}</p>
            <Button variant="outline" size="sm" onClick={load}>Try again</Button>
          </>
        ) : (
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        )}
      </Panel>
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
      <Panel className="flex flex-col gap-2 text-sm" data-testid="smb-not-installed">
        <div><StatusBadge tone="bad">Not installed</StatusBadge></div>
        <p className="text-muted-foreground">
          Samba (smbd) is not installed on this host. Install the samba package, then refresh.
        </p>
        <div>
          <Button variant="outline" size="sm" onClick={onRefresh}>Refresh</Button>
        </div>
      </Panel>
    )
  }

  const confirm = confirming ? CONFIRM[confirming.unit][confirming.action] : undefined
  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={onRefresh} disabled={refreshing} aria-label="Refresh SMB status">
          <Icon icon={RefreshIcon} size={15} className={refreshing ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
      </HeaderActions>
      <Panel className="flex flex-col gap-4" aria-label="Service">
        <header className="flex items-center gap-2.5">
          <div className="min-w-0 flex-1">
            <h2 className="truncate text-sm leading-5 font-medium text-foreground">Samba</h2>
            <p className="micro truncate">{st.configPath}</p>
          </div>
          <StatusBadge tone={st.running ? "ok" : "bad"} pulse={st.running}>
            {st.running ? "Shares online" : "Shares offline"}
          </StatusBadge>
        </header>
        <Summary st={st} />
        <div className="grid gap-3 sm:grid-cols-2">
          {st.units.map((u) => (
            <DaemonCard key={u.name} unit={u} busy={busy} onAction={ask} />
          ))}
        </div>
      </Panel>

      <Panel>
        {st.error ? (
          <p className="text-sm text-danger" role="alert">{st.error}</p>
        ) : (
          <GlobalForm key={JSON.stringify(st.global)} st={st} onStatus={onStatus} />
        )}
      </Panel>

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

// DaemonCard is one Samba daemon: its mark, role and systemd state on the
// card; its record and controls in a side sheet, with Stop alone at the
// bottom. Actions are labeled with the daemon name so smbd and nmbd never mix.
function DaemonCard({
  unit: u,
  busy,
  onAction,
}: {
  unit: SmbUnit
  busy: string | null
  onAction: (unit: SmbDaemon, action: SmbAction) => void
}) {
  const [open, setOpen] = useState(false)
  const name = u.name as SmbDaemon
  const loaded = u.load === "loaded"
  const running = u.active === "active"
  const enabled = u.unitFile === "enabled"
  const tone = unitTone(u)
  const label = !loaded ? "Not installed" : running ? "Running" : u.active === "failed" ? "Failed" : u.active === "inactive" ? "Stopped" : u.active
  const mark = (
    <GlyphTile icon={name === "smbd" ? ServerStackIcon : NetworkIcon} hue={tone === "ok" ? "green" : tone === "bad" ? "orange" : "ink"} size="lg" className={tone === "idle" ? "opacity-50" : undefined} />
  )
  const go = (action: SmbAction) => () => {
    setOpen(false)
    onAction(name, action)
  }
  const btn = (action: SmbAction, text: string, icon: IconGlyph) => (
    <Button key={action} variant="outline" size="sm" className="rounded-lg" disabled={!!busy} onClick={go(action)} aria-label={`${text} ${name}`}>
      <Icon icon={busy === `${name}:${action}` ? LoadingIcon : icon} size={14} className={busy === `${name}:${action}` ? "animate-spin" : undefined} /> {text}
    </Button>
  )
  return (
    <article className="flex flex-col gap-3 well p-4" data-testid={`daemon-${name}`}>
      <header className="flex items-start gap-3">
        {mark}
        <div className="min-w-0 flex-1">
          <p className="truncate font-mono text-[15px] leading-5 font-semibold text-foreground">{name}</p>
          <p className="mt-0.5 truncate text-xs text-muted-foreground">{TITLE[name] ?? ""}</p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <StatusBadge tone={tone} pulse={running} className="mr-1" compact>{label}</StatusBadge>
          <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${name}`} title="State and controls">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>
      {loaded && (
        <div className="flex flex-wrap gap-1.5" data-testid={`daemon-chips-${name}`}>
          <Chip icon={PowerIcon} tone={enabled ? "ok" : "warn"}>{enabled ? "On at boot" : `${u.unitFile || "off"} at boot`}</Chip>
          {running && u.since && <Chip icon={ClockIcon}>since {u.since}</Chip>}
        </div>
      )}

      {open && (
        <DetailSheet title={name} subtitle={TITLE[name]} mark={mark} badge={<StatusBadge tone={tone} pulse={running}>{label}</StatusBadge>} onClose={() => setOpen(false)} testId={`daemon-details-${name}`}>
          {loaded && (
            <div className="flex flex-wrap gap-2" data-testid={`daemon-actions-${name}`}>
              {running ? btn("restart", "Restart", RestartIcon) : btn("start", "Start", PlayIcon)}
              {enabled ? btn("disable", "Disable at boot", PowerIcon) : btn("enable", "Enable at boot", PowerIcon)}
            </div>
          )}
          <DetailSection title="Role">
            <p className="well px-3.5 py-3 text-xs text-muted-foreground">{ROLE[name] ?? ""}</p>
          </DetailSection>
          <DetailSection title="systemd unit">
            <DetailList>
              <DetailRow k="Load" v={u.load} />
              <DetailRow k="Active" v={u.active} />
              <DetailRow k="Sub state" v={u.sub} />
              <DetailRow k="At boot" v={u.unitFile || "off"} />
              <DetailRow k="Since" v={u.since} kind="text" />
            </DetailList>
          </DetailSection>
          {loaded && running && (
            <DangerZone actions={[{ label: `Stop ${name}`, aria: `Stop ${name}`, icon: StopIcon, onClick: go("stop") }]} testId={`daemon-danger-${name}`}>
              {name === "smbd" ? "Stopping smbd disconnects every client and takes every share offline until it starts again." : "Stopping nmbd hides the server from older Windows clients browsing by name. Shares keep working."}
            </DangerZone>
          )}
        </DetailSheet>
      )}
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
          onChange={(e) => set("workgroup", e.target.value)} className="w-full rounded-lg sm:w-48" />
      </SettingRow>
      <SettingRow label="NetBIOS name" hint="The name clients see when browsing the network." htmlFor="smb-netbios">
        <Input id="smb-netbios" value={g.netbiosName} placeholder={st.defaults.netbiosName} maxLength={15}
          onChange={(e) => set("netbiosName", e.target.value)} className="w-full rounded-lg sm:w-48" />
      </SettingRow>
      <SettingRow label="Server description" hint="server string, shown next to the name in some clients." htmlFor="smb-string">
        <Input id="smb-string" value={g.serverString} placeholder={st.defaults.serverString} maxLength={64}
          onChange={(e) => set("serverString", e.target.value)} className="w-full rounded-lg sm:w-48" />
      </SettingRow>
      <SettingRow label="Minimum protocol" hint="Clients older than this are refused." htmlFor="smb-proto">
        <NativeSelect id="smb-proto" value={g.minProtocol} onChange={(e) => set("minProtocol", e.target.value)} className="w-full sm:w-48">
          <option value="">Default ({st.defaults.minProtocol})</option>
          {options(PROTOCOLS, g.minProtocol).map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        </NativeSelect>
      </SettingRow>
      <SettingRow label="Encryption" hint="server smb encrypt, for SMB 3 clients. Required refuses clients without it." htmlFor="smb-encrypt">
        <NativeSelect id="smb-encrypt" value={g.encryption} onChange={(e) => set("encryption", e.target.value)} className="w-full sm:w-48">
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
