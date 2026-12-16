import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { UpdatePackage, UpdatesData } from "@/lib/types"

const api = vi.hoisted(() => {
  class UpdatesError extends Error {
    data?: unknown
    constructor(m: string, d?: unknown) {
      super(m)
      this.data = d
    }
  }
  const names = ["getUpdates", "checkPackages", "previewUpdates", "runUpdates", "restartStale", "holdPackage", "setAutoUpdates", "dismissUpdatesJob", "powerInstance"]
  return { UpdatesError, getTargetNode: () => "opi5", ...(Object.fromEntries(names.map((n) => [n, vi.fn()])) as Record<string, ReturnType<typeof vi.fn>>) }
})
vi.mock("@/lib/api", () => api)
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock("@/lib/toast", () => ({ toast }))

import { pickOption } from "@/lib/pick-option"

import { UpdatesPage } from "./updates-page"

const fns = api as unknown as Record<string, ReturnType<typeof vi.fn>>
const pkg = (name: string, over: Partial<UpdatePackage> = {}): UpdatePackage => ({ name, from: "1", to: "2", source: "Debian", security: false, interrupts: "", ...over })
const data: UpdatesData = {
  system: "Debian GNU/Linux 13", checked: new Date().toISOString(),
  packages: [pkg("curl", { security: true }), pkg("docker-ce", { source: "Docker", interrupts: "containers" }), pkg("linux-image-amd64", { security: true, interrupts: "machine" }), pkg("tzdata")],
  kept: [{ name: "fwupd", reason: "phased" }, { name: "jellyfin", reason: "held" }],
  services: [{ unit: "cron.service", restart: "safe", why: "" }, { unit: "ssh.service", restart: "safe", why: "" }, { unit: "docker.service", restart: "careful", why: "Every container stops and starts again." }, { unit: "dbus.service", restart: "machine", why: "Renewed with the machine." }],
  restart: { needed: true, kernel: "6.12.121", newKernel: "6.12.122", packages: [] },
  auto: { set: { on: false, scope: "security", at: "04:00", kernel: true, services: true, restart: false, restartAt: "04:30" }, installed: false, managed: false, next: "" },
  runs: [{ when: "2026-12-15T04:00:00Z", by: "automatic", updated: ["passwd"], added: [], removed: [], finished: true }],
}

const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }))

describe("UpdatesPage", () => {
  beforeEach(() => {
    toast.success.mockReset()
    toast.error.mockReset()
    for (const f of Object.values(fns)) if ("mockReset" in f) f.mockReset().mockResolvedValue(data)
    fns.previewUpdates.mockResolvedValue({ updated: ["curl"], added: [], removed: [] })
  })

  it.each([
    { name: "GIVEN everything waiting: WHEN Update all -> THEN every package is asked for", view: "", pick: "", button: "Update all", want: ["curl", "docker-ce", "linux-image-amd64", "tzdata"] },
    { name: "GIVEN the security view: WHEN updated -> THEN only those", view: "Security", pick: "", button: "Update these 2", want: ["curl", "linux-image-amd64"] },
    { name: "GIVEN the quiet view: WHEN updated -> THEN nothing that interrupts", view: "Interrupt nothing", pick: "", button: "Update these 2", want: ["curl", "tzdata"] },
    { name: "GIVEN one chosen: WHEN updated -> THEN that one", view: "", pick: "tzdata", button: "Update 1 chosen", want: ["tzdata"] },
  ])("$name", async ({ view, pick, button, want }) => {
    render(<UpdatesPage />)
    await screen.findByTestId("updates-packages")
    if (view) click(new RegExp(`^${view}`))
    if (pick) fireEvent.click(screen.getByRole("checkbox", { name: `Choose ${pick}` }))
    click(button)
    const dialog = await screen.findByTestId("update-confirm")
    const go = within(dialog).getByRole("button", { name: "Update" })
    await waitFor(() => expect(go).toHaveProperty("disabled", false))
    fireEvent.click(go)
    await waitFor(() => expect(fns.runUpdates).toHaveBeenCalledWith(want, []))
  })

  it("GIVEN an update that removes and stops containers: WHEN asked -> THEN both are said, and accepted by name", async () => {
    fns.previewUpdates.mockResolvedValue({ updated: ["docker-ce"], added: [], removed: ["docker-old"] })
    render(<UpdatesPage />)
    fireEvent.click(await screen.findByRole("checkbox", { name: "Choose docker-ce" }))
    click("Update 1 chosen")
    const dialog = await screen.findByTestId("update-confirm")
    await waitFor(() => expect(dialog.textContent).toContain("docker-old"))
    expect(dialog.textContent).toContain("every container stops")
    fireEvent.click(within(dialog).getByRole("button", { name: "Update and remove 1" }))
    await waitFor(() => expect(fns.runUpdates).toHaveBeenCalledWith(["docker-ce"], ["docker-old"]))
  })

  it("GIVEN apt refuses: WHEN asked -> THEN its words show and Update stays off", async () => {
    fns.previewUpdates.mockRejectedValue(new Error("apt cannot do this: held broken packages"))
    render(<UpdatesPage />)
    await screen.findByTestId("updates-packages")
    click("Update all")
    const dialog = await screen.findByTestId("update-confirm")
    expect((await within(dialog).findByRole("alert")).textContent).toContain("held broken")
    expect(within(dialog).getByRole("button", { name: "Update" })).toHaveProperty("disabled", true)
  })

  it("GIVEN services on the old version: WHEN the safe ones restart -> THEN only they do; Docker asks first; D-Bus offers no button", async () => {
    render(<UpdatesPage />)
    await screen.findByTestId("updates-stale")
    click("Restart safe (2)")
    await waitFor(() => expect(fns.restartStale).toHaveBeenCalledWith(["cron.service", "ssh.service"]))
    expect(screen.queryByRole("button", { name: "Restart dbus.service" })).toBeNull()
    await waitFor(() => expect(screen.getByRole("button", { name: "Restart docker.service" })).toHaveProperty("disabled", false))
    click("Restart docker.service")
    const dialog = await screen.findByTestId("updates-confirm")
    expect(dialog.textContent).toContain("Every container stops")
    fireEvent.click(within(dialog).getByRole("button", { name: "Restart" }))
    await waitFor(() => expect(fns.restartStale).toHaveBeenLastCalledWith(["docker.service"]))
  })

  it("GIVEN a new kernel waits: WHEN the machine restart is confirmed -> THEN the shown machine restarts", async () => {
    render(<UpdatesPage />)
    const box = await screen.findByTestId("restart-needed")
    expect(box.textContent).toContain("6.12.122")
    fireEvent.click(within(box).getByRole("button", { name: "Restart the machine" }))
    expect(fns.powerInstance).not.toHaveBeenCalled()
    fireEvent.click(within(await screen.findByTestId("updates-confirm")).getByRole("button", { name: "Restart the machine" }))
    await waitFor(() => expect(fns.powerInstance).toHaveBeenCalledWith("opi5", "reboot"))
  })

  it("GIVEN a package: WHEN held, and a held one let go -> THEN both are sent", async () => {
    render(<UpdatesPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Let jellyfin update" }))
    await waitFor(() => expect(fns.holdPackage).toHaveBeenCalledWith("jellyfin", false))
    click("Show details of docker-ce")
    fireEvent.click(await screen.findByRole("button", { name: "Hold at this version" }))
    await waitFor(() => expect(fns.holdPackage).toHaveBeenLastCalledWith("docker-ce", true))
  })

  it("GIVEN automatic updates off: WHEN set up and turned on -> THEN the choices go with it", async () => {
    render(<UpdatesPage />)
    await screen.findByTestId("auto-updates")
    await pickOption(screen.getByRole("combobox", { name: "What updates by itself" }), "Everything from the system")
    fireEvent.change(screen.getByLabelText("At"), { target: { value: "03:15" } })
    fireEvent.click(screen.getByRole("switch", { name: "Automatic updates" }))
    await waitFor(() => expect(fns.setAutoUpdates).toHaveBeenCalledWith({ ...data.auto.set, on: true, scope: "system", at: "03:15" }))
  })

  it("GIVEN automatic updates on: WHEN a choice changes -> THEN nothing is sent until Save", async () => {
    fns.getUpdates.mockResolvedValue({ ...data, auto: { ...data.auto, installed: true, managed: true, set: { ...data.auto.set, on: true } } })
    render(<UpdatesPage />)
    fireEvent.click(await screen.findByRole("switch", { name: "Include the kernel" }))
    expect(fns.setAutoUpdates).not.toHaveBeenCalled()
    click("Save")
    await waitFor(() => expect(fns.setAutoUpdates).toHaveBeenCalledWith({ ...data.auto.set, on: true, kernel: false }))
  })

  it("GIVEN a running job: WHEN it ends -> THEN the page locks, follows it and says so once", async () => {
    vi.useFakeTimers()
    const job = { id: "a", action: "check", names: [], state: "running", log: ["Hit:1"], started: "2026-12-16T10:00:00Z", finished: "", error: "" }
    fns.getUpdates.mockResolvedValueOnce({ ...data, job }).mockRejectedValueOnce(new Error("gone")).mockResolvedValue({ ...data, job: { ...job, state: "ok", finished: "2026-12-16T10:00:09Z" } })
    render(<UpdatesPage />)
    await act(() => vi.advanceTimersByTimeAsync(0))
    expect(screen.getByRole("button", { name: "Update all" })).toHaveProperty("disabled", true)
    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(screen.getByTestId("job-panel").textContent).toContain("Lost contact")
    await act(() => vi.advanceTimersByTimeAsync(2000))
    expect(toast.success).toHaveBeenCalledTimes(1)
    expect(screen.getByRole("button", { name: "Update all" })).toHaveProperty("disabled", false)
    vi.useRealTimers()
  })
})
