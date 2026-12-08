import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { ChevronRightIcon, Icon, LoadingIcon, LockIcon, PowerIcon, ServicesIcon } from "@/lib/icons"
import { bootLabel, serviceState } from "@/lib/services"
import type { SystemService } from "@/lib/types"

// ServiceMark is a unit's tile, tinted by its state.
export function ServiceMark({ s, size = "lg" }: { s: SystemService; size?: "md" | "lg" }) {
  const tone = serviceState(s).tone
  const hue = tone === "ok" ? "green" : tone === "bad" ? "orange" : tone === "warn" ? "blue" : "ink"
  return <GlyphTile icon={ServicesIcon} hue={hue} size={size} className={tone === "idle" ? "opacity-50" : undefined} />
}

// ServiceRow is one systemd unit in the list: its mark, name and what it is,
// where it came from as chips, whether it starts at boot, and its state. A
// unit has no controls here; they open with its record in the side sheet.
export function ServiceRow({ s, busy, onOpen }: { s: SystemService; busy: boolean; onOpen: () => void }) {
  const st = serviceState(s)
  const boot = s.unitFile === "enabled" || s.unitFile === "enabled-runtime"
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="service-row">
      <ServiceMark s={s} size="md" />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate font-mono text-sm font-medium text-foreground">{s.name}</span>
          {s.managed && <Chip tone="brand">Cortex</Chip>}
          {s.custom && !s.managed && <Chip>Added here</Chip>}
          {s.template && <Chip>Template</Chip>}
          {s.protected && <Chip icon={LockIcon} title={`Protected: ${s.protected}`}>Protected</Chip>}
        </div>
        {s.description && <p className="truncate text-xs text-muted-foreground">{s.description}</p>}
      </div>
      <Chip icon={PowerIcon} tone={boot ? "ok" : "neutral"} className="hidden md:inline-flex">{bootLabel(s.unitFile)}</Chip>
      {busy && <Icon icon={LoadingIcon} size={14} className="animate-spin text-muted-foreground" />}
      <StatusBadge tone={st.tone} pulse={st.tone === "ok"} className="shrink-0" compact>{st.label}</StatusBadge>
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of ${s.name}`} title="Status, log, unit file, controls">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}
