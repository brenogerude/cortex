import { useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { SectionHead } from "@/components/molecules/section-head"
import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select } from "@/components/ui/select"
import { ClockIcon } from "@/lib/icons"
import type { AutoSettings, AutoUpdates } from "@/lib/types"
import { autoSummary, SCOPES } from "@/lib/updates"

// AutoUpdatesPanel sets the system's own automatic updates. Turning them on or
// off happens at once; the rest is saved together.
export function AutoUpdatesPanel({ auto, busy, onSave }: { auto: AutoUpdates; busy: boolean; onSave: (a: AutoSettings) => Promise<boolean> }) {
  const [draft, setDraft] = useState<AutoSettings | null>(null)
  const a = draft ?? auto.set
  const edit = (c: Partial<AutoSettings>) => setDraft({ ...a, ...c })
  const save = async (v: AutoSettings) => {
    if (await onSave(v)) setDraft(null)
  }
  const on = auto.set.on
  return (
    <Panel className="flex flex-col gap-4" data-testid="auto-updates">
      <SectionHead icon={ClockIcon} hue="purple" title="Automatic updates" sub={autoSummary(auto)}>
        <ToggleSwitch checked={on} disabled={busy} aria-label="Automatic updates" onChange={(v) => void save({ ...a, on: v })} />
      </SectionHead>
      {!on && (
        <p className="text-sm text-muted-foreground">
          The system updates itself every day at the hour you choose, with its own unattended-upgrades. It goes on working even when Cortex is stopped.
        </p>
      )}
      {on && !auto.managed && (
        <p className="text-sm text-muted-foreground">Saving here replaces the settings made outside Cortex.</p>
      )}
      <div className="flex flex-col gap-4">
        <SettingRow label="What updates by itself"
          hint={a.scope === "all" ? "A Docker update restarts every container, at that hour." : a.scope === "system" ? "Debian's or Ubuntu's packages. Other repositories wait for you." : "Only fixes for known security holes. The rest waits for you."}>
          <Select value={a.scope} options={SCOPES} onChange={(scope) => edit({ scope })} disabled={busy} aria-label="What updates by itself" className="sm:w-72" />
        </SettingRow>
        <SettingRow label="At" hint="Every day, in this machine's time." htmlFor="auto-at">
          <Input id="auto-at" type="time" value={a.at} disabled={busy} onChange={(e) => edit({ at: e.target.value })} className="w-36 rounded-lg" />
        </SettingRow>
        <SettingRow label="Include the kernel" hint="It is installed and waits; it only takes over when the machine restarts.">
          <ToggleSwitch checked={a.kernel} disabled={busy} onChange={(kernel) => edit({ kernel })} aria-label="Include the kernel" />
        </SettingRow>
        <SettingRow label="Restart services left on the old version" hint="Only those that interrupt nobody. Docker, Samba and the network wait for you.">
          <ToggleSwitch checked={a.services} disabled={busy} onChange={(services) => edit({ services })} aria-label="Restart services left on the old version" />
        </SettingRow>
        <SettingRow label="Restart the machine when an update needs it" hint={a.restart ? "With everything on it, whoever is signed in." : "Never by itself: this page says when a restart is waiting."}>
          <div className="flex items-center gap-3">
            {a.restart && <Input type="time" value={a.restartAt} disabled={busy} aria-label="Restart the machine at" onChange={(e) => edit({ restartAt: e.target.value })} className="w-36 rounded-lg" />}
            <ToggleSwitch checked={a.restart} disabled={busy} onChange={(restart) => edit({ restart })} aria-label="Restart the machine when an update needs it" />
          </div>
        </SettingRow>
      </div>
      {draft && on && (
        <div className="flex justify-end gap-2">
          <Button variant="outline" className="rounded-lg" onClick={() => setDraft(null)}>Cancel</Button>
          <Button className="rounded-lg" disabled={busy || !a.at || !a.restartAt} onClick={() => void save(a)}>Save</Button>
        </div>
      )}
    </Panel>
  )
}
