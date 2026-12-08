import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { ChevronRightIcon, ClockIcon, EditIcon, Icon, LockIcon, SchedulerIcon, TimerIcon, UserIcon } from "@/lib/icons"
import { formatNextRun } from "@/lib/scheduler"
import type { CronJob, SystemTimer } from "@/lib/types"

function CronMark({ j }: { j: CronJob }) {
  return <GlyphTile icon={SchedulerIcon} hue={j.enabled ? "purple" : "ink"} size="md" className={j.enabled ? undefined : "opacity-50"} />
}

// CronRow is one cron job in the list: when it runs in words, the command,
// who it runs as and where it lives as chips, and when it runs next. Its
// controls open with its record in the side sheet.
export function CronRow({ j, onOpen }: { j: CronJob; onOpen: () => void }) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="cron-row">
      <CronMark j={j} />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate text-sm font-medium text-foreground">{j.describe || j.schedule}</span>
          <Chip mono>{j.schedule}</Chip>
          <Chip icon={UserIcon}>{j.user}</Chip>
          {!j.editable && <Chip icon={LockIcon} title={`Read-only: ${j.source}`}>{j.source}</Chip>}
        </div>
        <p className="truncate font-mono text-xs text-muted-foreground">{j.command}</p>
      </div>
      {j.enabled && j.nextRun && <Chip icon={ClockIcon} className="hidden md:inline-flex">{formatNextRun(j.nextRun)}</Chip>}
      <StatusBadge tone={j.enabled ? "ok" : "idle"} className="shrink-0" compact>{j.enabled ? "On" : "Off"}</StatusBadge>
      <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Show details of job ${j.id}`} title="Schedule, command, controls">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

// CronSheet is one job's record: Edit and the on/off switch on top for a
// job in a user crontab, the schedule and command in full, and Remove alone
// at the bottom. A job in a system file is shown read-only.
export function CronSheet({
  j,
  busy,
  onToggle,
  onEdit,
  onRemove,
  onClose,
}: {
  j: CronJob
  busy: boolean
  onToggle: (on: boolean) => void
  onEdit: () => void
  onRemove: () => void
  onClose: () => void
}) {
  const then = (fn: () => void) => () => {
    onClose()
    fn()
  }
  return (
    <DetailSheet
      title={j.describe || j.schedule}
      subtitle={`${j.schedule} - as ${j.user}`}
      mark={<GlyphTile icon={SchedulerIcon} hue={j.enabled ? "purple" : "ink"} size="lg" />}
      badge={<StatusBadge tone={j.enabled ? "ok" : "idle"}>{j.enabled ? "On" : "Off"}</StatusBadge>}
      onClose={onClose}
      testId="cron-details"
    >
      {j.editable ? (
        <div className="flex flex-col gap-3" data-testid="cron-actions">
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" className="rounded-lg" onClick={then(onEdit)} aria-label={`Edit job ${j.id}`}>
              <Icon icon={EditIcon} size={14} /> Edit
            </Button>
          </div>
          <div className="flex items-center justify-between gap-3 well px-3.5 py-3">
            <label htmlFor={`cron-on-${j.id}`} className="min-w-0 text-xs text-muted-foreground">
              Run on schedule. Off keeps the job in the crontab without running it.
            </label>
            <ToggleSwitch id={`cron-on-${j.id}`} checked={j.enabled} disabled={busy} onChange={onToggle} />
          </div>
        </div>
      ) : (
        <p className="flex items-center gap-1.5 well px-3.5 py-3 text-xs text-muted-foreground">
          <Icon icon={LockIcon} size={12} /> {j.source} belongs to a package and is read-only here.
        </p>
      )}
      <DetailSection title="Schedule">
        <DetailList>
          <DetailRow k="Cron" v={j.schedule} />
          <DetailRow k="Means" v={j.describe} kind="text" />
          <DetailRow k="Next run" v={j.enabled ? formatNextRun(j.nextRun) : "off"} kind="text" />
        </DetailList>
      </DetailSection>
      <DetailSection title="Command">
        <pre className="overflow-auto well p-3 font-mono text-xs whitespace-pre-wrap break-all text-foreground">{j.command}</pre>
      </DetailSection>
      <DetailSection title="Where">
        <DetailList>
          <DetailRow k="Runs as" v={j.user} />
          <DetailRow k="Source" v={j.source} kind="text" />
          <DetailRow k="Line" v={j.id} />
        </DetailList>
      </DetailSection>
      {j.editable && (
        <DangerZone actions={[{ label: "Remove job", aria: `Remove job ${j.id}`, onClick: then(onRemove) }]} testId="cron-danger">
          Removing deletes the line from the crontab of {j.user}. To keep the job without running it, switch it off instead.
        </DangerZone>
      )}
    </DetailSheet>
  )
}

// TimerRow is one systemd timer: what it starts and when. Timers belong to
// packages, so the row is read-only.
export function TimerRow({ t }: { t: SystemTimer }) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="timer-row">
      <GlyphTile icon={TimerIcon} hue="blue" size="md" />
      <div className="min-w-0 flex-1">
        <p className="truncate font-mono text-sm font-medium text-foreground">{t.unit.replace(/\.timer$/, "")}</p>
        <p className="truncate font-mono text-xs text-muted-foreground">{t.activates}</p>
        <p className="truncate text-xs text-foreground sm:hidden">next {formatNextRun(t.next)}</p>
      </div>
      <span className="hidden text-xs text-muted-foreground md:inline">last {t.last ? new Date(t.last).toLocaleString() : "never"}</span>
      <Chip icon={ClockIcon} className="max-sm:hidden">{formatNextRun(t.next)}</Chip>
    </li>
  )
}
