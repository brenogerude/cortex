import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { ServicesData, SystemService } from "@/lib/types"

const getServices = vi.fn()
const serviceAction = vi.fn()
const createService = vi.fn()
const deleteService = vi.fn()
vi.mock("@/lib/api", () => ({
  getServices: () => getServices(),
  serviceAction: (...a: unknown[]) => serviceAction(...a),
  createService: (...a: unknown[]) => createService(...a),
  deleteService: (...a: unknown[]) => deleteService(...a),
  getServiceDetail: vi.fn().mockResolvedValue({ name: "x", status: "", unitText: "" }),
  ServicesError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { ServicesPage } from "./services-page"

const renderPage = (path = "/control-panel/services") =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <ServicesPage />
    </MemoryRouter>,
  )

function svc(over: Partial<SystemService>): SystemService {
  return {
    name: "x", description: "", load: "loaded", active: "inactive", sub: "dead", unitFile: "disabled",
    template: false, custom: false, managed: false, protected: "", ...over,
  }
}

const data: ServicesData = {
  unitDir: "/etc/systemd/system",
  services: [
    svc({ name: "cortex-core", description: "Cortex core", active: "active", sub: "running", unitFile: "enabled", custom: true, protected: "it is Cortex itself" }),
    svc({ name: "cortex-networkd", description: "Cortex network daemon", unitFile: "enabled", custom: true }),
    svc({ name: "docker", description: "Docker Application Container Engine", active: "active", sub: "running", unitFile: "enabled" }),
    svc({ name: "nmbd", description: "Samba NMB Daemon" }),
    svc({ name: "photo-sync", description: "Photo library sync", custom: true }),
    svc({ name: "ssh", description: "OpenBSD Secure Shell server", active: "active", sub: "running", unitFile: "enabled", protected: "the NAS needs it to stay reachable and running" }),
  ],
}

function row(name: string) {
  return screen.getAllByTestId("service-row").find((r) => r.textContent?.includes(name))!
}

describe("ServicesPage", () => {
  beforeEach(() => {
    getServices.mockReset().mockResolvedValue(data)
    serviceAction.mockReset().mockResolvedValue(data)
    createService.mockReset().mockResolvedValue(data)
    deleteService.mockReset().mockResolvedValue(data)
  })

  it("GIVEN the NAS units: WHEN loaded -> THEN one row each and a summary", async () => {
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(6))
    const sum = screen.getByTestId("services-summary").textContent
    expect(sum).toContain("Running3of 6 services")
    expect(sum).toContain("Added here3")
    expect(screen.queryByLabelText("Actions of docker")).toBeNull()
  })

  const lockCases = [
    { given: "ssh", name: "ssh", stop: true, remove: false },
    { given: "Cortex", name: "cortex-core", stop: true, remove: false },
    { given: "docker (package unit)", name: "docker", stop: false, remove: false },
  ]
  it.each(lockCases)("GIVEN $given: WHEN its sheet opens -> THEN Stop sits in the danger zone, disabled: $stop, remove offered: $remove", async ({ name, stop, remove }) => {
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(6))
    fireEvent.click(within(row(name)).getByLabelText(`Show details of ${name}`))
    const danger = await screen.findByTestId("service-danger")
    expect((within(danger).getByLabelText(`Stop ${name}`) as HTMLButtonElement).disabled).toBe(stop)
    expect(screen.queryByLabelText(`Remove ${name}`) !== null).toBe(remove)
  })

  const actionCases = [
    { given: "a stopped unit", when: "Start is clicked", label: "Start nmbd", confirm: null, want: ["nmbd", "start"] },
    { given: "a running unit", when: "Stop is confirmed", label: "Stop docker", confirm: "Stop", want: ["docker", "stop"] },
    { given: "a running unit", when: "Restart is confirmed", label: "Restart docker", confirm: "Restart", want: ["docker", "restart"] },
  ]
  it.each(actionCases)("GIVEN $given: WHEN $when -> THEN the action is sent", async ({ label, confirm, want }) => {
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(6))
    fireEvent.click(screen.getByLabelText(`Show details of ${want[0]}`))
    fireEvent.click(await screen.findByLabelText(label))
    if (confirm) {
      expect(serviceAction).not.toHaveBeenCalled()
      fireEvent.click(within(await screen.findByTestId("service-confirm")).getByRole("button", { name: confirm }))
    }
    await waitFor(() => expect(serviceAction).toHaveBeenCalledWith(...want))
  })

  it("GIVEN an admin unit: WHEN removal is confirmed -> THEN delete is sent", async () => {
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(6))
    fireEvent.click(screen.getByLabelText("Show details of photo-sync"))
    fireEvent.click(within(await screen.findByTestId("service-danger")).getByLabelText("Remove photo-sync"))
    fireEvent.click(within(await screen.findByTestId("service-confirm")).getByRole("button", { name: "Remove service" }))
    await waitFor(() => expect(deleteService).toHaveBeenCalledWith("photo-sync"))
  })

  const many: ServicesData = { unitDir: "/etc/systemd/system", services: Array.from({ length: 23 }, (_, i) => svc({ name: `unit-${String(i).padStart(2, "0")}` })) }
  const pageCases = [
    { given: "23 units", when: "first shown", next: 0, rows: 10, range: "1-10 of 23", first: "unit-00" },
    { given: "23 units", when: "next is clicked twice", next: 2, rows: 3, range: "21-23 of 23", first: "unit-20" },
  ]
  it.each(pageCases)("GIVEN $given: WHEN $when -> THEN $rows rows, $range", async ({ next, rows, range, first }) => {
    getServices.mockResolvedValue(many)
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(10))
    for (let i = 0; i < next; i++) fireEvent.click(screen.getByLabelText("Next page"))
    expect(screen.getAllByTestId("service-row")).toHaveLength(rows)
    expect(screen.getAllByTestId("service-row")[0].textContent).toContain(first)
    expect(screen.getByTestId("services-pager").textContent).toContain(range)
  })

  it("GIVEN page 3 of 23 units: WHEN a search is typed -> THEN it goes back to page one", async () => {
    getServices.mockResolvedValue(many)
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(10))
    fireEvent.click(screen.getByLabelText("Next page"))
    fireEvent.click(screen.getByLabelText("Next page"))
    fireEvent.change(screen.getByLabelText("Search services"), { target: { value: "unit-1" } })
    expect(screen.getAllByTestId("service-row")).toHaveLength(10)
    expect(screen.getAllByTestId("service-row")[0].textContent).toContain("unit-10")
    expect(screen.queryByTestId("services-pager")).toBeNull()
  })

  it("GIVEN a search: WHEN typed -> THEN only matching rows remain", async () => {
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(6))
    fireEvent.change(screen.getByLabelText("Search services"), { target: { value: "samba" } })
    expect(screen.getAllByTestId("service-row")).toHaveLength(1)
  })

  it("GIVEN the register form: WHEN filled and submitted -> THEN the spec is sent", async () => {
    renderPage()
    await waitFor(() => expect(screen.getAllByTestId("service-row")).toHaveLength(6))
    fireEvent.click(screen.getByRole("button", { name: /Register/ }))
    const dlg = screen.getByTestId("service-create")
    fireEvent.change(within(dlg).getByLabelText("Service name"), { target: { value: "media-index" } })
    fireEvent.change(within(dlg).getByLabelText("Command"), { target: { value: "/usr/bin/python3 /opt/i/run.py" } })
    fireEvent.change(within(dlg).getByLabelText("Run as user"), { target: { value: "manager" } })
    fireEvent.click(within(dlg).getByRole("button", { name: "Register" }))
    await waitFor(() =>
      expect(createService).toHaveBeenCalledWith(
        expect.objectContaining({ name: "media-index", execStart: "/usr/bin/python3 /opt/i/run.py", user: "manager", enable: true, start: true }),
      ),
    )
  })

  it("GIVEN a link to the Cortex tab: WHEN opened -> THEN only Cortex's own units are listed, with the hint", async () => {
    renderPage("/control-panel/services?filter=cortex")
    await waitFor(() => expect(screen.getAllByTestId("service-row").length).toBe(2))
    expect(screen.getAllByTestId("service-row").map((r) => r.textContent ?? "").every((t) => t.includes("cortex-"))).toBe(true)
    expect(screen.getByTestId("cortex-tab-hint")).toBeTruthy()
    expect(screen.getByRole("button", { name: /^Cortex/ }).getAttribute("aria-pressed")).toBe("true")
  })
})
