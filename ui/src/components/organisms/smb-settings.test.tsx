import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { SmbStatus } from "@/lib/types"

const smbService = vi.fn()
const setSmbGlobal = vi.fn()
vi.mock("@/lib/api", () => ({
  getSmb: vi.fn(),
  smbService: (...a: unknown[]) => smbService(...a),
  setSmbGlobal: (...a: unknown[]) => setSmbGlobal(...a),
  SmbError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { SmbPanel } from "./smb-settings"

function status(over: Partial<SmbStatus> = {}): SmbStatus {
  return {
    installed: true, running: true, enabled: true, configPath: "/etc/samba/smb.conf", error: "",
    units: [
      { name: "smbd", load: "loaded", active: "active", sub: "running", unitFile: "enabled", since: "Sat" },
      { name: "nmbd", load: "loaded", active: "active", sub: "running", unitFile: "enabled", since: "Sat" },
    ],
    global: { workgroup: "", netbiosName: "", serverString: "", minProtocol: "SMB2", encryption: "", guestAccess: true },
    defaults: { workgroup: "WORKGROUP", netbiosName: "NAS", serverString: "Samba 4.19.5", minProtocol: "SMB2_02", encryption: "default", guestAccess: false },
    shares: ["Documents", "Media"],
    ...over,
  }
}

const noop = () => {}

describe("SmbPanel", () => {
  beforeEach(() => {
    smbService.mockReset().mockResolvedValue(status())
    setSmbGlobal.mockReset().mockResolvedValue(status())
  })

  const unit = (name: "smbd" | "nmbd", active: string, unitFile: string) => ({
    name, load: "loaded", active, sub: active === "active" ? "running" : "dead", unitFile, since: "Sat",
  })

  const renderCases = [
    {
      given: "both daemons running and enabled",
      st: status(),
      present: ["Restart smbd", "Stop smbd", "Disable at boot smbd", "Restart nmbd", "Stop nmbd", "Disable at boot nmbd"],
      absent: ["Start smbd", "Start nmbd"],
    },
    {
      given: "smbd running, nmbd stopped and disabled",
      st: status({ units: [unit("smbd", "active", "enabled"), unit("nmbd", "inactive", "disabled")] }),
      present: ["Stop smbd", "Start nmbd", "Enable at boot nmbd", "Disable at boot smbd"],
      absent: ["Start smbd", "Stop nmbd", "Disable at boot nmbd"],
    },
  ]
  it.each(renderCases)("GIVEN $given: WHEN each daemon's details open -> THEN its sheet offers its own controls, Stop in the danger zone", async ({ st, present, absent }) => {
    for (const d of ["smbd", "nmbd"]) {
      render(<SmbPanel st={st} onStatus={noop} onRefresh={noop} refreshing={false} />)
      expect(screen.queryByLabelText(`Actions of ${d}`)).toBeNull()
      fireEvent.click(screen.getByLabelText(`Show details of ${d}`))
      await screen.findByTestId(`daemon-details-${d}`)
      for (const name of present.filter((n) => n.endsWith(d))) expect(screen.getByRole("button", { name })).toBeDefined()
      for (const name of absent.filter((n) => n.endsWith(d))) expect(screen.queryByRole("button", { name })).toBeNull()
      const danger = screen.queryByTestId(`daemon-danger-${d}`)
      if (present.includes(`Stop ${d}`)) expect(within(danger!).getByLabelText(`Stop ${d}`)).toBeDefined()
      else expect(danger).toBeNull()
      expect(screen.getByTestId("smb-shares").textContent).toContain("Shares2")
      expect(screen.getByLabelText("Workgroup").getAttribute("placeholder")).toBe("WORKGROUP")
      cleanup()
    }
  })

  it("GIVEN samba is not installed: WHEN rendered -> THEN no controls, only a notice", () => {
    render(<SmbPanel st={status({ installed: false, running: false })} onStatus={noop} onRefresh={noop} refreshing={false} />)
    expect(screen.getByTestId("smb-not-installed")).toBeDefined()
    expect(screen.queryByRole("button", { name: "Stop smbd" })).toBeNull()
  })

  const stopped = status({ units: [unit("smbd", "inactive", "disabled"), unit("nmbd", "inactive", "disabled")] })
  const actionCases = [
    { given: "running daemons", when: "Stop smbd is confirmed", st: status(), click: "Stop smbd", confirm: "Stop smbd", unit: "smbd", action: "stop" },
    { given: "running daemons", when: "Restart smbd is confirmed", st: status(), click: "Restart smbd", confirm: "Restart smbd", unit: "smbd", action: "restart" },
    { given: "running daemons", when: "Stop nmbd is confirmed", st: status(), click: "Stop nmbd", confirm: "Stop nmbd", unit: "nmbd", action: "stop" },
    { given: "running daemons", when: "Restart nmbd is clicked", st: status(), click: "Restart nmbd", confirm: "", unit: "nmbd", action: "restart" },
    { given: "stopped daemons", when: "Start nmbd is clicked", st: stopped, click: "Start nmbd", confirm: "", unit: "nmbd", action: "start" },
    { given: "disabled daemons", when: "Enable at boot smbd is clicked", st: stopped, click: "Enable at boot smbd", confirm: "", unit: "smbd", action: "enable" },
  ]
  it.each(actionCases)("GIVEN $given: WHEN $when -> THEN only $unit gets $action", async ({ st, click, confirm, unit, action }) => {
    render(<SmbPanel st={st} onStatus={noop} onRefresh={noop} refreshing={false} />)
    fireEvent.click(screen.getByLabelText(`Show details of ${unit}`))
    fireEvent.click(await screen.findByRole("button", { name: click }))
    if (confirm) {
      expect(smbService).not.toHaveBeenCalled()
      fireEvent.click(screen.getAllByRole("button", { name: confirm }).at(-1)!)
    }
    await waitFor(() => expect(smbService).toHaveBeenCalledWith(unit, action))
    expect(smbService).toHaveBeenCalledTimes(1)
  })

  it("GIVEN running daemons: WHEN Stop smbd is cancelled -> THEN nothing is requested", async () => {
    render(<SmbPanel st={status()} onStatus={noop} onRefresh={noop} refreshing={false} />)
    fireEvent.click(screen.getByLabelText("Show details of smbd"))
    fireEvent.click(await screen.findByRole("button", { name: "Stop smbd" }))
    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }))
    expect(smbService).not.toHaveBeenCalled()
  })

  const saveCases = [
    { given: "the NAS settings", when: "workgroup is typed", field: "Workgroup", value: " HOME ", want: { workgroup: "HOME", minProtocol: "SMB2", guestAccess: true } },
    { given: "the NAS settings", when: "the NetBIOS name is typed", field: "NetBIOS name", value: "NAS2", want: { netbiosName: "NAS2" } },
  ]
  it.each(saveCases)("GIVEN $given: WHEN $when and saved -> THEN only [global] values are sent", async ({ field, value, want }) => {
    render(<SmbPanel st={status()} onStatus={noop} onRefresh={noop} refreshing={false} />)
    expect((screen.getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(screen.getByLabelText(field), { target: { value } })
    fireEvent.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => expect(setSmbGlobal).toHaveBeenCalledWith(expect.objectContaining(want)))
  })
})
