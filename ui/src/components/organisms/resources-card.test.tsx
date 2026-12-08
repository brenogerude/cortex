import { fireEvent, render, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { Instance } from "@/lib/node"
import type { HealthFrame } from "@/lib/types"

const streams = vi.hoisted(() => ({ opened: [] as (string | null | undefined)[], frames: {} as Record<string, unknown> }))
vi.mock("@/lib/api", () => ({
  openHealthStream: (h: { onFrame: (f: unknown) => void }, node?: string | null) => {
    streams.opened.push(node)
    const f = streams.frames[node ?? "local"]
    if (f) queueMicrotask(() => h.onFrame(f))
    return () => {}
  },
}))

import { ResourcesCard } from "./resources-card"

const frame = (over: Partial<HealthFrame>): HealthFrame => ({
  at: "", status: "ok", cpuPct: 3, cpuStatus: "ok", cores: [2, 4, 1, 5], memPct: 6, memStatus: "ok",
  mem: { usedBytes: 500 * 2 ** 20, cacheBytes: 2 ** 30, buffersBytes: 0, freeBytes: 6 * 2 ** 30, totalBytes: 8 * 2 ** 30 },
  cpuTempC: 27, uptimeSec: 1, load1: 0.01, load5: 0.05, load15: 0.1, processes: [], thresholds: {} as never, ...over,
})

const master: Instance = { key: "local", name: "thinkcentre", online: true, node: null }
const opi: Instance = { key: "10.42.0.2", name: "opi5", online: true, node: "pi" }
const gone: Instance = { key: "10.42.0.3", name: "router", online: false, node: "gw" }

beforeEach(() => {
  streams.opened = []
  streams.frames = { local: frame({}), pi: frame({ cpuPct: 41, cores: [40, 42, 39, 43, 41, 40, 42, 41], cpuTempC: 66 }) }
})

describe("ResourcesCard", () => {
  const stepCases = [
    { given: "the master and a joined machine", when: "Next is clicked", instances: [master, opi], clicks: 1,
      then: "the machine's stream opens and its values show", name: "opi5", node: "pi", cpu: "41" },
    { given: "the master and a joined machine", when: "Next is clicked twice", instances: [master, opi], clicks: 2,
      then: "it wraps back to the master", name: "thinkcentre", node: null, cpu: "3" },
  ]
  it.each(stepCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ instances, clicks, name, node, cpu }) => {
    render(<ResourcesCard instances={instances} />)
    for (let i = 0; i < clicks; i++) fireEvent.click(screen.getByLabelText("Next instance"))
    expect(screen.getByTestId("instance-name").textContent).toBe(name)
    expect(streams.opened.at(-1)).toBe(node)
    expect((await screen.findByRole("tab", { name: /CPU [0-9]/ })).textContent).toContain(cpu)
  })

  const metricCases = [
    { given: "one machine", when: "CPU is open", tab: "", then: "a bar per core", testid: "cpu-cores", text: "Core 3" },
    { given: "one machine", when: "Memory is picked", tab: "Memory", then: "used, cache and free", testid: "metric-detail", text: "Cache and buffers" },
    { given: "one machine", when: "Load is picked", tab: "Load", then: "1, 5 and 15 minutes", testid: "metric-detail", text: "15 min" },
    { given: "one machine", when: "CPU temp is picked", tab: "CPU temp", then: "the bands", testid: "metric-detail", text: "hot from 75 C" },
  ]
  it.each(metricCases)("GIVEN $given: WHEN $when -> THEN the detail shows $then", async ({ tab, testid, text }) => {
    render(<ResourcesCard instances={[master]} />)
    expect(screen.queryByLabelText("Next instance")).toBeNull()
    await screen.findByTestId("cpu-cores")
    if (tab) fireEvent.click(screen.getByRole("tab", { name: new RegExp(`^${tab}`) }))
    expect(screen.getByTestId(testid).textContent).toContain(text)
  })

  const accelCases = [
    { given: "a machine with a GPU, NPU and video engine", when: "GPU is picked", tab: "GPU", text: "800 MHz" },
    { given: "a machine with a GPU, NPU and video engine", when: "NPU is picked", tab: "NPU", text: "Core 2" },
    { given: "a machine with a GPU, NPU and video engine", when: "Video engine is picked", tab: "Video engine", text: "decoding x1" },
  ]
  it.each(accelCases)("GIVEN $given: WHEN $when -> THEN the detail shows $text", async ({ tab, text }) => {
    streams.frames.local = frame({
      gpu: { pct: 12, cores: [], freqMHz: 800, tempC: 40 },
      npu: { pct: 30, cores: [10, 20, 60], freqMHz: 1000, tempC: 41 },
      vpu: { engines: [], decoding: 1, encoding: 0, processing: 0, decodeTasksPerSec: 0 },
    })
    render(<ResourcesCard instances={[master]} />)
    fireEvent.click(await screen.findByRole("tab", { name: new RegExp(`^${tab}`) }))
    expect(screen.getByTestId("metric-detail").textContent).toContain(text)
  })

  it("GIVEN a machine up for 19h 34m: WHEN shown -> THEN its uptime sits by the title", async () => {
    streams.frames.local = frame({ uptimeSec: 19 * 3600 + 34 * 60 })
    render(<ResourcesCard instances={[master]} />)
    expect((await screen.findByTestId("instance-uptime")).textContent).toBe("Up 19h 34m")
  })

  it("GIVEN a machine that does not answer: WHEN shown -> THEN it says so instead of values", () => {
    render(<ResourcesCard instances={[gone]} />)
    expect(screen.getByTestId("metric-detail").textContent).toBe("router is not answering")
  })
})
