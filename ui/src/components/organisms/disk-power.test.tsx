import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { DiskItem } from "@/components/molecules/disk-item"
import { BayMap } from "@/components/organisms/bay-map"
import { DiskPowerDialog } from "@/components/organisms/disk-power-dialog"
import type { DiskEntry, DiskPowerRequest, DiskPowerResult } from "@/lib/types"

vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

function disk(over: Partial<DiskEntry> = {}, power: Partial<DiskEntry["power"]> = {}): DiskEntry {
  return {
    id: "a", identity: "sn:M:A", alias: "Backup", notes: "", tags: [], bayNo: 1, bayLabel: "Bay 1",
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
    power: { policy: "always-on", idleMin: 0, supported: true, state: "idle", applied: "x", appliedAt: "", error: "", ...power },
    ...over,
  }
}

describe("PowerIndicator next to the disk name", () => {
  const testCases = [
    { given: "a spinning disk", d: disk(), tone: "on" },
    { given: "a spun-down disk", d: disk({}, { state: "standby" }), tone: "off" },
    { given: "a disk the bridge cannot report", d: disk({}, { state: "" }), tone: "unknown" },
    { given: "a detached disk", d: disk({ present: false, device: "" }), tone: "unknown" },
    { given: "an SSD", d: disk({ rotational: false }, { supported: false, state: "" }), tone: "on" },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN the indicator is $tone", ({ d, tone }) => {
    render(<DiskItem disk={d} />)
    expect(screen.getByTestId("power-indicator").getAttribute("data-tone")).toBe(tone)
  })
})

describe("DiskItem power button", () => {
  const testCases = [
    { given: "a spinning disk", d: disk(), label: "Spin down Backup", fires: "off" },
    { given: "a spun-down disk", d: disk({}, { state: "standby" }), label: "Wake Backup", fires: "wake" },
  ]
  it.each(testCases)("GIVEN $given: WHEN its power button is clicked -> THEN it calls $fires", ({ d, label, fires }) => {
    const off = vi.fn()
    const wake = vi.fn()
    render(<DiskItem disk={d} onPowerOff={off} onWake={wake} />)
    fireEvent.click(screen.getByLabelText(label))
    expect((fires === "off" ? off : wake).mock.calls.length).toBe(1)
  })

  it("GIVEN an SSD: WHEN rendered -> THEN there is no power button", () => {
    render(<DiskItem disk={disk({ rotational: false }, { supported: false })} onPowerOff={() => {}} onWake={() => {}} />)
    expect(screen.queryByLabelText("Spin down Backup")).toBeNull()
  })
})

function plan(over: Partial<DiskPowerResult> = {}): DiskPowerResult {
  return {
    action: "standby", dryRun: true, confirm: "", error: "", unmounted: [], pools: [],
    disks: [{ id: "a", alias: "Backup", device: "/dev/sdb", done: false, error: "" }],
    ...over,
  }
}

const pooled = plan({
  confirm: "PROBOX",
  pools: [{ uuid: "u", name: "PROBOX", mount: "/mnt/PROBOX", members: ["/dev/sdb1", "/dev/sdc1", "/dev/sdd1"] }],
})

describe("DiskPowerDialog pool guard", () => {
  const testCases = [
    { given: "a standalone disk", dry: plan(), typed: "", button: "Spin down", enabled: true, sentConfirm: "" },
    { given: "a pool member", dry: pooled, typed: "", button: "Unmount pool and spin down", enabled: false, sentConfirm: null },
    { given: "a pool member", dry: pooled, typed: "probox", button: "Unmount pool and spin down", enabled: false, sentConfirm: null },
    { given: "a pool member", dry: pooled, typed: "PROBOX", button: "Unmount pool and spin down", enabled: true, sentConfirm: "PROBOX" },
  ]
  it.each(testCases)(
    "GIVEN $given: WHEN '$typed' is typed -> THEN '$button' enabled=$enabled",
    async ({ dry, typed, button, enabled, sentConfirm }) => {
      const call = vi.fn(async (req: DiskPowerRequest) => (req.dryRun ? dry : { ...dry, dryRun: false }))
      render(<DiskPowerDialog open onOpenChange={() => {}} title="Spin down Backup" call={call} />)
      const btn = await screen.findByRole("button", { name: button })
      if (dry.pools.length) {
        expect(screen.getByTestId("banner-danger").textContent).toContain("the entire storage pool must be unmounted first")
        fireEvent.change(screen.getByPlaceholderText("Paste or type the name"), { target: { value: typed } })
      }
      expect((btn as HTMLButtonElement).disabled).toBe(!enabled)
      if (sentConfirm !== null) {
        fireEvent.click(btn)
        await waitFor(() => expect(call).toHaveBeenCalledTimes(2))
        expect(call.mock.calls[1][0]).toEqual({ action: "standby", dryRun: false, confirm: sentConfirm })
      }
    },
  )
})

describe("BayMap batch power", () => {
  const bays = [
    { no: 1, label: "Bay 1", byPath: "p1", diskId: "a" },
    { no: 2, label: "Bay 2", byPath: "p2", diskId: "b" },
  ]
  const testCases = [
    { given: "all bay disks spinning", disks: [disk(), disk({ id: "b" })], off: true, wake: false },
    { given: "all bay disks asleep", disks: [disk({}, { state: "standby" }), disk({ id: "b" }, { state: "sleeping" })], off: false, wake: true },
    { given: "a mix", disks: [disk(), disk({ id: "b" }, { state: "standby" })], off: true, wake: true },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN power off=$off, wake=$wake", ({ disks, off, wake }) => {
    render(<BayMap bays={bays} disks={disks} onPowerOff={() => {}} onWake={() => {}} />)
    expect(!!screen.queryByRole("button", { name: /Power off all bays/ })).toBe(off)
    expect(!!screen.queryByRole("button", { name: /Wake all bays/ })).toBe(wake)
    expect(screen.getAllByTestId("power-indicator")).toHaveLength(2)
  })
})
