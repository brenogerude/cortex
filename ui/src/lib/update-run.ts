import type { NodeSummary } from "@/lib/types"

// An update of one instance as the Nodes page follows it: the master tells
// the node's core to download and check its programs (installing), the node
// restarts its units (restarting), and the core answers again on the new
// build (done). failed carries the reason; a node that is not back within
// UPDATE_TIMEOUT_MS failed too.
export type UpdatePhase = "installing" | "restarting" | "done" | "failed"

export type UpdateRun = {
  node: string
  phase: UpdatePhase
  startedAt: number
  endedAt?: number
  // The core's build and process uptime when the update started: a new
  // build, or an uptime that went back, proves the restart happened.
  prevBuild: string
  prevUptime: number
  programs: string[]
  error: string
}

export const UPDATE_TIMEOUT_MS = 120_000

export function startRun(node: string, core: NodeSummary | undefined, now: number): UpdateRun {
  return { node, phase: "installing", startedAt: now, prevBuild: core?.build ?? "", prevUptime: core?.uptimeSec ?? 0, programs: [], error: "" }
}

// advanceRun moves a restarting run on from what the master reports of the
// instance: its core back online on a new build (or restarted on the same
// one) and every other part (its modules) online with nothing left to
// install is done; past the timeout is failed, naming what is missing.
export function advanceRun(run: UpdateRun, core: NodeSummary | undefined, now: number, parts: NodeSummary[] = []): UpdateRun {
  if (run.phase !== "restarting") return run
  const coreBack = core?.state === "online" && !!core.build &&
    (core.build !== run.prevBuild || core.uptimeSec < run.prevUptime) && !core.updateAvailable
  const behind = parts.filter((p) => p !== core && (p.state !== "online" || p.updateAvailable))
  if (coreBack && behind.length === 0) return { ...run, phase: "done", endedAt: now }
  if (now - run.startedAt > UPDATE_TIMEOUT_MS) {
    const unit = (name: string) => `journalctl -u cortex-agent-${name} on it`
    let error: string
    if (core?.state !== "online") {
      error = `${run.node} is not back after ${UPDATE_TIMEOUT_MS / 1000}s: check the machine is on (${unit(run.node)}).`
    } else if (!coreBack) {
      error = `${run.node} answers but still runs the old build: its units may not have restarted (${unit(run.node)}).`
    } else {
      const names = behind.map((p) => p.name).join(", ")
      error = `${names} still ${behind.length > 1 ? "run" : "runs"} the old build or is not back: ${behind.map((p) => unit(p.name)).join("; ")}.`
    }
    return { ...run, phase: "failed", endedAt: now, error }
  }
  return run
}

// elapsed is a run's duration so far (or in all), as "12s" or "1m 05s".
export function elapsed(run: UpdateRun, now: number): string {
  const sec = Math.max(0, Math.round(((run.endedAt ?? now) - run.startedAt) / 1000))
  return sec < 60 ? `${sec}s` : `${Math.floor(sec / 60)}m ${String(sec % 60).padStart(2, "0")}s`
}
