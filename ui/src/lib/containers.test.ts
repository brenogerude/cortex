import { describe, expect, it } from "vitest"

import { containerState, filterContainers, portLabel, stackState, stackViews } from "./containers"
import type { Container } from "./types"

const c = (over: Partial<Container>): Container => ({
  id: over.name ?? "x", name: "x", image: "img:1", state: "running", status: "Up 1 hour", exitCode: 0,
  ports: [], mounts: [], networks: [], hostNetwork: false, protected: false, ...over,
})

describe("containerState", () => {
  it.each([
    { given: "a running one", over: {}, want: ["ok", "Running"] },
    { given: "a failing health check", over: { health: "unhealthy" }, want: ["bad", "Unhealthy"] },
    { given: "a health check that starts", over: { health: "starting" }, want: ["warn", "Starting"] },
    { given: "one stopped on purpose", over: { state: "exited" }, want: ["idle", "Stopped"] },
    { given: "one that stopped with an error", over: { state: "exited", attention: "Stopped with exit code 1" }, want: ["bad", "Failed"] },
    { given: "one nobody started", over: { state: "created" }, want: ["idle", "Not started"] },
    { given: "one that could not start", over: { state: "created", attention: "Could not start: port in use" }, want: ["bad", "Failed"] },
    { given: "a crash loop", over: { state: "restarting" }, want: ["bad", "Restarting"] },
  ])("GIVEN $given: WHEN drawn -> THEN $want", ({ over, want }) => {
    const s = containerState(c(over))
    expect([s.tone, s.label]).toEqual(want)
  })
})

describe("stackState", () => {
  it.each([
    { given: "one running and a finished setup job", list: [c({}), c({ state: "exited" })], want: "Running" },
    { given: "one that failed", list: [c({}), c({ state: "exited", attention: "bad" })], want: "Needs a look" },
    { given: "all stopped", list: [c({ state: "exited" })], want: "Stopped" },
  ])("GIVEN $given: WHEN drawn -> THEN $want", ({ list, want }) => {
    const containers = list.map((x) => ({ ...x, stack: "s" }))
    const [v] = stackViews({ engine: { state: "running" }, stacks: [{ name: "s", portainer: false, managed: false }], containers })
    expect(stackState(v).label).toBe(want)
  })
})

describe("filterContainers", () => {
  const list = [
    c({ name: "web", image: "nginx:1", stack: "site", ports: [{ host: 8085, container: 80, proto: "tcp" }] }),
    c({ name: "db", image: "postgres:17", state: "exited", attention: "Stopped with exit code 1" }),
  ]
  it.each([
    { given: "a port", q: "8085", f: "all", want: ["web"] },
    { given: "an image", q: "POSTGRES", f: "all", want: ["db"] },
    { given: "a stack", q: "site", f: "all", want: ["web"] },
    { given: "the stopped filter", q: "", f: "stopped", want: ["db"] },
    { given: "a search outside the filter", q: "web", f: "attention", want: [] },
  ] as const)("GIVEN $given: WHEN filtered -> THEN $want", ({ q, f, want }) => {
    expect(filterContainers(list, q, f).map((x) => x.name)).toEqual(want)
  })
})

describe("portLabel", () => {
  it.each([
    { given: "a TCP port", p: { host: 8080, container: 80, proto: "tcp" }, want: "8080:80" },
    { given: "a UDP port", p: { host: 53, container: 53, proto: "udp" }, want: "53:53/udp" },
    { given: "a loopback port", p: { address: "127.0.0.1", host: 5432, container: 5432, proto: "tcp" }, want: "127.0.0.1:5432:5432" },
    { given: "an IPv6 address", p: { address: "fd00::1", host: 80, container: 80, proto: "tcp" }, want: "[fd00::1]:80:80" },
  ])("GIVEN $given: WHEN written -> THEN $want", ({ p, want }) => {
    expect(portLabel(p)).toBe(want)
  })
})
