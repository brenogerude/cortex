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

describe("DisksCard bay power", () => {
  const inBay = [{ no: 1, label: "Bay 1", byPath: "p1", diskId: "a" }, { no: 2, label: "Bay 2", byPath: "p2", diskId: "b" }]
  const testCases = [
    { given: "no disk in the bay", bays: [] as Bay[], disks: [disk()], off: false, wake: false },
    { given: "bay disks spinning", bays: inBay, disks: [disk({ bayNo: 1 }), disk({ id: "b", bayNo: 2 })], off: true, wake: false },
    {
      given: "bay disks asleep",
      bays: inBay,
      disks: [disk({ bayNo: 1, power: { ...disk().power, state: "standby" } }), disk({ id: "b", bayNo: 2, power: { ...disk().power, state: "sleeping" } })],
      off: false,
      wake: true,
    },
    { given: "a mix", bays: inBay, disks: [disk({ bayNo: 1 }), disk({ id: "b", bayNo: 2, power: { ...disk().power, state: "standby" } })], off: true, wake: true },
  ]
  it.each(testCases)("GIVEN $given: WHEN the card renders -> THEN power off bay=$off, wake bay=$wake, no bay map", ({ bays, disks, off, wake }) => {
    render(<DisksCard slot={slot(bays, disks)} />)
    expect(screen.queryByRole("button", { name: /Power off bay/ }) !== null).toBe(off)
    expect(screen.queryByRole("button", { name: /Wake bay/ }) !== null).toBe(wake)
    expect(screen.queryByTestId("bay-map")).toBeNull()
  })
})

describe("DisksCard order", () => {
  it.each([
    {
      given: "two disks in slots 2 and 1 and two outside the bay on sdb and sda",
      disks: [
        disk({ id: "s2", alias: "Slot two", device: "/dev/sdc", bayNo: 2 }),
        disk({ id: "nb", alias: "On sdb", device: "/dev/sdb" }),
        disk({ id: "s1", alias: "Slot one", device: "/dev/sdd", bayNo: 1 }),
        disk({ id: "na", alias: "On sda", device: "/dev/sda" }),
      ],
      want: ["On sda", "On sdb", "Slot one", "Slot two"],
    },
  ])("GIVEN $given: WHEN the card renders -> THEN the list reads $want", ({ disks, want }) => {
    render(<DisksCard slot={slot([], disks)} />)
    const names = screen.getAllByTestId("disk-item").map((el) => want.find((w) => el.textContent?.includes(w)))
    expect(names).toEqual(want)
  })
})
