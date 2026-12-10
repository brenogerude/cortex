import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Leftover } from "@/lib/types"

const api = vi.hoisted(() => ({ leftovers: vi.fn(), compareLeftover: vi.fn(), removeLeftover: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { PoolLeftovers } from "./pool-leftovers"

const left = (name: string, over: Partial<Leftover> = {}): Leftover => ({
  path: `/mnt/tank/${name}.before-subvolume`, subvolume: `/mnt/tank/${name}`, subvolumeOk: true, removing: false, removeError: "", ...over,
})
const ok = { dryRun: false, confirm: "", steps: [], warnings: [], error: "" }

beforeEach(() => {
  vi.clearAllMocks()
  api.removeLeftover.mockResolvedValue(ok)
  api.compareLeftover.mockImplementation((path: string) => Promise.resolve({
    path, subvolume: path.replace(".before-subvolume", ""), items: 10, bytes: 2048, subItems: 10, subBytes: 2048, match: true,
  }))
})

describe("PoolLeftovers list", () => {
  const testCases = [
    { given: "no kept originals", when: "the pool opens", then: "nothing is shown", items: [] as Leftover[], rows: 0, enabled: [] as boolean[] },
    { given: "a finished conversion", when: "the pool opens", then: "it is listed and can be removed", items: [left("Documents")], rows: 1, enabled: [true] },
    { given: "an original whose subvolume is gone", when: "the pool opens", then: "its Remove is disabled", items: [left("Old", { subvolumeOk: false })], rows: 1, enabled: [false] },
    { given: "an original being removed", when: "the pool opens", then: "its Remove is disabled", items: [left("Media", { removing: true })], rows: 1, enabled: [false] },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ items, rows, enabled }) => {
    api.leftovers.mockResolvedValue({ mount: "/mnt/tank", leftovers: items })
    render(<PoolLeftovers mount="/mnt/tank" onChanged={() => {}} />)
    await waitFor(() => expect(api.leftovers).toHaveBeenCalledWith("/mnt/tank"))
    if (rows === 0) {
      await new Promise((r) => setTimeout(r, 0))
      expect(screen.queryByTestId("pool-leftovers")).toBeNull()
      return
    }
    const found = await screen.findAllByTestId("leftover-row")
    expect(found).toHaveLength(rows)
    found.forEach((row, i) => expect(within(row).getByRole("button", { name: /^Remove/ }).hasAttribute("disabled")).toBe(!enabled[i]))
  })
})

describe("PoolLeftovers remove", () => {
  it("GIVEN a finished conversion: WHEN Remove is confirmed with the folder name -> THEN the server is asked and the list reloads", async () => {
    api.leftovers.mockResolvedValue({ mount: "/mnt/tank", leftovers: [left("Documents")] })
    const changed = vi.fn()
    render(<PoolLeftovers mount="/mnt/tank" onChanged={changed} />)
    fireEvent.click(await screen.findByRole("button", { name: "Remove Documents.before-subvolume" }))
    expect((await screen.findByTestId("leftover-match")).textContent).toContain("same files")
    const go = screen.getByRole("button", { name: "Remove original" })
    expect(go.hasAttribute("disabled")).toBe(true)
    fireEvent.change(screen.getByPlaceholderText(/Paste or type the name/), { target: { value: "Documents.before-subvolume" } })
    fireEvent.click(go)
    await waitFor(() => expect(api.removeLeftover).toHaveBeenCalledWith("/mnt/tank/Documents.before-subvolume", "Documents.before-subvolume"))
    await waitFor(() => expect(changed).toHaveBeenCalled())
    expect(api.leftovers).toHaveBeenCalledTimes(2)
  })

  it("GIVEN a subvolume that changed since the conversion: WHEN the dialog opens -> THEN the difference is flagged", async () => {
    api.leftovers.mockResolvedValue({ mount: "/mnt/tank", leftovers: [left("Documents")] })
    api.compareLeftover.mockResolvedValue({ path: "", subvolume: "", items: 10, bytes: 4096, subItems: 9, subBytes: 2048, match: false })
    render(<PoolLeftovers mount="/mnt/tank" onChanged={() => {}} />)
    fireEvent.click(await screen.findByRole("button", { name: "Remove Documents.before-subvolume" }))
    expect((await screen.findByTestId("leftover-match")).textContent).toContain("The two differ")
  })
})
