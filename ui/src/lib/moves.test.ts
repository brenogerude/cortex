import { describe, expect, it } from "vitest"

import { bestAddress, decideAll, firstChoices, hows, moveState, namesOld, portsNow, putIn, seconds, stages, startable, swapOld } from "./moves"
import type { Move, MoveCheck, MoveMount, MovePort, MoveSource } from "./types"

const mount = (source: string, over: Partial<MoveMount> = {}): MoveMount => ({ source, services: ["app"], targets: ["/x"], ...over })
const src = (...mounts: MoveMount[]) => ({ mounts, canCopy: true }) as MoveSource
const folders = (...paths: string[]) => firstChoices(src(...paths.map((p) => mount(p))))
const move = (over: Partial<Move>): Move => ({
  id: "1", from: "a", to: "b", fromHost: "old", toHost: "new", what: { stack: "tv" }, source: "tv", name: "tv",
  state: "copying", step: "pull", copies: [{ source: "/d", bytes: 0, pct: 0 }], auto: false, wait: 180, at: "", pass: 0, lines: [], ...over,
})

describe("what happens to a mount", () => {
  it.each([
    { given: "a folder", m: mount("/d"), want: ["copy", "path", "leave"], off: false },
    { given: "a volume", m: mount("tv_db", { volume: "tv_db" }), want: ["copy", "empty"], off: false },
    { given: "a folder that is not there", m: mount("/d", { missing: true }), want: ["copy", "path", "leave"], off: true },
    { given: "a network volume", m: mount("nas", { volume: "nas", noCopy: "On another server" }), want: ["copy", "empty"], off: true },
  ])("GIVEN $given: WHEN asked -> THEN the answers fit it, and a copy only where it can be", ({ m, want, off }) => {
    expect(hows(m).map((h) => h.how)).toEqual(want)
    expect(Boolean(hows(m)[0].off)).toBe(off)
  })

  it("GIVEN a source: WHEN the form opens -> THEN nothing is chosen and the server's own paths are left out", () => {
    expect(firstChoices(src(mount("/d"), mount("/var/run/docker.sock", { system: true }))).map((c) => c.how)).toEqual([""])
  })

  it("GIVEN one that cannot be copied: WHEN all are to be copied -> THEN it stays undecided", () => {
    const s = src(mount("/d"), mount("/gone", { missing: true }))
    expect(decideAll(s, firstChoices(s), true).map((c) => c.how)).toEqual(["copy", ""])
    expect(decideAll(s, firstChoices(s), false).map((c) => c.how)).toEqual(["path", "path"])
  })

  it.each([
    { given: "folders of two places", list: ["/srv/tv/jelly", "/mnt/pool/media"], want: ["/mnt/b/jelly", "/mnt/b/media"] },
    { given: "two of the same name", list: ["/srv/a/config", "/srv/b/config"], want: ["/mnt/b/a/config", "/mnt/b/b/config"] },
    { given: "one inside another", list: ["/srv/tv", "/srv/tv/db"], want: ["/mnt/b/tv", "/mnt/b/tv/db"] },
  ])("GIVEN $given: WHEN put in one folder -> THEN none of them meet", ({ list, want }) => {
    expect(putIn(folders(...list), "/mnt/b/").map((c) => c.path)).toEqual(want)
  })
})

describe("settings that name the old machine", () => {
  const old = ["192.168.1.10", "nas"]
  it.each([
    { given: "its address with a port", text: "URL=http://192.168.1.10:8096/x", names: ["URL"], want: "URL=http://10.0.0.2:8096/x" },
    { given: "its name", text: "HOST=NAS", names: ["HOST"], want: "HOST=10.0.0.2" },
    { given: "a longer address", text: "URL=192.168.1.100", names: [], want: "URL=192.168.1.100" },
    { given: "a word with its name in it", text: "DIR=/mnt/nasa\nB=my-nas\nC=nas.example.com", names: [], want: "DIR=/mnt/nasa\nB=my-nas\nC=nas.example.com" },
  ])("GIVEN $given: WHEN read -> THEN only that machine is found and replaced", ({ text, names, want }) => {
    expect(namesOld(text, old)).toEqual(names)
    expect(swapOld(text, old, "10.0.0.2")).toBe(want)
  })
})

describe("addresses and ports there", () => {
  it.each([
    { given: "a shared network", from: ["10.42.0.1"], to: [["192.168.1.5", false], ["10.42.0.9", false]], want: "10.42.0.9" },
    { given: "only a VPN shared", from: ["10.8.0.1"], to: [["10.8.0.2", true], ["192.168.1.5", false]], want: "192.168.1.5" },
    { given: "no IPv4", from: ["10.0.0.1"], to: [["fd00::1", false]], want: "" },
  ])("GIVEN $given: WHEN an address is suggested -> THEN it is the nearest", ({ from, to, want }) => {
    expect(bestAddress(from.map((address) => ({ address })), to.map(([address, vpn]) => ({ address: address as string, vpn: vpn as boolean })))).toBe(want)
  })

  it("GIVEN two ports of a file: WHEN one was changed -> THEN only it reads as chosen", () => {
    const p = (over: Partial<MovePort> = {}): MovePort => ({ service: "dns", published: "53", target: 53, proto: "tcp", to: "53", ...over })
    expect(portsNow([p(), p({ proto: "udp", problem: "taken" })], [p({ proto: "udp", off: true }), p({ published: "gone" })])).toEqual([p(), p({ proto: "udp", off: true })])
  })
})

describe("a move as it reads", () => {
  it.each([
    { given: "it copies", m: move({ step: "volumes" }), now: "Copy the files while it runs here" },
    { given: "it waits for the click", m: move({ state: "ready", step: "ready" }), now: "Wait for you to switch" },
    { given: "there is nothing to copy", m: move({ copies: [], auto: true, step: "stop" }), now: "Stop it on old" },
    { given: "it runs there", m: move({ state: "finishing", step: "finish" }), now: "Remove it from old" },
    { given: "it is over", m: move({ state: "finished", step: "finish" }), now: undefined },
  ])("GIVEN $given: WHEN shown -> THEN one step is the current one", ({ m, now }) => {
    expect(stages(m).find((s) => s.state === "now")?.label).toBe(now)
  })

  it("GIVEN a canceled move: WHEN it never stopped -> THEN it did not go back", () => {
    expect(moveState(move({ state: "canceled" })).label).toBe("Canceled")
    expect(moveState(move({ state: "canceled", downAt: "x" })).label).toBe("Went back")
    expect([seconds(0), seconds(8), seconds(125), seconds(120)]).toEqual(["less than 1 s", "8 s", "2 min 5 s", "2 min"])
  })

  it("GIVEN a check with a stop: WHEN asked to start -> THEN it cannot", () => {
    const c = { notes: [{ text: "a" }], services: [], compose: "", folders: [], addresses: [], ports: [] } as MoveCheck
    expect([startable(null), startable(c), startable({ ...c, error: "bad" }), startable({ ...c, notes: [{ text: "a", stop: true }] })]).toEqual([false, true, false, false])
  })
})
