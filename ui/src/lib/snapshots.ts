import type { Tone } from "@/components/atoms/status-dot"
import type { SnapshotPolicy } from "@/lib/types"

export const UNITS = ["hours", "days", "weeks", "months"] as const
export type Unit = (typeof UNITS)[number]

const SINGULAR: Record<string, string> = { hours: "hour", days: "day", weeks: "week", months: "month" }

// unitText names a count of units: "1 day", "2 weeks".
export function unitText(n: number, unit: string): string {
  return `${n} ${n === 1 ? (SINGULAR[unit] ?? unit) : unit}`
}

function hourText(h: number): string {
  return `${String(h).padStart(2, "0")}:00`
}

// scheduleText is a policy's interval in words: "Every hour",
// "Every 2 weeks at 03:00", "Every month at 03:00".
export function scheduleText(p: Pick<SnapshotPolicy, "every" | "unit" | "hour">): string {
  const every = p.every === 1 ? `Every ${SINGULAR[p.unit] ?? p.unit}` : `Every ${unitText(p.every, p.unit)}`
  return p.unit === "hours" ? every : `${every} at ${hourText(p.hour)}`
}

// coverageText says how far back the kept snapshots reach: keep x interval.
export function coverageText(p: Pick<SnapshotPolicy, "every" | "unit" | "keep">): string {
  return `about ${unitText(p.every * p.keep, p.unit)} back`
}

// policyState is the badge of a policy: what blocks it, else on or off.
export function policyState(p: SnapshotPolicy): { tone: Tone; label: string } {
  if (p.missing) return { tone: "bad", label: "Folder missing" }
  if (!p.subvolume) return { tone: "warn", label: "Needs subvolume" }
  if (!p.enabled) return { tone: "idle", label: "Off" }
  return { tone: "ok", label: "Active" }
}

// policyOfSnapshot finds the policy that made a snapshot, by its folder
// (<pool>/.snapshots/<policy id>/<time>).
export function policyOfSnapshot(path: string, policies: SnapshotPolicy[]): SnapshotPolicy | undefined {
  return policies.find((p) => path.startsWith(`${p.mount.replace(/\/$/, "")}/.snapshots/${p.id}/`))
}

// newPolicy is the draft a new policy starts from: daily at 03:00, keep a week.
export function newPolicy(path = ""): SnapshotPolicy {
  return {
    id: "", name: "", path, mount: "", enabled: true, every: 1, unit: "days", hour: 3, keep: 7,
    count: 0, lastRun: "", nextRun: "", subvolume: false, missing: false,
  }
}
