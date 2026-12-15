import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Container, ContainerDetail, ContainersData } from "@/lib/types"

type Stream = { onData: (d: ContainersData) => void; onError: (refused: boolean) => void }
const api = vi.hoisted(() => ({ getContainers: vi.fn(), getContainer: vi.fn(), getContainerSecret: vi.fn(), openContainersStream: vi.fn() }))
vi.mock("@/lib/api", () => api)
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { ContainersPage } from "./containers-page"

const c = (name: string, over: Partial<Container> = {}): Container => ({
  id: name, name, image: `${name}:1`, state: "running", status: "Up 1 hour", exitCode: 0,
  ports: [], mounts: [], networks: [], hostNetwork: false, ...over,
})
const data: ContainersData = {
  engine: { state: "running", version: "29.10.2" },
  stacks: [{ name: "media", portainer: false }, { name: "monitoring", portainer: true }],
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
    { given: "a stopped Docker", engine: { state: "stopped" }, says: "Docker is stopped", link: "Services page" },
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
})
