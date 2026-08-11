import { render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { DisksCard } from "@/components/organisms/disks-card"
import type { Bay, CardSlot, DiskEntry } from "@/lib/types"

vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

function disk(over: Partial<DiskEntry> = {}): DiskEntry {
  return {
    id: "a", identity: "sn:M:A", alias: "Backup", notes: "", tags: [], bayNo: 0, bayLabel: "",
    present: true, duplicate: false, device: "/dev/sdb", model: "M", serial: "A", wwn: "", sizeBytes: 1,
    bus: "usb", linkMbps: 0, rotational: true, byPath: "p1", mounts: [], byId: [], firstSeen: "", lastSeen: "",
    link: {
      transport: "USB", standard: "", speed: "", maxSpeed: "", bridge: "", bridgeId: "", usbVersion: "",
      driver: "", interface: "", ifSpeed: "", ifMaxSpeed: "", mode: "", usbPort: "",
    },
    health: {
      status: "PASSED", error: "", tempC: 0, powerOnHours: 0, reallocated: 0, pending: 0,
      mediaErrors: 0, firmware: "", rotationRpm: 0, checkedAt: "", crcErrors: 0, crcTracked: false,
    },
    sataCap: { supported: false, tool: false, limit: "", setAt: "", error: "", output: "" },
    cmdTimeout: { chosen: 0, current: 30, error: "" },
    linkErrors: { tracked: false, count: 0, base: 0, baseAt: "", since: 0, lastRiseAt: "" },
    power: { policy: "always-on", idleMin: 0, supported: true, state: "idle", applied: "x", appliedAt: "", error: "" },
    ...over,
  }
}

function slot(bays: Bay[], disks: DiskEntry[]): CardSlot {
  return { data: { disks, bays, bridges: [], kernel: { available: true, seenAt: "", events: [], lastBoot: { checked: false, clean: true, endedAt: "", detail: "", crash: [] } } }, lastRun: "", lastOK: "" }
}

describe("DisksCard bay map", () => {
  const testCases = [
    { given: "no disk was given a bay", when: "the card renders", then: "no bay map section is shown",
      bays: [] as Bay[], disks: [disk()], shown: false },
    { given: "a disk sits in bay 1", when: "the card renders", then: "the bay map section is shown",
      bays: [{ no: 1, label: "Bay 1", byPath: "p1", diskId: "a" }], disks: [disk({ bayNo: 1, bayLabel: "Bay 1" })], shown: true },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ bays, disks, shown }) => {
    render(<DisksCard slot={slot(bays, disks)} />)
    expect(screen.queryByText("Bay map") !== null).toBe(shown)
    expect(screen.queryByTestId("bay-map") !== null).toBe(shown)
    expect(screen.queryByText(/No bays yet/)).toBeNull()
  })
})
