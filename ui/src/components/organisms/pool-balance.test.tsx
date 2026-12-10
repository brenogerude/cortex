import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { PoolBalance as Data } from "@/lib/types"

const api = vi.hoisted(() => ({
  poolBalance: vi.fn(),
  startPoolBalance: vi.fn(),
  controlPoolBalance: vi.fn(),
}))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { PoolBalance, profileText } from "./pool-balance"

const idle: Data = {
  mount: "/mnt/tank", devices: 4, running: false, paused: false, done: 0, total: 0, left: -1, detail: "",
  data: ["raid5"], metadata: ["raid1"], system: ["raid1"],
  dataTargets: ["raid1", "raid1c3", "raid10", "raid5", "raid6"], metadataTargets: ["raid1", "raid1c3", "raid1c4", "raid10"],
}
const plan = { dryRun: true, confirm: "tank", steps: [{ argv: ["btrfs", "balance", "start"], note: "go", output: "", error: "", done: false, optional: false }], warnings: ["heavy I/O"], error: "" }

beforeEach(() => {
  vi.clearAllMocks()
  api.poolBalance.mockResolvedValue(idle)
  api.startPoolBalance.mockResolvedValue(plan)
  api.controlPoolBalance.mockResolvedValue({ ...plan, dryRun: false })
})

async function open() {
  render(<PoolBalance uuid="tank-uuid" name="tank" />)
  const box = await screen.findByTestId("pool-balance")
  await within(box).findByText("RAID 5")
  return box
}

describe("profileText", () => {
  const testCases = [
    { given: "raid1c3", when: "named", then: "it reads RAID 1C3", p: "raid1c3", want: "RAID 1C3" },
    { given: "dup", when: "named", then: "it reads DUP", p: "dup", want: "DUP" },
    { given: "single", when: "named", then: "it is capitalized", p: "single", want: "Single" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ p, want }) => expect(profileText(p)).toBe(want))
})

describe("PoolBalance state", () => {
  const testCases = [
    { given: "a running balance", when: "Pause is clicked", then: "the API pauses it", state: { running: true, left: 60, done: 4, total: 10 }, button: "Pause", action: "pause", text: "40% done" },
    { given: "a paused balance", when: "Resume is clicked", then: "the API resumes it", state: { running: true, paused: true, left: 60 }, button: "Resume", action: "resume", text: "Balance paused" },
    { given: "a running balance", when: "Cancel is clicked", then: "the API cancels it", state: { running: true, left: 10 }, button: "Cancel balance", action: "cancel", text: "90% done" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ state, button, action, text }) => {
    api.poolBalance.mockResolvedValue({ ...idle, ...state })
    const box = await open()
    const run = within(box).getByTestId("pool-balance-running")
    expect(run.textContent).toContain(text)
    fireEvent.click(within(run).getByRole("button", { name: button }))
    await waitFor(() => expect(api.controlPoolBalance).toHaveBeenCalledWith("tank-uuid", action))
  })

  it("GIVEN a stopped convert: WHEN the section loads -> THEN both data profiles and the hint show", async () => {
    api.poolBalance.mockResolvedValue({ ...idle, data: ["raid5", "raid6"] })
    render(<PoolBalance uuid="tank-uuid" name="tank" />)
    const box = await screen.findByTestId("pool-balance")
    await within(box).findByText("RAID 5 + RAID 6")
    expect(box.textContent).toContain("stopped part-way")
  })
})

describe("PoolBalance start", () => {
  const testCases = [
    {
      given: "an idle pool", when: "a compact runs at 10%", then: "it starts without a typed name",
      act: async (dialog: HTMLElement) => {
        fireEvent.change(within(dialog).getByLabelText("Usage threshold"), { target: { value: "10" } })
        fireEvent.click(within(dialog).getByRole("button", { name: "Review plan" }))
        await within(dialog).findByText("heavy I/O")
        expect(within(dialog).queryByRole("textbox")).toBeNull()
        fireEvent.click(within(dialog).getByRole("button", { name: "Start compact" }))
      },
      button: "Compact",
      want: { kind: "compact", usage: 10, data: "", metadata: "", dryRun: false, confirm: "" },
    },
    {
      given: "a four-disk raid5", when: "data converts to RAID 6 and metadata to RAID 1C3 with the name typed", then: "the convert starts with both targets",
      act: async (dialog: HTMLElement) => {
        fireEvent.change(within(dialog).getByLabelText("Data profile"), { target: { value: "raid6" } })
        fireEvent.change(within(dialog).getByLabelText("Metadata profile"), { target: { value: "raid1c3" } })
        fireEvent.click(within(dialog).getByRole("button", { name: "Review plan" }))
        await within(dialog).findByText("heavy I/O")
        fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "tank" } })
        fireEvent.click(within(dialog).getByRole("button", { name: "Start change raid level" }))
      },
      button: "Change RAID level",
      want: { kind: "convert", usage: 25, data: "raid6", metadata: "raid1c3", dryRun: false, confirm: "tank" },
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ act, button, want }) => {
    const box = await open()
    fireEvent.click(within(box).getByRole("button", { name: button }))
    const dialog = await screen.findByRole("dialog")
    await act(dialog)
    await waitFor(() => expect(api.startPoolBalance).toHaveBeenLastCalledWith("tank-uuid", want))
  })

  it("GIVEN an idle pool: WHEN Change RAID level keeps both profiles -> THEN Review plan stays disabled", async () => {
    const box = await open()
    fireEvent.click(within(box).getByRole("button", { name: "Change RAID level" }))
    const dialog = await screen.findByRole("dialog")
    expect((within(dialog).getByRole("button", { name: "Review plan" }) as HTMLButtonElement).disabled).toBe(true)
  })
})
