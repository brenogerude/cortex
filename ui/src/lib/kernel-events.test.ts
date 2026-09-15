import { describe, expect, it } from "vitest"

import { diskSummary, hintFor } from "./kernel-events"
import type { KernelEvent } from "./types"

const now = Date.parse("2026-11-17T15:00:00Z")
const ev = (p: Partial<KernelEvent>): KernelEvent => ({
  at: "2026-11-17T14:50:00Z", lastAt: "2026-11-17T14:55:00Z", count: 1, kind: "disk-io", severity: "bad",
  device: "sda", diskId: "d4", disk: "D4", message: "critical target error, dev sda", boot: "current", expected: "", ...p,
})
describe("diskSummary", () => {
  it.each([
    { name: "nothing for the disk", evs: [ev({ diskId: "other" })], want: null },
    { name: "errors count, warnings ignored", evs: [ev({ count: 571 }), ev({ kind: "link", severity: "warn", count: 9, lastAt: "2026-11-17T14:58:00Z" })], want: { severity: "bad", count: 571, kind: "disk-io" } },
    { name: "only warnings", evs: [ev({ kind: "link", severity: "warn", count: 3 })], want: { severity: "warn", count: 3, kind: "link" } },
    { name: "older than a day", evs: [ev({ lastAt: "2026-11-15T00:00:00Z" })], want: null },
  ])("GIVEN $name -> THEN $want", ({ evs, want }) => {
    const s = diskSummary(evs, "d4", now)
    expect(s && { severity: s.severity, count: s.count, kind: s.latest.kind }).toEqual(want)
  })
})

describe("hintFor", () => {
  it.each([
    { msg: "sd 1:0:0:0: [sdb] Synchronize Cache(10) failed: Result: hostbyte=DID_NO_CONNECT driverbyte=DRIVER_OK", has: "was going away" },
    { msg: "sd 0:0:0:0: [sda] tag#0 FAILED Result: hostbyte=DID_TIME_OUT driverbyte=DRIVER_OK cmd_age=74s", has: "command timeout" },
    { msg: "sd 0:0:0:0: [sda] tag#0 Sense Key : Illegal Request [current]", has: "SATA link" },
    { msg: "I/O error, dev sda, sector 9 op 0x1:(WRITE)", has: "did not reach the disk" },
    { msg: "something new", has: "" },
  ])("GIVEN $msg -> THEN explains $has", ({ msg, has }) => {
    const h = hintFor(msg)
    if (has) expect(h).toContain(has)
    else expect(h).toBe("")
  })
})
