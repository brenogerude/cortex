// Presentation helpers. Pure, unit-testable.

const UNITS = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"]

// formatBytes renders a byte count with binary units, e.g. 4508876738560 -> "4.1 TiB".
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B"
  const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), UNITS.length - 1)
  const value = n / 1024 ** i
  return `${value.toFixed(i === 0 ? 0 : 1)} ${UNITS[i]}`
}

// formatDuration renders seconds as "2h 15m" / "12m" / "45s".
export function formatDuration(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "0s"
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (h > 0) return `${h}h ${m}m`
  if (m > 0) return `${m}m ${s}s`
  return `${s}s`
}

// formatUptime renders seconds as "17d 12h" / "12h 5m" / "5m".
export function formatUptime(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "0m"
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${m}m`
  return `${m}m`
}

// relativeTime renders an ISO timestamp as "just now" / "12s ago" / "5m ago".
export function relativeTime(iso: string): string {
  if (!iso) return "never"
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) return "never"
  const diff = Math.max(0, Date.now() - then)
  const s = Math.floor(diff / 1000)
  if (s < 5) return "just now"
  if (s < 60) return `${s}s ago`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ago`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h}h ago`
  return `${Math.floor(h / 24)}d ago`
}

// formatBps renders a byte-per-second rate, e.g. 9000000 -> "8.6 MiB/s".
export function formatBps(n: number): string {
  return `${formatBytes(n)}/s`
}

// formatTemp renders a Celsius reading with the degree sign, 38 -> 38 deg C.
// The escape keeps the source ASCII; the browser renders the real glyph.
export function formatTemp(c: number): string {
  return `${c}\u00B0C`
}

// clip cuts text to at most max characters, ending in "..." when it had to
// cut. A caller tells a cut by the result differing from its input.
export function clip(text: string, max: number): string {
  if (text.length <= max) return text
  return `${text.slice(0, Math.max(0, max - 3)).trimEnd()}...`
}
