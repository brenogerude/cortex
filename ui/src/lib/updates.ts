import type { AutoUpdates, UpdatePackage, UpdateRun, UpdatesData } from "@/lib/types"

export type UpdateView = "all" | "security" | "quiet"

// UPDATE_VIEWS are the sets the list can show, and update in one go.
export const UPDATE_VIEWS: { key: UpdateView; label: string }[] = [
  { key: "all", label: "All" },
  { key: "security", label: "Security" },
  { key: "quiet", label: "Interrupt nothing" },
]

export function packagesOf(d: UpdatesData, view: UpdateView): UpdatePackage[] {
  return d.packages.filter((p) => view === "all" || (view === "security" ? p.security : !p.interrupts))
}

// INTERRUPTS says what taking a package means for the machine.
export const INTERRUPTS: Record<string, { chip: string; text: string }> = {
  machine: { chip: "Needs a restart", text: "Installing it interrupts nothing, but the new version works only after the machine restarts." },
  containers: { chip: "Restarts containers", text: "Docker restarts with it: every container stops and starts again." },
  shares: { chip: "Restarts shares", text: "Samba restarts with it: whoever has a shared folder open is disconnected for a moment." },
}

// interruptions is what a set of packages does, each said once.
export function interruptions(names: string[], d: UpdatesData): string[] {
  const kinds = new Set(d.packages.filter((p) => names.includes(p.name)).map((p) => p.interrupts))
  return ["containers", "shares", "machine"].filter((k) => kinds.has(k)).map((k) => INTERRUPTS[k].text)
}

export const KEPT_REASON: Record<string, string> = {
  held: "Held at its version: no update takes it, the automatic ones included.",
  phased: "Ubuntu hands this update out gradually; this machine's turn comes by itself.",
  kept: "apt leaves it for later: its new version does not fit the other packages yet.",
}

export const SCOPES = [
  { value: "security", label: "Security updates only" },
  { value: "system", label: "Everything from the system" },
  { value: "all", label: "Every repository, Docker included" },
]

export const RUN_BY: Record<string, string> = { automatic: "Automatic", cortex: "From Cortex", terminal: "From a terminal" }

export function runSummary(r: UpdateRun): string {
  const parts = [[r.updated.length, "updated"], [r.added.length, "installed"], [r.removed.length, "removed"]] as const
  return parts.filter(([n]) => n > 0).map(([n, what]) => `${n} ${what}`).join(", ")
}

export function autoSummary(a: AutoUpdates): string {
  if (!a.set.on) return "Off: nothing updates until someone does it here."
  if (!a.managed) return "On, as set outside Cortex."
  const next = a.next ? ` Next: ${new Date(a.next).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" })}.` : ""
  return `On.${next}`
}

// countOf says "3 packages", "1 package".
export const countOf = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`

// serviceName is a stale unit as a person knows it.
export const serviceName = (unit: string) => ({ "user.slice": "People signed in", "init.scope": "systemd" })[unit] ?? unit
