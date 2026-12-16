import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { pickOption } from "@/lib/pick-option"
import type { DiskEntry } from "@/lib/types"

const updateDisk = vi.fn()
vi.mock("@/lib/api", () => ({ updateDisk: (...a: unknown[]) => updateDisk(...a) }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { DiskEditDialog } from "./disk-edit-dialog"

function disk(power: Partial<DiskEntry["power"]> = {}): DiskEntry {
  return {
    id: "abc", identity: "sn:M:A", alias: "Backup", notes: "", tags: [], bayNo: 0, bayLabel: "",
    present: true, duplicate: false, device: "/dev/sdb", model: "M", serial: "A", wwn: "", sizeBytes: 1,
    bus: "usb", linkMbps: 0, rotational: true, byPath: "", mounts: [], byId: [], firstSeen: "", lastSeen: "",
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
    power: { policy: "always-on", idleMin: 0, supported: true, state: "", applied: "", appliedAt: "", error: "", ...power },
  }
}

describe("DiskEditDialog power policy", () => {
  beforeEach(() => updateDisk.mockReset().mockResolvedValue({ disks: [], bays: [] }))

  const testCases = [
    {
      given: "an always-on disk",
      when: "spin down at 60 min is chosen",
      d: disk(),
      act: () => {
        fireEvent.click(screen.getByLabelText("Spin down when idle"))
        fireEvent.click(screen.getByRole("button", { name: "1 h" }))
      },
      want: { power: "spindown", idleMin: 60 },
    },
    {
      given: "an always-on disk",
      when: "spin down is chosen with the default idle",
      d: disk(),
      act: () => fireEvent.click(screen.getByLabelText("Spin down when idle")),
      want: { power: "spindown", idleMin: 20 },
    },
    {
      given: "a spindown disk",
      when: "always on is chosen",
      d: disk({ policy: "spindown", idleMin: 30 }),
      act: () => fireEvent.click(screen.getByLabelText("Always on (24/7)")),
      want: { power: "always-on" },
    },
    {
      given: "a disk behind a bridge without pass-through",
      when: "manual / bypass is chosen",
      d: disk({ error: "the disk or its USB bridge rejected the power command (no ATA pass-through)" }),
      act: () => fireEvent.click(screen.getByLabelText("Manual / bypass")),
      want: { power: "manual" },
    },
    {
      given: "a manual disk",
      when: "always on is chosen",
      d: disk({ policy: "manual" }),
      act: () => fireEvent.click(screen.getByLabelText("Always on (24/7)")),
      want: { power: "always-on" },
    },
    {
      given: "a disk",
      when: "the policy is left alone",
      d: disk(),
      act: () => {},
      want: { power: undefined },
    },
  ]
  it.each([
    { given: "an unmanaged timeout", when: "180 s is chosen", pick: "180 s (SMR disks)", want: 180 },
    { given: "an unmanaged timeout", when: "it is left alone", pick: null, want: undefined },
    { given: "an unmanaged timeout", when: "kernel default is picked again", pick: "Not managed (kernel default, 30 s)", want: undefined },
  ])("GIVEN $given: WHEN $when -> THEN the patch carries cmdTimeout $want", async ({ pick, want }) => {
    render(<DiskEditDialog open onOpenChange={() => {}} disk={disk()} />)
    if (pick !== null) await pickOption(screen.getByLabelText("Command timeout"), pick)
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(updateDisk).toHaveBeenCalledTimes(1))
    expect(updateDisk.mock.calls[0][1].cmdTimeout).toBe(want)
  })

  it.each(testCases)("GIVEN $given: WHEN $when -> THEN the patch carries it", async ({ d, act, want }) => {
    render(<DiskEditDialog open onOpenChange={() => {}} disk={d} />)
    act()
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(updateDisk).toHaveBeenCalledTimes(1))
    const patch = updateDisk.mock.calls[0][1]
    expect(patch.power).toBe(want.power)
    if ("idleMin" in want) expect(patch.idleMin).toBe(want.idleMin)
  })

  it.each([
    { given: "an SSD", d: { ...disk({ supported: false }), rotational: false }, expectText: "not a spinning disk" },
    { given: "a detached disk", d: { ...disk({ supported: false }), present: false }, expectText: "applied as soon as it is attached" },
  ])("GIVEN $given: WHEN the dialog opens -> THEN it explains the policy is not applied now", ({ d, expectText }) => {
    render(<DiskEditDialog open onOpenChange={() => {}} disk={d} />)
    expect(screen.getByTestId("power-policy").textContent).toContain(expectText)
  })

  it.each([
    { given: "a disk whose bridge rejected hdparm", d: disk({ error: "the disk or its USB bridge rejected the power command (no ATA pass-through)" }), hint: true },
    { given: "a disk with no error", d: disk(), hint: false },
    { given: "a rejected disk already on manual", d: disk({ policy: "manual", error: "the disk or its USB bridge rejected the power command (no ATA pass-through)" }), hint: false },
  ])("GIVEN $given: WHEN the dialog opens -> THEN the bypass hint shows is $hint", ({ d, hint }) => {
    render(<DiskEditDialog open onOpenChange={() => {}} disk={d} />)
    expect(screen.queryByTestId("bypass-hint") !== null).toBe(hint)
  })
})
