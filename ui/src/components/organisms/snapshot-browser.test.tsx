import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { SnapshotBrowse } from "@/lib/types"

const api = vi.hoisted(() => ({ browseSnapshot: vi.fn(), restoreSnapshot: vi.fn(), snapshotDownloadUrl: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { SnapshotBrowser, snapshotTime } from "./snapshot-browser"

const SNAP = "/mnt/tank/.snapshots/p1/2026-12-01_03-00-00"
const ok = { dryRun: false, confirm: "", steps: [], warnings: [], error: "" }
const tree: Record<string, SnapshotBrowse["entries"]> = {
  "": [
    { name: "docs", kind: "dir", size: 0, modified: "2026-12-01T02:00:00Z" },
    { name: "report.pdf", kind: "file", size: 2048, modified: "2026-11-30T10:00:00Z" },
  ],
  docs: [{ name: "a.txt", kind: "file", size: 5, modified: "2026-11-29T10:00:00Z" }],
}

function serve(origin: string) {
  api.browseSnapshot.mockImplementation((snapshot: string, path: string) =>
    Promise.resolve({ snapshot, origin, path, entries: tree[path] ?? [], truncated: false }))
}

beforeEach(() => {
  vi.clearAllMocks()
  serve("/mnt/tank/Documents")
  api.restoreSnapshot.mockResolvedValue(ok)
  api.snapshotDownloadUrl.mockReturnValue("/dl")
})

async function open() {
  render(<SnapshotBrowser snapshot={SNAP} onClose={() => {}} />)
  return screen.findByTestId("snapshot-browser")
}

async function menu(box: HTMLElement, name: string, item: string) {
  fireEvent.click(within(box).getByRole("button", { name: `Actions of ${name}` }))
  fireEvent.click(await screen.findByRole("button", { name: item }))
}

describe("SnapshotBrowser", () => {
  it("GIVEN a snapshot: WHEN a folder is opened and the crumb clicked -> THEN it walks in and back out", async () => {
    const box = await open()
    expect(await within(box).findAllByTestId("snapshot-entry")).toHaveLength(2)
    fireEvent.click(within(box).getByRole("button", { name: "Open docs" }))
    await waitFor(() => expect(api.browseSnapshot).toHaveBeenLastCalledWith(SNAP, "docs"))
    expect(await within(box).findByText("a.txt")).toBeTruthy()
    fireEvent.click(within(within(box).getByTestId("snapshot-crumbs")).getByRole("button", { name: "2026-12-01_03-00-00" }))
    await waitFor(() => expect(api.browseSnapshot).toHaveBeenLastCalledWith(SNAP, ""))
  })

  const testCases = [
    { given: "a file in a snapshot", when: "a copy is restored", then: "the API restores it beside the current one", folder: "", name: "report.pdf", item: "Restore a copy of report.pdf", confirm: false, want: ["report.pdf", "copy"] },
    { given: "a file in a sub folder", when: "it replaces the current one, confirmed", then: "the API restores it in place", folder: "docs", name: "a.txt", item: "Replace current a.txt", confirm: true, want: ["docs/a.txt", "replace"] },
    { given: "an opened folder", when: "the whole folder is restored as a copy", then: "the API gets the folder's path", folder: "docs", name: "docs", item: "Restore a copy of docs", confirm: false, want: ["docs", "copy"] },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ folder, name, item, confirm, want }) => {
    const box = await open()
    if (folder) {
      fireEvent.click(await within(box).findByRole("button", { name: `Open ${folder}` }))
      await within(box).findByText("a.txt")
    } else {
      await within(box).findByText(name)
    }
    await menu(box, name, item)
    if (confirm) fireEvent.click(await screen.findByRole("button", { name: "Replace current" }))
    await waitFor(() => expect(api.restoreSnapshot).toHaveBeenCalledWith(SNAP, want[0], want[1]))
  })

  it("GIVEN a file: WHEN downloaded -> THEN a link to its stream is followed", async () => {
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {})
    const box = await open()
    await within(box).findByText("report.pdf")
    await menu(box, "report.pdf", "Download report.pdf")
    expect(api.snapshotDownloadUrl).toHaveBeenCalledWith(SNAP, "report.pdf")
    expect(click).toHaveBeenCalled()
    click.mockRestore()
  })

  it("GIVEN a snapshot whose subvolume is gone: WHEN a file's actions open -> THEN restore is disabled", async () => {
    serve("")
    const box = await open()
    await within(box).findByText("report.pdf")
    expect(within(box).getByTestId("snapshot-origin").textContent).toContain("is gone")
    fireEvent.click(within(box).getByRole("button", { name: "Actions of report.pdf" }))
    expect((await screen.findByRole("button", { name: "Restore a copy of report.pdf" })).hasAttribute("disabled")).toBe(true)
  })

  it.each([
    { given: "a policy snapshot name", when: "read as a time", then: "it is a date", path: SNAP, empty: false },
    { given: "a hand-named snapshot", when: "read as a time", then: "it is empty", path: "/mnt/tank/my snap", empty: true },
  ])("GIVEN $given: WHEN $when -> THEN $then", ({ path, empty }) => {
    expect(snapshotTime(path) === "").toBe(empty)
  })
})
