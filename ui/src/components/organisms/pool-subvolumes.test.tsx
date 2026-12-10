import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Subvolume } from "@/lib/types"

const api = vi.hoisted(() => ({
  poolSubvolumes: vi.fn(),
  createSubvolume: vi.fn(),
  snapshotSubvolume: vi.fn(),
  setSubvolumeReadOnly: vi.fn(),
  deleteSubvolume: vi.fn(),
  snapshotPathInfo: vi.fn(),
  convertToSubvolume: vi.fn(),
  leftovers: vi.fn(),
}))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { PoolSubvolumes } from "./pool-subvolumes"

const sv = (id: number, rel: string, over: Partial<Subvolume> = {}): Subvolume => ({
  id, rel, path: `/mnt/tank/${rel}`, parent: 5, gen: 1, uuid: `u${id}`, parentUuid: "", snapshot: false, readOnly: false, default: false, ...over,
})
const list = [sv(256, "media"), sv(257, "docs", { readOnly: true }), sv(258, ".snapshots/p1/2026-12-09_03-00-00", { snapshot: true, readOnly: true, parentUuid: "u256" })]
const ok = { dryRun: false, confirm: "", steps: [], warnings: [], error: "" }

beforeEach(() => {
  vi.clearAllMocks()
  api.poolSubvolumes.mockResolvedValue({ mount: "/mnt/tank", subvolumes: list })
  api.leftovers.mockResolvedValue({ mount: "/mnt/tank", leftovers: [] })
  for (const f of [api.createSubvolume, api.snapshotSubvolume, api.setSubvolumeReadOnly, api.deleteSubvolume, api.convertToSubvolume]) f.mockResolvedValue(ok)
  api.snapshotPathInfo.mockImplementation((path: string) => Promise.resolve(
    path === "/mnt/tank/Documents" ? { path, mount: "/mnt/tank", subvolume: false, reason: "Documents is a plain folder." }
      : path === "/mnt/tank/media" ? { path, mount: "/mnt/tank", subvolume: true, reason: "" }
        : { path, mount: "/mnt/tank", subvolume: false, reason: `${path} does not exist` }))
})

async function open() {
  render(<PoolSubvolumes uuid="tank-uuid" name="tank" />)
  return screen.findByTestId("pool-subvolumes")
}

describe("PoolSubvolumes list", () => {
  const testCases = [
    { given: "two subvolumes and a snapshot", when: "the section loads", then: "snapshots stay hidden", showSnaps: false, rows: 2 },
    { given: "two subvolumes and a snapshot", when: "snapshots are shown", then: "all three are listed", showSnaps: true, rows: 3 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ showSnaps, rows }) => {
    const box = await open()
    await within(box).findByText("media")
    if (showSnaps) fireEvent.click(within(box).getByRole("checkbox", { name: /Show snapshots \(1\)/ }))
    expect(within(box).getAllByTestId("subvolume-row")).toHaveLength(rows)
  })

  it("GIVEN an unmounted pool error: WHEN the section loads -> THEN the error shows", async () => {
    api.poolSubvolumes.mockRejectedValue(new Error("pool tank is not mounted; mount it first"))
    const box = await open()
    expect((await within(box).findByTestId("pool-subvolumes-error")).textContent).toContain("not mounted")
  })
})

describe("PoolSubvolumes actions", () => {
  const testCases = [
    {
      given: "a free name",
      when: "a subvolume is created",
      then: "the API creates it",
      act: async (box: HTMLElement) => {
        fireEvent.click(within(box).getByRole("button", { name: /New subvolume/ }))
        fireEvent.change(within(box).getByLabelText("Subvolume path"), { target: { value: "Photos" } })
        fireEvent.click(within(box).getByRole("button", { name: "Create" }))
      },
      check: () => expect(api.createSubvolume).toHaveBeenCalledWith("tank-uuid", "Photos"),
    },
    {
      given: "a subvolume",
      when: "a writable snapshot is taken",
      then: "the API snapshots it without read-only",
      act: async (box: HTMLElement) => {
        fireEvent.click(within(box).getByRole("button", { name: "Actions of media" }))
        fireEvent.click(await screen.findByRole("button", { name: "Snapshot media" }))
        fireEvent.change(within(box).getByLabelText("Snapshot path"), { target: { value: "media-clone" } })
        fireEvent.click(within(box).getByRole("checkbox", { name: /Read-only/ }))
        fireEvent.click(within(box).getByRole("button", { name: "Take snapshot" }))
      },
      check: () => expect(api.snapshotSubvolume).toHaveBeenCalledWith("tank-uuid", "media", "media-clone", false),
    },
    {
      given: "a read-only subvolume",
      when: "it is made writable",
      then: "the API clears the flag",
      act: async (box: HTMLElement) => {
        fireEvent.click(within(box).getByRole("button", { name: "Actions of docs" }))
        fireEvent.click(await screen.findByRole("button", { name: "Make writable docs" }))
      },
      check: () => expect(api.setSubvolumeReadOnly).toHaveBeenCalledWith("tank-uuid", "docs", false),
    },
    {
      given: "a subvolume",
      when: "it is deleted with its name typed",
      then: "the API deletes it with the confirmation",
      act: async (box: HTMLElement) => {
        fireEvent.click(within(box).getByRole("button", { name: "Actions of media" }))
        fireEvent.click(await screen.findByRole("button", { name: "Delete subvolume media" }))
        const dialog = await screen.findByRole("dialog")
        const del = within(dialog).getByRole("button", { name: "Delete" }) as HTMLButtonElement
        expect(del.disabled).toBe(true)
        fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "media" } })
        fireEvent.click(del)
      },
      check: () => expect(api.deleteSubvolume).toHaveBeenCalledWith("tank-uuid", "media", "media"),
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ act, check }) => {
    const box = await open()
    await within(box).findByText("media")
    await act(box)
    await waitFor(check)
  })
})

describe("PoolSubvolumes new subvolume on a taken path", () => {
  const testCases = [
    { given: "Documents is a plain folder", when: "it is typed as a new subvolume", then: "the form converts it instead", rel: "Documents", note: "subvolume-plain", button: "Convert to subvolume", converts: true },
    { given: "media is already a subvolume", when: "it is typed as a new subvolume", then: "the form says so and cannot submit", rel: "media", note: "subvolume-exists", button: "Create", converts: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ rel, note, button, converts }) => {
    const box = await open()
    fireEvent.click(within(box).getByRole("button", { name: /New subvolume/ }))
    fireEvent.change(within(box).getByLabelText("Subvolume path"), { target: { value: rel } })
    await within(box).findByTestId(note)
    const btn = within(box).getByRole("button", { name: button }) as HTMLButtonElement
    expect(btn.disabled).toBe(!converts)
    if (converts) {
      fireEvent.click(btn)
      await waitFor(() => expect(api.convertToSubvolume).toHaveBeenCalledWith("/mnt/tank/Documents"))
    }
    expect(api.createSubvolume).not.toHaveBeenCalled()
  })
})
