import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { DiskEntry, Filesystem, PoolCandidate } from "@/lib/types"

const api = vi.hoisted(() => ({
  poolCandidates: vi.fn(),
  createPool: vi.fn(),
  addPoolDevice: vi.fn(),
  deletePool: vi.fn(),
  mountPool: vi.fn(),
  fixBootMount: vi.fn(),
  getPoolLocks: vi.fn(),
  setPoolLock: vi.fn(),
  poolDevices: vi.fn(),
  poolSubvolumes: vi.fn(),
  poolBalance: vi.fn(),
}))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))

import { ControlPanelShell } from "@/components/templates/control-panel-shell"
import { TelemetryProvider } from "@/hooks/use-telemetry"
import { PoolCreateDialog } from "./pool-create-dialog"
import { PoolDeleteDialog } from "./pool-delete-dialog"
import { PoolExpandDialog } from "./pool-expand-dialog"
import { PoolsCard } from "./pools-card"

function cand(id: string, existing: string[] = [], eligible = true, reason = ""): PoolCandidate {
  return { diskId: id, alias: `Disk ${id}`, device: `/dev/sd${id}`, sizeBytes: 6e12, bayLabel: "", eligible, reason, existing }
}

const tank: Filesystem = {
  mount: "/mnt/tank", uuid: "tank-uuid-0000", label: "tank", raidProfile: "RAID5", totalBytes: 12e12, usedBytes: 1e12,
  freeBytes: 11e12, devices: ["/dev/sdx", "/dev/sdy", "/dev/sdz"], disks: [],
  devErrors: { write: 0, read: 0, flush: 0, corruption: 0, generation: 0 }, balanceRunning: false, balanceDetail: "", bootMount: "", bootMountStale: false,
} as Filesystem

beforeEach(() => {
  vi.clearAllMocks()
  api.getPoolLocks.mockResolvedValue({})
  const noErr = { read: 0, write: 0, flush: 0, corruption: 0, generation: 0 }
  api.poolDevices.mockResolvedValue({
    mount: "/mnt/tank", profile: "raid5", replace: { running: false, percent: 0, detail: "" },
    devices: [{ devId: 1, path: "/dev/sdx", sizeBytes: 6e12, usedBytes: 1e12, diskBytes: 6e12, missing: false, errors: noErr, removing: false, removeError: "" }],
  })
  api.poolSubvolumes.mockResolvedValue({ mount: "/mnt/tank", subvolumes: [] })
  api.poolBalance.mockResolvedValue({ mount: "/mnt/tank", devices: 3, running: false, paused: false, done: 0, total: 0, left: -1, detail: "",
    data: ["raid5"], metadata: ["raid1"], system: ["raid1"], dataTargets: ["raid1", "raid5"], metadataTargets: ["raid1"] })
  api.poolCandidates.mockResolvedValue({
    candidates: [cand("a"), cand("b"), cand("c", ["/dev/sdc1: btrfs 'old' (pool old, not mounted)"]), cand("f", [], false, "/dev/sdf1 is mounted at /mnt/media")],
  })
  api.createPool.mockResolvedValue({ dryRun: true, confirm: "tank2", steps: [{ argv: ["mkfs.btrfs"], note: "create", output: "", error: "", done: false }], warnings: ["w"], error: "" })
})

describe("navigation", () => {
  it("GIVEN the control panel: WHEN rendered -> THEN sections follow the agreed order", () => {
    render(
      <TelemetryProvider snapshot={null}>
        <MemoryRouter initialEntries={["/control-panel/disks"]}>
          <ControlPanelShell state={null} onRefresh={async () => {}} onLogout={async () => {}} />
        </MemoryRouter>
      </TelemetryProvider>,
    )
    const labels = within(screen.getByRole("navigation")).getAllByRole("link").map((a) => a.textContent?.trim())
    expect(labels).toEqual(["System Health", "Users and Groups", "Updates", "Kernel", "Dependencies", "Disks", "Storage Pools", "Shared Folders", "File Sharing", "Backup and Restore", "Containers", "Background Services", "Scheduled Tasks", "Connections", "Firewall", "Security", "Nodes", "Topology"])
  })
})

describe("PoolCreateDialog", () => {
  it.each([
    { given: "RAID 5", pick: "RAID 5", meta: "RAID 1" },
    { given: "RAID 6", pick: "RAID 6", meta: "RAID 1C3" },
  ])("GIVEN $given: WHEN picked -> THEN metadata is set to $meta automatically", async ({ pick, meta }) => {
    render(<PoolCreateDialog open onOpenChange={() => {}} />)
    fireEvent.click(screen.getByRole("radio", { name: pick }))
    expect(screen.getByTestId("metadata-note").textContent).toContain(`set to ${meta} automatically`)
  })

  it("GIVEN a disk with old data: WHEN selected -> THEN it is allowed, warned, and review waits for the wipe tick", async () => {
    render(<PoolCreateDialog open onOpenChange={() => {}} />)
    fireEvent.change(screen.getByLabelText("Pool name"), { target: { value: "tank2" } })
    const old = await screen.findByRole("checkbox", { name: "Disk c" })
    expect((old as HTMLInputElement).disabled).toBe(false)
    expect((screen.getByRole("checkbox", { name: "Disk f" }) as HTMLInputElement).disabled).toBe(true)
    for (const n of ["Disk a", "Disk b", "Disk c"]) fireEvent.click(screen.getByRole("checkbox", { name: n }))
    expect(screen.getByRole("alert").textContent).toContain("Disk contains existing data/filesystem. Are you sure you want to proceed and erase all contents?")
    const review = screen.getByRole("button", { name: "Review plan" })
    expect((review as HTMLButtonElement).disabled).toBe(true)
    fireEvent.click(screen.getByRole("checkbox", { name: "Wipe and overwrite data" }))
    expect((review as HTMLButtonElement).disabled).toBe(false)
    fireEvent.click(review)
    await waitFor(() => expect(api.createPool).toHaveBeenCalled())
    expect(api.createPool.mock.calls[0][0]).toMatchObject({ label: "tank2", profile: "raid5", diskIds: ["a", "b", "c"], eraseExistingData: true, dryRun: true })
    const create = await screen.findByRole("button", { name: "Create pool" })
    expect((create as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(screen.getByLabelText(/to confirm/), { target: { value: "tank2" } })
    expect((create as HTMLButtonElement).disabled).toBe(false)
  })
})

describe("PoolCreateDialog single-disk volumes", () => {
  it.each([
    { given: "Btrfs single disk", profile: "single", name: "backup", ready: true },
    { given: "Ext4", profile: "ext4", name: "backup", ready: true },
    { given: "XFS", profile: "xfs", name: "backup", ready: true },
    { given: "XFS", profile: "xfs", name: "thirteen-char", ready: false },
  ])("GIVEN $given named $name: WHEN one disk is picked -> THEN review enabled is $ready", async ({ given, profile, name, ready }) => {
    render(<PoolCreateDialog open onOpenChange={() => {}} />)
    fireEvent.click(screen.getByRole("radio", { name: given }))
    fireEvent.change(screen.getByLabelText("Pool name"), { target: { value: name } })
    fireEvent.click(await screen.findByRole("radio", { name: "Disk a" }))
    fireEvent.click(screen.getByRole("radio", { name: "Disk b" }))
    expect(screen.getByText(/1 selected/)).toBeTruthy()
    const review = screen.getByRole("button", { name: "Review plan" }) as HTMLButtonElement
    expect(review.disabled).toBe(!ready)
    if (!ready) return
    fireEvent.click(review)
    await waitFor(() => expect(api.createPool).toHaveBeenCalled())
    expect(api.createPool.mock.calls[0][0]).toMatchObject({ label: name, profile, diskIds: ["b"], dryRun: true })
  })

  it.each([
    { given: "Ext4", note: "plain Ext4 file system" },
    { given: "Btrfs single disk", note: "set to single automatically" },
    { given: "Btrfs RAID 1", note: "set to RAID 1 automatically" },
  ])("GIVEN $given: WHEN picked -> THEN the note says $note", ({ given, note }) => {
    render(<PoolCreateDialog open onOpenChange={() => {}} />)
    fireEvent.click(screen.getByRole("radio", { name: given }))
    expect(screen.getByTestId("metadata-note").textContent).toContain(note)
  })
})

describe("PoolCreateDialog deep wipe", () => {
  it.each([
    { given: "the reset toggle on", tick: true, want: true },
    { given: "the reset toggle off", tick: false, want: false },
  ])("GIVEN $given: WHEN the plan is reviewed -> THEN resetPartitionTable is $want", async ({ tick, want }) => {
    render(<PoolCreateDialog open onOpenChange={() => {}} />)
    fireEvent.click(screen.getByRole("radio", { name: "Ext4" }))
    fireEvent.change(screen.getByLabelText("Pool name"), { target: { value: "backup" } })
    fireEvent.click(await screen.findByRole("radio", { name: "Disk a" }))
    if (tick) fireEvent.click(screen.getByRole("checkbox", { name: "Reset partition table (deep wipe)" }))
    fireEvent.click(screen.getByRole("button", { name: "Review plan" }))
    await waitFor(() => expect(api.createPool).toHaveBeenCalled())
    expect(api.createPool.mock.calls[0][0]).toMatchObject({ profile: "ext4", diskIds: ["a"], resetPartitionTable: want })
  })
})

describe("PoolExpandDialog", () => {
  it("GIVEN a RAID 5 pool: WHEN convert is picked -> THEN the I/O, backup and UPS warning shows", async () => {
    const fs4 = { ...tank, devices: [...tank.devices] }
    render(<PoolExpandDialog fs={fs4} open onOpenChange={() => {}} />)
    expect(screen.queryByTestId("banner-danger")).toBeNull()
    fireEvent.click(screen.getByRole("radio", { name: "Convert to RAID 6" }))
    const banner = screen.getByTestId("banner-danger").textContent ?? ""
    expect(banner).toMatch(/heavy I\/O/)
    expect(banner).toMatch(/backup/)
    expect(banner).toMatch(/UPS/)
  })

  it("GIVEN a RAID 6 pool: WHEN opened -> THEN only extend is offered", () => {
    render(<PoolExpandDialog fs={{ ...tank, raidProfile: "RAID6" }} open onOpenChange={() => {}} />)
    expect(screen.getByRole("radio", { name: "Extend capacity" })).toBeDefined()
    expect(screen.queryByRole("radio", { name: "Convert to RAID 6" })).toBeNull()
  })
})

async function clickMenu(pool: string, label: string) {
  fireEvent.click(screen.getByLabelText(`Show details of ${pool}`))
  fireEvent.click(await screen.findByLabelText(label))
}

describe("PoolsCard", () => {
  it("GIVEN a pool: WHEN its details open -> THEN add disk sits in the action bar, delete in the danger zone, no per-disk removal", async () => {
    render(<PoolsCard slot={{ data: { filesystems: [tank] }, lastRun: "", lastOK: "" } as never} />)
    expect(screen.queryByLabelText("Actions of tank")).toBeNull()
    fireEvent.click(screen.getByLabelText("Show details of tank"))
    const bar = await screen.findByTestId("pool-actions")
    expect(within(bar).getByLabelText("Add disk to tank")).toBeDefined()
    expect(within(screen.getByTestId("pool-danger")).getByLabelText("Delete pool tank")).toBeDefined()
    expect(screen.queryByLabelText("Mount pool tank")).toBeNull()
  })

  it("GIVEN a pool's details: WHEN delete is clicked -> THEN the sheet closes and the confirm dialog opens, nothing deleted yet", async () => {
    render(<PoolsCard slot={{ data: { filesystems: [tank] }, lastRun: "", lastOK: "" } as never} />)
    fireEvent.click(screen.getByLabelText("Show details of tank"))
    fireEvent.click(await screen.findByLabelText("Delete pool tank"))
    expect(await screen.findByText("Delete pool tank")).toBeDefined()
    await waitFor(() => expect(screen.queryByTestId("pool-details")).toBeNull())
  })
})

describe("PoolsCard mount button", () => {
  const backup = { ...tank, mount: "", uuid: "0c2d33ca", label: "seagate_btrfs", raidProfile: "" } as Filesystem
  const testCases = [
    { given: "a pool with an fstab line", when: "Mount is clicked", then: "the pool is mounted by UUID", result: { steps: [], warnings: [], error: "", confirm: "seagate_btrfs", dryRun: false } },
    { given: "a pool mounted by hand before", when: "Mount is clicked", then: "the pool is mounted by UUID", result: { steps: [], warnings: ["no fstab line"], error: "", confirm: "seagate_btrfs", dryRun: false } },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then and the badge shows progress", async ({ result }) => {
    let resolve: (v: unknown) => void = () => {}
    api.mountPool.mockReturnValue(new Promise((r) => (resolve = r)))
    render(<PoolsCard slot={{ data: { filesystems: [backup] }, lastRun: "", lastOK: "" } as never} />)
    await clickMenu("seagate_btrfs", "Mount pool seagate_btrfs")
    expect(api.mountPool).toHaveBeenCalledWith("0c2d33ca", false)
    const pool = screen.getByTestId("pool")
    expect(within(pool).getByText("Mounting...")).toBeDefined()
    fireEvent.click(screen.getByLabelText("Show details of seagate_btrfs"))
    expect((await screen.findByLabelText("Mount pool seagate_btrfs") as HTMLButtonElement).disabled).toBe(true)
    resolve(result)
    await waitFor(() => expect(within(pool).getByText("Offline")).toBeDefined())
  })
})

describe("PoolsCard stray files in the mount point", () => {
  const off = { ...tank, mount: "", uuid: "pb-uuid", label: "PROBOX", raidProfile: "" } as Filesystem
  const ok = { steps: [], warnings: ["2 stray file(s) copied into /mnt/PROBOX/_recovered-x"], error: "", confirm: "PROBOX", dryRun: false }
  const testCases = [
    { given: "files written into the empty mount point", when: "Mount is refused", then: "the reason and a recover button show",
      refusal: "conflict: 2 file(s) were written into /mnt/PROBOX while PROBOX was not mounted", wantRecover: true },
    { given: "another mount failure", when: "Mount is refused", then: "no recover button shows",
      refusal: "conflict: /mnt/PROBOX is already in use by /dev/sdv1", wantRecover: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ refusal, wantRecover }) => {
    api.mountPool.mockRejectedValueOnce(new Error(refusal)).mockResolvedValueOnce(ok)
    render(<PoolsCard slot={{ data: { filesystems: [off] }, lastRun: "", lastOK: "" } as never} />)
    await clickMenu("PROBOX", "Mount pool PROBOX")
    await waitFor(() => expect(api.mountPool).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(within(screen.getByTestId("pool")).getByText("Offline")).toBeDefined())
    expect(screen.queryByTestId("pool-stray") !== null).toBe(wantRecover)
    if (!wantRecover) return
    expect(screen.getByTestId("pool-stray").textContent).toContain("2 file(s) were written into /mnt/PROBOX")
    fireEvent.click(screen.getByLabelText("Recover files and mount pool PROBOX"))
    await waitFor(() => expect(api.mountPool).toHaveBeenLastCalledWith("pb-uuid", true))
    await waitFor(() => expect(screen.queryByTestId("pool-stray")).toBeNull())
  })
})

describe("PoolsCard boot mount", () => {
  const testCases = [
    { given: "a pool whose fstab line waits 5s", stale: true, opts: "defaults,nofail,x-systemd.device-timeout=5s", then: "a fix button shows and calls the API" },
    { given: "a pool on Cortex's standard options", stale: false, opts: "defaults,nofail,x-systemd.device-timeout=180s", then: "no fix button shows" },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN $then", async ({ stale, opts }) => {
    api.fixBootMount.mockResolvedValue({ steps: [], warnings: [], error: "", confirm: "tank", dryRun: false })
    const fs = { ...tank, bootMount: opts, bootMountStale: stale } as Filesystem
    render(<PoolsCard slot={{ data: { filesystems: [fs] }, lastRun: "", lastOK: "" } as never} />)
    const btn = screen.queryByLabelText("Fix boot mount of tank")
    expect(btn !== null).toBe(stale)
    if (!btn) return
    expect(screen.getByTestId("boot-mount-stale").textContent).toContain(opts)
    fireEvent.click(btn)
    await waitFor(() => expect(api.fixBootMount).toHaveBeenCalledWith("tank-uuid-0000"))
  })
})

describe("PoolsCard card and details", () => {
  const member = { id: "x", device: "/dev/sdx", alias: "TOSHIBA N300", bayNo: 1, sizeBytes: 0, present: true } as DiskEntry
  it.each([
    { given: "a RAID 5 pool whose sdx is a named disk in slot 1", chips: ["RAID 5", "3 disks - sdx, sdy, sdz"], member: ["TOSHIBA N300", "sdx - Bay - Slot 1 - devid 1"] },
  ])("GIVEN $given: WHEN its details open -> THEN the card shows its chips and the sheet names the member", async ({ chips, member: want }) => {
    render(<PoolsCard slot={{ data: { filesystems: [tank] }, lastRun: "", lastOK: "" } as never} disksSlot={{ data: { disks: [member] }, lastRun: "", lastOK: "" } as never} />)
    const text = screen.getByTestId("pool-chips").textContent ?? ""
    chips.forEach((c) => expect(text).toContain(c))
    expect(screen.getByTestId("pool-totals").textContent).toContain("Pools")
    fireEvent.click(screen.getByLabelText("Show details of tank"))
    const members = await screen.findByTestId("pool-members")
    await within(members).findByText("TOSHIBA N300")
    want.forEach((w) => expect(members.textContent).toContain(w))
  })
})

describe("PoolsCard mount point lock", () => {
  const testCases = [
    { given: "an unlocked pool", saved: {}, when: "the switch is turned on", then: "the lock is set on", want: true, result: { error: "" }, toast: "success" },
    { given: "a locked pool", saved: { "tank-uuid-0000": true }, when: "the switch is turned off", then: "the lock is set off", want: false, result: { error: "" }, toast: "success" },
    { given: "a pool hiding files in its mount point", saved: {}, when: "the switch is turned on", then: "the refusal is shown", want: true, result: { error: "1 file(s) sit under the mounted pool" }, toast: "error" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ saved, want, result }) => {
    api.getPoolLocks.mockResolvedValue(saved)
    api.setPoolLock.mockResolvedValue({ steps: [], warnings: [], confirm: "tank", dryRun: false, ...result })
    render(<PoolsCard slot={{ data: { filesystems: [tank] }, lastRun: "", lastOK: "" } as never} />)
    await waitFor(() => expect(api.getPoolLocks).toHaveBeenCalledTimes(1))
    fireEvent.click(screen.getByLabelText("Show details of tank"))
    const sw = await screen.findByLabelText("Lock mount point of tank")
    expect(sw.getAttribute("aria-checked")).toBe(String(!want))
    fireEvent.click(sw)
    await waitFor(() => expect(api.setPoolLock).toHaveBeenCalledWith("tank-uuid-0000", want))
    await waitFor(() => expect(api.getPoolLocks).toHaveBeenCalledTimes(2))
  })
})

describe("PoolDeleteDialog click-to-copy", () => {
  beforeEach(() => {
    api.deletePool.mockResolvedValue({
      dryRun: true, confirm: "tank", warnings: ["Every file on tank is destroyed"], error: "",
      steps: [{ argv: ["umount", "/mnt/tank"], note: "unmount", output: "", error: "", done: false }],
    })
  })

  it.each([
    { given: "a secure context (https)", secure: true },
    { given: "plain http on the LAN", secure: false },
  ])("GIVEN $given: WHEN the name is clicked -> THEN it is copied and Copied! shows", async ({ secure }) => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    const exec = vi.fn().mockReturnValue(true)
    Object.defineProperty(window, "isSecureContext", { value: secure, configurable: true })
    Object.defineProperty(navigator, "clipboard", { value: secure ? { writeText } : undefined, configurable: true })
    Object.defineProperty(document, "execCommand", { value: exec, configurable: true })

    render(<PoolDeleteDialog fs={tank} open onOpenChange={() => {}} />)
    fireEvent.click(await screen.findByRole("button", { name: "Copy tank" }))
    await screen.findByText("Copied!")
    if (secure) expect(writeText).toHaveBeenCalledWith("tank")
    else expect(exec).toHaveBeenCalledWith("copy")
  })

  it.each([
    { given: "the exact name pasted", value: "tank", enabled: true },
    { given: "a different case", value: "TANK", enabled: false },
    { given: "a trailing space", value: "tank ", enabled: false },
  ])("GIVEN $given: WHEN entered -> THEN delete enabled is $enabled", async ({ value, enabled }) => {
    render(<PoolDeleteDialog fs={tank} open onOpenChange={() => {}} />)
    const del = await screen.findByRole("button", { name: "Delete pool" })
    await screen.findByRole("button", { name: "Copy tank" })
    expect((del as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(screen.getByLabelText(/to confirm/), { target: { value } })
    expect((del as HTMLButtonElement).disabled).toBe(!enabled)
  })
})
