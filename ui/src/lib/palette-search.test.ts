import { describe, expect, it } from "vitest"

import { search } from "./palette-search"
import { SECTIONS } from "./sections"

const items = SECTIONS.map((s) => ({ name: s.label, hint: s.group, keywords: s.keywords }))

describe("search", () => {
  const testCases = [
    { given: "the sections", when: "SFTP is typed", query: "SFTP", top: "File Sharing", via: "SFTP" },
    { given: "the sections", when: "smb is typed in lower case", query: "smb", top: "File Sharing", via: "SMB" },
    { given: "the sections", when: "cron is typed", query: "cron", top: "Scheduled Tasks", via: "Cron" },
    { given: "the sections", when: "wireguard is typed", query: "wireguard", top: "Connections", via: "WireGuard" },
    { given: "the sections", when: "a name prefix is typed", query: "fire", top: "Firewall", via: undefined },
    { given: "the sections", when: "a name and a keyword match different pages", query: "file", top: "File Sharing", via: undefined },
    { given: "the sections", when: "two words narrow to one page", query: "time machine", top: "File Sharing", via: "Time Machine" },
    { given: "the sections", when: "the group is typed", query: "cluster", top: "Nodes", via: "Cluster" },
    { given: "the sections", when: "shorthand of a name is typed", query: "bkp", top: "Backup and Restore", via: undefined },
  ]

  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $top ranks first", ({ query, top, via }) => {
    const hits = search(items, query)
    expect(hits[0]?.item.name).toBe(top)
    expect(hits[0]?.via).toBe(via)
  })

  it("GIVEN the menu: WHEN a group is named -> THEN no page has that name too", () => {
    const pages = SECTIONS.map((s) => s.label.toLowerCase())
    expect(SECTIONS.map((s) => s.group.toLowerCase()).filter((g) => pages.includes(g))).toEqual([])
  })

  const emptyCases = [
    { given: "the sections", when: "nothing matches", query: "zzqx", count: 0 },
    { given: "the sections", when: "the query is blank", query: "   ", count: SECTIONS.length },
  ]

  it.each(emptyCases)("GIVEN $given: WHEN $when -> THEN $count items come back", ({ query, count }) => {
    expect(search(items, query)).toHaveLength(count)
  })
})
