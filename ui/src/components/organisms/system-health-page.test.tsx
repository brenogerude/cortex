import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { SystemHealthPage } from "./system-health-page"
import type { HealthFrame } from "@/lib/types"

// FakeEventSource records every stream the page opens and lets a test push
// frames into it.
class FakeEventSource {
  static all: FakeEventSource[] = []
  url: string
  closed = false
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  private listeners: Record<string, ((e: MessageEvent) => void)[]> = {}
  constructor(url: string) {
    this.url = url
    FakeEventSource.all.push(this)
  }
  addEventListener(name: string, fn: (e: MessageEvent) => void) {
    ;(this.listeners[name] ??= []).push(fn)
  }
  close() {
    this.closed = true
  }
  emit(f: HealthFrame) {
    for (const fn of this.listeners.health ?? []) fn(new MessageEvent("health", { data: JSON.stringify(f) }))
  }
}

const gib = 1024 ** 3
function frame(over: Partial<HealthFrame> = {}): HealthFrame {
  return {
    at: "2026-11-15T23:00:00Z",
    status: "healthy",
    cpuPct: 20,
    cpuStatus: "healthy",
    cores: [10, 30],
    memPct: 25,
    memStatus: "healthy",
    mem: { usedBytes: 2 * gib, cacheBytes: gib, buffersBytes: 0, freeBytes: 5 * gib, totalBytes: 8 * gib },
    cpuTempC: 50,
    uptimeSec: 3600,
    load1: 0.5,
    load5: 0.4,
    load15: 0.3,
    processes: [
      { pid: 412, name: "smbd", cpuPct: 6.4, memPct: 1.1, rssBytes: 90e6, kernel: false },
      { pid: 41, name: "nmbd", cpuPct: 0.1, memPct: 0.4, rssBytes: 30e6, kernel: false },
      { pid: 15, name: "kworker/0:2", cpuPct: 0, memPct: 0, rssBytes: 0, kernel: true },
    ],
    thresholds: { cpu: { warnPct: 75, critPct: 100 }, mem: { warnPct: 75, critPct: 100 } },
    ...over,
  }
}

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal("EventSource", FakeEventSource)
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function mount() {
  const view = render(<SystemHealthPage />)
  const es = FakeEventSource.all[0]
  act(() => es.emit(frame()))
  return { view, es }
}

describe("SystemHealthPage stream lifecycle", () => {
  it("GIVEN the page: WHEN mounted then unmounted -> THEN one stream opens and is closed", () => {
    const { view, es } = mount()
    expect(FakeEventSource.all).toHaveLength(1)
    expect(es.url).toBe("/api/health/stream")
    expect(es.closed).toBe(false)
    view.unmount()
    expect(es.closed).toBe(true)
  })

  it("GIVEN a live page: WHEN frames arrive -> THEN the CPU window grows to the right", () => {
    const { es } = mount()
    act(() => es.emit(frame({ cpuPct: 33 })))
    act(() => es.emit(frame({ cpuPct: 44 })))
    expect(screen.getByTestId("cpu-panel").textContent).toContain("44%")
  })
})

describe("SystemHealthPage status", () => {
  const testCases = [
    { given: "everything below the limits", over: {}, cpu: "brand", mem: "purple" },
    { given: "CPU in the warning band", over: { status: "warning", cpuStatus: "warning", cpuPct: 80 }, cpu: "warn", mem: "purple" },
    { given: "memory at the unhealthy limit", over: { status: "critical", memStatus: "critical", memPct: 100 }, cpu: "brand", mem: "bad" },
  ] as const
  it.each(testCases)("GIVEN $given: WHEN a frame arrives -> THEN the CPU row reads $cpu and memory $mem", ({ over, cpu, mem }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    expect(screen.getByRole("tab", { name: /^CPU [0-9]/ }).getAttribute("data-tone")).toBe(cpu)
    expect(screen.getByRole("tab", { name: /^Memory/ }).getAttribute("data-tone")).toBe(mem)
    expect(screen.queryByTestId("health-status")).toBeNull()
  })

  it("GIVEN a page: WHEN Thresholds is pressed -> THEN the thresholds dialog opens", () => {
    mount()
    fireEvent.click(screen.getByRole("button", { name: "Thresholds" }))
    expect(screen.getByTestId("thresholds-dialog")).toBeTruthy()
  })

  it("GIVEN the System Health view: WHEN rendered -> THEN no network or storage readouts", () => {
    mount()
    expect(screen.queryByText(/Mbps|end0|eth0/)).toBeNull()
    expect(screen.queryByText(/mount|volume/i)).toBeNull()
  })
})

describe("SystemHealthPage accelerators", () => {
  const accel = {
    gpu: { pct: 37, cores: [], freqMHz: 1000, tempC: 37 },
    npu: { pct: 40, cores: [12, 9, 99], freqMHz: 1000, tempC: 38 },
  }
  const testCases = [
    { given: "a GPU", over: accel, tab: "GPU", testid: "gpu-panel-pct", text: "37%", cores: 0 },
    { given: "a 3-core NPU", over: accel, tab: "NPU", testid: "npu-panel-pct", text: "40%", cores: 3 },
  ]
  it.each(testCases)("GIVEN $given: WHEN its tab is picked -> THEN it reads $text", ({ over, tab, testid, text, cores }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    fireEvent.click(screen.getByRole("tab", { name: new RegExp(`^${tab}`) }))
    expect(screen.getByTestId(testid).textContent).toBe(text)
    const detail = screen.getByTestId("metric-detail")
    expect(detail.textContent).toContain("1000 MHz")
    const coreLabels = [...detail.querySelectorAll("span")].filter((e) => /^Core \d$/.test(e.textContent ?? ""))
    expect(coreLabels).toHaveLength(cores)
  })

  it("GIVEN a host with no accelerator counters: WHEN rendered -> THEN no GPU, NPU or video engine tab", () => {
    mount()
    expect(screen.queryByRole("tab", { name: /^(GPU|NPU|Video engine)/ })).toBeNull()
  })
})

describe("SystemHealthPage video engine", () => {
  const vpu = { engines: ["rkvdec-core0", "rkvenc-core0"], decoding: 0, encoding: 0, processing: 0, decodeTasksPerSec: 0 }
  const testCases = [
    { given: "an RKMPP transcode", over: { vpu: { ...vpu, decoding: 1, encoding: 1, decodeTasksPerSec: 386.4 } },
      row: "2 sessions", line: "decoding x1, encoding x1 - 386 decode tasks/s" },
    { given: "an idle video engine", over: { vpu }, row: "Idle", line: "idle" },
  ]
  it.each(testCases)("GIVEN $given: WHEN its tab is picked -> THEN the row reads $row and the detail $line", ({ over, row, line }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    act(() => es.emit(frame(over)))
    const tab = screen.getByRole("tab", { name: /^Video engine/ })
    expect(tab.textContent).toContain(row)
    fireEvent.click(tab)
    expect(screen.getByTestId("vpu-panel-vpu-line").textContent).toBe(line)
    const peak = screen.queryByTestId("vpu-panel-vpu-peak")
    if (over.vpu.decodeTasksPerSec > 0) expect(peak?.textContent).toContain(`0 to ${Math.round(over.vpu.decodeTasksPerSec)} decode tasks/s`)
    else expect(peak).toBeNull()
  })
})

describe("health summary", () => {
  const summaryCases = [
    { given: "two programs and a kernel thread", when: "a frame arrives", then: "the counts and the heaviest process",
      over: {}, procs: "2 programs, 1 kernel threads", busiest: "smbd", largest: "smbd" },
    { given: "a process hogging the CPU", when: "a frame arrives", then: "it is the busiest, in warning",
      over: { processes: [{ pid: 7, name: "ffmpeg", cpuPct: 88, memPct: 2, rssBytes: 10e6, kernel: false },
        { pid: 8, name: "postgres", cpuPct: 1, memPct: 9, rssBytes: 700e6, kernel: false }] },
      procs: "2 programs, 0 kernel threads", busiest: "ffmpeg", largest: "postgres" },
  ]
  it("GIVEN the summary shows the uptime: WHEN rendered -> THEN the Resources title does not repeat it", () => {
    mount()
    expect(screen.getByTestId("health-summary").textContent).toContain("1h")
    expect(screen.queryByTestId("instance-uptime")).toBeNull()
  })

  it.each(summaryCases)("GIVEN $given: WHEN $when -> THEN $then", ({ over, procs, busiest, largest }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    expect(screen.getByTestId("health-procs").textContent).toContain(procs)
    expect(screen.getByTestId("health-busiest").textContent).toContain(busiest)
    expect(screen.getByTestId("health-largest").textContent).toContain(largest)
  })
})

describe("ProcessPanel", () => {
  it("GIVEN three processes: WHEN searched by name in the filters -> THEN only matches remain, shown as a chip", () => {
    mount()
    fireEvent.click(screen.getByRole("button", { name: /Filters/ }))
    fireEvent.change(screen.getByLabelText("Search by PID or name"), { target: { value: "mbd" } })
    expect(screen.getAllByTestId("process-row")).toHaveLength(2)
    expect(screen.getByTestId("process-count").textContent).toBe("2 of 3")
    expect(screen.getByTestId("filter-count").textContent).toBe("1")
    fireEvent.click(screen.getByLabelText('Clear "mbd"'))
    expect(screen.getAllByTestId("process-row")).toHaveLength(3)
  })

  const many = Array.from({ length: 40 }, (_, i) => ({ pid: 100 + i, name: `w${i}`, cpuPct: 40 - i, memPct: 0.1, rssBytes: 0, kernel: false }))
  const pageCases = [
    { given: "40 processes", when: "first shown", next: 0, page: "1 / 4", range: "1-10 of 40", first: "100" },
    { given: "40 processes", when: "Next page is pressed three times", next: 3, page: "4 / 4", range: "31-40 of 40", first: "130" },
  ]
  it.each(pageCases)("GIVEN $given: WHEN $when -> THEN page $page shows $range", ({ next, page, range, first }) => {
    const { es } = mount()
    act(() => es.emit(frame({ processes: many })))
    for (let i = 0; i < next; i++) fireEvent.click(screen.getByLabelText("Next page"))
    expect(screen.getByTestId("process-page").textContent).toBe(page)
    expect(screen.getByTestId("process-pager").textContent).toContain(range)
    expect(screen.getAllByTestId("process-row")[0].textContent).toContain(first)
  })

  it("GIVEN a kernel thread: WHEN its side sheet opens -> THEN it has no Stop", () => {
    mount()
    fireEvent.click(screen.getByLabelText("Show details of kworker/0:2 (15)"))
    expect(screen.getByTestId("process-details").textContent).toContain("cannot be signalled")
    expect(screen.queryByLabelText("Stop kworker/0:2 (15)")).toBeNull()
  })
  const killCases = [
    { given: "a stoppable process", status: 200, body: { pid: 412, name: "smbd", signal: "KILL" }, error: null },
    { given: "a protected process", status: 403, body: { error: "smbd (pid 412) cannot be stopped here" }, error: "cannot be stopped here" },
  ]
  it.each(killCases)("GIVEN $given: WHEN SIGKILL is confirmed -> THEN the request is sent and the outcome shown", async ({ status, body, error }) => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status }))
    vi.stubGlobal("fetch", fetchMock)
    mount()
    fireEvent.click(screen.getByLabelText("Show details of smbd (412)"))
    fireEvent.click(screen.getByLabelText("Stop smbd (412)"))
    fireEvent.click(screen.getByRole("radio", { name: /Force stop/ }))
    fireEvent.click(screen.getByRole("button", { name: "Send SIGKILL" }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe("/api/processes/412/kill")
    expect(JSON.parse(init.body)).toEqual({ signal: "KILL" })
    if (error) {
      expect(await screen.findByTestId("kill-error")).toHaveProperty("textContent", expect.stringContaining(error))
    } else {
      await waitFor(() => expect(screen.queryByTestId("kill-dialog")).toBeNull())
    }
  })
})
