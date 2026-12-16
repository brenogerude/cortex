// moves.ts - pure helpers for moving a stack to another machine: the plan
// the page builds, and how a move reads.
import type { Tone } from "@/components/atoms/status-dot"
import { envRows } from "./stacks"
import type { Move, MoveChoice, MoveCheck, MoveMount, MovePort, MoveSource } from "./types"

// asking is the mounts the user decides about.
export const asking = (s: MoveSource): MoveMount[] => s.mounts.filter((m) => !m.system)

// mountName is how a mount reads: the volume's name, or the path.
export const mountName = (m: { source: string; volume?: string }) => m.volume || m.source

// HOWS is what can happen to a mount, in the user's words.
export function hows(m: MoveMount, canCopy = true): { how: string; label: string; off?: string }[] {
  const off = m.noCopy || (m.missing ? "There is nothing at this path to copy." : canCopy ? undefined : "This machine needs rsync to copy.")
  return [
    { how: "copy", label: "Copy the files", off },
    ...(m.volume ? [{ how: "empty", label: "Start empty" }] : [{ how: "path", label: "Only change the path" }, { how: LEAVE, label: "Do not copy" }]),
  ]
}

// LEAVE is the page's own answer: nothing is copied and the path stays. To
// the machines that is a path that changes to itself.
export const LEAVE = "leave"
export const asSent = (c: MoveChoice): MoveChoice => (c.how === LEAVE ? { ...c, how: "path", path: c.source } : c)

// keepChoices carries the answers over to what moves now.
export const keepChoices = (s: MoveSource, had: MoveChoice[]): MoveChoice[] => firstChoices(s).map((c) => had.find((o) => o.source === c.source) ?? c)

// movedWhat is what a move is about: the stack, or some services of it.
export const movedWhat = (m: Move) => (m.what.service?.length ? `${m.what.service.join(", ")} of ${m.source}` : m.source)

// firstChoices has an entry per mount, none of them decided.
export function firstChoices(s: MoveSource): MoveChoice[] {
  return asking(s).map((m) => ({ source: m.source, volume: m.volume, file: m.file, how: "", path: m.volume ? undefined : m.source }))
}

export const undecided = (list: MoveChoice[]) => list.filter((c) => !c.how).length

// putIn places every folder in one folder of the new machine, under its own
// name. Two of the same name keep the folder above them too, and one that is
// inside another stays inside it.
export function putIn(list: MoveChoice[], base: string): MoveChoice[] {
  const root = base.replace(/\/+$/, "")
  const all = list.filter((c) => !c.volume).map((c) => c.source)
  const last = (p: string, n: number) => p.split("/").filter(Boolean).slice(-n).join("/")
  const place = (p: string): string => {
    const outer = all.filter((o) => p.startsWith(`${o}/`)).sort((x, y) => y.length - x.length)[0]
    if (outer) return place(outer) + p.slice(outer.length)
    let n = 1
    while (n < 9 && all.some((o) => o !== p && last(o, n) === last(p, n))) n++
    return `${root}/${last(p, n)}`
  }
  return list.map((c) => (c.volume || c.how === LEAVE ? c : { ...c, path: place(c.source), replace: undefined }))
}

// decideAll gives every mount the same answer, where it can have it.
export function decideAll(s: MoveSource, list: MoveChoice[], copy: boolean): MoveChoice[] {
  return list.map((c) => {
    const m = asking(s).find((o) => o.source === c.source)
    const pick = m && hows(m, s.canCopy)[copy ? 0 : 1]
    return pick && !pick.off ? { ...c, how: pick.how } : c
  })
}

// oldNames is how settings may name the machine it leaves.
export const oldNames = (s: MoveSource): string[] => [...s.addresses.map((a) => a.address), s.hostname].filter(Boolean)

const named = (names: string[]) =>
  new RegExp(`(?<![\\w.-])(${names.map((n) => n.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|")})(?![\\w-]|\\.\\w)`, "gi")

// namesOld lists the variables whose value names the old machine.
export function namesOld(env: string, names: string[]): string[] {
  if (names.length === 0) return []
  return envRows(env).filter((r) => named(names).test(r.value)).map((r) => r.name)
}

// swapOld writes the new address wherever the text names the old machine.
export function swapOld(text: string, names: string[], to: string): string {
  return names.length === 0 ? text : text.replace(named(names), to)
}

// bestAddress is where the old machine reaches the new one: the first
// address in a network they share, and not a VPN's.
export function bestAddress(from: { address: string; vpn?: boolean }[], to: { address: string; vpn?: boolean }[]): string {
  const net = (a: string) => a.split(".").slice(0, 3).join(".")
  const v4 = to.filter((a) => !a.address.includes(":"))
  const near = (vpn: boolean) => v4.find((a) => Boolean(a.vpn) === vpn && from.some((f) => net(f.address) === net(a.address)))
  return (near(false) ?? v4.find((a) => !a.vpn) ?? near(true) ?? v4[0])?.address ?? ""
}

// samePort: both are the same port of the Compose file, whatever is chosen
// for it.
export const samePort = (a: MovePort, b: MovePort) =>
  a.service === b.service && a.published === b.published && (a.address ?? "") === (b.address ?? "") && a.target === b.target && a.proto === b.proto

// portsNow is every port of the file with what the user chose for it.
export const portsNow = (all: MovePort[], chosen: MovePort[]) => all.map((p) => chosen.find((o) => samePort(o, p)) ?? p)

// startable: the new machine has nothing against the plan.
export const startable = (c: MoveCheck | null) => c !== null && !c.error && !c.notes.some((n) => n.stop)

// ---- a move that runs ------------------------------------------------------

export const isActive = (m: Move) => ["copying", "ready", "switching", "finishing", "returning"].includes(m.state)

export function moveState(m: Move): { tone: Tone; label: string } {
  switch (m.state) {
    case "copying": return { tone: "live", label: "Getting ready" }
    case "ready": return { tone: "warn", label: "Ready to switch" }
    case "switching": return { tone: "warn", label: "Switching" }
    case "finishing": return { tone: "live", label: "Removing the old one" }
    case "finished": return { tone: "ok", label: "Moved" }
    case "returning": return { tone: "warn", label: "Going back" }
    case "canceled": return { tone: "idle", label: m.downAt ? "Went back" : "Canceled" }
    default: return { tone: "bad", label: "Failed" }
  }
}

// Stage is one line of the progress list.
export type Stage = { label: string; state: "done" | "now" | "next" }

const ORDER = ["pull", "folders", "create", "volumes", "again", "ready", "catchup", "ports", "stop", "last", "up", "health", "finish", "end"]

// stages is the way of a move, in the words of the page. Steps that have
// nothing to do for this one are left out.
export function stages(m: Move): Stage[] {
  const copies = m.copies.length > 0
  const list: [string, string, boolean][] = [
    ["pull", `Download the images on ${m.toHost}`, true],
    ["again", "Copy the files while it runs here", copies],
    ["ready", m.auto ? "Copy what changed meanwhile" : "Wait for you to switch", copies || !m.auto],
    ["stop", `Stop it on ${m.fromHost}`, true],
    ["last", "Copy the last changes", copies],
    ["up", `Start it on ${m.toHost}`, true],
    ["health", "Wait until it is healthy", true],
    ["finish", `Remove it from ${m.fromHost}`, true],
  ]
  const at = m.state === "finished" ? ORDER.length : ORDER.indexOf(m.step)
  const shown = list.filter(([, , on]) => on)
  const now = shown.find(([k]) => ORDER.indexOf(k) >= at)
  return shown.map((s) => ({ label: s[1], state: ORDER.indexOf(s[0]) < at ? "done" : s === now ? "now" : "next" }))
}

// seconds reads a short time: "less than 1 s", "8 s", "2 min 5 s".
export function seconds(n: number): string {
  if (n < 1) return "less than 1 s"
  return n < 60 ? `${n} s` : `${Math.floor(n / 60)} min${n % 60 ? ` ${n % 60} s` : ""}`
}
