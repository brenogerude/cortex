import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { DiskEntry } from "@/lib/types"

const forgetDisk = vi.fn()
const toastError = vi.fn()
vi.mock("@/lib/api", () => ({ forgetDisk: (...a: unknown[]) => forgetDisk(...a) }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: (...a: unknown[]) => toastError(...a) } }))

import { DiskForgetDialog } from "./disk-forget-dialog"

const detached = {
  id: "abc", alias: "Old backup", model: "ST5000", serial: "WG1", lastSeen: "", present: false,
} as DiskEntry

describe("DiskForgetDialog", () => {
  beforeEach(() => {
    forgetDisk.mockReset()
    toastError.mockReset()
  })

  const testCases = [
    { given: "the server accepts", when: "Forget is clicked", reply: "ok", button: "Forget", calls: 1, closed: true, error: false },
    { given: "the server refuses", when: "Forget is clicked", reply: "fail", button: "Forget", calls: 1, closed: false, error: true },
    { given: "a detached disk", when: "Cancel is clicked", reply: "ok", button: "Cancel", calls: 0, closed: true, error: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN forget calls = $calls, closed = $closed", async ({ reply, button, calls, closed, error }) => {
    if (reply === "ok") forgetDisk.mockResolvedValue({ disks: [], bays: [] })
    else forgetDisk.mockRejectedValue(new Error("an attached disk cannot be forgotten"))
    const onOpenChange = vi.fn()
    render(<DiskForgetDialog open onOpenChange={onOpenChange} disk={detached} />)
    fireEvent.click(screen.getByRole("button", { name: button }))
    await waitFor(() => expect(onOpenChange.mock.calls.length > 0 || toastError.mock.calls.length > 0).toBe(true))
    expect(forgetDisk).toHaveBeenCalledTimes(calls)
    if (calls) expect(forgetDisk).toHaveBeenCalledWith("abc")
    expect(onOpenChange.mock.calls.some((c) => c[0] === false)).toBe(closed)
    expect(toastError.mock.calls.length > 0).toBe(error)
  })
})
