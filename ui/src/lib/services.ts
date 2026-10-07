// services.ts - pure helpers for the Services page: how a unit's state reads,
// which filter it falls in, and which actions the page offers for it.
import type { Tone } from "@/components/atoms/status-dot"
import type { SystemService } from "./types"

export type ServiceFilter = "all" | "running" | "failed" | "enabled" | "custom" | "cortex"

export const SERVICE_FILTERS: { key: ServiceFilter; label: string }[] = [
  { key: "all", label: "All" },
  { key: "running", label: "Running" },
  { key: "failed", label: "Failed" },
  { key: "enabled", label: "Start at boot" },
  { key: "custom", label: "Added here" },
  { key: "cortex", label: "Cortex" },
]

// isCortexUnit: the master and its daemons (cortex-networkd, cortex-storaged)
// plus the units Cortex runs for them (its dnsmasq, linked agents).
export function isCortexUnit(name: string): boolean {
  return name.startsWith("cortex-")
}

// serviceState is the state pill: tone and words.
export function serviceState(s: SystemService): { tone: Tone; label: string } {
  if (s.active === "failed") return { tone: "bad", label: "Failed" }
  if (s.active === "active") return { tone: "ok", label: s.sub === "running" ? "Running" : "Active" }
  if (s.active === "activating" || s.active === "reloading") return { tone: "warn", label: "Starting" }
  if (s.active === "deactivating") return { tone: "warn", label: "Stopping" }
  return { tone: "idle", label: "Stopped" }
}

// bootLabel says what happens at boot, from the unit file state.
export function bootLabel(unitFile: string): string {
  switch (unitFile) {
    case "enabled":
    case "enabled-runtime":
      return "Starts at boot"
    case "disabled":
      return "Manual"
    case "static":
      return "Started by others"
    case "masked":
      return "Masked"
    case "indirect":
    case "generated":
    case "alias":
      return "Indirect"
    default:
      return unitFile === "-" ? "No unit file" : unitFile
  }
}

// canToggleBoot: only enabled and disabled units have a boot switch;
// static, masked and generated units are wired by something else.
export function canToggleBoot(s: SystemService): boolean {
  return !s.template && (s.unitFile === "enabled" || s.unitFile === "disabled")
}

export function filterServices(list: SystemService[], query: string, filter: ServiceFilter): SystemService[] {
  const q = query.trim().toLowerCase()
  return list.filter((s) => {
    if (q && !s.name.toLowerCase().includes(q) && !s.description.toLowerCase().includes(q)) return false
    switch (filter) {
      case "running":
        return s.active === "active"
      case "failed":
        return s.active === "failed"
      case "enabled":
        return s.unitFile === "enabled"
      case "custom":
        return s.custom
      case "cortex":
        return isCortexUnit(s.name)
    }
    return true
  })
}

// isRunning: the page offers Stop/Restart for a running unit, Start otherwise.
export function isRunning(s: SystemService): boolean {
  return s.active === "active" || s.active === "activating" || s.active === "reloading"
}
