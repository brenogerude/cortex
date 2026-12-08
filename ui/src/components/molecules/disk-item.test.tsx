import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DiskEntry } from "@/lib/types"

import { DiskItem } from "./disk-item"

function disk(over: Partial<DiskEntry> = {}): DiskEntry {
  return {
    id: "abc123",
    identity: "wwn:0x5000",
    alias: "Parity",
    notes: "",
    tags: [],
    bayNo: 2,
    bayLabel: "Bay 2",
    present: true,
    duplicate: false,
    device: "/dev/sda",
    model: "TOSHIBA MG08",
    serial: "X1Y2",
    wwn: "0x5000",
    sizeBytes: 16e12,
    bus: "usb",
    linkMbps: 5000,
    rotational: true,
    byPath: "usb-0:1",
    mounts: [],
    byId: [],
    firstSeen: "",
    lastSeen: "",
    link: {
      transport: "USB", standard: "USB 3.2 Gen 1", speed: "5000 Mbps", maxSpeed: "", bridge: "",
      bridgeId: "", usbVersion: "", driver: "uas", interface: "SATA 3.3", ifSpeed: "6.0 Gb/s", ifMaxSpeed: "", mode: "", usbPort: "",
    },
    health: {
      status: "PASSED", error: "", tempC: 38, powerOnHours: 1200, reallocated: 0, pending: 0,
      mediaErrors: 0, firmware: "", rotationRpm: 7200, checkedAt: "", crcErrors: 0, crcTracked: false,
    },
    sataCap: { supported: false, tool: false, limit: "", setAt: "", error: "", output: "" },
    cmdTimeout: { chosen: 0, current: 30, error: "" },
    linkErrors: { tracked: false, count: 0, base: 0, baseAt: "", since: 0, lastRiseAt: "" },
    power: {
      policy: "always-on", idleMin: 0, supported: true, state: "active/idle",
      applied: "hdparm -B 254 -S 0 /dev/sda", appliedAt: "", error: "",
    },
    ...over,
  }
}

const basePower = disk().power

describe("DiskItem power line", () => {
  const testCases = [
    { given: "an always-on disk spinning", power: basePower, expectText: "Always on (24/7) - spinning" },
    {
      given: "a backup disk asleep",
      power: { ...basePower, policy: "spindown", idleMin: 20, state: "standby" },
      expectText: "Spin down after 20 min - spun down",
    },
    {
      given: "a bridge that rejects hdparm",
      power: { ...basePower, error: "the disk or its USB bridge rejected the power command (no ATA pass-through)" },
      expectText: "not applied: the disk or its USB bridge rejected the power command",
    },
    { given: "a policy not applied yet", power: { ...basePower, applied: "" }, expectText: "applying..." },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN the power line reads $expectText", ({ power, expectText }) => {
    render(<DiskItem disk={disk({ power })} />)
    expect(screen.getByTestId("disk-power").textContent).toContain(expectText)
  })

  it.each([
    { given: "an SSD", d: disk({ rotational: false, power: { ...basePower, supported: false, applied: "" } }) },
  ])("GIVEN $given: WHEN rendered -> THEN no power line is shown", ({ d }) => {
    render(<DiskItem disk={d} />)
    expect(screen.queryByTestId("disk-power")).toBeNull()
  })
})

describe("DiskItem", () => {
  const testCases = [
    { given: "an attached disk", d: disk(), expectText: "38\u00B0C" },
    { given: "an attached disk in a bay", d: disk(), expectText: "Bay - Slot 2" },
    { given: "a detached disk", d: disk({ present: false, device: "" }), expectText: "Missing" },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN shows $expectText", ({ d, expectText }) => {
    render(<DiskItem disk={d} onEdit={() => {}} onRename={async () => {}} />)
    expect(screen.getByText(expectText)).toBeDefined()
  })

  it.each([
    { given: "an attached disk with a forget handler", d: disk(), onForget: true, forget: false },
    { given: "a detached disk with no forget handler", d: disk({ present: false, device: "" }), onForget: false, forget: false },
    { given: "a detached disk with a forget handler", d: disk({ present: false, device: "" }), onForget: true, forget: true },
  ])("GIVEN $given: WHEN rendered -> THEN offers edit, forget shown = $forget", ({ d, onForget, forget }) => {
    render(<DiskItem disk={d} onEdit={() => {}} onRename={async () => {}} onForget={onForget ? () => {} : undefined} />)
    if (d.present) fireEvent.click(screen.getByRole("button", { name: "Show details of Parity" }))
    expect(screen.getByRole("button", { name: "Edit Parity" })).toBeDefined()
    expect(screen.queryByRole("button", { name: "Forget Parity" }) !== null).toBe(forget)
    expect(screen.queryByRole("button", { name: /delete|remove/i })).toBeNull()
  })

  it.each([
    { given: "no kernel events", kernel: null, shown: false },
    {
      given: "kernel disk errors today",
      kernel: { severity: "bad" as const, count: 571, latest: { at: "", lastAt: new Date().toISOString(), count: 571, kind: "disk-io", severity: "bad", device: "sda", diskId: "abc123", disk: "Parity", message: "critical target error, dev sda", boot: "current", expected: "" } },
      shown: true,
    },
  ])("GIVEN $given: WHEN rendered -> THEN kernel line shown = $shown", ({ kernel, shown }) => {
    render(<DiskItem disk={disk()} kernel={kernel} />)
    const line = screen.queryByTestId("kernel-summary")
    expect(line !== null).toBe(shown)
    if (line) expect(line.textContent).toContain("571 errors in the last 24 h")
  })
})

describe("DiskItem actions", () => {
  it.each([
    { given: "an attached disk", d: disk(), onCard: false },
    { given: "a detached disk", d: disk({ present: false, device: "" }), onCard: true },
  ])("GIVEN $given: WHEN rendered -> THEN edit on the card = $onCard and no power or locate on the card", ({ d, onCard }) => {
    render(<DiskItem disk={d} onEdit={() => {}} onLocate={() => {}} onPowerOff={() => {}} />)
    expect(screen.queryByRole("button", { name: "Edit Parity" }) !== null).toBe(onCard)
    expect(screen.queryByRole("button", { name: "Locate Parity" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Spin down Parity" })).toBeNull()
  })

  it("GIVEN an attached disk: WHEN its details open -> THEN edit, blink and spin down sit in the sheet", () => {
    render(<DiskItem disk={disk()} onEdit={() => {}} onLocate={() => {}} onPowerOff={() => {}} />)
    fireEvent.click(screen.getByRole("button", { name: "Show details of Parity" }))
    const bar = screen.getByTestId("disk-actions")
    expect(bar.textContent).toContain("Edit")
    expect(bar.textContent).toContain("Blink LED")
    expect(bar.textContent).toContain("Spin down")
  })
})

describe("DiskItem details sheet", () => {
  it.each([
    { given: "an attached disk", d: disk(), expectText: "X1Y2", button: true },
    { given: "a detached disk", d: disk({ present: false, device: "" }), expectText: "", button: false },
  ])("GIVEN $given: WHEN the details button is clicked -> THEN the sheet shows the serial ($button)", ({ d, expectText, button }) => {
    render(<DiskItem disk={d} />)
    const open = screen.queryByRole("button", { name: "Show details of Parity" })
    expect(open !== null).toBe(button)
    if (!open) return
    expect(screen.queryByTestId("disk-details")).toBeNull()
    fireEvent.click(open)
    expect(screen.getByTestId("disk-details").textContent).toContain(expectText)
  })
})
