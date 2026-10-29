import { describe, expect, it } from "vitest"

import { mergeLines } from "@/hooks/use-backup-stream"
import { describeSchedule, lineTone, formatRate, originalPlace, pacingSummary, pacingWarnings, suggestTarget } from "./backup"
import type { BackupPacing } from "./types"

const safe: BackupPacing = { bwLimitKBps: 25600, idleIO: true, runMinutes: 20, restMinutes: 5, fsync: false }

describe("backup helpers", () => {
  it.each([
    { s: { frequency: "weekly", weekday: 0, day: 1, hour: 3, minute: 0 }, want: "Every Sunday at 03:00" },
    { s: { frequency: "biweekly", weekday: 6, day: 1, hour: 23, minute: 5 }, want: "Every other Saturday at 23:05" },
    { s: { frequency: "monthly", weekday: 0, day: 15, hour: 2, minute: 30 }, want: "Monthly on day 15 at 02:30" },
    { s: { frequency: "manual", weekday: 0, day: 1, hour: 0, minute: 0 }, want: "Manual only" },
  ])("describes $want", ({ s, want }) => {
    expect(describeSchedule(s)).toBe(want)
  })

  it.each([
    { kbps: 0, want: "no cap" },
    { kbps: 800, want: "800 KB/s" },
    { kbps: 25600, want: "25 MB/s" },
    { kbps: 1536, want: "1.5 MB/s" },
  ])("formats $kbps KB/s as $want", ({ kbps, want }) => {
    expect(formatRate(kbps)).toBe(want)
  })

  it("summarizes the protective defaults", () => {
    expect(pacingSummary(safe)).toBe("max 25 MB/s, idle I/O, rest 5 min every 20 min")
    expect(pacingWarnings(safe, safe)).toEqual([])
  })

  it("warns about every protection turned off", () => {
    const w = pacingWarnings({ bwLimitKBps: 0, idleIO: false, runMinutes: 0, restMinutes: 5, fsync: false }, safe)
    expect(w).toHaveLength(3)
    expect(w[0]).toMatch(/No rate cap/)
    expect(pacingWarnings({ ...safe, bwLimitKBps: 102400 }, safe)[0]).toMatch(/twice the safe default/)
  })

  it("picks the backup disk as the target", () => {
    expect(suggestTarget([{ path: "/mnt/PROBOX", name: "PROBOX" }, { path: "/mnt/BACKUP", name: "BACKUP" }])).toBe("/mnt/BACKUP")
  })

  it.each([
    { item: "/mnt/BACKUP/c/Photos/2024/a.jpg", want: "/mnt/PROBOX/Photos/2024/a.jpg" },
    { item: "/mnt/BACKUP/c/Photos", want: "/mnt/PROBOX/Photos" },
    { item: "/mnt/BACKUP/c/stray.txt", want: null },
    { item: "/mnt/PROBOX/Photos/x", want: null },
  ])("maps $item back to $want", ({ item, want }) => {
    expect(originalPlace(item, "/mnt/BACKUP/c", ["/mnt/PROBOX/Photos", "/mnt/PROBOX/Docs"])).toBe(want)
  })

  it("merges streamed lines once each and keeps the newest", () => {
    const l = (seq: number) => ({ seq, text: `line ${seq}` })
    const have = mergeLines([], [l(1), l(2)])
    expect(mergeLines(have, [l(2), l(3)]).map((x) => x.seq)).toEqual([1, 2, 3])
    expect(mergeLines(have, [l(1)])).toBe(have)
    expect(mergeLines([l(1), l(2), l(3)], [l(4)], 3).map((x) => x.seq)).toEqual([2, 3, 4])
  })

  it.each([
    { text: "-- paused by user", tone: "text-sky-300" },
    { text: "$ rsync -aH ...", tone: "text-zinc-500" },
    { text: "rsync: [receiver] write failed", tone: "text-red-400" },
    { text: "Total bytes sent: 6.00M", tone: "text-amber-200" },
    { text: "Photos/2024/a.jpg", tone: "text-zinc-200" },
  ])("colors $text", ({ text, tone }) => {
    expect(lineTone(text)).toBe(tone)
  })
})
