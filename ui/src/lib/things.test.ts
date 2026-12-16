import { describe, expect, it } from "vitest"

import { filterThings, imageThings, networkThings, totalSize, unused, usedLine, volumeThings } from "./things"

const now = new Date().toISOString()
const images = imageThings([
  { id: `sha256:${"a".repeat(64)}`, tags: ["nginx:1", "nginx:latest"], size: 1024, created: now, usedBy: ["a", "b", "c", "d"] },
  { id: `sha256:${"b".repeat(64)}`, tags: [], size: 2048, created: now, usedBy: [] },
])
const volumes = volumeThings([
  { name: "c".repeat(64), anonymous: true, driver: "local", path: "/x", usedBy: [] },
  { name: "db", anonymous: false, driver: "local", path: "/x", stack: "wiki", usedBy: [] },
], { db: 1024 })
const networks = networkThings([{ id: "1", name: "bridge", driver: "bridge", internal: false, builtin: true, usedBy: [] }])

describe("things", () => {
  it.each([
    { given: "an image with two names", when: "shown", got: images[0].line, want: "also nginx:latest, made just now" },
    { given: "an image with none", when: "shown", got: images[1].line, want: "bbbbbbbbbbbb, a newer one took its name, made just now" },
    { given: "four users", when: "named", got: usedLine(images[0]), want: "Used by a, b, c and 1 more" },
    { given: "a volume Docker named", when: "shown", got: volumes[0].name, want: "cccccccccccc" },
    { given: "one volume measured", when: "added up", got: totalSize(volumes), want: "1.0 KiB" },
    { given: "none measured", when: "added up", got: totalSize(networks), want: "" },
    { given: "Docker's own network", when: "asked whether it can go", got: unused(networks[0]), want: false },
    { given: "a stack's name", when: "searched", got: filterThings(volumes, "WIKI", true).map((t) => t.id), want: ["db"] },
    { given: "an image in use", when: "only unused are kept", got: filterThings(images, "", true).length, want: 1 },
  ])("GIVEN $given: WHEN $when -> THEN $want", ({ got, want }) => expect(got).toEqual(want))
})
