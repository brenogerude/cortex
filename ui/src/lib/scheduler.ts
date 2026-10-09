// scheduler.ts - pure helpers for the Scheduler page: schedule presets, a
// quick client-side shape check (the server is the real validator), and how
// a next run time reads.

export const SCHEDULE_PRESETS: { label: string; value: string }[] = [
  { label: "Every 5 minutes", value: "*/5 * * * *" },
  { label: "Hourly", value: "0 * * * *" },
  { label: "Daily 03:00", value: "0 3 * * *" },
  { label: "Weekly, Sunday 03:00", value: "0 3 * * 0" },
  { label: "Monthly, 1st 03:00", value: "0 3 1 * *" },
  { label: "At boot", value: "@reboot" },
]

const MACROS = ["@reboot", "@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"]

// scheduleShape returns "" when the schedule has the right shape, else what
// is wrong with it. Field values are checked by the server.
export function scheduleShape(s: string): string {
  const t = s.trim()
  if (!t) return "Enter a schedule"
  if (t.startsWith("@")) return MACROS.includes(t.toLowerCase()) ? "" : "Unknown shorthand"
  const n = t.split(/\s+/).length
  return n === 5 ? "" : `A schedule has 5 fields (minute hour day month weekday), this has ${n}`
}

// unescapedPercent: cron turns a bare % into a newline, so the form warns
// before the server refuses it.
export function unescapedPercent(cmd: string): boolean {
  return /(^|[^\\])%/.test(cmd)
}

// formatNextRun renders an RFC3339 time as "in 7 min" when close, else as a
// short local date and time. "" reads as a dash.
export function formatNextRun(iso: string, now: Date = new Date()): string {
  if (!iso) return "-"
  const t = new Date(iso)
  if (Number.isNaN(t.getTime())) return "-"
  const min = Math.round((t.getTime() - now.getTime()) / 60000)
  if (min >= 0 && min < 60) return min <= 0 ? "now" : `in ${min} min`
  if (min >= 60 && min < 24 * 60) return `in ${Math.floor(min / 60)} h ${min % 60} min`
  return t.toLocaleString(undefined, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
}
