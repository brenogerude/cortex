import { renderHook } from "@testing-library/react"
import type { ReactNode } from "react"
import { describe, expect, it, vi } from "vitest"

import type { ModulesData } from "@/lib/types"

import { ModulesContext, moduleVersion, useModuleChange } from "./modules-context"

const data = (backups: number, network = 1): ModulesData => ({
  modules: [
    { name: "backups", version: backups, lastModified: "", datasets: [] },
    { name: "network", version: network, lastModified: "", datasets: [] },
  ],
})

function setup(initial: ModulesData | null) {
  const onChange = vi.fn()
  let value = initial
  const wrapper = ({ children }: { children: ReactNode }) => (
    <ModulesContext.Provider value={value}>{children}</ModulesContext.Provider>
  )
  const hook = renderHook(() => useModuleChange("backups", onChange), { wrapper })
  const push = (next: ModulesData | null) => {
    value = next
    hook.rerender()
  }
  return { onChange, push }
}

describe("useModuleChange", () => {
  const testCases = [
    { given: "no event yet", when: "the first versions arrive", then: "it does not refetch", steps: [null, data(3)], calls: 0 },
    { given: "a baseline", when: "the same version is pushed again", then: "it does not refetch", steps: [data(3), data(3)], calls: 0 },
    { given: "a baseline", when: "another module changes", then: "it does not refetch", steps: [data(3), data(3, 9)], calls: 0 },
    { given: "a baseline", when: "its module changes twice", then: "it refetches twice", steps: [data(3), data(4), data(6)], calls: 2 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ steps, calls }) => {
    const { onChange, push } = setup(steps[0])
    for (const s of steps.slice(1)) push(s)
    expect(onChange).toHaveBeenCalledTimes(calls)
  })

  it("reads a module's version", () => {
    expect(moduleVersion(data(5), "backups")).toBe(5)
    expect(moduleVersion(data(5), "nope")).toBeUndefined()
    expect(moduleVersion(null, "backups")).toBeUndefined()
  })
})
