import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { KernelData } from "@/lib/types"

const api = vi.hoisted(() => {
  class KernelError extends Error {
    data?: unknown
    constructor(m: string, d?: unknown) {
      super(m)
      this.data = d
    }
  }
  const names = ["getKernel", "getKernelCatalog", "getKernelDriver", "setKernelOption", "setKernelFlag", "endKernelTrial", "powerInstance"]
  return { KernelError, getTargetNode: () => "opi5", ...(Object.fromEntries(names.map((n) => [n, vi.fn()])) as Record<string, ReturnType<typeof vi.fn>>) }
})
vi.mock("@/lib/api", () => api)
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock("@/lib/toast", () => ({ toast }))

import { KernelPage } from "./kernel-page"

const fns = api as unknown as Record<string, ReturnType<typeof vi.fn>>
const base: KernelData = { kernel: "6.12.122", boot: "grub", trials: true, options: [], flags: [], elsewhere: [{ text: "quiet", where: "Boot loader" }], restart: false, router: true, applying: false }
const ixgbe = { name: "ixgbe", description: "Intel 10G", builtin: false, loaded: false, storage: false,
  params: [{ name: "allow_unsupported_sfp", type: "bool", description: "Allow unsupported" }, { name: "debug", type: "int", description: "Debug level" }] }
const catalog = { drivers: ["e1000e", "ixgbe", "nvme_core", "tcp_cubic"], flags: [{ name: "workqueue.power_efficient", type: "bool", description: "Save power", live: "N" }],
  inUse: [{ name: "ixgbe", description: "Intel 10G", devices: ["Intel Corporation 82599ES"] }, { name: "e1000e", description: "Intel 1G", devices: [] }] }
const list = (name: string) => within(screen.getByRole("list", { name })).getAllByRole("button").map((b) => b.textContent)
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }))

describe("KernelPage", () => {
  beforeEach(() => {
    toast.success.mockReset()
    toast.error.mockReset()
    for (const f of Object.values(fns)) if ("mockReset" in f) f.mockReset().mockResolvedValue(base)
    fns.getKernelDriver.mockResolvedValue(ixgbe)
    fns.getKernelCatalog.mockResolvedValue(catalog)
  })
  afterEach(() => vi.useRealTimers())

  it("GIVEN the machine's hardware: WHEN a card is picked -> THEN its driver's options show and one is set", async () => {
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Add a driver option" }))
    await screen.findByRole("list", { name: "Drivers" })
    expect(list("Drivers")).toEqual(["Intel Corporation 82599ESixgbe", "Intel 1Ge1000e"])
    click(/82599ES/)
    await screen.findByText("Allow unsupported")
    expect(fns.getKernelDriver).toHaveBeenCalledWith("ixgbe")
    click("Add")
    await waitFor(() => expect(fns.setKernelOption).toHaveBeenCalledWith({ driver: "ixgbe", name: "allow_unsupported_sfp", value: "1", remove: false }))
    await waitFor(() => expect(screen.queryByTestId("kernel-option-dialog")).toBeNull())
  })

  it("GIVEN a driver not in use: WHEN typed -> THEN the kernel's own list finds it", async () => {
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Add a driver option" }))
    await screen.findByRole("list", { name: "Drivers" })
    fireEvent.change(screen.getByLabelText("Driver"), { target: { value: "nvme-c" } })
    expect(list("Drivers")).toEqual(["nvme_coreNot in use on this machine"])
  })

  it("GIVEN the kernel's built-in options: WHEN one is picked -> THEN the field waits for its value", async () => {
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Add a boot flag" }))
    fireEvent.change(await screen.findByLabelText("Flag"), { target: { value: "power" } })
    click(/workqueue.power_efficient.*Now: N/)
    expect(screen.getByLabelText("Flag")).toHaveProperty("value", "workqueue.power_efficient=")
  })

  it("GIVEN a driver inside the kernel: WHEN looked up -> THEN it points to the boot flags and cannot be added", async () => {
    fns.getKernelDriver.mockResolvedValue({ ...ixgbe, name: "tcp_cubic", builtin: true })
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Add a driver option" }))
    fireEvent.change(screen.getByLabelText("Driver"), { target: { value: "tcp_cubic" } })
    click("Show options")
    expect(await screen.findByText("tcp_cubic.option=value")).toBeTruthy()
    expect(screen.getByRole("button", { name: "Add" })).toHaveProperty("disabled", true)
  })

  it.each([
    { name: "GIVEN trials: WHEN a flag is added -> THEN it says the power brings it back", trials: true, says: /turning its power off and on/ },
    { name: "GIVEN no trials: WHEN a flag is added -> THEN it says the risk", trials: false, says: /cannot try a flag first/ },
  ])("$name", async ({ trials, says }) => {
    fns.getKernel.mockResolvedValue({ ...base, trials })
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Add a boot flag" }))
    expect(screen.getByText(says)).toBeTruthy()
    fireEvent.change(screen.getByLabelText("Flag"), { target: { value: " pcie_aspm=off " } })
    click("Add")
    await waitFor(() => expect(fns.setKernelFlag).toHaveBeenCalledWith("pcie_aspm=off", false))
  })

  it("GIVEN a refused flag: WHEN added -> THEN the dialog stays with what was typed", async () => {
    fns.setKernelFlag.mockRejectedValue(new api.KernelError("root decides how the machine starts", base))
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: "Add a boot flag" }))
    fireEvent.change(screen.getByLabelText("Flag"), { target: { value: "root=x" } })
    click("Add")
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Could not change it", "root decides how the machine starts"))
    expect(screen.getByLabelText("Flag")).toHaveProperty("value", "root=x")
  })

  it.each([
    { name: "GIVEN a trial that came up: WHEN kept -> THEN it is kept", state: "running", button: "Keep", keep: true },
    { name: "GIVEN a trial that came up: WHEN dropped -> THEN it is dropped", state: "running", button: "Drop the change", keep: false },
    { name: "GIVEN a trial that failed: WHEN dismissed -> THEN it is gone", state: "failed", button: "Dismiss", keep: false },
  ])("$name", async ({ state, button, keep }) => {
    fns.getKernel.mockResolvedValue({ ...base, trial: { state }, flags: [{ flag: "a=1", state: state === "running" ? "trying" : "failed" }] })
    render(<KernelPage />)
    fireEvent.click(await screen.findByRole("button", { name: button }))
    await waitFor(() => expect(fns.endKernelTrial).toHaveBeenCalledWith(keep))
  })

  it("GIVEN a change being applied: WHEN it is undone -> THEN the reason is said", async () => {
    vi.useFakeTimers()
    fns.getKernel.mockResolvedValueOnce({ ...base, flags: [{ flag: "a=1", state: "active" }] }).mockResolvedValue({ ...base, error: "update-grub: no space left" })
    fns.setKernelFlag.mockResolvedValue({ ...base, applying: true })
    render(<KernelPage />)
    await act(() => vi.advanceTimersByTimeAsync(0))
    click("Remove a=1")
    await act(() => vi.advanceTimersByTimeAsync(0))
    expect(within(screen.getByTestId("kernel-summary")).getByText("Applying")).toBeTruthy()
    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(toast.error).toHaveBeenCalledWith("The change was undone", "update-grub: no space left")
    expect(screen.getByTestId("kernel-error").textContent).toContain("no space left")
  })

  it("GIVEN the router with a trial waiting: WHEN restarted -> THEN it warns, restarts that machine and follows it back", async () => {
    vi.useFakeTimers()
    fns.getKernel.mockResolvedValue({ ...base, restart: true, trial: { state: "waiting" }, flags: [{ flag: "a=1", state: "trial" }] })
    render(<KernelPage />)
    await act(() => vi.advanceTimersByTimeAsync(0))
    click("Restart the machine")
    const dialog = screen.getByTestId("updates-confirm")
    expect(dialog.textContent).toMatch(/internet stops for the whole house.*trial start/)
    fireEvent.click(within(dialog).getByRole("button", { name: "Restart the machine" }))
    await act(() => vi.advanceTimersByTimeAsync(0))
    expect(fns.powerInstance).toHaveBeenCalledWith("opi5", "reboot")
    fns.getKernel.mockRejectedValueOnce(new Error("down")).mockResolvedValue({ ...base, trial: { state: "running" }, flags: [{ flag: "a=1", state: "trying" }] })
    await act(() => vi.advanceTimersByTimeAsync(6000))
    expect(toast.success).toHaveBeenCalledWith("The machine is back")
    expect(screen.getByRole("button", { name: "Keep" })).toBeTruthy()
  })
})
