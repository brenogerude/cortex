import { render, screen } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { describe, expect, it } from "vitest"

import type { Instance } from "@/lib/node"
import type { MachineReading } from "@/lib/overview"

import { MachineCard } from "./machine-card"

const master: Instance = { key: "local", name: "thinkcentre", online: true, node: null }
const opi: Instance = { key: "10.42.0.2", name: "opi5", online: true, node: "pi" }
const gone: Instance = { key: "10.42.0.3", name: "router", online: false, node: "gw" }

const full: MachineReading = { cpuPct: 3, memPct: 6, memUsed: 2 ** 29, memTotal: 2 ** 33, cores: 4, uptimeSec: 19 * 3600 + 34 * 60, load1: 0.5, tempC: 27 }
const hot: MachineReading = { ...full, cpuPct: 92, memPct: 80, tempC: 80 }
const polled: MachineReading = { cpuPct: 41, memPct: 55, memUsed: 2 ** 30, memTotal: 2 ** 33, cores: 8, uptimeSec: 3600 }

const draw = (inst: Instance, reading: MachineReading | null, self = false, history?: number[]) =>
  render(<MemoryRouter><ul><MachineCard inst={inst} self={self} reading={reading} history={history} /></ul></MemoryRouter>)

describe("MachineCard", () => {
  const testCases = [
    { given: "this instance with a calm snapshot", when: "drawn", inst: master, reading: full, then: "three dials, uptime and Normal",
      state: "Up 19h 34m", cpu: "3", mem: "6", temp: "27 C", tempSub: "Normal", cpuSub: "4 cores, load 0.50" },
    { given: "this instance running hot", when: "drawn", inst: master, reading: hot, then: "the temperature says Hot",
      state: "Up 19h 34m", cpu: "92", mem: "80", temp: "80 C", tempSub: "Hot", cpuSub: "4 cores, load 0.50" },
    { given: "a joined machine reporting its SoC temperature", when: "drawn", inst: opi, reading: { ...polled, tempC: 52 }, then: "three dials, the temperature Normal",
      state: "Up 1h 0m", cpu: "41", mem: "55", temp: "52 C", tempSub: "Normal", cpuSub: "8 cores" },
    { given: "a joined machine on an older Cortex", when: "drawn", inst: opi, reading: polled, then: "two dials and no temperature",
      state: "Up 1h 0m", cpu: "41", mem: "55", temp: null, tempSub: null, cpuSub: "8 cores" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ inst, reading, state, cpu, mem, temp, tempSub, cpuSub }) => {
    draw(inst, reading)
    expect(screen.getByTestId("machine-state").textContent).toBe(state)
    expect(screen.getByTestId("gauge-cpu").dataset.pct).toBe(cpu)
    expect(screen.getByTestId("gauge-cpu").textContent).toContain(cpuSub)
    expect(screen.getByTestId("gauge-mem").dataset.pct).toBe(mem)
    const t = screen.queryByTestId("gauge-temp")
    if (temp === null) expect(t).toBeNull()
    else {
      expect(t?.textContent?.replace(/\s/g, "")).toContain(temp.replace(" ", ""))
      expect(t?.textContent).toContain(tempSub)
    }
  })

  const quietCases = [
    { given: "a machine that does not answer", when: "drawn", inst: gone, then: "empty dials and a note", state: "Not answering", note: "router is not answering" },
    { given: "an online machine with no reading yet", when: "drawn", inst: opi, then: "it says it is reading", state: "Reading...", note: "Collecting the CPU trace" },
  ]
  it.each(quietCases)("GIVEN $given: WHEN $when -> THEN $then", ({ inst, state, note }) => {
    draw(inst, null)
    expect(screen.getByTestId("machine-state").textContent).toBe(state)
    expect(screen.getByTestId("gauge-cpu").dataset.pct).toBe("")
    expect(screen.getByText(note)).toBeTruthy()
  })

  const selfCases = [
    { given: "the serving instance in a cluster", when: "drawn", self: true, then: "it is tagged and links to System Health", tagged: true },
    { given: "another machine", when: "drawn", self: false, then: "it is not tagged", tagged: false },
  ]
  it.each(selfCases)("GIVEN $given: WHEN $when -> THEN $then", ({ self, tagged }) => {
    draw(master, full, self, [1, 2, 3])
    expect(screen.queryByText("This instance") !== null).toBe(tagged)
    expect(screen.getByLabelText("Show System Health of thinkcentre").getAttribute("href")).toBe("/control-panel/system-health")
    expect(document.querySelector("[data-graph=area]")?.getAttribute("data-points")).toBe("3")
  })

  const linkCases = [
    { given: "this instance", when: "its chevron is read", then: "System Health with no instance", inst: master, href: "/control-panel/system-health" },
    { given: "a joined machine", when: "its chevron is read", then: "System Health naming it", inst: opi, href: "/control-panel/system-health?instance=opi5" },
  ]
  it.each(linkCases)("GIVEN $given: WHEN $when -> THEN $then", ({ inst, href }) => {
    draw(inst, polled)
    expect(screen.getByLabelText(`Show System Health of ${inst.name}`).getAttribute("href")).toBe(href)
  })
})
