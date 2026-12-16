import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { openOptions, pickOption } from "@/lib/pick-option"
import { ScrubItem } from "@/components/molecules/scrub-item"
import { MountItem } from "@/components/molecules/mount-item"
import { AddMountDialog } from "@/components/organisms/add-mount-dialog"
import { UnmountDialog } from "@/components/organisms/unmount-dialog"
import type { MountStatus, ScrubStatus } from "@/lib/types"

const api = vi.hoisted(() => ({
  mountCandidates: vi.fn(),
  mountDevice: vi.fn(),
  unmountPath: vi.fn(),
}))
vi.mock("@/lib/api", () => api)
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

beforeEach(() => {
  Object.values(api).forEach((f) => f.mockReset())
  api.mountDevice.mockResolvedValue({ steps: [], error: "" })
  api.unmountPath.mockResolvedValue({ steps: [], error: "" })
})

describe("AddMountDialog /mnt/ prefix and pool guard", () => {
  const cands = {
    candidates: [
      { device: "/dev/sdb", fstype: "btrfs", label: "PROBOX", uuid: "u", eligible: false, reason: "member of btrfs pool PROBOX (3 device(s), mounted at /mnt/PROBOX); mounting one member on its own can corrupt the pool, use Storage > Pools" },
      { device: "/dev/sdf1", fstype: "ext4", label: "", uuid: "b", eligible: true, reason: "" },
    ],
  }
  const testCases = [
    { given: "a plain name", typed: "Backup", value: "Backup", enabled: true },
    { given: "a name with slashes", typed: "a/b", value: "ab", enabled: true },
    { given: "a name starting with a dot", typed: ".hidden", value: ".hidden", enabled: false },
    { given: "no name", typed: "", value: "", enabled: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN typed -> THEN the field holds '$value' and Mount enabled=$enabled", async ({ typed, value, enabled }) => {
    api.mountCandidates.mockResolvedValue(cands)
    render(<AddMountDialog open onOpenChange={() => {}} />)
    await waitFor(() => expect(screen.getByLabelText("Filesystem").textContent).toContain("/dev/sdf1 - ext4"))
    expect(screen.getByTestId("mount-prefix").textContent).toBe("/mnt/")
    const input = screen.getByLabelText("Mount point") as HTMLInputElement
    fireEvent.change(input, { target: { value: typed } })
    expect(input.value).toBe(value)
    const btn = screen.getByRole("button", { name: "Mount" }) as HTMLButtonElement
    expect(btn.disabled).toBe(!enabled)
    if (enabled) {
      fireEvent.click(btn)
      await waitFor(() => expect(api.mountDevice).toHaveBeenCalledWith({ name: value, device: "/dev/sdf1", persist: true }))
    }
  })

  it("GIVEN a PROBOX member disk: WHEN the dialog opens -> THEN it is listed disabled with the reason", async () => {
    api.mountCandidates.mockResolvedValue(cands)
    render(<AddMountDialog open onOpenChange={() => {}} />)
    await waitFor(() => expect(screen.getByLabelText("Filesystem").textContent).toContain("/dev/sdf1 - ext4"))
    const member = (await openOptions(screen.getByLabelText("Filesystem"))).find((o) => o.textContent?.includes("/dev/sdb"))
    expect(member?.getAttribute("aria-disabled")).toBe("true")
    expect(screen.getByTestId("mount-blocked").textContent).toContain("member of btrfs pool PROBOX")
  })
})

function mount(over: Partial<MountStatus>): MountStatus {
  return { path: "/mnt/Backup", expected: true, mounted: true, device: "/dev/sdf1", fstype: "ext4", uuid: "b", ...over }
}

describe("MountItem actions", () => {
  const testCases = [
    { given: "a mounted folder", m: mount({}), pool: undefined, shown: ["Unmount /mnt/Backup"], hidden: ["Mount /mnt/Backup", "Remove /mnt/Backup"] },
    { given: "an unmounted fstab folder", m: mount({ mounted: false }), pool: undefined, shown: ["Mount /mnt/Backup", "Remove /mnt/Backup"], hidden: ["Unmount /mnt/Backup"] },
    { given: "an unmounted pool", m: mount({ path: "/mnt/PROBOX", mounted: false }), pool: "PROBOX", shown: ["Mount /mnt/PROBOX"], hidden: ["Remove /mnt/PROBOX"] },
    { given: "the root filesystem", m: mount({ path: "/" }), pool: undefined, shown: [], hidden: ["Unmount /"] },
    { given: "a pool mounted by hand (no fstab line)", m: mount({ path: "/mnt/BACKUP", expected: false, uuid: "", fstype: "btrfs", device: "/dev/sdb1" }), pool: "seagate_btrfs", shown: ["Unmount /mnt/BACKUP"], hidden: ["Mount /mnt/BACKUP", "Remove /mnt/BACKUP"] },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN only the fitting actions show", ({ m, pool, shown, hidden }) => {
    render(<MountItem mount={m} pool={pool} onUnmount={() => {}} onMount={() => {}} onRemove={() => {}} />)
    shown.forEach((l) => expect(screen.getByLabelText(l)).toBeDefined())
    hidden.forEach((l) => expect(screen.queryByLabelText(l)).toBeNull())
  })
})

describe("UnmountDialog", () => {
  const testCases = [
    { given: "a standalone folder", pool: undefined, typed: "", enabled: true, confirm: "" },
    { given: "a pool, name not typed", pool: "PROBOX", typed: "", enabled: false, confirm: null },
    { given: "a pool, name typed", pool: "PROBOX", typed: "PROBOX", enabled: true, confirm: "PROBOX" },
  ]
  it.each(testCases)("GIVEN $given: WHEN confirming -> THEN Unmount enabled=$enabled", async ({ pool, typed, enabled, confirm }) => {
    render(<UnmountDialog path="/mnt/X" pool={pool} onClose={() => {}} />)
    if (pool) fireEvent.change(screen.getByPlaceholderText("Paste or type the name"), { target: { value: typed } })
    const btn = screen.getByRole("button", { name: "Unmount" }) as HTMLButtonElement
    expect(btn.disabled).toBe(!enabled)
    if (confirm !== null) {
      fireEvent.click(btn)
      await waitFor(() => expect(api.unmountPath).toHaveBeenCalledWith("/mnt/X", confirm))
    }
  })
})

function scrub(over: Partial<ScrubStatus>): ScrubStatus {
  return { mount: "/mnt/PROBOX", running: false, lastStart: "", durationSec: 0, errorsFound: 0, errorsCorrected: 0, status: "", bytesScrubbed: 0, ...over }
}

describe("ScrubItem controls", () => {
  const testCases = [
    { given: "never scrubbed", s: scrub({}), buttons: ["Start scrub"], absent: ["Cancel scrub", "Resume"] },
    { given: "a running scrub", s: scrub({ running: true, status: "running", bytesScrubbed: 5e11 }), buttons: ["Cancel scrub"], absent: ["Start scrub"] },
    { given: "a cancelled scrub", s: scrub({ status: "aborted", lastStart: "2026-11-14T03:00:00Z" }), buttons: ["Start scrub", "Resume"], absent: ["Cancel scrub"] },
  ]
  it.each(testCases)("GIVEN $given: WHEN rendered -> THEN the fitting buttons show", ({ s, buttons, absent }) => {
    const onAction = vi.fn()
    render(<ScrubItem scrub={s} usedBytes={1e12} busy={false} onAction={onAction} onSchedule={async () => {}} />)
    buttons.forEach((b) => expect(screen.getByRole("button", { name: b })).toBeDefined())
    absent.forEach((b) => expect(screen.queryByRole("button", { name: b })).toBeNull())
    if (s.running) expect(screen.getByTestId("scrub-progress").textContent).toContain("50%")
  })

  it("GIVEN a schedule that is off: WHEN it is enabled weekly at 02:00 and saved -> THEN the schedule is sent", async () => {
    const onSchedule = vi.fn(async () => {})
    render(
      <ScrubItem
        scrub={scrub({})}
        usedBytes={0}
        busy={false}
        onAction={() => {}}
        onSchedule={onSchedule}
        schedule={{ mount: "/mnt/PROBOX", enabled: false, frequency: "monthly", hour: 3, nextRun: "" }}
      />,
    )
    expect(screen.getByTestId("scrub-schedule-chip").textContent).toBe("Automatic scrub off")
    fireEvent.click(screen.getByLabelText("Schedule scrub of /mnt/PROBOX"))
    fireEvent.click(screen.getByRole("switch"))
    await pickOption(screen.getByLabelText("Scrub frequency"), "Weekly")
    await pickOption(screen.getByLabelText("Scrub start hour"), "at 02:00")
    fireEvent.click(screen.getByRole("button", { name: "Save schedule" }))
    await waitFor(() => expect(onSchedule).toHaveBeenCalledWith({ mount: "/mnt/PROBOX", enabled: true, frequency: "weekly", hour: 2, nextRun: "" }))
    await waitFor(() => expect(screen.queryByTestId("scrub-schedule")).toBeNull())
  })
})
