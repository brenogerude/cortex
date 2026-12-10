import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { DiskEntry, PoolDevice, PoolDevices } from "@/lib/types"

const api = vi.hoisted(() => ({
  poolDevices: vi.fn(),
  removePoolDevice: vi.fn(),
  replacePoolDevice: vi.fn(),
  growPoolDevice: vi.fn(),
  resetPoolDeviceErrors: vi.fn(),
  cancelPoolReplace: vi.fn(),
  poolCandidates: vi.fn(),
}))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { PoolMembers, canGrow, errorTotal } from "./pool-members"

const TB = 1e12
const noErr = { read: 0, write: 0, flush: 0, corruption: 0, generation: 0 }
const dev = (devId: number, path: string, over: Partial<PoolDevice> = {}): PoolDevice => ({
  devId, path, sizeBytes: 6 * TB, usedBytes: TB, diskBytes: 6 * TB, missing: false, errors: noErr, removing: false, removeError: "", ...over,
})
const disks = [{ alias: "Disk A", device: "/dev/sdx", bayNo: 1 }, { alias: "Disk B", device: "/dev/sdy", bayNo: 2 }] as DiskEntry[]
const base = (over: Partial<PoolDevices> = {}): PoolDevices => ({
  mount: "/mnt/tank",
  profile: "raid5",
  devices: [dev(1, "/dev/sdx", { errors: { ...noErr, read: 4 } }), dev(2, "/dev/sdy", { diskBytes: 8 * TB }), dev(3, "", { missing: true })],
  replace: { running: false, percent: 0, detail: "Never started" },
  ...over,
})
const plan = { dryRun: true, confirm: "tank", steps: [{ argv: ["btrfs", "replace", "start"], note: "copy", output: "", error: "", done: false, optional: false }], warnings: ["heavy I/O"], error: "" }

beforeEach(() => {
  vi.clearAllMocks()
  api.poolDevices.mockResolvedValue(base())
  for (const f of [api.removePoolDevice, api.replacePoolDevice]) f.mockResolvedValue(plan)
  for (const f of [api.growPoolDevice, api.resetPoolDeviceErrors, api.cancelPoolReplace]) f.mockResolvedValue({ ...plan, dryRun: false })
  api.poolCandidates.mockResolvedValue({ candidates: [{ diskId: "n", alias: "Disk N", device: "/dev/sdn", sizeBytes: 8 * TB, bayLabel: "", eligible: true, reason: "", existing: [] }] })
})

async function open() {
  render(<PoolMembers uuid="tank-uuid" name="tank" disks={disks} />)
  const box = await screen.findByTestId("pool-members")
  await within(box).findByText("Disk A")
  return box
}

describe("member helpers", () => {
  const testCases = [
    { given: "a member on a bigger disk", when: "growth is checked", then: "it can grow", d: dev(2, "/dev/sdy", { diskBytes: 8 * TB }), grow: true, errs: 0 },
    { given: "a member filling its disk", when: "growth is checked", then: "it cannot grow", d: dev(1, "/dev/sdx"), grow: false, errs: 0 },
    { given: "a missing member with errors", when: "both are checked", then: "it cannot grow and errors add up", d: dev(3, "", { missing: true, diskBytes: 0, errors: { ...noErr, read: 2, flush: 1 } }), grow: false, errs: 3 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ d, grow, errs }) => {
    expect(canGrow(d)).toBe(grow)
    expect(errorTotal(d)).toBe(errs)
  })
})

describe("PoolMembers list", () => {
  it("GIVEN two present members and a missing one: WHEN the section loads -> THEN all three rows show their state", async () => {
    const box = await open()
    expect(within(box).getAllByTestId("pool-member-row")).toHaveLength(3)
    expect(within(box).getByText("Missing disk 3")).toBeTruthy()
    expect(within(box).getByText("Can grow")).toBeTruthy()
  })

  it("GIVEN a running replace: WHEN the section loads -> THEN progress shows and Cancel calls the API", async () => {
    api.poolDevices.mockResolvedValue(base({ replace: { running: true, percent: 42.5, detail: "" } }))
    const box = await open()
    const banner = within(box).getByTestId("pool-replace-running")
    expect(banner.textContent).toContain("42.5%")
    fireEvent.click(within(banner).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(api.cancelPoolReplace).toHaveBeenCalledWith("tank-uuid"))
  })

  it("GIVEN a failed remove: WHEN the section loads -> THEN its error shows", async () => {
    api.poolDevices.mockResolvedValue(base({ devices: [dev(1, "/dev/sdx", { removeError: "ERROR: No space left on device" })] }))
    const box = await open()
    expect(within(box).getByText("Remove failed")).toBeTruthy()
    expect(within(box).getByText("ERROR: No space left on device")).toBeTruthy()
  })
})

describe("PoolMembers actions", () => {
  const testCases = [
    {
      given: "a member on a bigger disk", when: "it is grown", then: "the API grows that devid",
      act: async () => {
        fireEvent.click(screen.getByRole("button", { name: "Actions of Disk B" }))
        fireEvent.click(await screen.findByRole("button", { name: "Grow Disk B to full size" }))
      },
      check: () => expect(api.growPoolDevice).toHaveBeenCalledWith("tank-uuid", 2),
    },
    {
      given: "a member with read errors", when: "its counters are reset", then: "the API resets that devid",
      act: async () => {
        fireEvent.click(screen.getByRole("button", { name: "Actions of Disk A" }))
        fireEvent.click(await screen.findByRole("button", { name: "Reset error counters of Disk A" }))
      },
      check: () => expect(api.resetPoolDeviceErrors).toHaveBeenCalledWith("tank-uuid", 1),
    },
    {
      given: "a failing member and a blank disk", when: "it is replaced and the name typed", then: "the plan is reviewed then run with the confirmation",
      act: async () => {
        fireEvent.click(screen.getByRole("button", { name: "Actions of Disk A" }))
        fireEvent.click(await screen.findByRole("button", { name: "Replace Disk A" }))
        const dialog = await screen.findByRole("dialog")
        fireEvent.click(await within(dialog).findByRole("radio"))
        fireEvent.click(within(dialog).getByRole("button", { name: "Review plan" }))
        await within(dialog).findByText("heavy I/O")
        fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "tank" } })
        fireEvent.click(within(dialog).getByRole("button", { name: "Replace disk" }))
      },
      check: () => {
        expect(api.replacePoolDevice).toHaveBeenCalledWith("tank-uuid", { devId: 1, diskId: "n", eraseExistingData: false, dryRun: true, confirm: "" })
        expect(api.replacePoolDevice).toHaveBeenCalledWith("tank-uuid", { devId: 1, diskId: "n", eraseExistingData: false, dryRun: false, confirm: "tank" })
      },
    },
    {
      given: "a missing member", when: "it is removed and the name typed", then: "the remove runs with the confirmation",
      act: async () => {
        fireEvent.click(screen.getByRole("button", { name: "Actions of Missing disk 3" }))
        fireEvent.click(await screen.findByRole("button", { name: "Remove Missing disk 3 from pool" }))
        const dialog = await screen.findByRole("dialog")
        fireEvent.click(within(dialog).getByRole("button", { name: "Review plan" }))
        await within(dialog).findByText("heavy I/O")
        fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "tank" } })
        fireEvent.click(within(dialog).getByRole("button", { name: "Remove disk" }))
      },
      check: () => expect(api.removePoolDevice).toHaveBeenLastCalledWith("tank-uuid", expect.objectContaining({ devId: 3, dryRun: false, confirm: "tank" })),
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ act, check }) => {
    await open()
    await act()
    await waitFor(check)
  })
})
