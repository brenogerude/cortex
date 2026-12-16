import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { pickOption } from "@/lib/pick-option"
import type { CardSlot, SnapshotPolicy } from "@/lib/types"

const api = vi.hoisted(() => ({
  snapshotPolicies: vi.fn(),
  saveSnapshotPolicy: vi.fn(),
  deleteSnapshotPolicy: vi.fn(),
  runSnapshotPolicy: vi.fn(),
  snapshotPathInfo: vi.fn(),
  convertToSubvolume: vi.fn(),
  browseFolder: vi.fn(),
}))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { SnapshotsCard } from "./snapshots-card"

const roots = [{ path: "/mnt/PROBOX", name: "PROBOX" }]
const media: SnapshotPolicy = {
  id: "a1", name: "media", path: "/mnt/PROBOX/media", mount: "/mnt/PROBOX", enabled: true, every: 2, unit: "weeks", hour: 3, keep: 6,
  count: 2, lastRun: "2026-12-01T03:00:00Z", nextRun: "2026-12-15T03:00:00Z", subvolume: true, missing: false,
}
const slot: CardSlot = {
  data: { count: 2, snapshots: [
    { id: 300, gen: 10, path: "/mnt/PROBOX/.snapshots/a1/2026-11-17_03-00-00" },
    { id: 301, gen: 12, path: "/mnt/PROBOX/.snapshots/a1/2026-12-01_03-00-00" },
  ] },
} as CardSlot

beforeEach(() => {
  vi.clearAllMocks()
  api.browseFolder.mockResolvedValue({ path: "/mnt/PROBOX", root: "/mnt/PROBOX", parent: "", entries: [], truncated: false })
})

describe("SnapshotsCard", () => {
  const testCases = [
    {
      given: "no policy yet",
      when: "the card loads",
      then: "it invites to add one",
      policies: [] as SnapshotPolicy[],
      check: () => expect(screen.getByText("No snapshot policy yet.")).toBeTruthy(),
    },
    {
      given: "a 2-week policy",
      when: "the card loads",
      then: "its schedule, retention and snapshots show",
      policies: [media],
      check: () => {
        const row = screen.getByTestId("snapshot-policy-row")
        expect(within(row).getByText("Every 2 weeks at 03:00")).toBeTruthy()
        expect(within(row).getByText("Keep 6")).toBeTruthy()
        const list = screen.getByTestId("snapshot-list")
        expect(within(list).getAllByText("media")).toHaveLength(2)
        expect(within(list).getAllByText(/\.snapshots\/a1/)[0].textContent).toContain("2026-12-01")
      },
    },
    {
      given: "a policy whose folder became a plain folder",
      when: "the card loads",
      then: "the card flags it",
      policies: [{ ...media, subvolume: false }],
      check: () => {
        expect(screen.getByText("Needs subvolume")).toBeTruthy()
        expect(screen.getByText("1 need attention")).toBeTruthy()
      },
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ policies, check }) => {
    api.snapshotPolicies.mockResolvedValue({ policies, roots })
    render(<SnapshotsCard slot={slot} />)
    await waitFor(check)
  })
})

describe("SnapshotsCard load failure", () => {
  const testCases = [
    {
      given: "a storage service without snapshot policies",
      when: "the card loads",
      then: "it shows the error instead of claiming no pool is mounted",
      error: "GET /api/snapshots/policies: 404",
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ error }) => {
    api.snapshotPolicies.mockRejectedValue(new Error(error))
    render(<SnapshotsCard slot={slot} />)
    const box = await screen.findByTestId("snapshot-policies-error")
    expect(box.textContent).toContain(error)
    expect(screen.queryByRole("button", { name: "Add a snapshot policy" })).toBeNull()
  })
})

describe("New policy", () => {
  const testCases = [
    {
      given: "a subvolume folder",
      when: "a policy is added",
      then: "it is saved with the chosen interval and retention",
      info: { path: "/mnt/PROBOX/media", mount: "/mnt/PROBOX", subvolume: true, reason: "" },
      canAdd: true,
    },
    {
      given: "a plain folder",
      when: "a policy is added",
      then: "adding waits for a conversion",
      info: { path: "/mnt/PROBOX/media", mount: "/mnt/PROBOX", subvolume: false, reason: "media is a plain folder. btrfs snapshots whole subvolumes, so convert it to one first." },
      canAdd: false,
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ info, canAdd }) => {
    api.snapshotPolicies.mockResolvedValue({ policies: [], roots })
    api.snapshotPathInfo.mockResolvedValue(info)
    api.saveSnapshotPolicy.mockResolvedValue({ policies: [media], roots })
    render(<SnapshotsCard slot={slot} />)
    await screen.findByText("No snapshot policy yet.")
    fireEvent.click(screen.getByRole("button", { name: "Add a snapshot policy" }))
    const sheet = await screen.findByTestId("snapshot-policy")
    fireEvent.change(within(sheet).getByLabelText("Folder to snapshot"), { target: { value: "/mnt/PROBOX/media" } })
    fireEvent.change(within(sheet).getByLabelText("Run every"), { target: { value: "2" } })
    await pickOption(within(sheet).getByLabelText("Interval unit"), "weeks")
    fireEvent.change(within(sheet).getByLabelText("Snapshots to keep"), { target: { value: "6" } })
    await waitFor(() => expect(api.snapshotPathInfo).toHaveBeenCalledWith("/mnt/PROBOX/media"))
    const add = within(sheet).getByRole("button", { name: "Add policy" }) as HTMLButtonElement
    if (!canAdd) {
      await within(sheet).findByRole("button", { name: "Convert to subvolume" })
      expect(add.disabled).toBe(true)
      return
    }
    await waitFor(() => expect(add.disabled).toBe(false))
    fireEvent.click(add)
    await waitFor(() =>
      expect(api.saveSnapshotPolicy).toHaveBeenCalledWith(expect.objectContaining({ path: "/mnt/PROBOX/media", every: 2, unit: "weeks", keep: 6, enabled: true })),
    )
  })
})

describe("Policy actions", () => {
  const testCases = [
    {
      given: "a policy",
      when: "Take snapshot now is clicked",
      then: "it runs that policy",
      act: async (sheet: HTMLElement) => fireEvent.click(within(sheet).getByRole("button", { name: /Take snapshot now/ })),
      check: () => expect(api.runSnapshotPolicy).toHaveBeenCalledWith("a1"),
    },
    {
      given: "a policy with 2 snapshots",
      when: "it is deleted with its snapshots",
      then: "the delete asks to remove them",
      act: async (sheet: HTMLElement) => {
        fireEvent.click(within(sheet).getByRole("button", { name: "Delete snapshot policy media" }))
        fireEvent.click(await screen.findByRole("checkbox"))
        fireEvent.click(screen.getByRole("button", { name: "Delete policy" }))
      },
      check: () => expect(api.deleteSnapshotPolicy).toHaveBeenCalledWith("a1", true),
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ act, check }) => {
    api.snapshotPolicies.mockResolvedValue({ policies: [media], roots })
    api.runSnapshotPolicy.mockResolvedValue({ steps: [], error: "" })
    api.deleteSnapshotPolicy.mockResolvedValue({ steps: [], error: "" })
    render(<SnapshotsCard slot={slot} />)
    fireEvent.click(await screen.findByRole("button", { name: "Edit snapshot policy media" }))
    await act(await screen.findByTestId("snapshot-policy"))
    await waitFor(check)
  })
})
