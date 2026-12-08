import { useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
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
import { createService, ServicesError } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { ServicesData, ServiceSpec } from "@/lib/types"

const BLANK: ServiceSpec = {
  name: "", description: "", execStart: "", workingDirectory: "", user: "", restart: "on-failure", enable: true, start: true,
}

// ServiceCreateDialog registers a new long-running service. The server writes
// /etc/systemd/system/<name>.service, reloads systemd and enables/starts it as
// asked; it checks the program exists and refuses names already installed.
export function ServiceCreateDialog({
  unitDir,
  onClose,
  onSaved,
}: {
  unitDir: string
  onClose: () => void
  onSaved: (d: ServicesData) => void
}) {
  const [sp, setSp] = useState<ServiceSpec>(BLANK)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState("")
  const set = <K extends keyof ServiceSpec>(k: K, v: ServiceSpec[K]) => setSp((p) => ({ ...p, [k]: v }))

  async function save() {
    setSaving(true)
    setError("")
    try {
      onSaved(await createService(sp))
      toast.success(`Registered ${sp.name}`, `${unitDir}/${sp.name}.service written and loaded.`)
      onClose()
    } catch (e) {
      if (e instanceof ServicesError && e.data) onSaved(e.data)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg" data-testid="service-create">
        <DialogHeader>
          <DialogTitle>Register a service</DialogTitle>
          <DialogDescription>
            Runs one program in the background under systemd, restarted if it stops. The unit file goes in {unitDir} and can be
            removed from this page later.
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-3">
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Name
            <Input value={sp.name} placeholder="media-index" maxLength={128} onChange={(e) => set("name", e.target.value)}
              className="rounded-lg font-mono" aria-label="Service name" />
          </label>
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Description
            <Input value={sp.description} placeholder="Media library indexer" maxLength={200}
              onChange={(e) => set("description", e.target.value)} className="rounded-lg" aria-label="Description" />
          </label>
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Command
            <Input value={sp.execStart} placeholder="/usr/bin/python3 /opt/indexer/run.py --watch"
              onChange={(e) => set("execStart", e.target.value)} className="rounded-lg font-mono" aria-label="Command" />
            <span className="text-xs font-normal text-muted-foreground">Start with the program's absolute path.</span>
          </label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
              Working folder
              <Input value={sp.workingDirectory} placeholder="optional" onChange={(e) => set("workingDirectory", e.target.value)}
                className="rounded-lg font-mono" aria-label="Working folder" />
            </label>
            <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
              Run as user
              <Input value={sp.user} placeholder="root" onChange={(e) => set("user", e.target.value)}
                className="rounded-lg font-mono" aria-label="Run as user" />
            </label>
          </div>
          <label className="flex flex-col gap-1 text-sm font-medium text-foreground">
            Restart
            <NativeSelect value={sp.restart} onChange={(e) => set("restart", e.target.value)} aria-label="Restart policy">
              <option value="on-failure">When it fails</option>
              <option value="always">Always</option>
              <option value="no">Never</option>
            </NativeSelect>
          </label>
          <div className="flex flex-col gap-3 border-t border-line pt-3">
            <SettingRow label="Start at boot" htmlFor="svc-enable">
              <ToggleSwitch id="svc-enable" checked={sp.enable} onChange={(v) => set("enable", v)} />
            </SettingRow>
            <SettingRow label="Start now" htmlFor="svc-start">
              <ToggleSwitch id="svc-start" checked={sp.start} onChange={(v) => set("start", v)} />
            </SettingRow>
          </div>
          {error && <p className="text-sm text-danger" role="alert" data-testid="service-error">{error}</p>}
        </div>

        <DialogFooter>
          <Button variant="outline" className="rounded-lg" onClick={onClose}>Cancel</Button>
          <Button className="rounded-lg" onClick={save} disabled={saving || !sp.name.trim() || !sp.execStart.trim()}>
            {saving ? "Registering..." : "Register"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
