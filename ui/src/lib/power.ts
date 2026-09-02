import type { DiskEntry, DiskPower } from "@/lib/types"

export type PowerPolicy = "always-on" | "spindown" | "manual"

// IDLE_CHOICES are the idle times the backend accepts (hdparm -S can express
// them exactly).
export const IDLE_CHOICES = [10, 20, 30, 60, 120] as const
export const DEFAULT_IDLE = 20

export function idleText(min: number): string {
  return min >= 60 ? `${min / 60} h` : `${min} min`
}

// policyText is the short label shown on a disk card.
export function policyText(p: DiskPower): string {
  if (p.policy === "manual") return "Manual (bypass)"
  return p.policy === "spindown" ? `Spin down after ${idleText(p.idleMin || DEFAULT_IDLE)}` : "Always on (24/7)"
}

// NO_PASS_THROUGH is the server's status for a bridge that rejects hdparm
// (disks/power.go noPassThrough); such a disk is a candidate for bypass.
export const NO_PASS_THROUGH = "no ATA pass-through"

// stateText names the drive's power mode as hdparm -C reports it.
export function stateText(state: string): string {
  if (state === "standby" || state === "sleeping") return "spun down"
  if (state === "") return "unknown"
  return "spinning"
}

export type PowerTone = "on" | "off" | "unknown"

// powerTone is the indicator color: on (green) while the disk is attached and
// not spun down, off (red) when spun down, unknown (gray) when detached or the
// bridge does not answer CHECK POWER MODE. Disks that do not spin (SSD, NVMe)
// are on whenever attached.
export function powerTone(d: DiskEntry): PowerTone {
  if (!d.present) return "unknown"
  if (!d.power.supported) return "on"
  if (d.power.state === "standby" || d.power.state === "sleeping") return "off"
  return d.power.state === "" ? "unknown" : "on"
}

export function isAsleep(d: DiskEntry): boolean {
  return powerTone(d) === "off"
}
