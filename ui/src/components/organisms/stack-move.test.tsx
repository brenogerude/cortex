import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { pickOption } from "@/lib/pick-option"
import type { Container, ContainersData, Move, MoveCheck, MovePlan, MovePort, Moves, MoveSource } from "@/lib/types"

const api = vi.hoisted(() => ({
  getContainers: vi.fn(), getContainer: vi.fn(), getContainerSize: vi.fn(), getContainerActivity: vi.fn(), openContainersStream: vi.fn(() => () => {}),
  getMoves: vi.fn(), lookMove: vi.fn(), sizeMove: vi.fn(), checkMove: vi.fn(), findPointers: vi.fn(), startMove: vi.fn(), actMove: vi.fn(), forgetMove: vi.fn(),
  getFoldersOf: vi.fn(), getTargetNode: vi.fn(() => "old"),
}))
vi.mock("@/lib/api", () => new Proxy(api, { get: (t, k) => (k in t ? t[k as keyof typeof t] : k === "then" ? undefined : vi.fn()), has: () => true }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { ContainersPage } from "./containers-page"

const c = (name: string, over: Partial<Container> = {}): Container => ({
  id: name, name, image: `${name}:1`, state: "running", status: "Up 1 hour", exitCode: 0,
  ports: [], mounts: [], networks: [], hostNetwork: false, protected: false, ...over,
})
const data: ContainersData = {
  engine: { state: "running", version: "29" }, stacks: [{ name: "tv", portainer: false, managed: true }],
  containers: [c("cloudflared"), c("jelly", { stack: "tv", service: "jelly" })],
}
const port = (over: Partial<MovePort> = {}): MovePort => ({ service: "jelly", published: "8096", target: 8096, proto: "tcp", to: "8096", ...over })
const machines = [{ name: "old", host: "thinkcentre", online: true }, { name: "new", host: "opi5", online: true }]
const none: Moves = { moves: [], machines }
const source: MoveSource = {
  name: "tv", compose: "services: {}\n", env: "URL=http://10.0.0.1:8096\n", from: "file", containers: ["jelly"], services: [{ name: "jelly", containers: ["jelly"], moves: true }], names: ["jelly"],
  mounts: [
    { source: "/mnt/a/media", services: ["jelly"], targets: ["/media"] },
    { source: "tv_db", volume: "tv_db", services: ["jelly"], targets: ["/db"] },
    { source: "/etc/localtime", services: ["jelly"], targets: ["/etc/localtime"], system: true },
  ],
  ports: [port()], hostNetwork: false, addresses: [{ address: "10.0.0.1", interface: "eth0", vpn: false }], hostname: "thinkcentre",
  images: [], canCopy: true, notes: [],
}
const fine: MoveCheck = { notes: [], services: [], compose: "", addresses: [{ address: "10.0.0.2", interface: "eth0", vpn: false }], folders: [], ports: [port()] }
const move = (over: Partial<Move> = {}): Move => ({
  id: "m1", from: "old", to: "new", fromHost: "thinkcentre", toHost: "opi5", what: { stack: "tv" }, source: "tv", name: "tv",
  state: "copying", step: "pull", copies: [], auto: false, wait: 180, at: new Date().toISOString(), pass: 0, lines: ["2026-12-15T10:00:00Z Downloading"], ...over,
})

const page = () => render(<MemoryRouter initialEntries={["/control-panel/containers"]}><ContainersPage /></MemoryRouter>)
async function form() {
  page()
  fireEvent.click(await screen.findByLabelText("Show details of stack tv"))
  fireEvent.click(await screen.findByLabelText("Move tv to another machine"))
  return within(await screen.findByTestId("stack-move"))
}
// settled waits for the check of what was last typed or picked.
const settled = async () => {
  await act(() => vi.advanceTimersByTimeAsync(700))
}
const lastCheck = () => api.checkMove.mock.calls.at(-1)![0] as MovePlan

describe("moving a stack", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    for (const f of Object.values(api)) f.mockClear()
    api.getContainers.mockResolvedValue(data)
    api.getContainer.mockResolvedValue({ id: "x", command: "", restart: "", privileged: false, inspect: "{}", env: [] })
    api.getContainerSize.mockResolvedValue({ written: 1, total: 1 })
    api.getContainerActivity.mockResolvedValue({ events: [] })
    api.getMoves.mockResolvedValue(none)
    api.lookMove.mockResolvedValue(source)
    api.sizeMove.mockResolvedValue({ sizes: { "/mnt/a/media": 2048, tv_db: 1024 } })
    api.checkMove.mockResolvedValue(fine)
    api.findPointers.mockResolvedValue({ pointers: [{ node: "old", container: "homepage", where: "HREF" }, { node: "old", container: "jelly", where: "URL" }] })
    api.startMove.mockResolvedValue(move())
    api.getFoldersOf.mockResolvedValue({ path: "/mnt/b", parent: "/mnt", folders: ["apps"], starts: ["/mnt/b"] })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it.each([
    { given: "one machine", moves: { moves: [], machines: machines.slice(0, 1) } },
    { given: "a node's own page", moves: null },
  ])("GIVEN $given: WHEN a stack is opened -> THEN it cannot be moved", async ({ moves }) => {
    api.getMoves.mockResolvedValue(moves)
    page()
    fireEvent.click(await screen.findByLabelText("Show details of stack tv"))
    await settled()
    expect(screen.queryByLabelText("Move tv to another machine")).toBeNull()
  })

  it("GIVEN a folder and a volume: WHEN the form opens -> THEN nothing is chosen and it cannot start", async () => {
    const f = await form()
    await f.findByText("2 of 2 still need an answer.")
    await settled()
    expect(f.getAllByTestId("move-mount")).toHaveLength(2)
    expect(document.querySelectorAll('[data-testid="move-mount"] [aria-checked="true"]')).toHaveLength(0)
    expect((f.getByText("Start the move").closest("button") as HTMLButtonElement).disabled).toBe(true)
  })

  it("GIVEN an answer for each: WHEN started -> THEN the plan says exactly that, and its progress opens", async () => {
    const f = await form()
    fireEvent.click(within(await f.findByLabelText("What happens to /mnt/a/media")).getByText("Only change the path"))
    fireEvent.change(f.getByLabelText("New path of /mnt/a/media"), { target: { value: "/mnt/b/media" } })
    fireEvent.click(within(f.getByLabelText("What happens to tv_db")).getByText("Copy the files"))
    fireEvent.change(f.getByLabelText("Port for 8096"), { target: { value: "8097" } })
    await settled()
    expect(f.getByTestId("move-summary").textContent).toContain("1.0 KiB in 1 place go to opi5")
    api.getMoves.mockResolvedValue({ ...none, moves: [move()] })
    fireEvent.click(f.getByText("Start the move"))
    const sheet = await screen.findByTestId("move-sheet")
    const p = api.startMove.mock.calls[0][0] as MovePlan
    expect(p.choices).toEqual([
      { source: "/mnt/a/media", volume: undefined, file: undefined, how: "path", path: "/mnt/b/media", replace: undefined, bytes: 2048 },
      { source: "tv_db", volume: "tv_db", file: undefined, how: "copy", path: undefined, replace: undefined, bytes: 1024 },
    ])
    expect([p.from, p.to, p.what, p.auto, p.clean]).toEqual(["old", "new", { stack: "tv" }, false, false])
    expect(p.ports).toEqual([port({ to: "8097" })])
    expect(within(sheet).getByText("Download the images on opi5")).toBeTruthy()
  })

  it("GIVEN a folder with files there: WHEN copied onto -> THEN it asks before it replaces them", async () => {
    api.checkMove.mockResolvedValue({ ...fine, folders: [{ source: "/mnt/a/media", path: "/mnt/b/media", exists: true, entries: 3 }], notes: [{ text: "It has files", stop: true }] })
    const f = await form()
    fireEvent.click(await f.findByText("Copy all the files"))
    await settled()
    expect((f.getByText("Start the move").closest("button") as HTMLButtonElement).disabled).toBe(true)
    fireEvent.click(f.getByRole("checkbox", { name: /Replace what is there/ }))
    await settled()
    expect(lastCheck().choices[0].replace).toBe(true)
    // Another folder is another question.
    fireEvent.change(f.getByLabelText("New path of /mnt/a/media"), { target: { value: "/mnt/b/other" } })
    await settled()
    expect(lastCheck().choices[0].replace).toBeUndefined()
  })

  it.each([
    { given: "a new folder", how: "Copy the files", exists: false, says: "Not on opi5 yet: the move makes this folder." },
    { given: "a new folder", how: "Only change the path", exists: false, says: "Not on opi5 yet: the move makes this folder, and it starts empty." },
    { given: "a folder that is there", how: "Copy the files", exists: true, says: "" },
  ])("GIVEN $given: WHEN $how is picked -> THEN it says whether the folder is made", async ({ how, exists, says }) => {
    api.checkMove.mockResolvedValue({ ...fine, folders: [{ source: "/mnt/a/media", path: "/mnt/a/media", exists, entries: 0, free: 1 }] })
    const f = await form()
    fireEvent.click(within(await f.findByLabelText("What happens to /mnt/a/media")).getByText(how))
    await settled()
    if (says) expect(f.getByText(says)).toBeTruthy()
    else expect(f.queryByText(/the move makes this folder/)).toBeNull()
  })

  it("GIVEN a folder picker: WHEN a folder is used -> THEN its path is written", async () => {
    const f = await form()
    fireEvent.click(within(await f.findByLabelText("What happens to /mnt/a/media")).getByText("Copy the files"))
    fireEvent.click(f.getByLabelText("Browse folders for /mnt/a/media"))
    fireEvent.click(await f.findByText("Use this folder"))
    expect((f.getByLabelText("New path of /mnt/a/media") as HTMLInputElement).value).toBe("/mnt/b")
    expect(api.getFoldersOf.mock.calls.every(([node]) => node === "new")).toBe(true)
  })

  it("GIVEN settings that name the old machine: WHEN loaded -> THEN they are named, and one click changes them", async () => {
    const f = await form()
    await settled()
    expect(f.getByTestId("move-old-names").textContent).toContain("URL names thinkcentre")
    expect(f.getByTestId("move-pointers").textContent).toContain("homepage")
    expect(f.getByTestId("move-pointers").textContent).not.toContain("jelly")
    fireEvent.click(f.getByText("Use 10.0.0.2"))
    await settled()
    expect(lastCheck().env).toBe("URL=http://10.0.0.2:8096\n")
    expect(f.queryByTestId("move-old-names")).toBeNull()
  })

  it("GIVEN a machine without rsync: WHEN the form opens -> THEN nothing can be copied, and it says what to install", async () => {
    api.lookMove.mockResolvedValue({ ...source, canCopy: false })
    const f = await form()
    expect((await f.findByText("Install it in Dependencies")).getAttribute("href")).toBe("/control-panel/dependencies")
    fireEvent.click(f.getByText("Copy all the files"))
    expect(f.getByText("2 of 2 still need an answer.")).toBeTruthy()
  })

  it("GIVEN a protected container: WHEN its name is not typed -> THEN it cannot start", async () => {
    api.lookMove.mockResolvedValue({ ...source, mounts: [], confirm: true })
    const f = await form()
    await settled()
    const go = f.getByText("Start the move").closest("button") as HTMLButtonElement
    expect(go.disabled).toBe(true)
    fireEvent.change(f.getByLabelText(/It holds a protected container/), { target: { value: "tv" } })
    expect(go.disabled).toBe(false)
  })

  it("GIVEN one service: WHEN moved from its own sheet -> THEN only it is asked for", async () => {
    page()
    fireEvent.click(await screen.findByLabelText("Show details of stack tv"))
    fireEvent.click(within(screen.getByTestId("stack-sheet")).getByLabelText("Show details of jelly"))
    fireEvent.click(await screen.findByLabelText("Move jelly to another machine"))
    await waitFor(() => expect(api.lookMove.mock.calls[0][0].what).toEqual({ stack: "tv", service: ["jelly"] }))
  })

  it("GIVEN an answer: WHEN clicked again -> THEN it is taken back, and not copying is an answer too", async () => {
    const f = await form()
    const row = within(await f.findByLabelText("What happens to /mnt/a/media"))
    fireEvent.click(row.getByText("Copy the files"))
    expect(f.getByText("1 of 2 still needs an answer.")).toBeTruthy()
    fireEvent.click(row.getByText("Copy the files"))
    expect(f.getByText("2 of 2 still need an answer.")).toBeTruthy()
    expect(row.queryByRole("radio", { checked: true })).toBeNull()
    fireEvent.click(row.getByText("Do not copy"))
    expect(f.queryByLabelText("New path of /mnt/a/media")).toBeNull()
    await settled()
    expect(lastCheck().choices[0]).toMatchObject({ how: "path", path: "/mnt/a/media" })
  })

  it("GIVEN a stack of two: WHEN one is left out -> THEN only the other's files are asked about, and answers are kept", async () => {
    const two = (moves: boolean) => [{ name: "jelly", containers: ["jelly"], moves: true }, { name: "vpn", containers: ["gluetun"], moves }]
    const own = { source: "/mnt/a/vpn", services: ["vpn"], targets: ["/vpn"] }
    api.lookMove.mockImplementation((p: MovePlan) => Promise.resolve(p.what.service ? { ...source, compose: "some", services: two(false) } : { ...source, services: two(true), mounts: [...source.mounts, own] }))
    const f = await form()
    expect(await f.findAllByTestId("move-mount")).toHaveLength(3)
    fireEvent.click(within(f.getByLabelText("What happens to tv_db")).getByText("Start empty"))
    fireEvent.click(f.getByRole("checkbox", { name: "Move vpn" }))
    await waitFor(() => expect(f.getAllByTestId("move-mount")).toHaveLength(2))
    expect(f.getByText("1 of 2 still needs an answer.")).toBeTruthy()
    expect(f.getByText("Stays on thinkcentre")).toBeTruthy()
    expect((f.getByRole("checkbox", { name: "Move jelly" }) as HTMLInputElement).disabled).toBe(true)
    await settled()
    expect(lastCheck()).toMatchObject({ what: { stack: "tv", service: ["jelly"] }, compose: "some" })
    fireEvent.click(f.getByRole("checkbox", { name: "Move vpn" }))
    await waitFor(() => expect(f.getAllByTestId("move-mount")).toHaveLength(3))
    await settled()
    expect(lastCheck().what.service).toBeUndefined()
  })

  it("GIVEN a service that cannot go alone: WHEN it says so -> THEN the form stays, and only the start waits", async () => {
    api.lookMove.mockResolvedValue({ ...source, services: [{ name: "dl", containers: ["dl"], moves: true }, { name: "vpn", containers: ["vpn"], moves: false }], notes: [{ service: "dl", text: "uses the network of vpn", stop: true }] })
    const f = await form()
    expect(await f.findByRole("checkbox", { name: "Move vpn" })).toBeTruthy()
    expect(f.getAllByTestId("move-mount")).toHaveLength(2)
    expect(f.getByText("Edit compose.yaml")).toBeTruthy()
    fireEvent.click(f.getByText("Copy nothing"))
    await settled()
    expect(f.getByTestId("move-summary").textContent).toBe("Solve what is in red first.")
    expect((f.getByText("Start the move").closest("button") as HTMLButtonElement).disabled).toBe(true)
  })

  it.each([
    { given: "it is ready", state: "ready", step: "ready", click: "Switch now", confirm: undefined, verb: "switch" },
    { given: "it still copies", state: "copying", step: "pull", click: "Cancel the move", confirm: "Cancel the move", verb: "cancel" },
    { given: "it is over", state: "finished", step: "finish", click: "Clear this record", confirm: undefined, verb: "forget" },
    { given: "the clean-up failed", state: "finishing", step: "", click: "Try again", confirm: undefined, verb: "retry", error: "It does not answer" },
  ])("GIVEN $given: WHEN $click is clicked -> THEN $verb is sent, asked for first where it matters", async ({ state, step, click, confirm, verb, error }) => {
    api.getMoves.mockResolvedValue({ ...none, moves: [move({ state, step, error })] })
    page()
    fireEvent.click(await screen.findByLabelText("Show the move of tv"))
    fireEvent.click(within(screen.getByTestId("move-sheet")).getByText(click))
    if (confirm) {
      expect(api.actMove).not.toHaveBeenCalled()
      fireEvent.click(within(screen.getByTestId("move-confirm")).getByText(confirm))
    }
    if (verb === "forget") return waitFor(() => expect(api.forgetMove).toHaveBeenCalledWith("m1"))
    await waitFor(() => expect(api.actMove).toHaveBeenCalledWith("m1", verb))
  })

  it("GIVEN a port that is taken there: WHEN it is kept, turned off or sent elsewhere -> THEN the plan says so", async () => {
    const dns = port({ service: "dns", published: "53", target: 53, proto: "udp", address: "192.168.1.100", to: "53", toAddress: "192.168.1.100" })
    api.checkMove.mockResolvedValue({ ...fine, ports: [port({ problem: "port 8096/tcp is in use on this server.", taken: true }), { ...dns, problem: "publishes on 192.168.1.100, which is not an address of this server." }] })
    const f = await form()
    await settled()
    const [web, name] = f.getAllByTestId("move-port").map((r) => within(r))
    expect(web.getByText(/in use on this server/)).toBeTruthy()
    expect(name.getByText(/not an address of this server/)).toBeTruthy()
    expect(name.queryByText("Keep it, I will free this port")).toBeNull()
    fireEvent.click(web.getByRole("checkbox", { name: /I will free this port/ }))
    await pickOption(name.getByLabelText("Address for 53/udp"), "10.0.0.2 (eth0)")
    await settled()
    expect(lastCheck().ports).toMatchObject([{ published: "8096", wait: true }, { published: "53", toAddress: "10.0.0.2", to: "53" }])
    fireEvent.click(name.getByRole("checkbox", { name: "Open 53/udp on opi5" }))
    await settled()
    expect(lastCheck().ports?.at(-1)).toMatchObject({ published: "53", off: true })
    expect(name.getByText("Not opened")).toBeTruthy()
  })

  it("GIVEN the same problem on tcp and udp: WHEN both are solved -> THEN nothing of it stays on the page", async () => {
    const note = { service: "dns", text: "publishes on 192.168.1.100, which is not an address of this server.", stop: true }
    api.checkMove.mockResolvedValue({ ...fine, notes: [note, note] })
    const f = await form()
    await settled()
    expect(f.getAllByText(/192\.168\.1\.100/)).toHaveLength(1)
    api.checkMove.mockResolvedValue({ ...fine, notes: [{ text: "Something else" }] })
    fireEvent.change(f.getByLabelText("Port for 8096"), { target: { value: "8097" } })
    await settled()
    expect(f.getByText("Something else")).toBeTruthy()
    expect(f.queryByText(/192\.168\.1\.100/)).toBeNull()
  })

  it("GIVEN files to copy: WHEN their deletion is ticked -> THEN the plan says so, and the summary too", async () => {
    const f = await form()
    expect(f.queryByRole("checkbox", { name: /Also delete the copied files/ })).toBeNull()
    fireEvent.click(await f.findByText("Copy all the files"))
    fireEvent.click(f.getByRole("checkbox", { name: /Also delete the copied files/ }))
    await settled()
    expect(f.getByTestId("move-summary").textContent).toContain("are deleted from thinkcentre")
    fireEvent.click(f.getByText("Start the move"))
    await waitFor(() => expect((api.startMove.mock.calls[0][0] as MovePlan).clean).toBe(true))
  })

  it("GIVEN a port that was not freed: WHEN the move is opened -> THEN it says why it did not switch", async () => {
    api.getMoves.mockResolvedValue({ ...none, moves: [move({ state: "ready", step: "ready", blocked: "dns: port 53/udp is in use on this server." })] })
    page()
    fireEvent.click(await screen.findByLabelText("Show the move of tv"))
    expect(within(screen.getByTestId("move-sheet")).getByText(/Not switched: dns: port 53/)).toBeTruthy()
  })

  it("GIVEN a stack stopped by its move: WHEN opened -> THEN it says where it goes, and cannot be started", async () => {
    api.getContainers.mockResolvedValue({ ...data, containers: [c("jelly", { stack: "tv", state: "exited", movedTo: "opi5" })] })
    page()
    fireEvent.click(await screen.findByLabelText("Show details of stack tv"))
    const sheet = within(screen.getByTestId("stack-sheet"))
    expect(sheet.getByTestId("moved-note").textContent).toContain("It is moving to opi5")
    for (const gone of ["Start", "Compose and .env", "Remove stack"]) expect(sheet.queryByText(gone)).toBeNull()
  })
})
