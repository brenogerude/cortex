// backup.ts - pure helpers for the Backup page: schedule wording, pacing
// summaries and warnings, and the default job a new form starts from.
import type { BackupData, BackupJobRequest, BackupPacing, BackupSchedule } from "./types"

export const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]

export const pad = (n: number) => String(n).padStart(2, "0")

// describeSchedule words a schedule: "Every Sunday at 03:00".
export function describeSchedule(s: BackupSchedule): string {
  const at = `at ${pad(s.hour)}:${pad(s.minute)}`
  switch (s.frequency) {
    case "weekly":
      return `Every ${WEEKDAYS[s.weekday] ?? "?"} ${at}`
    case "biweekly":
      return `Every other ${WEEKDAYS[s.weekday] ?? "?"} ${at}`
    case "monthly":
      return `Monthly on day ${s.day} ${at}`
  }
  return "Manual only"
}

// formatRate turns KB/s into "25 MB/s" or "800 KB/s"; 0 is no cap.
export function formatRate(kbps: number): string {
  if (kbps <= 0) return "no cap"
  if (kbps >= 1024) {
    const mb = kbps / 1024
    return `${Number.isInteger(mb) ? mb : mb.toFixed(1)} MB/s`
  }
  return `${kbps} KB/s`
}

// pacingSummary is the one-line view of a job's protections.
export function pacingSummary(p: BackupPacing): string {
  const parts = [p.bwLimitKBps > 0 ? `max ${formatRate(p.bwLimitKBps)}` : "no rate cap"]
  if (p.idleIO) parts.push("idle I/O")
  if (p.runMinutes > 0 && p.restMinutes > 0) parts.push(`rest ${p.restMinutes} min every ${p.runMinutes} min`)
  if (p.fsync) parts.push("flush per file")
  return parts.join(", ")
}

// pacingWarnings lists the protections that are off, compared with the
// protective defaults: the backup disk is SMR and shares the USB bus.
export function pacingWarnings(p: BackupPacing, d: BackupPacing): string[] {
  const w: string[] = []
  if (p.bwLimitKBps <= 0) w.push("No rate cap: a long copy can fill the SMR disk's cache and saturate the USB bus.")
  else if (d.bwLimitKBps > 0 && p.bwLimitKBps > d.bwLimitKBps * 2)
    w.push(`The cap is over twice the safe default (${formatRate(d.bwLimitKBps)}); an SMR disk slows to a crawl once its cache fills.`)
  if (!p.idleIO) w.push("Normal I/O priority: Jellyfin, shares and the dashboard wait behind the copy.")
  if (p.runMinutes <= 0 || p.restMinutes <= 0) w.push("No rest periods: the SMR disk never gets a quiet moment to drain its cache.")
  return w
}

// suggestTarget picks a root that looks like the backup disk.
export function suggestTarget(roots: BackupData["roots"]): string {
  return roots.find((r) => /backup/i.test(r.name))?.path ?? roots[0]?.path ?? ""
}

// newJob is the form's starting point: the protective pacing, weekly on
// Sunday 03:00, into <backup disk>/<name of the first source> by default.
export function newJob(data: BackupData): BackupJobRequest {
  const t = suggestTarget(data.roots)
  return {
    id: "",
    name: "",
    sources: [],
    target: t ? `${t}/cortex-backup` : "",
    mode: "incremental",
    pacing: { ...data.defaults },
    schedule: { frequency: "weekly", weekday: 0, day: 1, hour: 3, minute: 0 },
    enabled: true,
  }
}

// baseName is the last path element.
export function baseName(p: string): string {
  const parts = p.replace(/\/+$/, "").split("/")
  return parts[parts.length - 1] || p
}

// originalPlace says where a restored item goes back to: the item's path
// inside target/<source name>/... mapped onto the source's folder.
export function originalPlace(item: string, target: string, sources: string[]): string | null {
  const t = target.replace(/\/+$/, "")
  if (!item.startsWith(t + "/")) return null
  const rel = item.slice(t.length + 1)
  const top = rel.split("/")[0]
  const src = sources.find((s) => baseName(s) === top)
  if (!src) return null
  const parent = src.slice(0, src.length - baseName(src).length).replace(/\/+$/, "")
  return `${parent}/${rel}`
}

// lineTone colors a log line: kernel storage errors seen during the run
// (kernel: ...), Cortex's own notes (-- ...), the command ($ ...), rsync's
// errors, and the file names and summary in between.
export function lineTone(text: string): string {
  if (text.startsWith("kernel: ")) return "text-red-400 font-semibold"
  if (text.startsWith("-- ")) return "text-sky-300"
  if (text.startsWith("$ ")) return "text-zinc-500"
  if (/^rsync( error)?:|failed|error/i.test(text)) return "text-red-400"
  if (/^(Number of|Total|sent |total size|Literal data|Matched data|File list)/.test(text)) return "text-amber-200"
  return "text-zinc-200"
}
