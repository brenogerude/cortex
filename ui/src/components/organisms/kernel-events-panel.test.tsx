import { fireEvent, render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { pickOption } from "@/lib/pick-option"
import type { KernelEvent, KernelLog } from "@/lib/types"

const markKernelSeen = vi.fn()
vi.mock("@/lib/api", () => ({ markKernelSeen: () => markKernelSeen() }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { KernelEventsPanel } from "./kernel-events-panel"

const ev = (p: Partial<KernelEvent>): KernelEvent => ({
  at: "2026-11-17T14:50:00Z", lastAt: "2026-11-17T14:55:00Z", count: 1, kind: "disk-io", severity: "bad",
  device: "sda", diskId: "d4", disk: "D4", message: "critical target error, dev sda", boot: "current", expected: "", ...p,
})
const log = (events: KernelEvent[], lastBoot: Partial<KernelLog["lastBoot"]> = {}, available = true, seenAt = ""): KernelLog => ({
  available, events, seenAt, lastBoot: { checked: true, clean: true, endedAt: "", detail: "", crash: [], ...lastBoot },
})

describe("KernelEventsPanel", () => {
  it.each([
    { name: "no events", k: log([]), text: "No storage errors in the kernel log" },
    { name: "no journalctl", k: log([], {}, false), text: "cannot be read on this machine" },
  ])("GIVEN $name -> THEN it says so", ({ k, text }) => {
    render(<KernelEventsPanel kernel={k} />)
    expect(screen.getByTestId("kernel-events").textContent).toContain(text)
  })

  it("shows the kernel's words, the disk and the repeat count; filters by disk; caps the list", async () => {
    const evs = [
      ev({ count: 571 }),
      ...Array.from({ length: 9 }, (_, i) => ev({ diskId: "d1", disk: "D1", device: "sdb", kind: "link", severity: "warn", message: `usb 8-1.1: reset ${i}` })),
    ]
    render(<KernelEventsPanel kernel={log(evs)} />)
    expect(screen.getAllByTestId("kernel-event")).toHaveLength(8)
    const first = screen.getAllByTestId("kernel-event")[0].textContent ?? ""
    expect(first).toContain("D4 (sda)")
    expect(first).toContain("x571")
    expect(first).toContain("critical target error, dev sda")
    fireEvent.click(screen.getByText("Show all 10"))
    expect(screen.getAllByTestId("kernel-event")).toHaveLength(10)
    await pickOption(screen.getByLabelText("Filter kernel events by disk"), "D4")
    expect(screen.getAllByTestId("kernel-event")).toHaveLength(1)
  })

  it("explains an unclean previous boot with what it logged", () => {
    render(<KernelEventsPanel kernel={log([], { clean: false, endedAt: "2026-11-14T21:09:54Z", detail: "It stopped without a normal shutdown.",
      crash: [ev({ kind: "crash", boot: "previous", message: "Kernel panic - not syncing" })] })} />)
    const box = screen.getByTestId("last-boot").textContent ?? ""
    expect(box).toContain("did not shut down cleanly")
    expect(box).toContain("Kernel panic - not syncing")
  })

  it("explains a message and marks everything as seen on request", async () => {
    markKernelSeen.mockResolvedValue({})
    const { rerender } = render(<KernelEventsPanel kernel={log([ev({ kind: "link", severity: "warn", message: "sd 1:0:0:0: [sdb] Synchronize Cache(10) failed: Result: hostbyte=DID_NO_CONNECT driverbyte=DRIVER_OK" })])} />)
    expect(screen.getByTestId("kernel-hint").textContent).toContain("was going away")
    fireEvent.click(screen.getByRole("button", { name: "Mark all as seen" }))
    expect(markKernelSeen).toHaveBeenCalled()
    rerender(<KernelEventsPanel kernel={log([ev({})], {}, true, "2026-11-17T15:00:00Z")} />)
    expect(screen.queryByRole("button", { name: "Mark all as seen" })).toBeNull()
    expect(screen.getByTestId("kernel-event").textContent).toContain("seen")
  })
})
