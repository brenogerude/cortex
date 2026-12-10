import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Share, SharesData } from "@/lib/types"

const getShares = vi.fn()
const saveShare = vi.fn()
const deleteShare = vi.fn()
const snapshotPathInfo = vi.fn()
vi.mock("@/lib/api", () => ({
  snapshotPathInfo: (p: string) => snapshotPathInfo(p),
  getShares: () => getShares(),
  saveShare: (...a: unknown[]) => saveShare(...a),
  deleteShare: (...a: unknown[]) => deleteShare(...a),
  SharesError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { SharedFolderPage } from "./shared-folder-page"

function share(over: Partial<Share> = {}): Share {
  return {
    name: "Media", path: "/mnt/PROBOX/Media", comment: "", enabled: true, readOnly: false, browseable: true, guestOk: false,
    validUsers: [], custom: [{ key: "create mask", value: "0660" }], pathOk: true, pathProblem: "", suggested: "",
    subvolume: true, snapshotPolicy: "media-daily", createSubvolume: false,
    ...over,
  }
}

const documents = share({
  name: "Documents", path: "/DATA/Documents", pathOk: false, pathProblem: "does not exist", suggested: "/mnt/PROBOX/Documents",
})

function data(shares: Share[]): SharesData {
  return { shares, roots: ["/mnt/BACKUP", "/mnt/PROBOX"], users: ["manager"], configPath: "/etc/samba/smb.conf", error: "" }
}


async function menuItem(subject: string, label: string) {
  fireEvent.click(await screen.findByLabelText(`Show details of ${subject}`))
  return screen.findByLabelText(label)
}

describe("SharedFolderPage", () => {
  beforeEach(() => {
    getShares.mockReset().mockResolvedValue(data([documents, share()]))
    saveShare.mockReset().mockResolvedValue(data([share()]))
    deleteShare.mockReset().mockResolvedValue(data([share()]))
    snapshotPathInfo.mockReset().mockImplementation((path: string) =>
      Promise.resolve({ path, mount: "/mnt/PROBOX", subvolume: path === "/mnt/PROBOX/Media", reason: path === "/mnt/PROBOX/Media" ? "" : `${path} does not exist` }))
  })

  it("GIVEN the NAS shares: WHEN loaded -> THEN real rows, and the dangling path flagged with its fix", async () => {
    render(<SharedFolderPage />)
    await waitFor(() => expect(screen.getAllByTestId("share-row")).toHaveLength(2))
    expect(screen.getByTestId("broken-banner").textContent).toContain("Documents")
    expect(screen.getByTestId("path-problem").textContent).toBe("does not exist - found at /mnt/PROBOX/Documents")
    expect(screen.getAllByTestId("share-chips").map((c) => c.textContent)).toEqual(["Read/writeAll accounts1 custom setting", "Read/writeAll accountsSnapshots: media-daily1 custom setting"])
    expect(screen.getByTestId("share-summary").textContent).toContain("1 folder missing")
    expect(screen.queryByLabelText("Actions of Media")).toBeNull()
  })

  it("GIVEN Media: WHEN its details open -> THEN Edit tops the sheet and Remove sits alone in the danger zone", async () => {
    render(<SharedFolderPage />)
    fireEvent.click(await screen.findByLabelText("Show details of Media"))
    expect(within(await screen.findByTestId("share-actions")).getByLabelText("Edit Media")).toBeDefined()
    expect(within(screen.getByTestId("share-danger")).getByLabelText("Remove Media")).toBeDefined()
    expect(screen.getByTestId("share-details").textContent).toContain("create mask")
  })

  const saveCases = [
    {
      given: "Documents on a dangling path",
      when: "the suggested folder is used and saved",
      open: "Edit Documents",
      act: () => fireEvent.click(screen.getByText("use /mnt/PROBOX/Documents")),
      button: "Save",
      old: "Documents",
      want: { name: "Documents", path: "/mnt/PROBOX/Documents", custom: [{ key: "create mask", value: "0660" }] },
    },
    {
      given: "Media",
      when: "made read-only for manager and saved",
      open: "Edit Media",
      act: () => {
        fireEvent.click(screen.getByLabelText("Read only"))
        fireEvent.click(screen.getByRole("button", { name: "+ manager" }))
      },
      button: "Save",
      old: "Media",
      want: { readOnly: true, validUsers: ["manager"] },
    },
    {
      given: "the NAS shares",
      when: "a new share is placed on BACKUP",
      open: "Create",
      act: () => {
        fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Backup" } })
        fireEvent.click(screen.getByRole("button", { name: "/mnt/BACKUP/Backup" }))
      },
      button: "Create",
      old: undefined,
      want: { name: "Backup", path: "/mnt/BACKUP/Backup", readOnly: false, enabled: true },
    },
  ]
  it.each(saveCases)("GIVEN $given: WHEN $when -> THEN saveShare gets the share and its old name", async ({ open, act, button, old, want }) => {
    render(<SharedFolderPage />)
    await waitFor(() => expect(screen.getAllByTestId("share-row")).toHaveLength(2))
    fireEvent.click(open.startsWith("Edit ") ? await menuItem(open.slice(5), open) : screen.getByRole("button", { name: open }))
    act()
    fireEvent.click(screen.getByRole("button", { name: button }))
    await waitFor(() => expect(saveShare).toHaveBeenCalledWith(expect.objectContaining(want), old))
  })

  const snapCases = [
    { given: "a subvolume with a policy", when: "listed", then: "its policy shows", over: {}, want: "Snapshots: media-daily" },
    { given: "a subvolume without a policy", when: "listed", then: "it says no snapshots", over: { snapshotPolicy: "" }, want: "Subvolume, no snapshots" },
    { given: "a plain folder", when: "listed", then: "it warns it cannot be snapshotted", over: { subvolume: false, snapshotPolicy: "" }, want: "Not a subvolume" },
  ]
  it.each(snapCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ over, want }) => {
    getShares.mockResolvedValue(data([share(over)]))
    render(<SharedFolderPage />)
    expect((await screen.findByTestId("share-snapshots")).textContent).toBe(want)
  })

  const createCases = [
    { given: "a folder that does not exist", when: "shared as offered", then: "it is created as a subvolume", uncheck: false, want: true },
    { given: "a folder that does not exist", when: "shared with the subvolume box cleared", then: "nothing is created", uncheck: true, want: false },
  ]
  it.each(createCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ uncheck, want }) => {
    render(<SharedFolderPage />)
    await waitFor(() => expect(screen.getAllByTestId("share-row")).toHaveLength(2))
    fireEvent.click(screen.getByRole("button", { name: "Create" }))
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Films" } })
    fireEvent.click(screen.getByRole("button", { name: "/mnt/PROBOX/Films" }))
    const box = within(await screen.findByTestId("path-create")).getByRole("checkbox")
    if (uncheck) fireEvent.click(box)
    fireEvent.click(screen.getByRole("button", { name: "Create" }))
    await waitFor(() => expect(saveShare).toHaveBeenCalledWith(expect.objectContaining({ path: "/mnt/PROBOX/Films", createSubvolume: want }), undefined))
  })

  it("GIVEN Media is a subvolume: WHEN edited -> THEN the dialog says it can be snapshotted", async () => {
    render(<SharedFolderPage />)
    fireEvent.click(await menuItem("Media", "Edit Media"))
    expect((await screen.findByTestId("path-subvolume")).textContent).toContain("can be snapshotted")
    expect(screen.queryByTestId("path-create")).toBeNull()
  })

  it("GIVEN a save the server refuses: WHEN saved -> THEN its message stays in the dialog", async () => {
    saveShare.mockRejectedValue(new Error("path /mnt/PROBOX/Nope does not exist"))
    render(<SharedFolderPage />)
    await waitFor(() => expect(screen.getAllByTestId("share-row")).toHaveLength(2))
    fireEvent.click(await menuItem("Media", "Edit Media"))
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(screen.getByTestId("share-error").textContent).toContain("does not exist"))
    expect(screen.getByRole("button", { name: "Save" })).toBeDefined()
  })

  const removeCases = [
    { given: "Media", when: "removal is confirmed", confirm: "Remove share", calls: 1 },
    { given: "Media", when: "removal is cancelled", confirm: "Cancel", calls: 0 },
  ]
  it.each(removeCases)("GIVEN $given: WHEN $when -> THEN deleteShare calls = $calls", async ({ confirm, calls }) => {
    render(<SharedFolderPage />)
    await waitFor(() => expect(screen.getAllByTestId("share-row")).toHaveLength(2))
    fireEvent.click(await menuItem("Media", "Remove Media"))
    fireEvent.click(screen.getByRole("button", { name: confirm }))
    await waitFor(() => expect(deleteShare).toHaveBeenCalledTimes(calls))
    if (calls) expect(deleteShare).toHaveBeenCalledWith("Media")
  })
})
