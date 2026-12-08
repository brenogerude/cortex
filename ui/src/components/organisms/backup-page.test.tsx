import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { BackupData, BackupJob, BrowseData } from "@/lib/types"

const getBackups = vi.fn()
const saveBackupJob = vi.fn()
const runBackupJob = vi.fn()
const cancelBackupRun = vi.fn()
const restoreBackup = vi.fn()
const deleteBackupJob = vi.fn()
const browseFolder = vi.fn()
const pauseBackupRun = vi.fn()
const resumeBackupRun = vi.fn()
const deleteBackupRun = vi.fn()
const clearBackupHistory = vi.fn()
type Handlers = {
  onRun: (r: unknown) => void
  onLines: (l: unknown[]) => void
  onLine: (l: unknown) => void
  onDone: (r: unknown) => void
  onOpen?: () => void
}
let stream: Handlers | null = null
vi.mock("@/lib/api", () => ({
  getBackups: () => getBackups(),
  saveBackupJob: (...a: unknown[]) => saveBackupJob(...a),
  runBackupJob: (...a: unknown[]) => runBackupJob(...a),
  cancelBackupRun: () => cancelBackupRun(),
  restoreBackup: (...a: unknown[]) => restoreBackup(...a),
  deleteBackupJob: (...a: unknown[]) => deleteBackupJob(...a),
  browseFolder: (p: string) => browseFolder(p),
  pauseBackupRun: () => pauseBackupRun(),
  resumeBackupRun: () => resumeBackupRun(),
  deleteBackupRun: (id: string) => deleteBackupRun(id),
  clearBackupHistory: () => clearBackupHistory(),
  openBackupStream: (h: Handlers) => {
    stream = h
    return () => {
      stream = null
    }
  },
  BackupError: class extends Error {},
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { BackupPage } from "./backup-page"

const defaults = { bwLimitKBps: 25600, idleIO: true, runMinutes: 20, restMinutes: 5, fsync: false }
const job: BackupJob = {
  id: "j1", name: "Photos", sources: ["/mnt/PROBOX/Photos"], target: "/mnt/BACKUP/cortex-backup", mode: "incremental",
  pacing: defaults, schedule: { frequency: "weekly", weekday: 0, day: 1, hour: 3, minute: 0 }, enabled: true,
  nextRun: "2026-11-22T03:00:00Z",
}
const base: BackupData = {
  jobs: [], runs: [], status: "idle", external: [], timeZone: "UTC +00:00", idleIO: true, defaults,
  roots: [{ path: "/mnt/BACKUP", name: "BACKUP" }, { path: "/mnt/PROBOX", name: "PROBOX" }],
}
const runningRun = {
  id: "r1", jobId: "j1", jobName: "Photos", kind: "backup", trigger: "manual", state: "running", started: "2026-11-17T10:00:00Z",
  finished: "", percent: 42, rate: "24.9MB/s", done: "1.2G", resting: false, restUntil: "", paused: false, command: "rsync ...", error: "", log: [],
}
const listing = (path: string, names: string[]): BrowseData => ({
  path, root: path.split("/").slice(0, 3).join("/"), parent: "", truncated: false,
  entries: names.map((n) => ({ name: n, isDir: true, symlink: false, size: 0, modified: "" })),
})


async function menuItem(subject: string, label: string) {
  fireEvent.click(await screen.findByLabelText(`Show details of ${subject}`))
  return screen.findByLabelText(label)
}

describe("BackupPage", () => {
  beforeEach(() => {
    for (const f of [getBackups, saveBackupJob, runBackupJob, cancelBackupRun, restoreBackup, deleteBackupJob, browseFolder, pauseBackupRun, resumeBackupRun]) f.mockReset()
    stream = null
    browseFolder.mockImplementation(async (p: string) =>
      p.startsWith("/mnt/BACKUP/cortex-backup") ? listing(p, ["Photos"]) : listing(p, ["Photos", "Documents"]))
  })

  it("GIVEN no jobs: WHEN a new job is created -> THEN it is saved from the PROBOX source into BACKUP with the protective defaults", async () => {
    getBackups.mockResolvedValue(base)
    saveBackupJob.mockResolvedValue({ ...base, jobs: [job] })
    render(<BackupPage />)
    fireEvent.click(await screen.findByRole("button", { name: /New job/ }))
    const dialog = await screen.findByTestId("backup-dialog")
    expect(within(dialog).getByTestId("pacing").textContent).toMatch(/SMR/)
    expect(within(dialog).queryByTestId("pacing-warnings")).toBeNull()
    fireEvent.click(await within(dialog).findByLabelText("Select Photos"))
    fireEvent.click(within(dialog).getByRole("button", { name: "Add job" }))
    await waitFor(() =>
      expect(saveBackupJob).toHaveBeenCalledWith(expect.objectContaining({
        name: "Photos", sources: ["/mnt/PROBOX/Photos"], target: "/mnt/BACKUP/cortex-backup", mode: "incremental", pacing: defaults,
        schedule: { frequency: "weekly", weekday: 0, day: 1, hour: 3, minute: 0 },
      })),
    )
    expect(browseFolder).toHaveBeenCalledWith("/mnt/PROBOX")
  })

  it("GIVEN the job form: WHEN the cap and rests are turned off -> THEN it warns and saves exactly that", async () => {
    getBackups.mockResolvedValue({ ...base, jobs: [job] })
    saveBackupJob.mockResolvedValue({ ...base, jobs: [job] })
    render(<BackupPage />)
    fireEvent.click(await menuItem("Photos", "Edit job Photos"))
    const dialog = await screen.findByTestId("backup-dialog")
    fireEvent.change(within(dialog).getByLabelText("Bandwidth cap in MB/s"), { target: { value: "0" } })
    fireEvent.change(within(dialog).getByLabelText("Rest minutes"), { target: { value: "0" } })
    const warnings = within(dialog).getByTestId("pacing-warnings")
    expect(warnings.textContent).toMatch(/No rate cap/)
    expect(warnings.textContent).toMatch(/No rest periods/)
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }))
    await waitFor(() =>
      expect(saveBackupJob).toHaveBeenCalledWith(expect.objectContaining({ id: "j1", pacing: { ...defaults, bwLimitKBps: 0, restMinutes: 0 } })),
    )
  })

  it("GIVEN a job: WHEN listed -> THEN its schedule and pacing show, and Run now starts it", async () => {
    getBackups.mockResolvedValue({ ...base, jobs: [job] })
    runBackupJob.mockResolvedValue({ ...base, jobs: [job] })
    render(<BackupPage />)
    const row = await screen.findByTestId("backup-job")
    expect(row.textContent).toMatch(/Every Sunday at 03:00/)
    expect(within(row).getByTestId("job-pacing").textContent).toBe("max 25 MB/s, idle I/O, rest 5 min every 20 min")
    expect(screen.queryByLabelText(`Actions of ${job.name}`)).toBeNull()
    fireEvent.click(await menuItem(job.name, `Run ${job.name} now`))
    await waitFor(() => expect(runBackupJob).toHaveBeenCalledWith("j1"))
  })

  it("GIVEN a running copy: WHEN rsync prints file names -> THEN they stream into the live log and Pause pauses", async () => {
    getBackups.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running" })
    pauseBackupRun.mockResolvedValue({ ...base, jobs: [job], running: { ...runningRun, paused: true }, status: "paused" })
    resumeBackupRun.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running" })
    render(<BackupPage />)
    await waitFor(() => expect(stream).not.toBeNull())
    act(() => {
      stream!.onOpen?.()
      stream!.onRun(runningRun)
      stream!.onLines([{ seq: 1, text: "-- backup of Photos started (manual)" }])
      stream!.onLine({ seq: 2, text: "Photos/2024/beach.jpg" })
      stream!.onLine({ seq: 2, text: "Photos/2024/beach.jpg" }) // a resent line is dropped
      stream!.onLine({ seq: 3, text: "rsync: [sender] send_files failed to open" })
    })
    const log = await screen.findByRole("log")
    expect(log.textContent).toMatch(/Photos\/2024\/beach\.jpg/)
    expect(log.textContent?.match(/beach\.jpg/g)).toHaveLength(1)
    expect(screen.getByTestId("live-state").textContent).toBe("live")
    expect(screen.getByTestId("run-state").textContent).toBe("Running")
    expect(screen.getByTestId("run-status").textContent).toBe("42% - 1.2G copied at 24.9MB/s")
    fireEvent.click(screen.getByRole("button", { name: /Pause/ }))
    await waitFor(() => expect(pauseBackupRun).toHaveBeenCalled())
    act(() => stream!.onRun({ ...runningRun, paused: true }))
    expect(screen.getByTestId("run-state").textContent).toBe("Paused")
    fireEvent.click(screen.getByRole("button", { name: /Resume/ }))
    await waitFor(() => expect(resumeBackupRun).toHaveBeenCalled())
  })

  it("GIVEN a resting copy: WHEN End rest is clicked -> THEN it resumes; Cancel asks first", async () => {
    getBackups.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "resting" })
    resumeBackupRun.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running" })
    cancelBackupRun.mockResolvedValue({ ...base, jobs: [job] })
    render(<BackupPage />)
    await waitFor(() => expect(stream).not.toBeNull())
    act(() => stream!.onRun({ ...runningRun, resting: true, restUntil: "2026-11-17T10:25:00Z" }))
    expect((await screen.findByTestId("run-status")).textContent).toMatch(/Resting until/)
    fireEvent.click(screen.getByRole("button", { name: /End rest/ }))
    await waitFor(() => expect(resumeBackupRun).toHaveBeenCalled())
    fireEvent.click(screen.getByRole("button", { name: /^Cancel$/ }))
    expect(cancelBackupRun).not.toHaveBeenCalled()
    fireEvent.click(within(await screen.findByTestId("cancel-confirm")).getByRole("button", { name: "Cancel backup" }))
    await waitFor(() => expect(cancelBackupRun).toHaveBeenCalled())
  })

  it("GIVEN a run ends: WHEN the done frame arrives -> THEN the page reloads and shows the last result", async () => {
    getBackups.mockResolvedValueOnce({ ...base, jobs: [job], running: runningRun, status: "running" })
      .mockResolvedValue({ ...base, jobs: [job], runs: [{ ...runningRun, state: "ok", finished: "2026-11-17T11:00:00Z" }] })
    render(<BackupPage />)
    await waitFor(() => expect(stream).not.toBeNull())
    await screen.findByTestId("run-progress")
    act(() => stream!.onDone({ ...runningRun, state: "ok" }))
    await waitFor(() => expect(screen.getByTestId("backup-status").textContent).toMatch(/CopierIdle.*Last copyOKbackup of Photos/))
  })

  it("GIVEN a history: WHEN one entry is removed and the rest cleared -> THEN only finished runs offer removal and clearing asks first", async () => {
    const failed = { ...runningRun, id: "r0", state: "failed", error: "write failed", finished: "2026-11-17T09:00:00Z" }
    const cancelled = { ...runningRun, id: "r2", state: "cancelled", finished: "2026-11-17T09:30:00Z" }
    getBackups.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running", runs: [runningRun, cancelled, failed] })
    deleteBackupRun.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running", runs: [runningRun, cancelled] })
    clearBackupHistory.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running", runs: [runningRun] })
    render(<BackupPage />)
    await waitFor(() => expect(screen.getAllByTestId("run-row")).toHaveLength(3))
    fireEvent.click(screen.getAllByRole("button", { name: /^Show details of backup/ })[0])
    expect(await screen.findByTestId("run-details")).toBeTruthy()
    expect(screen.queryByTestId("run-danger")).toBeNull() // the running one has none
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" })
    await waitFor(() => expect(screen.queryByTestId("run-details")).toBeNull())
    fireEvent.click(screen.getAllByRole("button", { name: /^Show details of backup/ })[2])
    fireEvent.click(within(await screen.findByTestId("run-danger")).getByRole("button", { name: /from the history$/ }))
    await waitFor(() => expect(deleteBackupRun).toHaveBeenCalledWith("r0"))
    await waitFor(() => expect(screen.getAllByTestId("run-row")).toHaveLength(2))
    fireEvent.click(screen.getByRole("button", { name: "Clear history" }))
    const dialog = await screen.findByTestId("clear-history")
    expect(clearBackupHistory).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole("button", { name: "Clear history" }))
    await waitFor(() => expect(clearBackupHistory).toHaveBeenCalled())
    await waitFor(() => expect(screen.getAllByTestId("run-row")).toHaveLength(1))
  })

  it("GIVEN the cancel question is open: WHEN the run ends on its own -> THEN the question closes and stays closed", async () => {
    getBackups.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running" })
    render(<BackupPage />)
    await waitFor(() => expect(stream).not.toBeNull())
    act(() => stream!.onRun(runningRun))
    fireEvent.click(await screen.findByRole("button", { name: /^Cancel$/ }))
    expect(await screen.findByTestId("cancel-confirm")).toBeTruthy()
    getBackups.mockResolvedValue({ ...base, jobs: [job] })
    act(() => stream!.onDone({ ...runningRun, state: "ok" }))
    await waitFor(() => expect(screen.queryByTestId("cancel-confirm")).toBeNull())
    getBackups.mockResolvedValue({ ...base, jobs: [job], running: runningRun, status: "running" })
    act(() => stream!.onRun(runningRun))
    expect(screen.queryByTestId("cancel-confirm")).toBeNull()
  })

  it("GIVEN an rsync started outside Cortex: WHEN loaded -> THEN it is shown with its pid and command", async () => {
    getBackups.mockResolvedValue({ ...base, external: [{ pid: 4321, command: "rsync -a /mnt/PROBOX/x /mnt/BACKUP/", since: "" }] })
    render(<BackupPage />)
    const panel = await screen.findByTestId("external-copies")
    expect(panel.textContent).toMatch(/pid 4321: rsync -a \/mnt\/PROBOX\/x \/mnt\/BACKUP\//)
  })

  it("GIVEN a job's backup: WHEN a folder is picked to restore -> THEN it goes back to its original place", async () => {
    getBackups.mockResolvedValue({ ...base, jobs: [job] })
    restoreBackup.mockResolvedValue({ ...base, jobs: [job] })
    render(<BackupPage />)
    fireEvent.click(await menuItem(job.name, `Restore from ${job.name}`))
    const dialog = await screen.findByTestId("restore-dialog")
    fireEvent.click(await within(dialog).findByLabelText("Select Photos"))
    expect(within(dialog).getByTestId("restore-picked").textContent).toMatch(/Photos -> \/mnt\/PROBOX\/Photos/)
    fireEvent.click(within(dialog).getByRole("button", { name: "Restore 1" }))
    await waitFor(() =>
      expect(restoreBackup).toHaveBeenCalledWith({ jobId: "j1", paths: ["/mnt/BACKUP/cortex-backup/Photos"], destination: "", keepExisting: false }),
    )
  })
})
