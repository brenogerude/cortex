// kernel-events.ts - the kernel's storage messages as the UI judges them.
// The backend already picked them out of the kernel log and collapsed
// repeats; this decides what deserves an alert and what each disk shows.
import type { KernelEvent } from "./types"

export const KIND_LABEL: Record<string, string> = {
  "disk-io": "disk I/O",
  link: "USB link",
  fs: "filesystem",
  crash: "kernel crash",
}

const HOUR = 3600 * 1000
const DAY = 24 * HOUR

function lastAt(e: KernelEvent): number {
  return Date.parse(e.lastAt) || 0
}

// isSeen: the event ended before the user marked the log as seen, or Cortex
// caused it on purpose (e.g. it re-attached the disk).
export function isSeen(e: KernelEvent, seenAt: string | undefined): boolean {
  return !!e.expected || (!!seenAt && lastAt(e) <= (Date.parse(seenAt) || 0))
}

// HINTS put the kernel's most common storage messages in plain words, in the
// order they are tried.
const HINTS: [RegExp, string][] = [
  [/Synchroniz(e|ing) (SCSI )?[Cc]ache/, "The disk was going away (unplugged, powered off, re-attached or dropped) when the kernel tried to flush its write cache. Expected during a planned power cycle or re-attach of an unmounted disk; on a mounted disk, whatever was still in the cache was lost."],
  [/DID_NO_CONNECT/, "The command failed because the disk was no longer connected."],
  [/DID_TIME_OUT/, "The disk did not answer within the command timeout. An SMR drive busy reorganizing data can do this; a longer command timeout (Edit disk) lets it finish."],
  [/DID_ERROR|DID_RESET/, "The USB bridge reported a transport error or was reset while the command was in flight. Normal if the disk was being unplugged; otherwise look at the cable, bay and link speed."],
  [/Illegal Request|Invalid command operation code/, "The drive rejected a command it should accept, typically because the data reaching it was corrupted on the SATA link (see Link CRC errors)."],
  [/critical target error|I\/O error/, "A read or write failed: that data did not reach the disk (or could not be read)."],
  [/Device offlined/, "The kernel gave up on the disk after error recovery failed; it needs to be reattached (power cycle the bay)."],
  [/uas_eh_abort_handler|uas_eh_device_reset/, "A command over UAS timed out, so the kernel aborted it and reset the disk's USB link."],
  [/reset SuperSpeed USB device|reset high-speed USB device/, "The USB link to this device was reset to recover from an error."],
  [/USB disconnect/, "The USB device went away (unplugged, powered off or dropped off the bus)."],
  [/not accepting address|unable to enumerate/, "The USB device stopped responding and could not be brought back; it needs a power cycle."],
  [/BTRFS.*(errs:|error)/, "The filesystem could not write or read some blocks. A btrfs scrub shows whether data on disk is damaged."],
  [/Kernel panic|Oops|BUG:/, "The kernel itself crashed."],
  [/blocked for more than/, "A task waited minutes for I/O, so a disk or bus stopped answering."],
]

// hintFor explains a kernel message in plain words ("" when it is not one
// Cortex knows).
export function hintFor(message: string): string {
  return HINTS.find(([re]) => re.test(message))?.[1] ?? ""
}

// recentFor is a disk's events (newest first) seen in the last window ms.
export function recentFor(events: KernelEvent[], diskId: string, window = DAY, now = Date.now(), seenAt?: string): KernelEvent[] {
  return events.filter((e) => e.diskId === diskId && now - lastAt(e) < window && !isSeen(e, seenAt))
}

// diskSummary is the line a disk shows for its unseen events of the last
// 24 h: errors when there are any (counted, with the latest error), else the
// warnings; null when none.
export function diskSummary(events: KernelEvent[], diskId: string, now = Date.now(), seenAt?: string) {
  const evs = recentFor(events, diskId, DAY, now, seenAt)
  if (evs.length === 0) return null
  const bad = evs.filter((e) => e.severity === "bad")
  const shown = bad.length ? bad : evs
  const count = shown.reduce((n, e) => n + e.count, 0)
  const latest = [...shown].sort((a, b) => lastAt(b) - lastAt(a))[0]
  return { severity: bad.length ? ("bad" as const) : ("warn" as const), count, latest }
}
