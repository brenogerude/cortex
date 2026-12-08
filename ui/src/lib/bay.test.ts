import { describe, expect, it } from "vitest"

import { orderDisks, slotText } from "@/lib/bay"
import type { DiskEntry } from "@/lib/types"

function d(alias: string, device: string, bayNo = 0): DiskEntry {
  return { alias, device, bayNo } as DiskEntry
}

describe("orderDisks", () => {
  const testCases = [
    {
      given: "disks in no bay",
      when: "ordered",
      then: "they follow the device order",
      disks: [d("c", "/dev/sdc"), d("a", "/dev/sda"), d("b", "/dev/sdb")],
      want: ["a", "b", "c"],
    },
    {
      given: "a mix of bay and no-bay disks",
      when: "ordered",
      then: "no-bay disks come first, then bay disks by slot",
      disks: [d("s3", "/dev/sda", 3), d("nvme", "/dev/nvme0n1"), d("s1", "/dev/sdc", 1), d("sdb", "/dev/sdb"), d("s2", "/dev/sdd", 2)],
      want: ["nvme", "sdb", "s1", "s2", "s3"],
    },
    {
      given: "sdz and sdaa",
      when: "ordered",
      then: "the shorter kernel name comes first",
      disks: [d("aa", "/dev/sdaa"), d("z", "/dev/sdz")],
      want: ["z", "aa"],
    },
    {
      given: "a detached disk with no device",
      when: "ordered",
      then: "it sorts after the attached ones",
      disks: [d("gone", ""), d("a", "/dev/sda")],
      want: ["a", "gone"],
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", ({ disks, want }) => {
    expect(orderDisks(disks).map((x) => x.alias)).toEqual(want)
  })
})

describe("slotText", () => {
  it.each([{ given: "slot 2", no: 2, want: "Bay - Slot 2" }])("GIVEN $given: WHEN named -> THEN reads $want", ({ no, want }) => {
    expect(slotText(no)).toBe(want)
  })
})
