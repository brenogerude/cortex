import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { SchedulerData } from "@/lib/types"

const getScheduler = vi.fn()
const saveCronJob = vi.fn()
const deleteCronJob = vi.fn()
vi.mock("@/lib/api", () => ({
  getScheduler: () => getScheduler(),
  saveCronJob: (...a: unknown[]) => saveCronJob(...a),
  deleteCronJob: (...a: unknown[]) => deleteCronJob(...a),
  SchedulerError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { SchedulerPage } from "./scheduler-page"

const data: SchedulerData = {
  timeZone: "MST -07:00",
  users: ["manager", "root"],
  sources: [
    { name: "crontab of manager", user: "manager", editable: true, rev: "r1", error: "" },
    { name: "crontab of root", user: "root", editable: true, rev: "r0", error: "" },
    { name: "/etc/crontab", user: "", editable: false, rev: "s", error: "" },
  ],
  jobs: [
    { id: "manager:28", source: "crontab of manager", user: "manager", schedule: "0 1 * * *", command: "/home/manager/disk-utils/sync-disks.sh --sync",
      enabled: true, editable: true, describe: "Every day at 01:00", nextRun: "2026-11-16T01:00:00-07:00" },
    { id: "/etc/crontab:16", source: "/etc/crontab", user: "root", schedule: "17 * * * *", command: "cd / && run-parts --report /etc/cron.hourly",
      enabled: true, editable: false, describe: "Every hour at minute 17", nextRun: "" },
  ],
  timers: [{ unit: "logrotate.timer", activates: "logrotate.service", next: "2026-11-16T00:00:00-07:00", last: "" }],
}

async function loaded() {
  render(<SchedulerPage />)
  await waitFor(() => expect(screen.getAllByTestId("cron-row")).toHaveLength(2))
}


async function menuItem(subject: string, label: string) {
  fireEvent.click(await screen.findByLabelText(`Show details of ${subject}`))
  return screen.findByLabelText(label)
}

describe("SchedulerPage", () => {
  beforeEach(() => {
    getScheduler.mockReset().mockResolvedValue(data)
    saveCronJob.mockReset().mockResolvedValue(data)
    deleteCronJob.mockReset().mockResolvedValue(data)
  })

  it("GIVEN user and system jobs: WHEN loaded -> THEN both listed, only the user one editable, timers below", async () => {
    await loaded()
    expect(screen.getAllByText("Every day at 01:00").length).toBeGreaterThan(0)
    expect(screen.getAllByTestId("timer-row")).toHaveLength(1)
    expect(screen.getByTestId("scheduler-summary").textContent).toContain("2 on, 1 editable")
    expect(await menuItem("job /etc/crontab:16", "Show details of job /etc/crontab:16")).toBeTruthy()
    expect(screen.queryByTestId("cron-actions")).toBeNull()
    expect(screen.queryByTestId("cron-danger")).toBeNull()
  })

  it("GIVEN a user job: WHEN its sheet opens -> THEN Edit and the switch top it and Remove sits in the danger zone", async () => {
    await loaded()
    fireEvent.click(screen.getByLabelText("Show details of job manager:28"))
    expect(within(await screen.findByTestId("cron-actions")).getByLabelText("Edit job manager:28")).toBeTruthy()
    expect(within(screen.getByTestId("cron-danger")).getByLabelText("Remove job manager:28")).toBeTruthy()
  })

  it("GIVEN an enabled job: WHEN switched off -> THEN saved disabled with the crontab rev", async () => {
    await loaded()
    fireEvent.click(screen.getByLabelText("Show details of job manager:28"))
    fireEvent.click(within(await screen.findByTestId("cron-actions")).getByRole("switch"))
    await waitFor(() =>
      expect(saveCronJob).toHaveBeenCalledWith({
        id: "manager:28", rev: "r1", user: "manager", schedule: "0 1 * * *",
        command: "/home/manager/disk-utils/sync-disks.sh --sync", enabled: false,
      }),
    )
  })

  const addCases = [
    { given: "a preset and a command", preset: "Hourly", schedule: null, command: "/bin/true", send: true, want: "0 * * * *" },
    { given: "a four-field schedule", preset: null, schedule: "0 1 * *", command: "/bin/true", send: false, want: "" },
  ]
  it.each(addCases)("GIVEN $given: WHEN added -> THEN sent: $send", async ({ preset, schedule, command, send, want }) => {
    await loaded()
    fireEvent.click(screen.getByRole("button", { name: /Add job/ }))
    const dlg = screen.getByTestId("cron-dialog")
    if (preset) fireEvent.click(within(dlg).getByRole("button", { name: preset }))
    if (schedule) fireEvent.change(within(dlg).getByLabelText("Schedule"), { target: { value: schedule } })
    fireEvent.change(within(dlg).getByLabelText("Command"), { target: { value: command } })
    const button = within(dlg).getByRole("button", { name: "Add job" }) as HTMLButtonElement
    expect(button.disabled).toBe(!send)
    if (!send) {
      expect(within(dlg).getByTestId("schedule-hint").textContent).toContain("5 fields")
      return
    }
    fireEvent.click(button)
    await waitFor(() =>
      expect(saveCronJob).toHaveBeenCalledWith({ id: "", rev: "", user: "root", schedule: want, command, enabled: true }),
    )
  })

  it("GIVEN a user job: WHEN removal is confirmed -> THEN delete is sent with the rev", async () => {
    await loaded()
    fireEvent.click(await menuItem("job manager:28", "Remove job manager:28"))
    fireEvent.click(within(await screen.findByTestId("cron-delete")).getByRole("button", { name: "Remove job" }))
    await waitFor(() => expect(deleteCronJob).toHaveBeenCalledWith("manager:28", "r1"))
  })
})
