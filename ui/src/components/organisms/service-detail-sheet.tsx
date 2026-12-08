import { useEffect, useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet, type DangerAction } from "@/components/molecules/detail-sheet"
import { ServiceMark } from "@/components/molecules/service-row"
import { Button } from "@/components/ui/button"
import { getServiceDetail } from "@/lib/api"
import { DeleteIcon, Icon, LoadingIcon, LockIcon, PlayIcon, RestartIcon, StopIcon } from "@/lib/icons"
import { bootLabel, canToggleBoot, isRunning, serviceState } from "@/lib/services"
import type { ServiceAction, ServiceDetail, SystemService } from "@/lib/types"

function origin(s: SystemService): string {
  if (s.managed) return "Cortex"
  if (s.custom) return "Added here"
  return "Installed package"
}

// ServiceDetailSheet is one unit's whole record: its controls on top, its
// systemd state, then `systemctl status` (state plus latest log lines) and its
// unit file, read when the sheet opens. Stop and Remove sit alone at the
// bottom. Every control closes the sheet and hands the action to the page,
// which asks first where it can take something offline.
export function ServiceDetailSheet({
  service: s,
  busy,
  onAction,
  onClose,
}: {
  service: SystemService
  busy: boolean
  onAction: (action: ServiceAction | "delete") => void
  onClose: () => void
}) {
  const [d, setD] = useState<ServiceDetail | null>(null)
  const [error, setError] = useState("")

  useEffect(() => {
    let live = true
    getServiceDetail(s.name)
      .then((v) => live && setD(v))
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)))
    return () => {
      live = false
    }
  }, [s.name])

  const st = serviceState(s)
  const running = isRunning(s)
  const locked = s.protected !== ""
  const self = s.protected === "it is Cortex itself"
  const off = busy || s.template
  const why = locked ? `Protected: ${s.protected}` : undefined
  const go = (action: ServiceAction | "delete") => () => {
    onClose()
    onAction(action)
  }

  const danger: DangerAction[] = []
  if (running && !s.template) danger.push({ label: "Stop service", aria: `Stop ${s.name}`, icon: StopIcon, onClick: go("stop"), disabled: off || locked, title: why })
  if (s.custom && !locked && !s.name.startsWith("snap.")) danger.push({ label: "Remove service", aria: `Remove ${s.name}`, icon: DeleteIcon, onClick: go("delete"), disabled: off })

  return (
    <DetailSheet
      title={<span className="font-mono">{s.name}</span>}
      subtitle={s.description || `${s.name}.service`}
      mark={<ServiceMark s={s} />}
      badge={<StatusBadge tone={st.tone} pulse={st.tone === "ok"}>{st.label}</StatusBadge>}
      onClose={onClose}
      testId="service-detail"
    >
      {!s.template && (
        <div className="flex flex-col gap-3" data-testid="service-actions">
          <div className="flex flex-wrap items-center gap-2">
            {running ? (
              <Button variant="outline" size="sm" className="rounded-lg" disabled={off || locked} title={why} onClick={go("restart")} aria-label={`Restart ${s.name}`}>
                <Icon icon={RestartIcon} size={14} /> Restart
              </Button>
            ) : (
              <Button variant="outline" size="sm" className="rounded-lg" disabled={off || self} title={self ? why : undefined} onClick={go("start")} aria-label={`Start ${s.name}`}>
                <Icon icon={PlayIcon} size={14} /> Start
              </Button>
            )}
            {locked && <Chip icon={LockIcon} title={why}>Protected</Chip>}
          </div>
          {canToggleBoot(s) && (
            <div className="flex items-center justify-between gap-3 well px-3.5 py-3">
              <label htmlFor={`boot-${s.name}`} className="min-w-0 text-xs text-muted-foreground">
                Start at boot
              </label>
              <ToggleSwitch
                id={`boot-${s.name}`}
                checked={s.unitFile === "enabled"}
                disabled={off || (locked && s.unitFile === "enabled")}
                onChange={(v) => go(v ? "enable" : "disable")()}
              />
            </div>
          )}
        </div>
      )}

      <DetailSection title="Unit">
        <DetailList>
          <DetailRow k="Name" v={`${s.name}.service`} />
          <DetailRow k="Origin" v={origin(s)} kind="text" />
          <DetailRow k="Load" v={s.load} />
          <DetailRow k="Active" v={`${s.active} (${s.sub})`} />
          <DetailRow k="At boot" v={bootLabel(s.unitFile)} kind="text" />
          <DetailRow k="Protected" v={s.protected} kind="text" />
          <DetailRow k="Template" v={s.template ? "yes, runs only as instances" : ""} kind="text" />
        </DetailList>
      </DetailSection>

      {error && <p className="text-sm text-danger" role="alert">{error}</p>}
      {!d && !error && <Icon icon={LoadingIcon} size={20} className="animate-spin text-muted-foreground" />}
      {d && (
        <>
          <DetailSection title="Status and recent log">
            <pre className="max-h-80 overflow-auto well p-3 font-mono text-xs whitespace-pre text-foreground">{d.status || "(no output)"}</pre>
          </DetailSection>
          <DetailSection title="Unit file">
            <pre className="max-h-80 overflow-auto well p-3 font-mono text-xs whitespace-pre text-foreground">{d.unitText || "(no output)"}</pre>
          </DetailSection>
        </>
      )}

      <DangerZone actions={danger} testId="service-danger">
        {s.custom
          ? "Stopping takes the service offline until it starts again. Removing stops and disables it and deletes its unit file; Cortex keeps a copy in its backups."
          : "Stopping takes the service offline until it starts again or the next boot."}
      </DangerZone>
    </DetailSheet>
  )
}
