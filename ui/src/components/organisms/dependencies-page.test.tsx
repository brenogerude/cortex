import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Dependency, DepsData } from "@/lib/types"

const getDeps = vi.fn()
const installDeps = vi.fn()
const uninstallDeps = vi.fn()
const dismissDepsJob = vi.fn()
vi.mock("@/lib/api", () => ({
  getDeps: () => getDeps(),
  installDeps: (...a: unknown[]) => installDeps(...a),
  uninstallDeps: (...a: unknown[]) => uninstallDeps(...a),
  dismissDepsJob: (...a: unknown[]) => dismissDepsJob(...a),
  DepsError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { DependenciesPage } from "./dependencies-page"

function dep(over: Partial<Dependency>): Dependency {
  return {
    id: "x", name: "x", group: "network", uses: ["network"], role: "role", note: "", required: false, packages: ["x"], binary: "x", binaryPath: "",
    state: "missing", package: "", version: "", canInstall: true, canReinstall: false, canUninstall: false, ...over,
  }
}

const base: DepsData = {
  system: "Ubuntu 24.04.5 LTS", arch: "arm64", modules: ["network"],
  items: [
    dep({ id: "iproute2", name: "iproute2", group: "core", uses: ["core", "network"], required: true, state: "installed", package: "iproute2", version: "6.1.0", binaryPath: "/usr/sbin/ip", canInstall: false, canReinstall: true }),
    dep({ id: "hdparm", name: "hdparm", group: "core", uses: ["core", "storage"], required: true, state: "broken", package: "hdparm", version: "9.65" }),
    dep({ id: "dnsmasq", name: "dnsmasq", packages: ["dnsmasq-base", "dnsmasq"], note: "Installs dnsmasq-base" }),
    dep({ id: "bridge-utils", name: "bridge-utils", packages: ["bridge-utils"] }),
    dep({ id: "samba", name: "Samba", group: "leftover", uses: ["storage"], state: "installed", package: "samba", version: "4.19", canInstall: false, canUninstall: true }),
    dep({ id: "docker", name: "Docker", group: "leftover", uses: ["network", "containers"], state: "installed", package: "docker-ce", version: "29", canInstall: false, canUninstall: true }),
  ],
}

const running: DepsData = {
  ...base,
  items: base.items.map((d) => ({ ...d, canInstall: false, canReinstall: false, canUninstall: false })),
  job: { id: 1, action: "install", packages: ["dnsmasq-base"], state: "running", log: ["$ apt-get update", "Hit:1 noble InRelease"], started: new Date().toISOString(), finished: "", error: "" },
}

describe("DependenciesPage", () => {
  beforeEach(() => {
    getDeps.mockReset()
    installDeps.mockReset()
    uninstallDeps.mockReset()
    dismissDepsJob.mockReset()
  })

  const blocks = () => screen.getAllByTestId(/^group-/).map((e) => e.dataset.testid)
  const loadCases = [
    { given: "the master running the network module", when: "loaded", then: "core, network and leftover blocks, in order, with the summary", data: base,
      check: () => {
        expect(blocks()).toEqual(["group-core", "group-network", "group-leftover"])
        expect(screen.getAllByTestId("dep-row")).toHaveLength(6)
        const sum = screen.getByTestId("deps-summary").textContent
        for (const t of ["Installed1 of 4", "Required missing1", "Left over2", "arm64Ubuntu 24.04.5 LTS"]) expect(sum).toContain(t)
        expect(screen.getByText("Installs dnsmasq-base")).toBeTruthy()
        fireEvent.click(screen.getByLabelText("Show details of hdparm"))
        expect(within(screen.getByTestId("dep-actions")).getByText("Repair")).toBeTruthy()
        fireEvent.click(screen.getByLabelText("Show details of iproute2"))
        expect(screen.getByLabelText("Reinstall iproute2")).toBeTruthy()
        expect(screen.queryByLabelText("Uninstall iproute2")).toBeNull()
        expect(screen.queryByRole("checkbox")).toBeNull()
      } },
    { given: "leftovers", when: "loaded", then: "each says which module uses it and offers only uninstall", data: base,
      check: () => {
        const left = screen.getByTestId("group-leftover")
        expect(within(left).getAllByTestId("used-by").map((e) => e.textContent)).toEqual([
          "Used by the Storage module, not run here.", "Used by the Network and Containers modules, not run here."])
        expect(within(left).queryByText("Required")).toBeNull()
        expect(within(left).queryByText("Optional")).toBeNull()
        fireEvent.click(within(left).getByLabelText("Show details of Docker"))
        expect(within(screen.getByTestId("dep-danger")).getByLabelText("Uninstall Docker")).toBeTruthy()
        expect(screen.queryByTestId("dep-actions")).toBeNull()
      } },
    { given: "a running job", when: "loaded", then: "its log shows and every action is off", data: running,
      check: () => {
        expect(screen.getByTestId("job-log").textContent).toContain("Hit:1 noble InRelease")
        expect(screen.queryByRole("button", { name: "Install" })).toBeNull()
        expect(screen.queryByLabelText(/^Uninstall /)).toBeNull()
      } },
  ]
  it.each(loadCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ data, check }) => {
    getDeps.mockResolvedValue(data)
    render(<DependenciesPage />)
    await waitFor(() => expect(screen.getAllByTestId("dep-row").length).toBeGreaterThan(0))
    check()
  })

  const actionCases = [
    { given: "two missing network packages", when: "Install missing is confirmed", then: "both ids go out as an install after the apt command shows",
      open: "", click: "Install missing (2)", confirm: "Install", shows: "apt-get install -y --no-install-recommends dnsmasq-base bridge-utils",
      call: () => expect(installDeps).toHaveBeenCalledWith(["dnsmasq", "bridge-utils"], false) },
    { given: "Samba left over", when: "its uninstall is confirmed", then: "it is purged",
      open: "Show details of Samba", click: "Uninstall Samba", confirm: "Uninstall", shows: "apt-get purge -y --auto-remove samba",
      call: () => expect(uninstallDeps).toHaveBeenCalledWith(["samba"]) },
    { given: "two leftovers", when: "Uninstall all is confirmed", then: "both are purged in one job",
      open: "", click: "Uninstall all (2)", confirm: "Uninstall", shows: "apt-get purge -y --auto-remove samba docker-ce",
      call: () => expect(uninstallDeps).toHaveBeenCalledWith(["samba", "docker"]) },
  ]
  it.each(actionCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ open, click, confirm, shows, call }) => {
    getDeps.mockResolvedValue(base)
    installDeps.mockResolvedValue(running)
    uninstallDeps.mockResolvedValue({ ...running, job: { ...running.job!, action: "uninstall" } })
    render(<DependenciesPage />)
    await screen.findAllByTestId("dep-row")
    if (open) fireEvent.click(screen.getByLabelText(open))
    fireEvent.click(screen.queryByLabelText(click) ?? screen.getByText(click))
    const dialog = await screen.findByTestId("deps-confirm")
    expect(dialog.textContent).toContain(shows)
    fireEvent.click(within(dialog).getByRole("button", { name: confirm }))
    await waitFor(call)
    expect(await screen.findByTestId("job-panel")).toBeTruthy()
  })

  it("GIVEN iproute2 installed: WHEN reinstall is confirmed -> THEN it is sent as a reinstall", async () => {
    getDeps.mockResolvedValue(base)
    installDeps.mockResolvedValue(running)
    render(<DependenciesPage />)
    fireEvent.click(await screen.findByLabelText("Show details of iproute2"))
    fireEvent.click(screen.getByLabelText("Reinstall iproute2"))
    const dialog = await screen.findByTestId("deps-confirm")
    expect(dialog.textContent).toContain("--reinstall iproute2")
    fireEvent.click(within(dialog).getByRole("button", { name: "Reinstall" }))
    await waitFor(() => expect(installDeps).toHaveBeenCalledWith(["iproute2"], true))
  })

  const done: DepsData = {
    ...base,
    items: base.items.map((d) => (d.id === "dnsmasq" ? { ...d, state: "installed", package: "dnsmasq-base", version: "2.91", canInstall: false, canReinstall: true } : d)),
    job: { ...running.job!, state: "ok", finished: new Date().toISOString(), log: [...running.job!.log, "Setting up dnsmasq-base (2.91) ..."] },
  }

  it("GIVEN a running job: WHEN apt finishes -> THEN polling stops, the badge flips to Installed and the job can be dismissed", async () => {
    getDeps.mockResolvedValueOnce(running).mockResolvedValue(done)
    dismissDepsJob.mockResolvedValue({ ...done, job: undefined })
    render(<DependenciesPage />)
    expect(await screen.findByText("Running")).toBeTruthy()
    expect(await screen.findByText("Done", {}, { timeout: 3000 })).toBeTruthy()
    const calls = getDeps.mock.calls.length
    const row = screen.getByText("dnsmasq").closest("li")!
    expect(within(row).getAllByText("Installed").length).toBeGreaterThan(0)
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }))
    await waitFor(() => expect(screen.queryByTestId("job-panel")).toBeNull())
    expect(dismissDepsJob).toHaveBeenCalledWith(1)
    await new Promise((r) => setTimeout(r, 1200))
    expect(getDeps.mock.calls.length).toBe(calls)
  })

  it("GIVEN a running job: WHEN a poll fails -> THEN the page says so and recovers on the next good read", async () => {
    getDeps.mockResolvedValueOnce(running).mockRejectedValueOnce(new Error("GET /api/deps: 502")).mockResolvedValue(done)
    render(<DependenciesPage />)
    expect(await screen.findByText(/Lost contact with the server/, {}, { timeout: 3000 })).toBeTruthy()
    expect(await screen.findByText("Done", {}, { timeout: 4000 })).toBeTruthy()
    expect(screen.queryByText(/Lost contact/)).toBeNull()
  }, 10000)
})
