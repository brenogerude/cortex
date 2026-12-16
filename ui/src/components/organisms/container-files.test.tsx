import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { outcomeText, problemIn } from "@/lib/container-files"
import type { Container, ContainerFileOutcome } from "@/lib/types"

const api = vi.hoisted(() => {
  class FileChangedError extends Error {}
  return {
    FileChangedError, getContainerPlaces: vi.fn(), getContainerFolder: vi.fn(), getContainerFile: vi.fn(), getContainerFileVersions: vi.fn(), getContainerFileVersion: vi.fn(),
    writeContainerFile: vi.fn(), changeContainerFile: vi.fn(),
  }
})
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock("@/lib/api", () => api)
vi.mock("@/lib/toast", () => ({ toast }))
vi.mock("@/components/molecules/code-editor", () => ({
  default: ({ value, onChange, label, problem }: { value: string; onChange: (v: string) => void; label: string; problem?: { line: number } }) => (
    <textarea aria-label={label} value={value} data-line={problem?.line} onChange={(e) => onChange(e.target.value)} />
  ),
}))

import { ContainerFiles } from "./container-files"

const nginx: Container = {
  id: "n1", name: "nginx", image: "nginx:1", state: "running", status: "Up", exitCode: 0, ports: [], networks: [], hostNetwork: false, protected: false,
  mounts: [{ kind: "bind", source: "/srv/nginx", target: "/etc/nginx", readOnly: false }],
}
const PATH = "/etc/nginx/nginx.conf"
const onDirty = vi.fn()
const leave = vi.fn((f: () => void) => f())

async function openFile(over: Partial<Container> = {}, sharing: string[] = []) {
  render(<ContainerFiles c={{ ...nginx, ...over }} sharing={sharing} onDirty={onDirty} leave={leave} />)
  fireEvent.click(await screen.findByTitle("nginx.conf"))
  return (await screen.findByLabelText("nginx.conf", { selector: "textarea" })) as HTMLTextAreaElement
}
const type = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } })
const press = (name: string | RegExp) => act(async () => void fireEvent.click(screen.getByRole("button", { name })))

describe("ContainerFiles", () => {
  beforeEach(() => {
    vi.clearAllMocks()
    leave.mockImplementation((f) => f())
    api.getContainerPlaces.mockResolvedValue({ places: [{ path: "/etc/localtime", host: "/etc/localtime", kind: "", readOnly: true, why: "it is part of the system" }, { path: "/etc/nginx", host: "/srv/nginx", kind: "dir", readOnly: false }] })
    api.getContainerFolder.mockImplementation((_id: string, path: string) => Promise.resolve({
      path, host: path.replace("/etc/nginx", "/srv/nginx"),
      entries: path === "/etc/nginx" ? [
        { name: "conf.d", kind: "dir", size: 0, modified: "" }, { name: "nginx.conf", kind: "file", size: 10, modified: "" }, { name: "away", kind: "other", link: true, size: 0, modified: "" },
      ] : [],
    }))
    api.getContainerFile.mockResolvedValue({ path: PATH, host: "/srv/nginx/nginx.conf", text: "old", hash: "h1", modified: new Date().toISOString() })
    api.getContainerFileVersions.mockResolvedValue({ versions: [] })
  })

  it("GIVEN one folder it was given: WHEN opened -> THEN it starts there, with a link out not to be opened", async () => {
    await openFile()
    expect(screen.getByTestId("files-path").textContent).toBe("/etc/nginx")
    expect(screen.getByText("On the server: /srv/nginx")).toBeTruthy()
    expect((screen.getByText("away").closest("button") as HTMLButtonElement).disabled).toBe(true)
    fireEvent.click(screen.getByTitle("conf.d"))
    expect(await screen.findByText("This folder is empty.")).toBeTruthy()
    await press("Up")
    await press("Up")
    expect(screen.getByText("Not edited here: it is part of the system")).toBeTruthy()
  })

  const outcomes: { given: string; outcome: ContainerFileOutcome; title: string; ok?: boolean; line?: string; dirty: boolean }[] = [
    { given: "the container runs with it", outcome: { state: "applied", hash: "h2" }, title: "Applied nginx.conf", ok: true, dirty: false },
    { given: "its own test refuses it", outcome: { state: "refused", back: true, hash: "h1", said: `nginx: [emerg] unknown directive "x" in ${PATH}:7` }, title: "nginx does not accept this file", line: "7", dirty: true },
    { given: "it does not stay up with it", outcome: { state: "undone", back: true, hash: "h1", said: "bad" }, title: "nginx did not stay up with this file", dirty: true },
    { given: "it never ran", outcome: { state: "down", hash: "h2", said: "bad" }, title: "nginx does not stay up", dirty: false },
  ]
  it.each(outcomes)("GIVEN $given: WHEN applied -> THEN it says so", async ({ outcome, title, ok, line, dirty }) => {
    api.writeContainerFile.mockResolvedValue(outcome)
    const box = await openFile()
    type(box, "new")
    await press("Apply and restart")
    expect(api.writeContainerFile).toHaveBeenCalledWith("n1", { path: PATH, text: "new", base: "h1", confirm: undefined }, true)
    expect((ok ? toast.success : toast.error).mock.calls[0][0]).toBe(title)
    expect(Boolean(screen.queryByTestId("file-outcome"))).toBe(!ok)
    expect(box.value).toBe("new")
    expect(box.dataset.line).toBe(line)
    expect(Boolean(screen.queryByText("Not saved"))).toBe(dirty)
    expect(onDirty).toHaveBeenLastCalledWith(dirty)
  })

  it("GIVEN an edit: WHEN saved only -> THEN nothing restarts and the next edit starts from it", async () => {
    api.writeContainerFile.mockResolvedValue({ state: "saved", hash: "h2" })
    const box = await openFile()
    expect((screen.getByRole("button", { name: "Save only" }) as HTMLButtonElement).disabled).toBe(true)
    type(box, "new")
    await press("Save only")
    expect(api.writeContainerFile.mock.calls[0][2]).toBe(false)
    type(box, "newer")
    await press("Save only")
    expect(api.writeContainerFile.mock.calls[1][1].base).toBe("h2")
  })

  it("GIVEN a file changed on the server meanwhile: WHEN written -> THEN it asks, and only then writes over it", async () => {
    api.writeContainerFile.mockRejectedValueOnce(new api.FileChangedError()).mockResolvedValue({ state: "applied", hash: "h3" })
    type(await openFile(), "mine")
    await press("Apply and restart")
    expect(screen.getByTestId("file-changed")).toBeTruthy()
    await press("Write mine over it")
    expect(api.writeContainerFile.mock.calls[1]).toEqual(["n1", { path: PATH, text: "mine", base: undefined, confirm: undefined }, true])
  })

  it("GIVEN a protected container others use: WHEN applied -> THEN its name is typed first", async () => {
    api.writeContainerFile.mockResolvedValue({ state: "applied", hash: "h2" })
    type(await openFile({ protected: true }, ["qbittorrent"]), "new")
    await press("Apply and restart")
    expect(api.writeContainerFile).not.toHaveBeenCalled()
    const ask = screen.getByTestId("apply-confirm")
    expect(ask.textContent).toContain("qbittorrent uses its network")
    type(within(ask).getByRole("textbox"), "nginx")
    await press("Apply")
    expect(api.writeContainerFile.mock.calls[0][1].confirm).toBe("nginx")
  })

  it("GIVEN a file that is not text: WHEN opened -> THEN it says why", async () => {
    api.getContainerFile.mockRejectedValue(new Error("it holds a private key"))
    render(<ContainerFiles c={nginx} sharing={[]} onDirty={onDirty} leave={leave} />)
    fireEvent.click(await screen.findByTitle("nginx.conf"))
    expect(await screen.findByText("It is not opened here: it holds a private key.")).toBeTruthy()
  })

  it("GIVEN an earlier version: WHEN used -> THEN it is in the editor, not on the server", async () => {
    api.getContainerFileVersions.mockResolvedValue({ versions: [{ id: "v1", at: new Date().toISOString(), size: 5 }] })
    api.getContainerFileVersion.mockResolvedValue({ text: "before" })
    const box = await openFile()
    fireEvent.click(await screen.findByText("Put in the editor"))
    await waitFor(() => expect(box.value).toBe("before"))
    expect(api.writeContainerFile).not.toHaveBeenCalled()
  })

  it("GIVEN a folder: WHEN a file is made in it -> THEN it opens; a name with a slash is not taken", async () => {
    api.changeContainerFile.mockResolvedValue(undefined)
    render(<ContainerFiles c={nginx} sharing={[]} onDirty={onDirty} leave={leave} />)
    await screen.findByTitle("nginx.conf")
    await press("File")
    const name = within(screen.getByTestId("file-dialog")).getByLabelText("Name")
    type(name, "a/b")
    expect((screen.getByRole("button", { name: "Make it" }) as HTMLButtonElement).disabled).toBe(true)
    type(name, "site.conf")
    await press("Make it")
    expect(api.changeContainerFile).toHaveBeenCalledWith("n1", "make", { path: "/etc/nginx/site.conf", folder: false })
    expect(api.getContainerFile).toHaveBeenCalledWith("n1", "/etc/nginx/site.conf")
  })
})

describe("container-files", () => {
  it.each([
    { given: "nginx's words", said: `nginx: [emerg] unexpected "}" in ${PATH}:12\nnginx: configuration file ${PATH} test failed`, want: { line: 12, text: 'unexpected "}"' } },
    { given: "another file's line", said: "nginx: [emerg] bad in /etc/nginx/other.conf:3", want: undefined },
    { given: "nothing", said: undefined, want: undefined },
  ])("GIVEN $given: WHEN read -> THEN only a line of this file is marked", ({ said, want }) => {
    expect(problemIn(said, PATH)).toEqual(want)
  })

  it("GIVEN neither text runs: WHEN worded -> THEN it says the old one is back", () => {
    expect(outcomeText({ state: "down", back: true, hash: "" }, "app").body).toContain("The old file is back")
  })
})
