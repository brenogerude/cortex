import type { Tone } from "@/components/atoms/status-dot"
import type { Dependency, DepsData } from "@/lib/types"

// GROUPS orders the page's blocks: what every instance needs, then each
// module this instance runs, then what is installed but used by nothing here.
export const GROUPS = [
  { key: "core", label: "Cortex core", hint: "Every instance: disks, ports and the machine's name." },
  { key: "network", label: "Network module", hint: "LAN, NAT, VPN routing and the USB adapter." },
  { key: "storage", label: "Storage module", hint: "Pools, snapshots and shared folders." },
  { key: "containers", label: "Containers module", hint: "Apps in containers." },
  { key: "leftover", label: "Leftover dependencies",
    hint: "Installed, but nothing on this instance uses them. Uninstalling purges them, their config files and what apt pulled in only for them." },
] as const

// PART_LABEL names a part of Cortex in "used by" lines.
const PART_LABEL: Record<string, string> = { core: "the core", network: "Network", storage: "Storage", containers: "Containers" }

// usedBy says which parts of Cortex rely on a leftover dependency.
export function usedBy(d: Dependency): string {
  const names = (d.uses ?? []).map((u) => PART_LABEL[u] ?? u)
  return names.length ? `Used by the ${names.join(" and ")} module${names.length > 1 ? "s" : ""}, not run here.` : ""
}

// depState is the badge for one dependency.
export function depState(d: Dependency): { tone: Tone; label: string } {
  if (d.state === "installed") return { tone: "ok", label: "Installed" }
  if (d.state === "broken") return { tone: "bad", label: "Broken" }
  if (d.state === "config") return { tone: "warn", label: "Config left" }
  return d.required ? { tone: "bad", label: "Missing" } : { tone: "idle", label: "Not installed" }
}

// summarize counts what the header line says, leftovers aside.
export function summarize(items: Dependency[]) {
  const used = items.filter((d) => d.group !== "leftover")
  const installed = used.filter((d) => d.state === "installed").length
  const requiredMissing = used.filter((d) => d.required && d.state !== "installed").length
  const leftover = items.length - used.length
  return { total: used.length, installed, missing: used.length - installed, requiredMissing, leftover }
}

// packageFor is the package apt acts on for a dependency: the one already
// there (docker-ce, a broken one, config left) or the catalog's first choice.
export function packageFor(d: Dependency): string {
  return d.package || d.packages[0] || d.id
}

export type DepsAction = "install" | "reinstall" | "uninstall"

// aptPreview is the command the confirm dialog shows; the server builds the
// real argv from its own catalog.
export function aptPreview(pkgs: string[], action: DepsAction): string {
  if (action === "uninstall") return `apt-get purge -y --auto-remove ${pkgs.join(" ")}`
  return `apt-get update && apt-get install -y --no-install-recommends${action === "reinstall" ? " --reinstall" : ""} ${pkgs.join(" ")}`
}

// ACTION_LABEL is each action as a verb.
export const ACTION_LABEL: Record<DepsAction, string> = { install: "Install", reinstall: "Reinstall", uninstall: "Uninstall" }

// jobRunning is true while an apt job runs.
export function jobRunning(d: DepsData | null): boolean {
  return d?.job?.state === "running"
}
