import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { DiskEntry } from "@/lib/types"

const setSataCap = vi.fn()
vi.mock("@/lib/api", () => ({ setSataCap: (...a: unknown[]) => setSataCap(...a) }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { SataCap } from "./sata-cap"

const disk = (cap: Partial<DiskEntry["sataCap"]>, ifSpeed = "6.0 Gb/s") =>
  ({
    id: "d4", alias: "D4 - Seagate", link: { ifSpeed, ifMaxSpeed: "6.0 Gb/s" },
    sataCap: { supported: true, tool: true, limit: "", setAt: "", error: "", output: "", ...cap },
  }) as unknown as DiskEntry

describe("SataCap", () => {
  it.each([
    { given: "a non-Seagate disk", cap: { supported: false }, text: null },
    { given: "openSeaChest missing", cap: { tool: false }, text: /Install openSeaChest on the Dependencies page/ },
    { given: "a cap not yet renegotiated", cap: { limit: "3.0", setAt: "2026-11-17T21:00:00Z" }, text: /power-cycle the bay/ },
  ])("GIVEN $given: WHEN shown -> THEN the matching hint", ({ cap, text }) => {
    const { container } = render(<SataCap disk={disk(cap)} />)
    if (text === null) expect(container.textContent).toBe("")
    else expect(screen.getByTestId("sata-cap").textContent).toMatch(text)
  })

  it("GIVEN a Seagate: WHEN its name is typed -> THEN Apply caps it at 3.0 Gb/s", async () => {
    setSataCap.mockResolvedValue({})
    render(<SataCap disk={disk({})} />)
    const apply = screen.getByRole("button", { name: "Apply" }) as HTMLButtonElement
    expect(apply.disabled).toBe(true)
    fireEvent.change(screen.getByLabelText("Confirm disk name"), { target: { value: "D4 - Seagate" } })
    expect(apply.disabled).toBe(false)
    fireEvent.click(apply)
    await waitFor(() => expect(setSataCap).toHaveBeenCalledWith("d4", { limit: "3.0", confirm: "D4 - Seagate" }))
  })
})
