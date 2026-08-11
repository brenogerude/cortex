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
    { given: "everything below the limits", over: {}, then: "Healthy" },
    { given: "CPU in the warning band", over: { status: "warning", cpuStatus: "warning", cpuPct: 80 }, then: "Warning" },
    { given: "memory at the unhealthy limit", over: { status: "critical", memStatus: "critical", memPct: 100 }, then: "Unhealthy" },
  ] as const
  it.each(testCases)("GIVEN $given: WHEN a frame arrives -> THEN the page reads $then", ({ over, then }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    expect(screen.getByTestId("health-status").textContent).toContain(then)
  })

  it("GIVEN the System Health view: WHEN rendered -> THEN no network or storage readouts", () => {
    mount()
    expect(screen.queryByText(/Mbps|end0|eth0/)).toBeNull()
    expect(screen.queryByText(/mount|volume/i)).toBeNull()
  })
})

describe("SystemHealthPage accelerators", () => {
  const testCases = [
    {
      given: "a GPU and a 3-core NPU",
      over: {
        gpu: { pct: 37, cores: [], freqMHz: 1000, tempC: 37 },
        npu: { pct: 40, cores: [12, 9, 99], freqMHz: 1000, tempC: 38 },
      },
      gpu: "37%",
      npu: "40%",
      npuCores: 3,
    },
    { given: "a host with no accelerator counters", over: {}, gpu: null, npu: null, npuCores: 0 },
  ]
  it.each(testCases)("GIVEN $given: WHEN frames arrive -> THEN GPU $gpu and NPU $npu", ({ over, gpu, npu, npuCores }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    act(() => es.emit(frame(over)))
    const gpuPanel = screen.getByTestId("gpu-panel")
    const npuPanel = screen.getByTestId("npu-panel")
    if (gpu) {
      expect(screen.getByTestId("gpu-panel-pct").textContent).toBe(gpu)
      expect(screen.getByTestId("npu-panel-pct").textContent).toBe(npu)
      expect(npuPanel.textContent).toContain("1000 MHz")
      const coreLabels = [...npuPanel.querySelectorAll("span")].filter((e) => /^Core \d$/.test(e.textContent ?? ""))
      expect(coreLabels).toHaveLength(npuCores)
    } else {
      expect(gpuPanel.textContent).toContain("no GPU load counter")
      expect(npuPanel.textContent).toContain("No NPU load counter")
    }
  })
})

describe("SystemHealthPage video engine", () => {
  const vpu = { engines: ["rkvdec-core0", "rkvenc-core0"], decoding: 0, encoding: 0, processing: 0, decodeTasksPerSec: 0 }
  const testCases = [
    { given: "an RKMPP transcode", over: { gpu: { pct: 0, cores: [], freqMHz: 1000, tempC: 45 }, vpu: { ...vpu, decoding: 1, encoding: 1, decodeTasksPerSec: 386.4 } },
      title: "GPU and video engine", line: "decoding x1, encoding x1 - 386 decode tasks/s", busy: true },
    { given: "an idle video engine", over: { gpu: { pct: 0, cores: [], freqMHz: 1000, tempC: 45 }, vpu },
      title: "GPU and video engine", line: "idle", busy: false },
    { given: "a video engine but no GPU counter", over: { vpu: { ...vpu, decoding: 2 } },
      title: "GPU and video engine", line: "decoding x2", busy: true },
    { given: "a host without a video engine", over: { gpu: { pct: 5, cores: [], freqMHz: 1000, tempC: 45 } },
      title: "GPU", line: null, busy: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN frames arrive -> THEN the panel reads $title, $line", ({ over, title, line, busy }) => {
    const { es } = mount()
    act(() => es.emit(frame(over)))
    act(() => es.emit(frame(over)))
    const panel = screen.getByTestId("gpu-panel")
    expect(panel.querySelector("h2")?.textContent).toBe(title)
    if (line === null) expect(screen.queryByTestId("gpu-panel-vpu")).toBeNull()
    else expect(screen.getByTestId("gpu-panel-vpu-line").textContent).toBe(line)
    expect(screen.queryByTestId("gpu-panel-vpu-busy") !== null).toBe(busy)
    const peak = screen.queryByTestId("gpu-panel-vpu-peak")
    if (over.vpu && over.vpu.decodeTasksPerSec > 0) expect(peak?.textContent).toContain(`0 to ${Math.round(over.vpu.decodeTasksPerSec)} decode tasks/s`)
    else expect(peak).toBeNull()
  })
})

describe("ProcessPanel", () => {
  it("GIVEN three processes: WHEN searched by name -> THEN only matches remain", () => {
    mount()
    fireEvent.change(screen.getByLabelText("Search by PID or name"), { target: { value: "mbd" } })
    expect(screen.getAllByTestId("process-row")).toHaveLength(2)
    expect(screen.getByTestId("process-count").textContent).toBe("2 of 3")
  })

  it("GIVEN a kernel thread: WHEN listed -> THEN its stop action is disabled", () => {
    mount()
    expect((screen.getByLabelText("Stop kworker/0:2 (15)") as HTMLButtonElement).disabled).toBe(true)
  })

  const killCases = [
    { given: "a stoppable process", status: 200, body: { pid: 412, name: "smbd", signal: "KILL" }, error: null },
    { given: "a protected process", status: 403, body: { error: "smbd (pid 412) cannot be stopped here" }, error: "cannot be stopped here" },
  ]
  it.each(killCases)("GIVEN $given: WHEN SIGKILL is confirmed -> THEN the request is sent and the outcome shown", async ({ status, body, error }) => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status }))
    vi.stubGlobal("fetch", fetchMock)
    mount()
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
