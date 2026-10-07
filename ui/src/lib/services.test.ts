import { describe, expect, it } from "vitest"

import { bootLabel, canToggleBoot, filterServices, serviceState, type ServiceFilter } from "./services"
import type { SystemService } from "./types"

function svc(over: Partial<SystemService>): SystemService {
  return {
    name: "x", description: "", load: "loaded", active: "inactive", sub: "dead", unitFile: "disabled",
    template: false, custom: false, managed: false, protected: "", ...over,
  }
}

const list = [
  svc({ name: "smbd", description: "Samba SMB Daemon", active: "active", sub: "running", unitFile: "enabled" }),
  svc({ name: "bluetooth", active: "failed", sub: "failed" }),
  svc({ name: "photo-sync", description: "Photo library sync", custom: true }),
  svc({ name: "apt-daily", unitFile: "static" }),
]

describe("services helpers", () => {
  const stateCases = [
    { given: "a running unit", s: list[0], want: { tone: "ok", label: "Running" } },
    { given: "a oneshot that exited", s: svc({ active: "active", sub: "exited" }), want: { tone: "ok", label: "Active" } },
    { given: "a failed unit", s: list[1], want: { tone: "bad", label: "Failed" } },
    { given: "a stopped unit", s: list[2], want: { tone: "idle", label: "Stopped" } },
  ]
  it.each(stateCases)("GIVEN $given: WHEN its state is read -> THEN $want.label", ({ s, want }) => {
    expect(serviceState(s)).toEqual(want)
  })

  const filterCases: { given: string; query: string; filter: ServiceFilter; want: string[] }[] = [
    { given: "no filter", query: "", filter: "all", want: ["smbd", "bluetooth", "photo-sync", "apt-daily"] },
    { given: "a description search", query: "samba", filter: "all", want: ["smbd"] },
    { given: "the running filter", query: "", filter: "running", want: ["smbd"] },
    { given: "the failed filter", query: "", filter: "failed", want: ["bluetooth"] },
    { given: "the added-here filter", query: "", filter: "custom", want: ["photo-sync"] },
    { given: "the boot filter", query: "", filter: "enabled", want: ["smbd"] },
  ]
  it.each(filterCases)("GIVEN $given: WHEN filtered -> THEN $want", ({ query, filter, want }) => {
    expect(filterServices(list, query, filter).map((s) => s.name)).toEqual(want)
  })

  const bootCases = [
    { given: "an enabled unit", s: list[0], label: "Starts at boot", toggle: true },
    { given: "a static unit", s: list[3], label: "Started by others", toggle: false },
    { given: "a template", s: svc({ template: true, unitFile: "enabled" }), label: "Starts at boot", toggle: false },
  ]
  it.each(bootCases)("GIVEN $given: WHEN its boot state is read -> THEN $label, switch $toggle", ({ s, label, toggle }) => {
    expect(bootLabel(s.unitFile)).toBe(label)
    expect(canToggleBoot(s)).toBe(toggle)
  })
})
