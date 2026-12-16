import { describe, expect, it } from "vitest"

import type { LanConfig, NetBus } from "./types"

import { busLabel, busSlowerText, cidrOverlaps, dnsPath, formatSpeed, inSubnet, secondsLeft, suggestLanAddress } from "./gateway"

const bus = (b: Partial<NetBus>): NetBus => ({ bus: "", standard: "", speed: "", max: "", driver: "", slot: "", slower: false, ...b })

const lanOf = (l: Partial<LanConfig>) => ({ address: "10.42.0.1/24", localDns: true, dns: ["172.18.0.53"], ...l }) as LanConfig

describe("gateway helpers", () => {
  const cases = [
    { given: "the NAS (WAN 192.168.1.0/24, Docker 172.17/16)", when: "a LAN is suggested", then: "10.42.0.1/24 is offered",
      run: () => suggestLanAddress(["192.168.1.100/24", "172.17.0.1/16"]), want: "10.42.0.1/24" },
    { given: "10.42.0.0/24 already used", when: "a LAN is suggested", then: "the next free subnet is offered",
      run: () => suggestLanAddress(["10.42.0.9/24"]), want: "10.43.0.1/24" },
    { given: "a /24 inside a /16", when: "compared", then: "they overlap",
      run: () => cidrOverlaps("172.17.5.1/24", "172.17.0.1/16"), want: true },
    { given: "two different /24s", when: "compared", then: "they do not overlap",
      run: () => cidrOverlaps("10.42.0.1/24", "10.43.0.1/24"), want: false },
    { given: "a client on the LAN", when: "checked", then: "it is inside",
      run: () => inSubnet("10.42.0.20", "10.42.0.1/24"), want: true },
    { given: "a WAN address", when: "checked against the LAN", then: "it is outside",
      run: () => inSubnet("192.168.1.50", "10.42.0.1/24"), want: false },
    { given: "a deadline 30.2s away", when: "counted", then: "31 seconds are left",
      run: () => secondsLeft("2026-11-15T12:00:30.200Z", Date.parse("2026-11-15T12:00:00Z")), want: 31 },
    { given: "a past deadline", when: "counted", then: "0 is shown",
      run: () => secondsLeft("2026-11-15T11:00:00Z", Date.parse("2026-11-15T12:00:00Z")), want: 0 },
    { given: "a gigabit link", when: "formatted", then: "1 Gb/s", run: () => formatSpeed(1000), want: "1 Gb/s" },
    { given: "an unknown speed", when: "formatted", then: "nothing is shown", run: () => formatSpeed(-1), want: "" },
    { given: "a PCIe 3.0 x1 card", when: "its bus is tagged", then: "the link is named",
      run: () => busLabel(bus({ bus: "PCIe", standard: "PCIe 3.0 x1" })), want: "PCIe 3.0 x1" },
    { given: "a port built into the chipset", when: "its bus is tagged", then: "Chipset",
      run: () => busLabel(bus({ bus: "PCI", standard: "Built into the chipset" })), want: "Chipset" },
    { given: "a USB 3 adapter at USB 2 speed", when: "explained", then: "it says to use a USB 3 port",
      run: () => busSlowerText(bus({ bus: "USB", standard: "USB 2.0 High Speed", slower: true })).includes("USB 3 port"), want: true },
    { given: "a x4 card in a x1 slot", when: "explained", then: "both links are named",
      run: () => busSlowerText(bus({ bus: "PCIe", standard: "PCIe 3.0 x1", max: "PCIe 3.0 x4 (8.0 GT/s)", slower: true })), want: "The card supports PCIe 3.0 x4 (8.0 GT/s) but runs at PCIe 3.0 x1. Move it to a faster slot to get its full bandwidth." },
    { given: "devices that ask the servers themselves", when: "the DNS is read", then: "only the servers show",
      run: () => dnsPath(lanOf({ localDns: false })), want: "172.18.0.53" },
    { given: "a container as the DNS", when: "the DNS is read", then: "its name and address show",
      run: () => dnsPath(lanOf({ dnsContainer: "adguard" })), want: "10.42.0.1 -> adguard (172.18.0.53)" },
    { given: "a container that is down", when: "the DNS is read", then: "the backup shows",
      run: () => dnsPath(lanOf({ dnsContainer: "adguard", dns: ["8.8.8.8"], dnsOnBackup: true })), want: "10.42.0.1 -> 8.8.8.8 (backup of adguard)" },
    { given: "a link at full speed", when: "explained", then: "nothing is said",
      run: () => busSlowerText(bus({ bus: "PCIe", standard: "PCIe 3.0 x1" })), want: "" },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ run, want }) => {
    expect(run()).toEqual(want)
  })
})
