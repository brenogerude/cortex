import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { openOptions, pickOption } from "@/lib/pick-option"
import type { Container, ContainerDetail, ContainerLogs, ContainersData, ContainerUsage } from "@/lib/types"

type Stream = { onData: (d: ContainersData) => void; onUsage: (u: ContainerUsage) => void; onError: (refused: boolean) => void }
const api = vi.hoisted(() => ({ getContainers: vi.fn(), getContainer: vi.fn(), getContainerSecret: vi.fn(), openContainersStream: vi.fn(),
  getContainerSize: vi.fn(), getContainerActivity: vi.fn(), actContainer: vi.fn(), actStack: vi.fn(), protectContainer: vi.fn(), openContainerLogs: vi.fn(),
  checkStack: vi.fn(), deployStack: vi.fn(), removeStack: vi.fn(), getStackFiles: vi.fn(), getStackHistory: vi.fn(), getStackVersion: vi.fn(), openStackJob: vi.fn(),
  readPortainer: vi.fn(), proposeStack: vi.fn(), proposeContainer: vi.fn(), adoptStack: vi.fn(),
  getImages: vi.fn(), getVolumes: vi.fn(), getVolumeSizes: vi.fn(), getNetworks: vi.fn(), getRegistries: vi.fn(), removeThing: vi.fn(), pullImage: vi.fn(), openPullJob: vi.fn(),
  createVolume: vi.fn(), createNetwork: vi.fn(), addRegistry: vi.fn(), removeRegistry: vi.fn(),
  getMoves: vi.fn(), lookMove: vi.fn(), sizeMove: vi.fn(), checkMove: vi.fn(), findPointers: vi.fn(), startMove: vi.fn(), actMove: vi.fn(), forgetMove: vi.fn(),
  getFoldersOf: vi.fn(), stopForward: vi.fn(), getTargetNode: vi.fn(() => "old"),
  tuneStack: vi.fn(), checkUpdates: vi.fn(), updateStack: vi.fn(), goBackStack: vi.fn(),
}))
const terminal = vi.hoisted(() => ({ props: null as null | { id: string; user: string; onEnd: (why: string) => void } }))
vi.mock("@/components/molecules/terminal-screen", () => ({
  default: (p: NonNullable<typeof terminal.props>) => {
    terminal.props = p
    return <div data-testid="terminal" />
  },
}))
vi.mock("@/lib/api", () => api)
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { ContainersPage } from "./containers-page"

const c = (name: string, over: Partial<Container> = {}): Container => ({
  id: name, name, image: `${name}:1`, state: "running", status: "Up 1 hour", exitCode: 0,
  ports: [], mounts: [], networks: [], hostNetwork: false, protected: false, ...over,
})
const data: ContainersData = {
  engine: { state: "running", version: "29.10.2" },
  stacks: [{ name: "media", portainer: false, managed: false }, { name: "monitoring", portainer: true, managed: false }],
  containers: [
    c("cloudflared"),
    c("jellyfin", { stack: "media", service: "jellyfin", ports: [{ host: 8096, container: 8096, proto: "tcp" }], mounts: [{ kind: "bind", source: "/mnt/media", target: "/media", readOnly: true }] }),
    c("prometheus", { stack: "monitoring", state: "exited", exitCode: 137, attention: "Killed: it ran out of memory" }),
  ],
}
const detail: ContainerDetail = {
  id: "jellyfin", command: "/jellyfin", restart: "unless-stopped", privileged: false, inspect: "{}",
  env: [{ name: "API_TOKEN", secret: true }, { name: "TZ", value: "UTC", secret: false }],
}

let stream: Stream
const closeStream = vi.fn()
const open = (path = "/control-panel/containers") => render(<MemoryRouter initialEntries={[path]}><ContainersPage /></MemoryRouter>)

describe("ContainersPage", () => {
  beforeEach(() => {
    closeStream.mockReset()
    api.getContainers.mockReset().mockResolvedValue(data)
    api.getContainer.mockReset().mockResolvedValue(detail)
    api.getContainerSecret.mockReset().mockResolvedValue({ value: "s3cret" })
    api.getContainerSize.mockReset().mockResolvedValue({ written: 10, total: 2048 })
    api.getContainerActivity.mockReset().mockResolvedValue({ events: [{ at: new Date().toISOString(), action: "stop", name: "jellyfin", stack: "media", from: "10.42.0.7", error: "it hangs" }] })
    for (const f of [api.actContainer, api.actStack, api.protectContainer]) f.mockReset().mockResolvedValue(undefined)
    api.getMoves.mockReset().mockResolvedValue(null)
    api.openContainerLogs.mockReset()
    api.openContainersStream.mockReset().mockImplementation((h: Stream) => {
      stream = h
      return closeStream
    })
  })

  it("GIVEN two stacks and a standalone container: WHEN loaded -> THEN the blocks come in the chosen order", async () => {
    open()
    await screen.findByTestId("standalone")
    const ids = ["containers-summary", "needs-a-look", "stacks", "standalone"]
    const order = [...document.querySelectorAll(ids.map((i) => `[data-testid="${i}"]`).join(","))].map((e) => e.getAttribute("data-testid"))
    expect(order).toEqual(ids)
    expect(screen.getByTestId("containers-summary").textContent).toContain("Running2of 3 containers")
    expect(within(screen.getByTestId("needs-a-look")).getByText("Killed: it ran out of memory")).toBeTruthy()
    expect(within(screen.getByTestId("stacks")).getByText("Portainer")).toBeTruthy()
  })

  it("GIVEN a stack: WHEN a container of it is opened -> THEN it replaces the sheet, and Back returns", async () => {
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(within(screen.getByTestId("stack-sheet")).getByLabelText("Show details of jellyfin"))
    expect(screen.queryByTestId("stack-sheet")).toBeNull()
    expect(screen.getByTestId("mount-row").textContent).toContain("Read-only")
    fireEvent.click(screen.getByLabelText("Back to media"))
    expect(screen.getByTestId("stack-sheet")).toBeTruthy()
    expect(screen.queryByTestId("container-sheet")).toBeNull()
  })

  it("GIVEN a standalone container: WHEN opened -> THEN there is nothing to go back to", async () => {
    open()
    fireEvent.click(await screen.findByLabelText("Show details of cloudflared"))
    expect(screen.getByTestId("container-sheet")).toBeTruthy()
    expect(screen.queryByLabelText(/^Back/)).toBeNull()
  })

  it("GIVEN a secret variable: WHEN Show is pressed, then Hide -> THEN its value is read once and gone again", async () => {
    open("/control-panel/containers?tab=containers")
    fireEvent.click(await screen.findByLabelText("Show details of jellyfin"))
    const show = await screen.findByLabelText("Show API_TOKEN")
    expect(screen.queryByText("s3cret")).toBeNull()
    expect(api.getContainerSecret).not.toHaveBeenCalled()
    fireEvent.click(show)
    await screen.findByText("s3cret")
    expect(api.getContainerSecret).toHaveBeenCalledWith("jellyfin", "API_TOKEN")
    fireEvent.click(screen.getByLabelText("Hide API_TOKEN"))
    expect(screen.queryByText("s3cret")).toBeNull()
  })

  it("GIVEN twelve containers: WHEN on page two and a search is typed -> THEN page one of the matches", async () => {
    api.getContainers.mockResolvedValue({ ...data, stacks: [], containers: Array.from({ length: 12 }, (_, i) => c(`app-${i + 10}`)) })
    open("/control-panel/containers?tab=containers")
    await waitFor(() => expect(screen.getAllByTestId("container-row")).toHaveLength(10))
    fireEvent.click(screen.getByLabelText("Next page"))
    expect(screen.getAllByTestId("container-row")).toHaveLength(2)
    fireEvent.change(screen.getByLabelText("Search containers"), { target: { value: "app-1" } })
    expect(screen.getAllByTestId("container-row")).toHaveLength(10)
  })

  it.each([
    { given: "no Docker", engine: { state: "missing" }, says: "Docker is not installed here", link: "Dependencies page" },
    { given: "a stopped Docker", engine: { state: "stopped" }, says: "Docker is stopped", link: "Background Services page" },
    { given: "a refused socket", engine: { state: "denied", error: "the socket belongs to root's group" }, says: "the socket belongs to root's group", link: "" },
  ])("GIVEN $given: WHEN loaded -> THEN it says '$says'", async ({ engine, says, link }) => {
    api.getContainers.mockResolvedValue({ engine, stacks: [], containers: [] })
    open()
    const notice = await screen.findByTestId("engine-notice")
    expect(notice.textContent).toContain(says)
    if (link) expect(within(notice).getByText(link)).toBeTruthy()
    expect(screen.queryByRole("tablist")).toBeNull()
  })

  it("GIVEN an open sheet: WHEN Compose replaces the container -> THEN the sheet follows its name", async () => {
    open()
    fireEvent.click(await screen.findByLabelText("Show details of cloudflared"))
    act(() => stream.onData({ ...data, containers: [c("cloudflared", { id: "new", image: "cloudflared:2" })] }))
    expect(within(screen.getByTestId("container-sheet")).getAllByText("cloudflared:2").length).toBeGreaterThan(0)
    expect(api.getContainer).toHaveBeenLastCalledWith("new")
  })

  it("GIVEN a loaded page: WHEN the daemon stops answering -> THEN the last state stays, marked, and it reconnects", async () => {
    open()
    await screen.findByTestId("stacks")
    vi.useFakeTimers()
    try {
      api.getContainers.mockRejectedValue(new Error("containersd is offline"))
      await act(async () => stream.onError(true))
      expect(screen.getByRole("status").textContent).toContain("containersd is offline")
      expect(screen.getByTestId("stacks")).toBeTruthy()
      act(() => void vi.advanceTimersByTime(5000))
      expect(api.openContainersStream).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it("GIVEN an open page: WHEN it is left -> THEN its stream is closed", async () => {
    const page = open()
    await screen.findByTestId("stacks")
    page.unmount()
    expect(closeStream).toHaveBeenCalled()
  })

  it("GIVEN a running container: WHEN Stop is pressed -> THEN it asks, and stops only when confirmed", async () => {
    open("/control-panel/containers?tab=containers")
    fireEvent.click(await screen.findByLabelText("Show details of jellyfin"))
    fireEvent.click(screen.getByLabelText("Stop jellyfin"))
    expect(api.actContainer).not.toHaveBeenCalled()
    fireEvent.click(within(screen.getByTestId("container-confirm")).getByText("Stop"))
    await waitFor(() => expect(api.actContainer).toHaveBeenCalledWith("jellyfin", "stop", undefined))
    await waitFor(() => expect(screen.queryByTestId("container-confirm")).toBeNull())
  })

  it("GIVEN a protected container whose network another uses: WHEN Restart is pressed -> THEN its name must be typed and the other is named", async () => {
    api.getContainers.mockResolvedValue({ ...data, stacks: [], containers: [c("vpn", { protected: true }), c("torrent", { networkOf: "vpn" })] })
    open("/control-panel/containers?tab=containers")
    fireEvent.click(await screen.findByLabelText("Show details of vpn"))
    fireEvent.click(screen.getByLabelText("Restart vpn"))
    const ask = within(screen.getByTestId("container-confirm"))
    expect(ask.getByText(/torrent uses its network and will restart after it/)).toBeTruthy()
    const go = ask.getByText("Restart") as HTMLButtonElement
    expect(go.disabled).toBe(true)
    fireEvent.change(ask.getByLabelText(/Type/), { target: { value: "vpn" } })
    fireEvent.click(go)
    await waitFor(() => expect(api.actContainer).toHaveBeenCalledWith("vpn", "restart", "vpn"))
  })

  it("GIVEN a stopped container: WHEN opened -> THEN it can be started at once and removed, not killed", async () => {
    open("/control-panel/containers?tab=containers")
    fireEvent.click(await screen.findByLabelText("Show details of prometheus"))
    expect(screen.queryByLabelText("Kill prometheus")).toBeNull()
    expect(screen.getByLabelText("Remove prometheus")).toBeTruthy()
    fireEvent.click(screen.getByLabelText("Start prometheus"))
    await waitFor(() => expect(api.actContainer).toHaveBeenCalledWith("prometheus", "start", undefined))
  })

  it("GIVEN readings on the stream: WHEN two came -> THEN rows and the sheet show the newest", async () => {
    open("/control-panel/containers?tab=containers")
    await screen.findByLabelText("Show details of jellyfin")
    expect(screen.queryByTestId("row-usage")).toBeNull()
    const use = (cpu: number) => ({ use: { jellyfin: { cpu, memory: 1048576, memoryLimit: 8388608, rx: 0, tx: 0, read: 0, write: 0, pids: 7 } } })
    act(() => { stream.onUsage(use(3)); stream.onUsage(use(42.4)) })
    expect(screen.getByTestId("row-usage").textContent).toContain("42%")
    fireEvent.click(screen.getByLabelText("Show details of jellyfin"))
    expect(screen.getByTestId("usage").textContent).toContain("42% of one core")
    expect((await screen.findByTestId("activity")).textContent).toContain("Failed to stop")
  })

  it("GIVEN a stack: WHEN its log is open -> THEN lines come merged and named, a reconnection starts over, and leaving the tab closes it", async () => {
    type H = { onOpen: () => void; onLogs: (l: ContainerLogs) => void; onError: (r: boolean) => void }
    let h!: H
    const close = vi.fn()
    api.openContainerLogs.mockImplementation((_ids: string[], _tail: number, x: H) => { h = x; return close })
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    expect(api.openContainerLogs).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("tab", { name: "Logs" }))
    expect(api.openContainerLogs.mock.calls[0].slice(0, 2)).toEqual([["jellyfin"], 200])
    const line = (text: string) => ({ lines: [{ id: "jellyfin", at: "2026-12-15T10:00:00Z", text }] })
    act(() => { h.onOpen(); h.onLogs(line("\u001b[32mhello\u001b[0m world")); h.onLogs({ ...line("bye"), dropped: 3 }) })
    expect(screen.getAllByTestId("log-line").map((e) => e.textContent)).toEqual(["hello world", "bye"])
    expect(screen.getByText(/3 came too fast/)).toBeTruthy()
    fireEvent.change(screen.getByLabelText("Filter log lines"), { target: { value: "WORLD" } })
    expect(screen.getAllByTestId("log-line")).toHaveLength(1)
    act(() => h.onOpen())
    expect(screen.queryByTestId("log-line")).toBeNull()
    fireEvent.click(screen.getByRole("tab", { name: "Services" }))
    expect(close).toHaveBeenCalledTimes(1)
  })

  const job = { id: "1", stack: "media", action: "deploy", state: "running", from: "10.0.0.5", at: "2026-12-15T10:00:00Z" }
  const managed = { ...data, stacks: data.stacks.map((s) => ({ ...s, managed: true })) }

  it("GIVEN a managed stack: WHEN a variable changes -> THEN it is checked, deployed and followed to its end", async () => {
    api.getContainers.mockResolvedValue(managed)
    api.getStackFiles.mockResolvedValue({ compose: "services: {}", env: "# note\nDB_PASSWORD=old\nTZ=UTC\n" })
    api.checkStack.mockReset().mockResolvedValue({ notes: [{ service: "app", text: "runs privileged" }], services: [{ name: "app", image: "nginx", change: "recreate" }] })
    api.deployStack.mockReset().mockResolvedValue(job)
    let frame!: (f: unknown) => void
    api.openStackJob.mockReset().mockImplementation((_n: string, h: { onOpen: () => void; onFrame: typeof frame }) => { h.onOpen(); frame = h.onFrame; return () => {} })
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByRole("tab", { name: "Compose and .env" }))
    fireEvent.click(await screen.findByRole("tab", { name: ".env" }))
    const pass = (await screen.findByLabelText("Value of DB_PASSWORD")) as HTMLInputElement
    expect(pass.type).toBe("password")
    fireEvent.change(pass, { target: { value: "new" } })
    await waitFor(() => expect(api.checkStack).toHaveBeenLastCalledWith({ name: "media", compose: "services: {}", env: "# note\nDB_PASSWORD=new\nTZ=UTC\n" }), { timeout: 3000 })
    expect((await screen.findByTestId("stack-check")).textContent).toContain("Replaced")
    const go = screen.getByRole("button", { name: "Deploy" }) as HTMLButtonElement
    await waitFor(() => expect(go.disabled).toBe(false))
    fireEvent.click(go)
    await waitFor(() => expect(api.openStackJob).toHaveBeenCalled())
    act(() => { frame({ job, lines: ["Container app Started"] }); frame({ job: { ...job, state: "failed", error: "no space left" }, lines: [] }) })
    expect(screen.getByTestId("stack-job").textContent).toContain("The deploy failed")
    expect(screen.getByTestId("stack-job").textContent).toContain("Container app Started")
  })

  const newer = { ...managed, updatesAt: "2026-12-15T10:00:00Z", updatesFailed: ["ghcr.io/x: denied"],
    stacks: [{ name: "media", portainer: false, managed: true, back: ["jellyfin"] }, { name: "monitoring", portainer: true, managed: false }],
    containers: data.containers.map((v) => ({ ...v, update: true, protected: v.name === "jellyfin" })) }

  it("GIVEN a newer image for a protected service: WHEN updated -> THEN the name is asked and the unticked snapshot is left out", async () => {
    api.getContainers.mockResolvedValue(newer)
    api.getStackFiles.mockResolvedValue({ compose: "services: {}", env: "" })
    const v = (path: string) => ({ path, pool: "/mnt/pool", folders: [`${path}/x`] })
    api.checkStack.mockReset().mockResolvedValue({ notes: [], services: [], subvolumes: [v("/mnt/pool/apps"), v("/mnt/pool")] })
    api.updateStack.mockReset().mockResolvedValue({ ...job, action: "update" })
    api.openStackJob.mockReset().mockReturnValue(() => {})
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(within(screen.getByTestId("stack-updates")).getByText("Update"))
    const ask = within(screen.getByTestId("update-stack"))
    const go = ask.getByText("Update") as HTMLButtonElement
    fireEvent.click(await ask.findByLabelText(/the whole pool/))
    expect(go.disabled).toBe(true)
    fireEvent.change(ask.getByLabelText(/protected container/), { target: { value: "media" } })
    fireEvent.click(go)
    await waitFor(() => expect(api.updateStack).toHaveBeenCalledWith("media", { services: ["jellyfin"], snapshots: ["/mnt/pool/apps"], confirm: "media" }))
  })

  it("GIVEN an update done before: WHEN going back -> THEN changed data is warned about and the name is asked", async () => {
    api.getContainers.mockResolvedValue(newer)
    api.goBackStack.mockReset().mockResolvedValue({ ...job, action: "back" })
    api.openStackJob.mockReset().mockReturnValue(() => {})
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByText("Go back"))
    const ask = within(screen.getByTestId("update-stack"))
    expect(ask.getByText(/stays changed/)).toBeTruthy()
    fireEvent.change(ask.getByLabelText(/protected container/), { target: { value: "media" } })
    fireEvent.click(ask.getByText("Go back"))
    await waitFor(() => expect(api.goBackStack).toHaveBeenCalledWith("media", "media"))
  })

  it("GIVEN a stack of Portainer with a newer image: WHEN opened -> THEN it says to bring it first, with no button", async () => {
    api.getContainers.mockResolvedValue(newer)
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack monitoring"))
    const box = within(screen.getByTestId("stack-updates"))
    expect(box.getByText(/Bring the stack to Cortex/)).toBeTruthy()
    expect(box.queryByRole("button")).toBeNull()
  })

  it("GIVEN the Images tab: WHEN the registries are asked again -> THEN it asks, and tells who did not answer", async () => {
    api.getContainers.mockResolvedValue(newer)
    api.getImages.mockReset().mockResolvedValue({ images: [] })
    api.getRegistries.mockReset().mockResolvedValue({ registries: [] })
    api.checkUpdates.mockReset().mockResolvedValue(undefined)
    open("/control-panel/containers?tab=images")
    const bar = within(await screen.findByTestId("updates"))
    expect(bar.getByText("ghcr.io/x: denied")).toBeTruthy()
    fireEvent.click(bar.getByText("Check now"))
    await waitFor(() => expect(api.checkUpdates).toHaveBeenCalledTimes(1))
  })

  it("GIVEN a published port: WHEN only this server may reach it -> THEN only that service is sent and the file changes", async () => {
    api.getContainers.mockResolvedValue(managed)
    api.getStackFiles.mockResolvedValue({ compose: "old", env: "" })
    api.checkStack.mockReset().mockResolvedValue({ notes: [], services: [] })
    const port = { index: 0, address: "", published: "8096", container: "8096", proto: "tcp" }
    const s = (name: string, ports: unknown[]) => ({ name, memory: "", cpus: "", ports })
    api.tuneStack.mockReset().mockImplementation((compose: string, set?: unknown[]) => Promise.resolve({ compose: set ? "new" : compose, services: [s("app", [port]), s("db", [])], addresses: [{ address: "10.8.0.1", interface: "wg0", vpn: true }] }))
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByRole("tab", { name: "Compose and .env" }))
    fireEvent.click(await screen.findByRole("tab", { name: "Ports and limits" }))
    const reach = await screen.findByLabelText("Who reaches port 8096 of app")
    expect((await openOptions(reach)).map((o) => o.textContent)).toEqual(["Every network", "This server only", "VPN only (10.8.0.1, wg0)"])
    await pickOption(reach, "This server only")
    fireEvent.click(screen.getByText("Write to the file"))
    await waitFor(() => expect(api.tuneStack).toHaveBeenLastCalledWith("new"))
    expect(api.tuneStack.mock.calls[1]).toEqual(["old", [s("app", [{ ...port, address: "127.0.0.1" }])]])
    await waitFor(() => expect(api.checkStack).toHaveBeenLastCalledWith({ name: "media", compose: "new", env: "" }), { timeout: 3000 })
  })

  it("GIVEN unsaved edits: WHEN the tab is left -> THEN it asks, and Keep editing keeps them", async () => {
    api.getContainers.mockResolvedValue(managed)
    api.getStackFiles.mockResolvedValue({ compose: "services: {}", env: "TZ=UTC" })
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByRole("tab", { name: "Compose and .env" }))
    fireEvent.click(await screen.findByRole("tab", { name: ".env" }))
    fireEvent.change(await screen.findByLabelText("Value of TZ"), { target: { value: "CET" } })
    fireEvent.click(screen.getByRole("tab", { name: "Services" }))
    fireEvent.click(within(await screen.findByTestId("discard")).getByText("Keep editing"))
    expect((screen.getByLabelText("Value of TZ") as HTMLInputElement).value).toBe("CET")
  })

  it("GIVEN a stack with volumes: WHEN removed with its data -> THEN its name must be typed", async () => {
    api.removeStack.mockReset().mockResolvedValue({ ...job, action: "remove" })
    api.openStackJob.mockReset().mockReturnValue(() => {})
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByLabelText("Remove stack media"))
    const ask = within(screen.getByTestId("remove-stack"))
    expect(ask.queryByText(/Compose file and variables too/)).toBeNull()
    fireEvent.click(ask.getByText("Delete its volumes too"))
    const go = ask.getByText("Remove") as HTMLButtonElement
    expect(go.disabled).toBe(true)
    fireEvent.change(ask.getByLabelText(/Type/), { target: { value: "media" } })
    fireEvent.click(go)
    await waitFor(() => expect(api.removeStack).toHaveBeenCalledWith("media", { volumes: true, files: false, confirm: "media" }))
  })

  it("GIVEN an open terminal: WHEN the tab is left -> THEN it asks first; an ended one can be opened again", async () => {
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByRole("tab", { name: "Terminal" }))
    fireEvent.change(screen.getByLabelText("User"), { target: { value: "app" } })
    fireEvent.click(screen.getByText("Open terminal"))
    await screen.findByTestId("terminal")
    expect(terminal.props?.user).toBe("app")
    fireEvent.click(screen.getByRole("tab", { name: "Services" }))
    fireEvent.click(within(await screen.findByTestId("discard")).getByText("Keep it open"))
    act(() => terminal.props?.onEnd("The shell ended."))
    expect(screen.getByText("The shell ended.")).toBeTruthy()
    expect(screen.getByText("Open again")).toBeTruthy()
    fireEvent.click(screen.getByRole("tab", { name: "Services" }))
    expect(screen.queryByTestId("discard")).toBeNull()
    expect(screen.queryByTestId("terminal")).toBeNull()
  })

  it("GIVEN a Portainer with three stacks: WHEN read and brought -> THEN only what can come is taken, and the token is gone", async () => {
    const p = (name: string, over = {}) => ({ name, from: "portainer", compose: "services: {}", env: "A=1", here: true, owned: false, notes: [], ...over })
    api.readPortainer.mockReset().mockResolvedValue({ stacks: [p("monitoring"), p("old", { owned: true }), p("swarm", { notes: [{ stop: true, text: "Not a Compose stack" }] }), p("gone", { here: false })] })
    api.adoptStack.mockReset().mockResolvedValue(undefined)
    open()
    fireEvent.click(await screen.findByLabelText("Import from Portainer"))
    fireEvent.change(screen.getByLabelText(/Portainer's address/), { target: { value: "https://10.0.0.2:9443" } })
    fireEvent.change(screen.getByLabelText("Access token"), { target: { value: "ptr_x" } })
    fireEvent.click(screen.getByText("Read its stacks"))
    fireEvent.click(await screen.findByText("Bring 1 stack"))
    await screen.findByTestId("portainer-next")
    expect(api.readPortainer).toHaveBeenCalledWith({ url: "https://10.0.0.2:9443", token: "ptr_x", insecure: false })
    expect(api.adoptStack.mock.calls).toEqual([[{ name: "monitoring", compose: "services: {}", env: "A=1" }]])
  })

  it("GIVEN a container in no stack: WHEN made one -> THEN the deploy names the container it replaces", async () => {
    api.proposeContainer.mockReset().mockResolvedValue({ name: "cloudflared", from: "containers", compose: "services:\n  cloudflared: {}\n", env: "T=1\n", here: true, owned: false, notes: [] })
    api.checkStack.mockReset().mockResolvedValue({ notes: [], services: [{ name: "cloudflared", image: "x", change: "create" }], confirm: true })
    api.deployStack.mockReset().mockResolvedValue({})
    api.openStackJob.mockReset().mockReturnValue(() => {})
    open()
    fireEvent.click(await screen.findByLabelText("Show details of cloudflared"))
    fireEvent.click(screen.getByText("Make it a stack"))
    const word = await screen.findByLabelText(/replaces a protected container/, undefined, { timeout: 3000 })
    expect((screen.getByText("Deploy").closest("button") as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(word, { target: { value: "cloudflared" } })
    fireEvent.click(screen.getByText("Deploy"))
    await screen.findByTestId("stack-job")
    expect(api.deployStack.mock.calls[0][0]).toMatchObject({ name: "cloudflared", replaces: "cloudflared", confirm: "cloudflared" })
  })

  it("GIVEN a stack another tool deployed: WHEN its files are kept -> THEN nothing is deployed", async () => {
    api.proposeStack.mockReset().mockResolvedValue({ name: "media", from: "files", path: "/srv/media/compose.yaml", compose: "services:\n  a: {}\n", env: "", here: true, owned: false, notes: [] })
    api.checkStack.mockReset().mockResolvedValue({ notes: [], services: [] })
    api.adoptStack.mockReset().mockResolvedValue(undefined)
    api.deployStack.mockReset()
    open()
    fireEvent.click(await screen.findByLabelText("Show details of stack media"))
    fireEvent.click(screen.getByText("Bring to Cortex"))
    expect(await screen.findByText("/srv/media/compose.yaml")).toBeTruthy()
    fireEvent.click(screen.getByText("Keep the files, deploy later"))
    await waitFor(() => expect(api.adoptStack).toHaveBeenCalledWith({ name: "media", compose: "services:\n  a: {}\n", env: "" }))
    expect(api.deployStack).not.toHaveBeenCalled()
  })

  it("GIVEN two unused volumes and one in use: WHEN the unused are removed -> THEN the word is asked for and only those go", async () => {
    const v = (name: string, usedBy: string[]) => ({ name, anonymous: false, driver: "local", path: "/x", usedBy })
    api.getVolumes.mockReset().mockResolvedValue({ volumes: [v("a", []), v("b", []), v("db", ["postgres"])] })
    api.getVolumeSizes.mockReset().mockResolvedValue({ sizes: { a: 1024, b: 1024 } })
    api.removeThing.mockReset().mockResolvedValue(undefined)
    open("/control-panel/containers?tab=volumes")
    fireEvent.click(await screen.findByText("Remove unused"))
    const dialog = screen.getByTestId("remove-things")
    expect(within(dialog).queryByText("db")).toBeNull()
    await within(dialog).findByText(/frees up to 2.0 KiB/)
    const go = within(dialog).getByText("Remove") as HTMLButtonElement
    expect(go.disabled).toBe(true)
    fireEvent.change(within(dialog).getByLabelText(/Type delete/), { target: { value: "delete" } })
    fireEvent.click(go)
    await waitFor(() => expect(api.removeThing.mock.calls).toEqual([["volumes", "a", "delete"], ["volumes", "b", "delete"]]))
    await waitFor(() => expect(api.getVolumes).toHaveBeenCalledTimes(2))
  })
})
