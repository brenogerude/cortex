import { describe, expect, it } from "vitest"

import { aptPreview, depState, packageFor, summarize, usedBy } from "./deps"
import type { Dependency } from "./types"

function dep(over: Partial<Dependency>): Dependency {
  return {
    id: "x", name: "x", group: "network", uses: ["network"], role: "", note: "", required: false, packages: ["x"], binary: "x", binaryPath: "",
    state: "missing", package: "", version: "", canInstall: true, canReinstall: false, canUninstall: false, ...over,
  }
}

describe("deps helpers", () => {
  const cases = [
    { given: "an installed package", when: "badged", then: "ok Installed", run: () => depState(dep({ state: "installed" })), want: { tone: "ok", label: "Installed" } },
    { given: "a required package missing", when: "badged", then: "bad Missing", run: () => depState(dep({ required: true })), want: { tone: "bad", label: "Missing" } },
    { given: "an optional package missing", when: "badged", then: "idle Not installed", run: () => depState(dep({})), want: { tone: "idle", label: "Not installed" } },
    { given: "a half-configured package", when: "badged", then: "bad Broken", run: () => depState(dep({ state: "broken" })), want: { tone: "bad", label: "Broken" } },
    { given: "docker-ce already installed", when: "the package is picked", then: "docker-ce, not docker.io",
      run: () => packageFor(dep({ packages: ["docker.io", "docker-ce"], package: "docker-ce" })), want: "docker-ce" },
    { given: "dnsmasq missing", when: "the package is picked", then: "the catalog's first choice",
      run: () => packageFor(dep({ packages: ["dnsmasq-base", "dnsmasq"] })), want: "dnsmasq-base" },
    { given: "one installed, one required missing, one optional missing", when: "summarized", then: "the counts",
      run: () => summarize([dep({ state: "installed" }), dep({ required: true }), dep({})]), want: { total: 3, installed: 1, missing: 2, requiredMissing: 1, leftover: 0 } },
    { given: "a leftover beside one installed", when: "summarized", then: "the leftover is counted apart",
      run: () => summarize([dep({ state: "installed" }), dep({ group: "leftover", state: "installed" })]), want: { total: 1, installed: 1, missing: 0, requiredMissing: 0, leftover: 1 } },
    { given: "an uninstall", when: "previewed", then: "a purge with what only it needed",
      run: () => aptPreview(["samba", "docker-ce"], "uninstall"), want: "apt-get purge -y --auto-remove samba docker-ce" },
    { given: "config files left", when: "badged", then: "warn Config left", run: () => depState(dep({ state: "config" })), want: { tone: "warn", label: "Config left" } },
    { given: "Docker left over", when: "its users are named", then: "both modules",
      run: () => usedBy(dep({ uses: ["network", "containers"] })), want: "Used by the Network and Containers modules, not run here." },
    { given: "a reinstall", when: "previewed", then: "--reinstall is in the command",
      run: () => aptPreview(["iproute2"], "reinstall"), want: "apt-get update && apt-get install -y --no-install-recommends --reinstall iproute2" },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ run, want }) => {
    expect(run()).toEqual(want)
  })
})
